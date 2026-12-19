package grpc

import "testing"

// TestWorkspaceQueueReason checks the closed wire vocabulary and removal on admission.
// TestWorkspaceQueueReason проверяет словарь причин и очистку поля после допуска.
func TestWorkspaceQueueReason(t *testing.T) {
	for _, reason := range []string{"SAVING_WORKSPACE", "RESTORING_WORKSPACE"} {
		if got := castRuntimeQueueReason("QUEUED", reason); got == nil || *got != reason {
			t.Errorf("missing queue reason %s", reason)
		}
		if got := castRuntimeQueueReason("RUNNING", reason); got == nil || *got != reason {
			t.Errorf("missing reason for queued execution in active root: %s", reason)
		}
		for _, state := range []string{"SUCCEEDED", "FAILED", "CANCELLED"} {
			if castRuntimeQueueReason(state, reason) != nil {
				t.Errorf("stale queue reason for %s", state)
			}
		}
	}
	if castRuntimeQueueReason("QUEUED", "CUSTOM_REASON") != nil {
		t.Error("unrecognized queue reason exposed")
	}
}
