package httptransport

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/libs/go/controlplaneclient"
	"github.com/codex-k8s/kodex/services/external/control-api-gateway/internal/transport/http/generated"
	"google.golang.org/protobuf/proto"
)

// TestChatTextReviewHTTPProjection exercises the generated router with exact long text, compact cards and invalid upstream combinations.
// TestChatTextReviewHTTPProjection проверяет сгенерированный маршрут с точным длинным текстом, краткими карточками и ошибками источника.
func TestChatTextReviewHTTPProjection(t *testing.T) {
	markdown := "| ссылка | значение |\r\n" + strings.Repeat("длинная строка ", 800) + "конец\r\n"
	digest := sha256.Sum256([]byte(markdown))
	for _, mode := range []string{"detail", "list", "missing", "digest", "leak", "external", "mixed"} {
		gate := gateCatalogFixture().Gates[0]
		gate.AllowedDecisions = []cp.OwnerGateDecision{cp.OwnerGateDecision_OWNER_GATE_DECISION_APPROVE, cp.OwnerGateDecision_OWNER_GATE_DECISION_REQUEST_CHANGES, cp.OwnerGateDecision_OWNER_GATE_DECISION_REJECT}
		for _, decision := range gate.AllowedDecisions {
			gate.DecisionConsequences = append(gate.DecisionConsequences, &cp.OwnerGateDecisionConsequence{Decision: decision, SafeSummary: "i18n:CHAT_TEXT_REVIEW_SCOPE"})
		}
		gate.TextReview = &cp.ChatTextReview{RequestTurnRef: "trn_request01", SourceTurnRef: "trn_source01", SourceMessageRef: "msg_review01", Revision: 2, FirstLine: 1, LastLine: 2, Sha256: hex.EncodeToString(digest[:]), Markdown: markdown}
		var response proto.Message = &cp.GetOwnerGateResponse{Gate: gate}
		path := "/api/v1/owner-gates/" + gate.Ref
		if mode == "list" || mode == "leak" {
			response = &cp.ListOwnerGatesResponse{Gates: []*cp.OwnerGate{gate}, Total: 1}
			path = "/api/v1/owner-gates"
		}
		switch mode {
		case "list", "missing":
			gate.TextReview.Markdown = ""
		case "digest":
			gate.TextReview.Sha256 = strings.Repeat("a", 64)
		case "external":
			gate.DecisionConsequences[0].ExecutesExternalEffect = true
		case "mixed":
			gate.IntegrationIntent = &cp.IntegrationIntent{}
		}
		recorder := httptest.NewRecorder()
		catalogTestHandler(&catalogRPCRecorder{response: response}).ServeHTTP(recorder, httptest.NewRequest("GET", path, nil))
		if mode != "detail" && mode != "list" {
			if recorder.Code != 502 || strings.Contains(recorder.Body.String(), "конец") {
				t.Fatalf("invalid review %s returned HTTP %d", mode, recorder.Code)
			}
			continue
		}
		var body map[string]any
		if recorder.Code != 200 || json.Unmarshal(recorder.Body.Bytes(), &body) != nil {
			t.Fatalf("review %s returned HTTP %d", mode, recorder.Code)
		}
		if mode == "list" {
			body = body["items"].([]any)[0].(map[string]any)
		}
		review, _ := body["textReview"].(map[string]any)
		if review["revision"] != float64(2) || review["sha256"] != gate.TextReview.Sha256 || (mode == "detail" && review["markdown"] != markdown) || (mode == "list" && review["markdown"] != nil) {
			t.Fatalf("review %s changed the selector or bytes", mode)
		}
	}
}

// TestChatTextReviewFeedbackHTTP checks the Unicode limit in both directions and rejects an overlong comment before the owner RPC.
// TestChatTextReviewFeedbackHTTP проверяет лимит символов Unicode в обоих направлениях и отклоняет слишком длинный комментарий до вызова владельца.
func TestChatTextReviewFeedbackHTTP(t *testing.T) {
	full := strings.Repeat("я📝", 1999) + "ж!"
	for _, comment := range []string{full, full + "?", "invalid\x00comment"} {
		gate := gateCatalogFixture().Gates[0]
		gate.DecisionComment = full
		gate.Decision = cp.OwnerGateDecision_OWNER_GATE_DECISION_REQUEST_CHANGES
		gate.State = cp.OwnerGateState_OWNER_GATE_STATE_CHANGES_REQUESTED
		client := &catalogRPCRecorder{response: &cp.ResolveOwnerGateResponse{Gate: gate}}
		handler := generated.Handler(&Server{control: &controlplaneclient.Client{Command: cp.NewPlatformCommandServiceClient(client)}})
		payload, err := json.Marshal(map[string]string{"decision": "REQUEST_CHANGES", "comment": comment})
		if err != nil {
			t.Fatal(err)
		}
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, managedTestRequest("POST", "/api/v1/owner-gates/"+gate.Ref+"/resolution", string(payload)))
		if comment != full {
			if recorder.Code != 400 || client.request != nil {
				t.Fatalf("invalid decision comment reached RPC or returned HTTP %d", recorder.Code)
			}
			continue
		}
		request, ok := client.request.(*cp.ResolveOwnerGateRequest)
		if recorder.Code != 200 || !ok || request.Comment != full || request.Decision != gate.Decision {
			t.Fatalf("resolution lost the full Unicode comment, HTTP %d", recorder.Code)
		}
		var response struct {
			Gate struct{ DecisionComment string }
		}
		if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil || response.Gate.DecisionComment != full {
			t.Fatal("response lost the full decision comment", err)
		}
	}
}
