package platform

import (
	"testing"
	"time"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
)

// TestRunHistoryVisibilitySeparatesOriginFromGraph checks that the root delta cannot authorize
// hidden activity, that a recipient still sees its own assignment, and that an unknown origin
// leaves only a monotonically ordered public position.
// TestRunHistoryVisibilitySeparatesOriginFromGraph проверяет, что корневой delta не выдаёт
// скрытые события, адресат видит своё поручение, а неизвестное происхождение оставляет лишь курсор.
func TestRunHistoryVisibilitySeparatesOriginFromGraph(t *testing.T) {
	t.Parallel()
	visibility := runHistoryVisibility{
		runs:     map[string]bool{"run_root01": false, "run_child01": true, "run_child02": false},
		family:   map[string]bool{"run_root01": false, "run_child01": true, "run_child02": false},
		nodeRuns: map[string]string{"nod_root01": "run_root01", "nod_child01": "run_child01", "nod_child02": "run_child02"},
	}
	event := entity.RunEvent{
		RunRef: "run_root01", Sequence: 5, GraphRevision: 7,
		Type: "DELEGATION_CREATED", NodeRef: "nod_child01", EdgeRef: "edg_private",
		Delta: entity.RunEventDelta{
			Run:       &entity.RunDelta{Ref: "run_root01", State: "RUNNING", Version: 9, ResultSummary: "group report", GateRefs: []string{"gat_hidden"}},
			Node:      &entity.RunNode{RunRef: "run_child01", Ref: "nod_child01", ParentNodeRef: "nod_root01", CallbackSummary: "private callback"},
			Execution: &entity.RunEventExecution{RunRef: "run_child01", NodeRef: "nod_child01"},
			Edge:      &entity.RunEdge{Ref: "edg_private", SourceNodeRef: "nod_root01", TargetNodeRef: "nod_child01"},
			Message:   &entity.RunMessage{Phase: "USER", Text: "Bounded assignment for the selected recipient"},
		},
	}
	if visibility.allowsEvent(event, "run_child01") {
		t.Fatal("event included a hidden delegation endpoint")
	}
	visibility.restrictDelegationEdge(&event)
	if !visibility.allowsEvent(event, "run_child01") || event.Delta.Message == nil {
		t.Fatal("the selected recipient lost its own assignment")
	}
	if visibility.allowsEvent(event, "run_child02") {
		t.Fatal("hidden aggregate origin was ignored")
	}
	visibility.restrictEventGrouping(&event)
	if event.EdgeRef != "" || event.Delta.Edge != nil || event.Delta.Node.ParentNodeRef != "" ||
		event.Delta.Node.CallbackSummary != "" || event.Delta.Run.ResultSummary != "" || len(event.Delta.Run.GateRefs) != 0 ||
		event.Delta.Run.State == "RUNNING" {
		t.Fatal("restricted event has hidden origin or group details")
	}
	if visibility.allowsEvent(entity.RunEvent{Delta: entity.RunEventDelta{Run: event.Delta.Run}}, "inv_unknown") {
		t.Fatal("root traffic metadata authorized an unrecognized event origin")
	}
	redacted := redactedRunHistoryEvent(event.RunRef, event.Sequence, event.GraphRevision)
	if redacted.Sequence != event.Sequence || redacted.GraphRevision != event.GraphRevision ||
		redacted.Delta.Run.EventSequence != event.Sequence || redacted.RunRef != event.RunRef ||
		redacted.Delta.Message != nil || redacted.Delta.Execution != nil || !redacted.OccurredAt.Equal(time.Unix(0, 0)) {
		t.Fatalf("unexpected redacted position: %#v", redacted)
	}
}
