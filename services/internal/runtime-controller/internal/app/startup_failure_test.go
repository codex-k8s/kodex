package app

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/internal/runtime-controller/internal/callback"
	"github.com/codex-k8s/kodex/services/internal/runtime-controller/internal/workload"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// TestTrackStartupPreservesTerminalReason places startup expiry between the first
// failed observation and the longer callback grace. No Pod deletion may precede the owner ACK.
// TestTrackStartupPreservesTerminalReason помещает истечение срока запуска между первым
// наблюдением отказа и концом ожидания callback. Удалять Pod до квитанции владельца нельзя.
func TestTrackStartupPreservesTerminalReason(t *testing.T) {
	const uid = "10000000-0000-4000-8000-000000001941"
	for _, tc := range []struct {
		diagnostic, summary string
		init                *workload.InitializationObservation
	}{
		{"WORKSPACE_INIT_EXITED_NONZERO", "i18n:RUNTIME_INIT_ARTIFACT_TRANSFER_AUTHORITY_REJECTED", &workload.InitializationObservation{PodUID: uid, Stage: "ARTIFACT_TRANSFER", Reason: "AUTHORITY_REJECTED", RecordValidated: true}},
		{"WORKSPACE_INIT_EXITED_NONZERO", "i18n:RUNTIME_INIT_UNKNOWN_UNKNOWN", &workload.InitializationObservation{PodUID: uid, Stage: "UNKNOWN", Reason: "UNKNOWN"}},
		{workload.TurnPodTempStorageDiagnostic, "i18n:RUNTIME_TEMP_STORAGE_EXHAUSTED", nil},
		{workload.TurnPodEvictedDiagnostic, "i18n:RUNTIME_ENVIRONMENT_EVICTED", nil},
		{workload.TurnPodMemoryDiagnostic, "i18n:RUNTIME_MEMORY_EXHAUSTED", nil},
	} {
		t.Run(tc.summary, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				input := runtimeTrackingInput()
				coordinator := callback.NewCoordinator()
				done := coordinator.Register(input)
				turns := &turnLifecycleStub{observation: workload.TurnPodObservation{State: "FAILED", PodFailed: true, DiagnosticCode: tc.diagnostic, ObservedPodUID: uid, Initialization: tc.init}}
				client := &runtimeWorkClientStub{complete: func(int) error {
					if turns.deletions.Load() != 0 || turns.stops.Load() != 0 {
						t.Error("startup discarded the terminal Pod before acknowledgment")
					}
					return nil
				}}
				tracker := trackingRuntime(client, turns, coordinator)
				tracker.inspectInterval, tracker.terminalGrace = 2*time.Second, 120*time.Second
				tracker.config.ExecutionTimeout = time.Hour
				deadline := time.Now().Add(29 * time.Second)
				tracker.track(t.Context(), input, done, false, time.Now().Add(time.Minute), deadline)
				code := "RUNTIME_UNAVAILABLE"
				if tc.init != nil {
					code = runtimecontract.InitializationFailureCode
				}
				if client.count() != 1 || client.requests[0].ResultSummary != tc.summary || client.requests[0].SafeErrorCode != code || client.requests[0].Success || turns.deletions.Load() != 1 || !time.Now().Equal(deadline) {
					t.Fatal("terminal reason, owner commit or deadline changed")
				}
			})
		})
	}
}

// startupReadStub separates the last regular inspection and the final check at startup expiry.
// startupReadStub разделяет последнее плановое наблюдение и завершающую сверку при истечении срока запуска.
type startupReadStub struct {
	turnLifecycleStub
	reads        int
	initialDelay time.Duration
	check        func(context.Context, workload.TurnPodObservation) (workload.TurnPodObservation, error)
}

// ObserveTurnPod allows the final observation to change or arrive late without real cluster access.
// ObserveTurnPod моделирует изменение или задержку последнего наблюдения без доступа к кластеру.
func (s *startupReadStub) ObserveTurnPod(ctx context.Context, _ runtimecontract.RunnerInput, _ bool) (workload.TurnPodObservation, error) {
	s.reads++
	if s.reads == 1 {
		time.Sleep(s.initialDelay)
		return s.observation, nil
	}
	return s.check(ctx, s.observation)
}

// TestTrackStartupRequiresCurrentFailure rejects changed or stale evidence. A winning
// callback or expired lease prevents the timer from submitting a competing completion.
// TestTrackStartupRequiresCurrentFailure отвергает изменившееся или просроченное наблюдение.
// При готовом callback либо истечении аренды таймер не отправляет конкурирующий результат.
func TestTrackStartupRequiresCurrentFailure(t *testing.T) {
	for _, scenario := range []string{"replacement", "record", "missing", "running", "read-error", "late-first", "late", "callback", "lease", "warm", "sibling-running", "conflict"} {
		t.Run(scenario, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				input := runtimeTrackingInput()
				coordinator := callback.NewCoordinator()
				done := coordinator.Register(input)
				client := &runtimeWorkClientStub{}
				turns := &startupReadStub{}
				const uid = "10000000-0000-4000-8000-000000001941"
				turns.observation = workload.TurnPodObservation{PodFailed: true, State: "FAILED", DiagnosticCode: workload.TurnPodTempStorageDiagnostic, ObservedPodUID: uid}
				if scenario == "record" {
					turns.observation.DiagnosticCode = "WORKSPACE_INIT_EXITED_NONZERO"
					turns.observation.Initialization = &workload.InitializationObservation{PodUID: uid, Stage: "UNKNOWN", Reason: "UNKNOWN"}
				}
				if scenario == "late-first" {
					turns.initialDelay = 1100 * time.Millisecond
				}
				if scenario == "sibling-running" {
					turns.observation.PodFailed = false
				}
				deadline := time.Now().Add(3 * time.Second)
				until := deadline.Add(time.Minute)
				if scenario == "lease" {
					until = deadline.Add(50 * time.Millisecond)
				}
				if scenario == "conflict" {
					client.complete = func(int) error { return status.Error(codes.AlreadyExists, "conflict") }
				}
				turns.check = func(ctx context.Context, current workload.TurnPodObservation) (workload.TurnPodObservation, error) {
					switch scenario {
					case "replacement":
						current.ObservedPodUID = "20000000-0000-4000-8000-000000001941"
					case "record":
						current.Initialization = &workload.InitializationObservation{PodUID: uid, Stage: "ARTIFACT_TRANSFER", Reason: "AUTHORITY_REJECTED", RecordValidated: true}
					case "missing":
						return workload.TurnPodObservation{State: "MISSING"}, nil
					case "running":
						current.PodFailed = false
					case "read-error":
						return current, context.Canceled
					case "late", "lease":
						bound, ok := ctx.Deadline()
						if !ok || bound.After(until) || bound.After(deadline.Add(time.Second)) {
							t.Fatal("unbounded recheck")
						}
						time.Sleep(time.Until(bound))
					case "callback":
						coordinator.Complete(input.LeaseRef)
					}
					return current, nil
				}
				tracker := trackingRuntime(client, turns, coordinator)
				tracker.inspectInterval, tracker.terminalGrace = 2*time.Second, 120*time.Second
				tracker.config.ExecutionTimeout = time.Hour
				tracker.config.RequestTimeout = 5 * time.Second
				tracker.track(t.Context(), input, done, scenario == "warm", until, deadline)
				wantReads := 2
				if scenario == "warm" || scenario == "sibling-running" || scenario == "late-first" {
					wantReads = 1
				}
				if turns.reads != wantReads {
					t.Fatal("unexpected observation count")
				}
				switch scenario {
				case "callback", "lease":
					if client.count() != 0 {
						t.Fatal("submitted completion after losing authority")
					}
					if scenario == "callback" && (turns.stops.Load() != 0 || turns.deletions.Load() != 0) {
						t.Fatal("callback winner triggered cleanup twice")
					}
				case "conflict":
					if client.count() != 1 || turns.stops.Load() != 0 || turns.deletions.Load() != 0 {
						t.Fatal("conflicting receipt triggered cleanup or retry")
					}
				default:
					if turns.stops.Load() != 1 || client.count() != 1 || client.requests[0].ResultSummary != "i18n:RUNTIME_STARTUP_TIMEOUT" {
						t.Fatal("unverified diagnosis survived startup")
					}
				}
			})
		})
	}
}
