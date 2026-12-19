package platform

import (
	"testing"
	"time"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
)

// TestRunStageTimingPreparation distinguishes a frozen resource wait, scheduler credit and a resumed absolute deadline.
// TestRunStageTimingPreparation отличает замороженную паузу, возврат бюджета планировщика и новый абсолютный срок.
func TestRunStageTimingPreparation(t *testing.T) {
	candidate := claimableExecution{nodeRef: "node", attempt: 1, generation: 2}
	now := time.Unix(1000, 0)
	row := runtimeImagePreparationRow{ref: "fixture", state: "SUSPENDED", executionAttempt: 1, executionGeneration: 2,
		deadline: now.Add(27 * time.Second), updatedAt: now.Add(400 * time.Millisecond)}
	row.work.ActiveBudgetSeconds = 60
	row.work.NodeRef = candidate.nodeRef
	for reason, want := range map[string]int32{"i18n:RUNTIME_WAITING_CPU": 27, "i18n:RUNTIME_WAITING_SCHEDULER": 60} {
		got := preparationTiming(row, candidate, reason)
		if got == nil || got.DeadlineAt != nil || got.PausedSeconds == nil || *got.PausedSeconds != want {
			t.Fatal("paused preparation lost its exact budget")
		}
	}
	row.state = "OPEN"
	row.deadline = now.Add(2 * time.Hour)
	got := preparationTiming(row, candidate, "i18n:RUNTIME_PREPARING_IMAGES")
	if got == nil || got.PausedSeconds != nil || !got.DeadlineAt.Equal(row.deadline) {
		t.Fatal("resumed preparation did not expose its own deadline")
	}
	candidate.generation++
	if preparationTiming(row, candidate, "i18n:RUNTIME_PREPARING_IMAGES") != nil {
		t.Fatal("stale generation acquired a timer")
	}
}

// TestControllerStageTiming permits only the reserved controller progress vocabulary and rejects mixed evidence.
// TestControllerStageTiming принимает только коды контроллера и отвергает смешанные данные.
func TestControllerStageTiming(t *testing.T) {
	deadline := time.Now().UTC()
	for code, stage := range map[string]string{"WORKLOAD_STARTING": "POD_STARTUP", "WORKLOAD_SCHEDULED": "TURN"} {
		evidence, err := controllerTiming(command.LeaseInput{Progress: "i18n:" + code, StageDeadlineAt: &deadline})
		if err != nil || len(evidence) != 1 || !evidence[0].valid("TURN_PROGRESS", nil, "") || evidence[0].stageTiming.Stage != stage ||
			!evidence[0].stageTiming.DeadlineAt.Equal(deadline) {
			t.Fatal("missing controller deadline")
		}
	}
	for _, payload := range []command.LeaseInput{
		{Progress: "message", StageDeadlineAt: &deadline},
		{Progress: "i18n:WORKLOAD_SCHEDULED", StageDeadlineAt: &deadline, Message: &entity.RunMessage{}},
		{Progress: "i18n:WORKLOAD_SCHEDULED", StageDeadlineAt: &deadline, Financial: &entity.ProviderFinancialSummary{}},
	} {
		if _, err := controllerTiming(payload); err == nil {
			t.Fatal("mixed or arbitrary progress accepted")
		}
	}
	if evidence, err := controllerTiming(command.LeaseInput{Progress: "legacy"}); err != nil || len(evidence) != 0 {
		t.Fatal("fabricated a historical deadline")
	}
}
