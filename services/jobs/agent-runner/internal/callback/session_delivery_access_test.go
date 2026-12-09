package callback

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
)

// TestSessionDeliveryAccessUsesOnlyBoundCredentials verifies reauthorization reaches the configured
// owner with exact runtime assertions, and bad input is rejected without contacting it.
// TestSessionDeliveryAccessUsesOnlyBoundCredentials проверяет точные callback-привязки и отказ лишнему запросу.
func TestSessionDeliveryAccessUsesOnlyBoundCredentials(t *testing.T) {
	input := validWarmTurnFixture()
	path := "/v1/executions/" + input.LeaseRef + "/delivery-access"
	id := "msg_" + strings.Repeat("a", 64)
	var seen atomic.Int32
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		seen.Add(1)
		var check runtimecontract.SessionDeliveryAccessRequest
		if request.Method != http.MethodPost || request.URL.Path != path ||
			request.Header.Get("Authorization") != "Bearer synthetic-execution-ticket" ||
			request.Header.Get("X-Kodex-Callback-Method") != "delivery-access" ||
			request.Header.Get("X-Kodex-Execution-Binding-Digest") != input.ExecutionBindingDigest ||
			request.Header.Get("X-Kodex-Session-Ref") != input.SessionRef || request.Header.Get("Cookie") != "" ||
			json.NewDecoder(request.Body).Decode(&check) != nil || len(check.NativeIDs) != 1 || check.NativeIDs[0] != id ||
			check.Purpose != "MODEL" {
			t.Error("authorization escaped its bound callback")
		}
		writer.WriteHeader(http.StatusForbidden)
	}))
	defer upstream.Close()
	base, err := url.Parse(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}
	client := &Client{http: upstream.Client(), base: base, token: "synthetic-execution-ticket"}
	valid := `{"purpose":"MODEL","native_ids":["` + id + `"]}`
	request := httptest.NewRequest(http.MethodPost, path, strings.NewReader(valid))
	request.Header.Set("Authorization", "Bearer synthetic-local-token")
	request.Header.Set("Cookie", "synthetic=ignored")
	result := httptest.NewRecorder()
	client.ServeSessionDeliveryAccess(result, request, input)
	if result.Code != http.StatusForbidden || seen.Load() != 1 {
		t.Fatal("negative owner result did not close the model boundary")
	}
	for _, body := range []string{
		`{"purpose":"MODEL","purpose":"RESUME","native_ids":["` + id + `"]}`,
		`{"purpose":"MODEL","native_ids":["` + id + `","other"]}`,
	} {
		result = httptest.NewRecorder()
		client.ServeSessionDeliveryAccess(result, httptest.NewRequest(http.MethodPost, path, strings.NewReader(body)), input)
		if result.Code != http.StatusBadRequest || seen.Load() != 1 {
			t.Fatal("malformed file authorization reached the owner")
		}
	}
}
