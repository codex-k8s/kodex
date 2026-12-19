package model

import (
	"context"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
)

// TestBoundTurnContext checks the seven-day ceiling without sleeping and preserves earlier
// parent cancellation, the independent owner workflow clock and legacy unbounded input.
// TestBoundTurnContext проверяет семисуточный предел без ожидания, сохраняет раннюю отмену
// родителя, независимые часы процесса владельца и прежний вход без локального ограничения.
func TestBoundTurnContext(t *testing.T) {
	input := Input{}
	parent := context.Background()
	plain, cancel := BoundTurnContext(parent, input)
	defer cancel()
	if _, ok := plain.Deadline(); ok {
		t.Fatal("unset policy acquired an extra deadline")
	}
	seconds := int64(604800)
	input.EnvironmentPolicy.Resources.TurnSeconds = &seconds
	earliest := time.Now().Add(7 * 24 * time.Hour)
	bounded, stop := BoundTurnContext(parent, input)
	defer stop()
	if deadline, ok := bounded.Deadline(); !ok || deadline.Before(earliest) || deadline.After(time.Now().Add(7*24*time.Hour)) {
		t.Fatal("configured turn did not receive its full seven-day budget")
	}
	expired, release := context.WithDeadline(parent, time.Now().Add(-time.Second))
	defer release()
	inherited, finish := BoundTurnContext(expired, input)
	defer finish()
	if inherited.Err() != context.DeadlineExceeded || TurnTimedOut(inherited, input) {
		t.Fatal("earlier parent expiry was extended or attributed to the turn")
	}
	timedOut, clean := context.WithTimeoutCause(parent, 0, errTurnTimeout)
	defer clean()
	if !TurnTimedOut(timedOut, input) {
		t.Fatal("ordinary turn timeout was not reported")
	}
	seconds = 60
	ownerDeadline := time.Now().UTC().Add(48 * time.Hour)
	input.ExecutionDeadline = &runtimecontract.RuntimeExecutionDeadline{EffectiveDeadlineAt: ownerDeadline}
	workflow, closeWorkflow := BoundTurnContext(parent, input)
	defer closeWorkflow()
	if deadline, ok := workflow.Deadline(); !ok || !deadline.Equal(ownerDeadline) {
		t.Fatal("ordinary turn ceiling replaced the exact owner deadline")
	}
}
