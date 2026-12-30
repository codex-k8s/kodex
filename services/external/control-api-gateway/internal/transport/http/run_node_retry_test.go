package httptransport

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/libs/go/controlplaneclient"
	"github.com/codex-k8s/kodex/services/external/control-api-gateway/internal/transport/http/generated"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// TestRunNodeRetry binds the read and explicit command to one graph node and fails closed on upstream drift or denial.
// TestRunNodeRetry связывает чтение и подтверждение с одним узлом и запрещает повтор при подмене или отказе владельца.
func TestRunNodeRetry(t *testing.T) {
	const root, node = "run_fixture01", "nod_fixture01"
	view := &cp.GetRunNodeRetryResponse{RunRef: root, NodeRef: node, NodeVersion: 3, FailurePhase: "UNKNOWN", EffectState: "UNKNOWN", RetryDisposition: "REVIEW_REQUIRED", Allowed: true}
	recorder := &catalogRPCRecorder{response: view}
	server := &Server{control: &controlplaneclient.Client{Query: cp.NewPlatformQueryServiceClient(recorder), Command: cp.NewPlatformCommandServiceClient(recorder)}}
	w := httptest.NewRecorder()
	server.GetRunNodeRetry(w, httptest.NewRequest("GET", "/", nil), root, node)
	var result generated.RunNodeRetry
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil || result.NodeVersion != 3 || result.RunRef != root || result.NodeRef != node || !result.Allowed || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("owner readback", w.Code)
	}
	view.NodeRef = "nod_other01"
	w = httptest.NewRecorder()
	server.GetRunNodeRetry(w, httptest.NewRequest("GET", "/", nil), root, node)
	if w.Code != 502 || strings.Contains(w.Body.String(), "nod_other01") {
		t.Fatal("foreign owner node disclosed")
	}
	recorder.request = nil
	recorder.failure = status.Error(codes.PermissionDenied, "private owner detail")
	invoke := func(payload string) *httptest.ResponseRecorder {
		response := httptest.NewRecorder()
		server.RetryRunNode(response, httptest.NewRequest("POST", "/", strings.NewReader(payload)), root, node, generated.RetryRunNodeParams{IfMatch: `"3"`, IdempotencyKey: "exact-retry-key"})
		return response
	}
	if w = invoke(`{"effectsReviewed":false}`); w.Code != 400 || recorder.request != nil {
		t.Fatal("review confirmation absent")
	}
	for range 2 {
		w = invoke(`{"effectsReviewed":true}`)
		req, ok := recorder.request.(*cp.RetryRunNodeRequest)
		if w.Code != 403 || !ok || req.RunRef != root || req.NodeRef != node || req.Mutation.GetExpectedVersion() != 3 || req.Mutation.GetIdempotencyKey() != "exact-retry-key" || !req.EffectsReviewed || strings.Contains(w.Body.String(), "private owner detail") {
			t.Fatal("owner retry identity")
		}
	}
}
