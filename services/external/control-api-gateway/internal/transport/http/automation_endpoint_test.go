package httptransport

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	pb "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/libs/go/controlplaneclient"
	"github.com/codex-k8s/kodex/services/external/control-api-gateway/internal/transport/http/generated"
	"google.golang.org/grpc"
)

// automationQueries records only the RPC reached after binding the project selector.
// automationQueries сохраняет только вызов после привязки селектора проекта.
type automationQueries struct {
	pb.PlatformQueryServiceClient
	preview *pb.PreviewAutomationRuleRequest
}

// PreviewAutomationRule supplies a stable decision without materializing a run.
// PreviewAutomationRule возвращает фиксированное решение без создания запуска.
func (q *automationQueries) PreviewAutomationRule(_ context.Context, req *pb.PreviewAutomationRuleRequest, _ ...grpc.CallOption) (*pb.PreviewAutomationRuleResponse, error) {
	q.preview = req
	return &pb.PreviewAutomationRuleResponse{Decisions: []*pb.AutomationDecision{{Key: "team", Reason: "MATCH"}}}, nil
}

// TestAutomationPreviewBoundary keeps typed literals exact and rejects forged ownership before forwarding.
// TestAutomationPreviewBoundary сохраняет литералы и отклоняет подмену владельца до передачи запроса.
func TestAutomationPreviewBoundary(t *testing.T) {
	q := &automationQueries{}
	s := &Server{control: &controlplaneclient.Client{Query: q}}
	term := `{"op":"EQ","path":"/sum","valueJson":"9007199254740993"}`
	for range 4 {
		term = `{"op":"NOT","terms":[` + term + `]}`
	}
	body := `{"rule":{"source":{"kind":"WEBHOOK"},"routing":{"mode":"FIRST","branches":[{"key":"team","when":` + term + `}]}},"sampleJson":"{}"}`
	call := func(ref, content string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		s.PreviewAutomationRule(w, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(content)), ref, generated.PreviewAutomationRuleParams{})
		return w
	}
	const project = "prj_fixture01"
	w := call(project, body)
	if w.Code != 200 || q.preview.GetProjectRef() != project || !strings.Contains(w.Body.String(), `"team"`) {
		t.Fatalf("invalid projection: %d %s", w.Code, w.Body.String())
	}
	cond := q.preview.Rule.Routing.Branches[0].When
	for range 4 {
		if len(cond.Terms) != 1 {
			t.Fatal("missing nested term")
		}
		cond = cond.Terms[0]
	}
	if cond.ValueJson != "9007199254740993" {
		t.Fatal("inexact literal")
	}
	q.preview = nil
	if call(project, `{"actorRef":"forged",`+body[1:]).Code != 400 || call("bad/ref", body).Code != 400 || q.preview != nil {
		t.Fatal("untrusted request reached owner")
	}
}

// TestAutomationReceiverProjection retains negative settings and exposes no secret fields.
// TestAutomationReceiverProjection сохраняет выключенные параметры и исключает ключи из ответа.
func TestAutomationReceiverProjection(t *testing.T) {
	w := httptest.NewRecorder()
	writeMessage(w, http.StatusOK, &pb.ListAutomationReceiversResponse{Receivers: []*pb.AutomationReceiver{{Ref: "rec_fixture01", Version: 4}}, Page: &pb.PageInfo{}}, "", "receivers")
	var page struct {
		Items []map[string]any `json:"items"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &page) != nil || len(page.Items) != 1 || page.Items[0]["enabled"] != false || page.Items[0]["idempotent"] != false || page.Items[0]["version"] != float64(4) || strings.Contains(w.Body.String(), "signingKey") {
		t.Fatalf("invalid page: %d %s", w.Code, w.Body.String())
	}
}
