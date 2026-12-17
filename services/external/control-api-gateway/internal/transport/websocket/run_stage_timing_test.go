package websockettransport

import (
	"testing"
	"time"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// TestRunStageTimingProjection exercises the common HTTP mapper and closed realtime decoder with active,
// paused and malformed execution snapshots without requiring a network connection.
// TestRunStageTimingProjection проверяет общий HTTP-преобразователь и закрытый декодер потока на активном,
// приостановленном и повреждённом снимках выполнения без сетевого подключения.
func TestRunStageTimingProjection(t *testing.T) {
	deadline := timestamppb.New(time.Unix(1800000000, 0))
	binding := &cp.RunEventExecution{RunRef: "run_fixture01", NodeRef: "nod_fixture01", SessionRef: "ses_fixture01", TurnRef: "trn_fixture01", TurnNumber: 1, Attempt: 1}
	event := &cp.RunEvent{Type: cp.RunEventType_RUN_EVENT_TYPE_TURN_PROGRESS, NodeRef: binding.NodeRef, Execution: binding,
		NodeState:   cp.RunNodeState_RUN_NODE_STATE_RUNNING,
		Node:        &cp.RunNode{RunRef: binding.RunRef, Ref: binding.NodeRef, TurnRef: binding.TurnRef, Attempt: 1, State: cp.RunNodeState_RUN_NODE_STATE_RUNNING, Type: cp.RunNodeType_RUN_NODE_TYPE_AGENT_EXECUTION},
		StageTiming: &cp.RunStageTiming{Stage: "TURN", DeadlineAt: deadline}}
	got, err := projectRunEvent(event, nil)
	if err != nil || got.StageTiming == nil || got.StageTiming.DeadlineAt == nil || *got.StageTiming.DeadlineAt != deadline.AsTime().Format(time.RFC3339) {
		t.Fatalf("turn deadline missing: %v", err)
	}
	remaining := int32(37)
	event.StageTiming.PausedSeconds = &remaining
	if _, err := projectRunEvent(event, nil); err == nil {
		t.Fatal("mixed clocks accepted")
	}
	event.Type = cp.RunEventType_RUN_EVENT_TYPE_NODE_STATE_CHANGED
	event.NodeState = cp.RunNodeState_RUN_NODE_STATE_QUEUED
	event.Node.State = event.NodeState
	event.StageTiming = &cp.RunStageTiming{Stage: "IMAGE_PREPARATION", PausedSeconds: &remaining}
	got, err = projectRunEvent(event, nil)
	if err != nil || got.StageTiming == nil || got.StageTiming.PausedSeconds == nil || *got.StageTiming.PausedSeconds != 37 || got.StageTiming.DeadlineAt != nil {
		t.Fatalf("paused budget missing: %v", err)
	}
	binding.Attempt++
	if _, err := projectRunEvent(event, nil); err == nil {
		t.Fatal("stale timing accepted")
	}
}
