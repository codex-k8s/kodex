package callback

import (
	"encoding/json"
	"io"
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

// TestOpenDeliveryArtifact binds the exact file and hidden claim to the execution transport.
// A missing pin never reaches the owner and response metadata must match before any byte is read.
// TestOpenDeliveryArtifact связывает точное вложение и закрытое назначение с исполнением.
// Неполные данные отклоняются локально, метаданные ответа сверяются до первого чтения.
func TestOpenDeliveryArtifact(t *testing.T) {
	input := validWarmTurnFixture()
	file := runtimecontract.SessionDeliveryAttachment{Ref: "art_" + strings.Repeat("a", 24), Revision: 5, Name: "test.txt", MediaType: "text/plain", SizeBytes: 3, SHA256: strings.Repeat("b", 64)}
	binding := runtimecontract.SessionDeliveryArtifactBinding{DeliveryRef: "dlv_" + strings.Repeat("d", 24), ClaimToken: "dlc_" + strings.Repeat("c", 24), NativeID: "msg_" + strings.Repeat("1", 64), Attachment: file}
	for _, scenario := range []string{"exact", "missing", "revoked", "length", "digest", "media", "duplicate", "encoding"} {
		t.Run(scenario, func(t *testing.T) {
			var calls atomic.Int32
			s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				var got runtimecontract.SessionDeliveryArtifactBinding
				if r.Method != http.MethodPost || r.URL.Path != "/v1/executions/"+input.LeaseRef+"/delivery-artifact" || r.URL.RawQuery != "" ||
					r.Header.Get("Authorization") != "Bearer synthetic-ticket" || r.Header.Get("X-Kodex-Callback-Method") != "delivery-artifact" ||
					r.Header.Get("X-Kodex-Execution-Binding-Digest") != input.ExecutionBindingDigest ||
					r.Header.Get("Accept") != file.MediaType || json.NewDecoder(r.Body).Decode(&got) != nil || got != binding {
					t.Error("wrong delivery binding")
				}
				w.Header().Set("Content-Type", file.MediaType)
				w.Header().Set("X-Kodex-Artifact-Digest", "sha256:"+file.SHA256)
				switch scenario {
				case "revoked":
					w.WriteHeader(http.StatusForbidden)
					return
				case "length":
					w.Header().Set("Content-Length", "4")
				case "digest":
					w.Header().Set("X-Kodex-Artifact-Digest", "sha256:"+strings.Repeat("d", 64))
				case "media":
					w.Header().Set("Content-Type", "text/markdown")
				case "duplicate":
					w.Header().Add("X-Kodex-Artifact-Digest", "extra")
				case "encoding":
					w.Header().Set("Content-Encoding", "gzip")
				}
				_, _ = io.WriteString(w, "abc")
			}))
			defer s.Close()
			base, err := url.Parse(s.URL)
			if err != nil {
				t.Fatal(err)
			}
			client := &Client{base: base, files: s.Client(), token: "synthetic-ticket"}
			value := binding
			if scenario == "missing" {
				value.Attachment.Revision = 0
			}
			body, err := client.OpenDeliveryArtifact(t.Context(), input, value)
			if scenario == "exact" {
				if err != nil {
					t.Fatal(err)
				}
				data, err := io.ReadAll(body)
				if body.Close() != nil || err != nil || string(data) != "abc" {
					t.Fatal("stream unavailable")
				}
			} else if err == nil || body != nil {
				t.Fatal("invalid response exposed a stream")
			}
			if (calls.Load() == 0) != (scenario == "missing") {
				t.Fatal("invalid claim reached owner")
			}
		})
	}
}
