package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/services/internal/runtime-controller/internal/callback"
	"github.com/codex-k8s/kodex/services/internal/runtime-controller/internal/workload"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// TestWorkingPodQuotaRecovery exercises the initial guarded denial, handoff and two requests
// under fresh leases. The scheduler wait must not refresh startup or observe an absent Pod.
// TestWorkingPodQuotaRecovery проверяет отказ допуска, передачу отслеживанию и два запроса
// после продлений аренды. Ожидание не обновляет срок запуска и не опрашивает отсутствующий Pod.
func TestWorkingPodQuotaRecovery(t *testing.T) {
	input := runtimeTrackingInput()
	coordinator := callback.NewCoordinator()
	done := coordinator.Register(input)
	turns := &turnLifecycleStub{observed: make(chan struct{}), observation: workload.TurnPodObservation{State: "READY"}}
	renewals := 0
	client := &runtimeWorkClientStub{renew: func() error { renewals++; return nil }}
	tracker := trackingRuntime(client, turns, coordinator)
	keeper := tracker.keepMaterializationLease(t.Context(), input)
	defer keeper.stop()
	if err := keeper.await(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(400 * time.Millisecond)
	calls, lastRenewal := 0, 0
	create := func(ctx context.Context) error {
		calls++
		if lastRenewal == renewals {
			t.Fatal("missing lease confirmation before create")
		}
		lastRenewal = renewals
		if end, ok := ctx.Deadline(); !ok || end.After(deadline) {
			t.Fatal("creation escaped its budget")
		}
		select {
		case <-turns.observed:
			t.Fatal("observed a missing Pod before admission")
		default:
		}
		if calls <= 2 {
			return workload.ErrTurnPodQuota
		}
		if calls != 3 {
			t.Fatal("repeated successful Pod creation")
		}
		return nil
	}
	if err := keeper.publishTurn(create); err != nil || keeper.waitingPod == nil {
		t.Fatal("temporary refusal failed the claim")
	}
	if err := keeper.handoff(); err != nil {
		t.Fatal(err)
	}
	lastRenewal = renewals
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		select {
		case <-turns.observed:
			coordinator.Complete(input.LeaseRef)
		case <-done:
		}
	}()
	tracker.trackPod(t.Context(), input, done, false, keeper.confirmedUntil, deadline, keeper.waitingPod)
	<-finished
	if calls != 3 || len(tracker.capacity) != 0 || client.count() != 0 || turns.stops.Load() != 0 || turns.deletions.Load() != 0 {
		t.Fatal("quota recovery lost the execution or repeated completion")
	}
	if len(client.progress) != 2 || client.progress[0] != "i18n:WORKLOAD_WAITING_SCHEDULER" || client.progress[1] != "i18n:WORKLOAD_SCHEDULED" || !client.deadlines[0].Equal(deadline) {
		t.Fatal("temporary refusal did not report one scheduler wait with the original deadline")
	}
}

// TestWorkingPodQuotaBoundaries rejects permanent or unknown outcomes, renewal denial,
// loss of leadership and a stale task while preserving the original startup timeout.
// TestWorkingPodQuotaBoundaries исключает повтор при постоянном и неизвестном отказе,
// отзыве аренды, утрате лидерства и устаревшей задаче, сохраняя исходный срок запуска.
func TestWorkingPodQuotaBoundaries(t *testing.T) {
	for _, mode := range []string{"permanent", "unknown", "timeout", "revoked", "completed", "cancelled", "expired"} {
		t.Run(mode, func(t *testing.T) {
			input := runtimeTrackingInput()
			coordinator := callback.NewCoordinator()
			done := coordinator.Register(input)
			client := &runtimeWorkClientStub{}
			turns := &turnLifecycleStub{observed: make(chan struct{})}
			tracker := trackingRuntime(client, turns, coordinator)
			ctx, cancel := context.WithCancelCause(t.Context())
			defer cancel(nil)
			lease := time.Now().Add(time.Minute)
			startup := time.Now().Add(150 * time.Millisecond)
			switch mode {
			case "revoked":
				client.renew = func() error { return status.Error(codes.PermissionDenied, "revoked") }
			case "completed":
				coordinator.Complete(input.LeaseRef)
			case "cancelled":
				cancel(workload.ErrLeadershipLost)
			case "expired":
				lease = time.Now().Add(-time.Second)
			}
			calls := 0
			tracker.trackPod(ctx, input, done, false, lease, startup, func(ctx context.Context) error {
				calls++
				if end, ok := ctx.Deadline(); !ok || end.After(startup) {
					t.Fatal("renewal extended startup")
				}
				switch mode {
				case "timeout":
					return workload.ErrTurnPodQuota
				case "unknown":
					return context.DeadlineExceeded
				default:
					return errors.New("permanent refusal")
				}
			})
			select {
			case <-turns.observed:
				t.Fatal("observed an unpublished Pod")
			default:
			}
			if len(tracker.capacity) != 0 {
				t.Fatal("leaked tracker capacity")
			}
			switch mode {
			case "timeout":
				if calls < 1 || client.count() != 1 || client.requests[0].ResultSummary != "i18n:RUNTIME_STARTUP_TIMEOUT" || turns.stops.Load() != 1 || turns.deletions.Load() != 1 || len(client.deadlines) != 1 || !client.deadlines[0].Equal(startup) {
					t.Fatal("startup timeout changed after temporary refusal")
				}
			case "permanent", "unknown":
				if calls != 1 || client.count() != 1 || client.requests[0].ResultSummary != "i18n:RUNTIME_MATERIALIZATION_FAILED" || client.requests[0].Success || turns.deletions.Load() != 1 {
					t.Fatal("terminal error was retried or converted to quota")
				}
			default:
				if calls != 0 || client.count() != 0 {
					t.Fatal("revoked turn created or completed a Pod")
				}
			}
		})
	}
}

// TestWorkingPodPermanentFailureHasNoRetry ensures that only an explicit quota
// refusal can move the immutable create operation from materialization to tracking.
// TestWorkingPodPermanentFailureHasNoRetry проверяет, что только явный отказ квоты
// позволяет передать неизменённое создание Pod из подготовки в отслеживание.
func TestWorkingPodPermanentFailureHasNoRetry(t *testing.T) {
	input := runtimeTrackingInput()
	coordinator := callback.NewCoordinator()
	coordinator.Register(input)
	client := &runtimeWorkClientStub{}
	tracker := trackingRuntime(client, &turnLifecycleStub{}, coordinator)
	keeper := tracker.keepMaterializationLease(t.Context(), input)
	defer keeper.stop()
	if err := keeper.await(); err != nil {
		t.Fatal(err)
	}
	denied := errors.New("admission denied")
	if err := keeper.publishTurn(func(context.Context) error { return denied }); !errors.Is(err, denied) || keeper.waitingPod != nil {
		t.Fatal("permanent refusal retained a publication action")
	}
	tracker.failClaim(t.Context(), input, nil, materializationFailureCode)
	if client.count() != 1 || client.requests[0].ResultSummary != "i18n:RUNTIME_MATERIALIZATION_FAILED" {
		t.Fatal("failure lost its original classification")
	}
}
