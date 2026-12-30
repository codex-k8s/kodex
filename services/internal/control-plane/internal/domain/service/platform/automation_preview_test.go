package platform

import (
	"testing"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value/automation"
)

// TestPreviewAutomationDecisions checks local numeric refusal before work exists. Reordered
// target declarations must not truncate or reject an independent JSON webhook.
// TestPreviewAutomationDecisions проверяет отказ до создания работы. Перестановка назначений
// не должна искажать или отклонять точный JSON соседнего вебхука.
func TestPreviewAutomationDecisions(t *testing.T) {
	d := automation.Definition{Name: "Сверка", MaxConcurrent: 2, MaxAttempts: 1, Source: automation.Source{Kind: "RUN_FINISHED", TargetType: "AGENT", TargetRef: "agent_source", TargetVersion: 1, Outcomes: []string{"SUCCEEDED"}},
		Routing: automation.Routing{Mode: "ALL"},
		Targets: []automation.Target{
			{Key: "remote", Kind: "WEBHOOK", ConnectionRef: "receiver_ref", ConnectionVersion: 1},
			{Key: "employee", Kind: "AGENT", TargetRef: "agent_second", TargetVersion: 1, AutomationText: "Проверить"},
			{Key: "process", Kind: "WORKFLOW", TargetRef: "workflow_one", TargetVersion: 1},
		}}
	for _, key := range []string{"employee", "process", "remote"} {
		d.Routing.Branches = append(d.Routing.Branches, automation.Branch{Key: key, Fields: []automation.Field{{Key: "value", Kind: "NUMBER", Path: "/value"}}})
	}
	if err := d.Validate(); err != nil {
		t.Fatal("invalid fixture", err)
	}
	for _, sample := range []string{`{"value":9007199254740993}`, `{"value":17.10}`} {
		clean, err := previewProjection([]byte(sample))
		if err != nil {
			t.Fatal(err)
		}
		decisions, err := previewAutomationDecisions(d, clean)
		if err != nil || len(decisions) != 3 {
			t.Fatal("preview decisions", err)
		}
		for i, item := range decisions {
			if item.Key != d.Routing.Branches[i].Key {
				t.Fatal("preview order changed")
			}
			if i < 2 && sample == `{"value":9007199254740993}` {
				if item.Reason != "NUMBER_PRECISION" || len(item.Input) != 0 {
					t.Fatal("precision loss not reported")
				}
			} else if item.Reason != "SELECTED" || string(item.Input) != sample {
				t.Fatal("exact JSON changed", item.Key, item.Reason)
			}
		}
	}
}
