package platform

import (
	"testing"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
)

// TestResumeBlockedByCurrentWorkspaceSnapshot checks that pause and writer authority still take
// priority and that an existing queued turn cannot bypass workspace failure.
// TestResumeBlockedByCurrentWorkspaceSnapshot проверяет приоритет паузы и писателя. Существующий
// ход в очереди также не разрешает возобновление после отказа снимка.
func TestResumeBlockedByCurrentWorkspaceSnapshot(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name, mode, state, reason  string
		paused, hasWriter, hasTurn bool
	}{
		{name: "idle", mode: "RESUME", state: "FAILED", reason: errs.WorkspaceSnapshotFailedReason, paused: true},
		{name: "queued", mode: "RESUME", state: "FAILED", reason: errs.WorkspaceSnapshotFailedReason, paused: true, hasTurn: true},
		{name: "not_paused", mode: "RESUME", state: "FAILED", reason: "SESSION_NOT_PAUSED"},
		{name: "writer_retained", mode: "RESUME", state: "FAILED", reason: "SESSION_STOP_PENDING", paused: true, hasTurn: true, hasWriter: true},
		{name: "stop", mode: "STOP", state: "STOPPED", paused: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			recipient := workMessageAdmission{state: "ACCEPTED", canReopen: true}
			selectWorkMessageControl(&recipient, workMessageControlState{
				workspaceSnapshotFailed: true, paused: test.paused, hasWriter: test.hasWriter, hasTurn: test.hasTurn,
				hasPending: true, hasCheckpoint: true,
			}, test.mode)
			if recipient.state != test.state || recipient.reason != test.reason || recipient.needsPump {
				t.Fatalf("unexpected control admission: state=%s reason=%s pump=%t", recipient.state, recipient.reason, recipient.needsPump)
			}
		})
	}
}
