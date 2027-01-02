package app

import (
	"context"
	"time"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/internal/runtime-controller/internal/workload"
)

// startupFailureKey freezes one cold Pod observation before startup expires.
// startupFailureKey фиксирует одно наблюдение отдельного Pod до истечения срока запуска.
type startupFailureKey struct {
	uid, diagnostic, initialization string
}

// observedStartupFailure accepts only a failed Pod and an exact closed cause.
// A single container exit can leave other containers running and cannot bypass StopTurn.
// observedStartupFailure принимает только завершившийся Pod и точную закрытую причину.
// При выходе одного контейнера другие могут ещё работать, поэтому StopTurn остаётся обязательным.
func observedStartupFailure(o workload.TurnPodObservation) startupFailureKey {
	if !o.PodFailed || o.State != "FAILED" || o.ObservedPodUID == "" {
		return startupFailureKey{}
	}
	switch o.DiagnosticCode {
	case "WORKSPACE_INIT_EXITED_NONZERO", "WORKSPACE_PREPARE_EXITED_NONZERO":
		if o.Initialization == nil || !o.Initialization.Valid() || o.Initialization.PodUID != o.ObservedPodUID {
			return startupFailureKey{}
		}
	case workload.TurnPodMemoryDiagnostic, workload.TurnPodTempStorageDiagnostic, workload.TurnPodEvictedDiagnostic:
		if o.Initialization != nil {
			return startupFailureKey{}
		}
	default:
		return startupFailureKey{}
	}
	return startupFailureKey{o.ObservedPodUID, o.DiagnosticCode, workload.InitializationObservationKey(o.Initialization)}
}

// confirmStartupFailure performs at most one lease-bounded read without renewing startup.
// An unavailable, late or changed observation cannot transfer a previous Pod's reason.
// confirmStartupFailure выполняет не более одного чтения в пределах аренды без продления запуска.
// Недоступное, позднее или изменённое наблюдение не переносит прежнюю причину отказа.
func (runtime *runtime) confirmStartupFailure(ctx context.Context, input runtimecontract.RunnerInput, until time.Time, key startupFailureKey) *workload.TurnPodObservation {
	if key.uid == "" {
		return nil
	}
	request, cancel := leaseBoundedRequest(ctx, min(time.Second, runtime.config.RequestTimeout), until)
	defer cancel()
	if renewalContextError(request) != nil {
		return nil
	}
	current, err := runtime.turns.ObserveTurnPod(request, input, false)
	if err != nil || renewalContextError(request) != nil || observedStartupFailure(current) != key {
		return nil
	}
	return &current
}

// completeObservedFailure delivers the same closed owner summary for either timer.
// completeObservedFailure передаёт одинаковое закрытое резюме владельцу при срабатывании любого из двух таймеров.
func (runtime *runtime) completeObservedFailure(parent context.Context, input runtimecontract.RunnerInput, diagnostic, uid string, init *workload.InitializationObservation, message string) {
	code := "RUNTIME_WORKLOAD_EXITED"
	switch diagnostic {
	case workload.TurnPodMemoryDiagnostic:
		code = "RUNTIME_MEMORY_EXHAUSTED"
	case workload.TurnPodTempStorageDiagnostic:
		code = "RUNTIME_TEMP_STORAGE_EXHAUSTED"
	case workload.TurnPodEvictedDiagnostic:
		code = "RUNTIME_ENVIRONMENT_EVICTED"
	}
	runtime.logger.WarnContext(parent, message, "diagnostic_code", diagnostic,
		"observed_pod_uid", uid, "run_ref", input.RunRef, "node_ref", input.NodeRef,
		"session_ref", input.SessionRef, "turn_ref", input.TurnRef, "attempt", input.Attempt, "runtime_revision_digest", input.RuntimeRevisionDigest)
	if init != nil && code != "RUNTIME_MEMORY_EXHAUSTED" {
		runtime.completeFailureWithInitialization(context.WithoutCancel(parent), input, init)
	} else {
		runtime.completeFailure(context.WithoutCancel(parent), input, code, diagnostic)
	}
}
