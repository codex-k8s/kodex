package platform

import "testing"

// TestCurrentQueueReason checks storage waits, precedence and loss of the transient hint.
// TestCurrentQueueReason проверяет ожидание каталога, приоритет планировщика и сброс подсказки.
func TestCurrentQueueReason(t *testing.T) {
	for state, want := range map[string]string{
		"QUIESCING": "SAVING_WORKSPACE", "CHECKPOINT_PENDING": "SAVING_WORKSPACE",
		"RESTORE_READY": "RESTORING_WORKSPACE", "RESTORING": "RESTORING_WORKSPACE",
		"EMPTY": "", "RESTORED": "", "WRITING": "", "BLOCKED": "", "CHECKPOINT_READY": "",
	} {
		if got := currentQueueReason("QUEUED", "", &state); got != want {
			t.Errorf("workspace %s: got %q, want %q", state, got, want)
		}
		if currentQueueReason("RUNNING", "", &state) != want || currentQueueReason("FAILED", "", &state) != "" {
			t.Errorf("stale workspace hint for %s", state)
		}
		if currentQueueReason("QUEUED", "PREPARING_IMAGES", &state) != "PREPARING_IMAGES" {
			t.Errorf("scheduler reason lost for %s", state)
		}
	}
	if currentQueueReason("QUEUED", "", nil) != "" {
		t.Fatal("fabricated storage hint")
	}
}
