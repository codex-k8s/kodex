package app

import (
	"testing"
	"time"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
)

// TestStartupClock checks independent phase budgets, resumed charging and the immutable outer bound.
// TestStartupClock проверяет раздельные сроки этапов, продолжение отсчёта и неизменяемую внешнюю границу.
func TestStartupClock(t *testing.T) {
	start := time.Unix(1000, 0)
	at := func(seconds int) time.Time { return start.Add(time.Duration(seconds) * time.Second) }
	clock := startupClock{remaining: make(map[string]time.Duration)}
	pull, init := int64(10), int64(21)
	policy := runtimecontract.RuntimeResourcePolicy{ImagePullSeconds: &pull, WorkspaceInitSeconds: &init}
	for _, step := range []struct {
		phase    string
		now, end int
	}{
		{"WORKLOAD_WAITING_SCHEDULER", 0, 30},
		{"WORKLOAD_WAITING_REGISTRY", 4, 14},
		{"WORKLOAD_WAITING_REGISTRY", 6, 14},
		{"WORKLOAD_PREPARING_WORKSPACE", 7, 28},
		{"WORKLOAD_WAITING_REGISTRY", 12, 19},
		{"WORKLOAD_PREPARING_WORKSPACE", 14, 30},
		{"WORKLOAD_WAITING_REGISTRY", 21, 26},
		{"WORKLOAD_STARTING", 26, 26},
	} {
		if got := clock.observe(step.phase, at(step.now), at(30), policy); !got.Equal(at(step.end)) {
			t.Fatalf("phase %s at %d ended at %s", step.phase, step.now, got)
		}
	}
}
