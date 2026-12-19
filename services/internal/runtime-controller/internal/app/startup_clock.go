package app

import (
	"time"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
)

// startupClock charges only observed phases while preserving the original outer deadline.
// startupClock учитывает только наблюдаемые этапы с сохранением исходного общего срока.
type startupClock struct {
	phase     string
	remaining map[string]time.Duration
	until     time.Time
}

// expired disallows a late READY observation from winning a race against a phase timer.
// expired исключает принятие запоздалого READY при гонке с таймером этапа.
func (clock *startupClock) expired(now time.Time) bool {
	return !clock.until.IsZero() && !now.Before(clock.until)
}

// observe resumes each remaining budget at most once per phase change. A repeated observation or
// failed progress report cannot renew it. Waiting for the scheduler consumes no registry budget.
// observe продолжает отсчёт остатка только при смене этапа. Повтор наблюдения или неудачный
// отчёт не продлевает срок. Ожидание планировщика не расходует время обращения к реестру.
func (clock *startupClock) observe(phase string, now, outer time.Time, resources runtimecontract.RuntimeResourcePolicy) time.Time {
	if clock.phase == phase || clock.expired(now) {
		return clock.until
	}
	if clock.phase != "" {
		clock.remaining[clock.phase] = clock.until.Sub(now)
	}
	clock.phase = phase
	clock.until = outer
	var bound *int64
	switch phase {
	case "WORKLOAD_WAITING_REGISTRY":
		bound = resources.ImagePullSeconds
	case "WORKLOAD_PREPARING_WORKSPACE":
		bound = resources.WorkspaceInitSeconds
	}
	if bound != nil {
		budget := runtimecontract.ShorterTimeout(outer.Sub(now), bound)
		if remaining, ok := clock.remaining[phase]; ok {
			budget = min(budget, remaining)
		}
		clock.until = now.Add(budget)
	}
	return clock.until
}
