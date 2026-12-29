package callback

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
)

// TestChatTextReviewTool checks opt-in discovery and a bounded two-phase selector without action authority.
// TestChatTextReviewTool проверяет явное назначение и двухфазный выбор текста без полномочий на действия.
func TestChatTextReviewTool(t *testing.T) {
	input := runtimecontract.RunnerInput{
		Mode: runtimecontract.RunnerModeTurn, AssistantScope: runtimecontract.AssistantScopeNone, ProjectRef: "prj_review01", TurnRef: "trn_review01",
		LeaseRef: "lea_review01", LeaseFence: "synthetic-fence", LeaseGeneration: 2,
	}
	const tool = runtimecontract.TextReviewTool
	params := map[string]any{"purpose": "Описание задачи", "source": "PREVIOUS_FINAL", "first_line": "1", "last_line": "10"}
	if _, _, _, ok := safeToolCallParameters(input, tool, params); ok || slices.Contains(runtimecontract.RuntimeMCPToolNames(input), tool) {
		t.Fatal("unassigned employee can request review")
	}
	input.Capabilities = []string{runtimecontract.TextReviewCapability}
	if !slices.Contains(runtimecontract.RuntimeMCPToolNames(input), tool) || !slices.ContainsFunc(tools(input), func(item map[string]any) bool { return item["name"] == tool }) {
		t.Fatal("review tool missing from producer or consumer")
	}
	owner := &toolProjectionOwner{}
	server := toolProjectionServer(owner)
	for _, revision := range []int64{1, 2} {
		if _, err := server.recordToolCallPhase(t.Context(), input, tool, params, map[string]any{"status": "PENDING_FINAL"}, nil, json.RawMessage(`"request-review1"`), 0, revision); err != nil {
			t.Fatal(err)
		}
	}
	if len(owner.requests) != 2 || owner.requests[0].GetSafeResult() != "" || owner.requests[1].GetSafeResult() != "PENDING_FINAL" || owner.invocations != 0 {
		t.Fatal("review selector did not retain the two-phase receipt")
	}
	for _, args := range []map[string]any{
		{"purpose": "test", "source": "CURRENT_FINAL", "text": "substitute"},
		{"purpose": "test", "source": "CURRENT_FINAL", "decision": "APPROVE"},
		{"purpose": "test", "source": "CURRENT_FINAL", "first_line": "1"},
		{"purpose": "test", "source": "CURRENT_FINAL", "first_line": "9", "last_line": "08"},
		{"purpose": "test", "source": "FOREIGN"},
	} {
		if _, _, _, ok := safeToolCallParameters(input, tool, args); ok {
			t.Fatal("invalid review selector accepted")
		}
	}
	input.AssistantScope = runtimecontract.AssistantScopeProject
	if runtimecontract.RuntimeTextReviewAvailable(input) {
		t.Fatal("assistant can submit private chat text")
	}
}
