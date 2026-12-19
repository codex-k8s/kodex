package workload

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/libs/go/serviceruntime"
	coordinationv1 "k8s.io/api/coordination/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	ktesting "k8s.io/client-go/testing"
)

// TestWorkspaceCleanupRetainsTicket guards against losing the writer record after a transient read error.
// TestWorkspaceCleanupRetainsTicket проверяет сохранность сведений о записи при временном сбое чтения.
func TestWorkspaceCleanupRetainsTicket(t *testing.T) {
	manager, client, input, pod := workspaceStoragePodFixture(t)
	ctx := t.Context()
	if err := manager.ensureTicket(ctx, ticketName(input.LeaseRef), pod.Name, "turn", input, strings.Repeat("a", 64), nil, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := client.CoreV1().Pods(manager.config.RuntimeNamespace).Create(ctx, pod, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	client.ClearActions()
	unavailable := true
	client.PrependReactor("get", "secrets", func(ktesting.Action) (bool, runtime.Object, error) {
		if unavailable {
			return true, nil, errors.New("ticket temporarily unavailable")
		}
		return false, nil, nil
	})
	if err := manager.DeleteTurn(ctx, input.LeaseRef); err == nil || errors.Is(err, ErrWorkspaceCleanupPending) || len(client.Actions()) != 1 {
		t.Fatal("ticket lookup failure must stop cleanup")
	}
	unavailable = false
	if err := manager.DeleteTurn(ctx, input.LeaseRef); !errors.Is(err, ErrWorkspaceCleanupPending) {
		t.Fatalf("expected deferred cleanup, got %v", err)
	}
	if _, err := client.CoreV1().Secrets(manager.config.RuntimeNamespace).Get(ctx, ticketName(input.LeaseRef), metav1.GetOptions{}); err != nil {
		t.Fatal("ticket deleted before writer acknowledgement")
	}
}

// TestStopTurnPreservesCallbackAuthorityUntilDurableCleanup checks a 150-second
// Pod grace budget, Pod-only Stop deletion and callback-ticket resolution until
// explicit DeleteTurn removes it. Fake readback is not proof of a durable owner
// completion receipt or successful live container shutdown.
// TestStopTurnPreservesCallbackAuthorityUntilDurableCleanup проверяет grace
// 150 секунд, удаление лишь Pod при Stop и доступность callback ticket до явного
// DeleteTurn. Fake readback не доказывает durable owner receipt завершения
// или успешную остановку реальных контейнеров.
func TestStopTurnPreservesCallbackAuthorityUntilDurableCleanup(t *testing.T) {
	client := fake.NewSimpleClientset()
	manager := newTestManager(t, client)
	execution := testExecution(false)
	sealTestTurnExecution(execution)
	input, binding, err := manager.BuildTurnInput(execution)
	if err != nil {
		t.Fatal(err)
	}
	if err := manager.EnsureTurn(t.Context(), input, binding, testCredentialProjection(input)); err != nil {
		t.Fatal(err)
	}
	pod, err := client.CoreV1().Pods(manager.config.RuntimeNamespace).Get(t.Context(), runtimecontract.RuntimeTurnPodName(input.LeaseRef), metav1.GetOptions{})
	if err != nil || pod.Spec.TerminationGracePeriodSeconds == nil || *pod.Spec.TerminationGracePeriodSeconds != 150 {
		t.Fatal("runtime shutdown budget was not materialized")
	}
	// HTTP shutdown and final descendant reaping retain their existing 5s/3s bounds.
	// HTTP shutdown и final descendant reaping сохраняют прежние границы 5s/3s.
	if runtimecontract.WorkspaceExecutorDrainSeconds+5+3 >= *pod.Spec.TerminationGracePeriodSeconds {
		t.Fatal("executor drain no longer fits the unchanged Pod termination grace")
	}
	secret, err := client.CoreV1().Secrets(manager.config.RuntimeNamespace).Get(t.Context(), ticketName(input.LeaseRef), metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	client.ClearActions()
	if err := manager.StopTurn(t.Context(), input.LeaseRef); err != nil {
		t.Fatal(err)
	}
	for _, action := range client.Actions() {
		if action.GetVerb() != "delete" {
			continue
		}
		if action.GetResource().Resource != "pods" {
			t.Fatal("stop removed callback material before receipt")
		}
		if value := action.(ktesting.DeleteAction).GetDeleteOptions().GracePeriodSeconds; value != nil && *value != 150 {
			t.Fatal("stop bypassed pod grace")
		}
	}
	resolved, err := manager.ResolveTurn(t.Context(), input.LeaseRef, string(secret.Data[ticketKey]))
	if err != nil || resolved.RuntimeRevisionDigest != input.RuntimeRevisionDigest {
		t.Fatal("callback binding lost during graceful stop")
	}
	if err := manager.DeleteTurn(t.Context(), input.LeaseRef); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.ResolveTurn(t.Context(), input.LeaseRef, string(secret.Data[ticketKey])); err == nil {
		t.Fatal("terminal cleanup retained callback ticket")
	}
}

// TestLeadershipRemainsHeldUntilVoluntaryDrainCompletes coordinates a worker's
// voluntary cancellation and drain using channels, checking the fake Lease stays
// held until join and is then released. It does not simulate a real competing
// controller or API-server lease persistence.
// TestLeadershipRemainsHeldUntilVoluntaryDrainCompletes через каналы согласует
// добровольную отмену и drain worker, проверяя удержание fake Lease до join
// и освобождение после него. Реальный конкурентный controller и устойчивое
// хранение lease в API server не моделируются.
func TestLeadershipRemainsHeldUntilVoluntaryDrainCompletes(t *testing.T) {
	client := fake.NewSimpleClientset()
	manager := newTestManager(t, client)
	lifecycle, cancel := context.WithCancel(t.Context())
	started, release := make(chan struct{}), make(chan struct{})
	finished := make(chan error, 1)
	go func() {
		finished <- manager.RunAsLeader(lifecycle, func(ctx context.Context) error {
			close(started)
			<-ctx.Done()
			if errors.Is(context.Cause(ctx), ErrLeadershipLost) {
				return errors.New("voluntary shutdown lost leadership")
			}
			<-release
			return ctx.Err()
		})
	}()
	select {
	case <-started:
	case <-time.After(time.Second):
		cancel()
		t.Fatal("leader did not start")
	}
	cancel()
	lease, err := client.CoordinationV1().Leases(manager.config.ControlNamespace).Get(t.Context(), "runtime-controller-leader", metav1.GetOptions{})
	if err != nil || lease.Spec.HolderIdentity == nil || *lease.Spec.HolderIdentity != manager.config.ControllerPodUID {
		close(release)
		t.Fatal("leader released before drain")
	}
	close(release)
	select {
	case err := <-finished:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("leader did not join after drain")
	}
	lease, err = client.CoordinationV1().Leases(manager.config.ControlNamespace).Get(t.Context(), "runtime-controller-leader", metav1.GetOptions{})
	if err != nil || lease.Spec.HolderIdentity == nil || *lease.Spec.HolderIdentity != "" {
		t.Fatal("leader retained lease after drain")
	}
}

// TestLeadershipLossIsDistinctFromVoluntaryShutdown cancels the leadership
// context before running the worker and requires the closed ErrLeadershipLost
// cause rather than conflating leadership loss with normal lifecycle shutdown.
// A concurrent worker failure remains discoverable alongside leadership loss.
// TestLeadershipLossIsDistinctFromVoluntaryShutdown отменяет leadership context
// до worker и требует закрытую причину ErrLeadershipLost, не смешивая
// потерю лидерства с обычной остановкой lifecycle.
// Одновременная ошибка работника сохраняется вместе с потерей лидерства.
func TestLeadershipLossIsDistinctFromVoluntaryShutdown(t *testing.T) {
	leadership, cancel := context.WithCancel(t.Context())
	cancel()
	err := runWithLeadership(t.Context(), leadership, func(ctx context.Context) error { <-ctx.Done(); return context.Cause(ctx) })
	if !errors.Is(err, ErrLeadershipLost) {
		t.Fatal("leadership loss was not closed separately")
	}
	workerErr := errors.New("cleanup failed")
	err = runWithLeadership(t.Context(), leadership, func(ctx context.Context) error {
		<-ctx.Done()
		return workerErr
	})
	if !errors.Is(err, ErrLeadershipLost) || !errors.Is(err, workerErr) {
		t.Fatalf("leadership loss discarded the worker failure: %v", err)
	}
}

// TestLeadershipLossStopsWorkerGroupAfterDrain reproduces the dispatcher returning plain
// context.Canceled on lease loss. The production worker group must terminate its peers
// only after the dispatcher has finished draining.
// TestLeadershipLossStopsWorkerGroupAfterDrain воспроизводит возврат context.Canceled
// диспетчером после потери аренды. Рабочая группа завершает соседей после завершения
// drain диспетчера.
func TestLeadershipLossStopsWorkerGroupAfterDrain(t *testing.T) {
	leadership, loseLeadership := context.WithCancel(t.Context())
	defer loseLeadership()
	draining, peerStopped := make(chan struct{}), make(chan struct{})
	drainComplete := make(chan struct{}, 1)
	group := serviceruntime.StartWorkers(t.Context(), func(ctx context.Context) error {
		return runWithLeadership(ctx, leadership, func(worker context.Context) error {
			<-worker.Done()
			close(draining)
			<-drainComplete
			return worker.Err()
		})
	}, func(ctx context.Context) error {
		<-ctx.Done()
		close(peerStopped)
		return ctx.Err()
	})
	defer group.Stop()
	defer close(drainComplete)
	wait, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	loseLeadership()
	select {
	case <-draining:
	case <-wait.Done():
		t.Fatal("dispatcher did not begin draining after leadership loss")
	}
	select {
	case <-peerStopped:
		t.Fatal("worker group stopped before the dispatcher drained")
	default:
	}
	drainComplete <- struct{}{}
	if err := group.Wait(wait); !errors.Is(err, ErrLeadershipLost) || errors.Is(err, context.Canceled) {
		t.Fatalf("worker group did not terminate for leadership loss: %v", err)
	}
	select {
	case <-peerStopped:
	default:
		t.Fatal("worker group returned before joining its peer")
	}
}

// TestStandbyLeadershipCancellationStopsNormally checks that a controller waiting for a held
// lease neither runs the dispatcher nor reports a failed process on ordinary shutdown.
// TestStandbyLeadershipCancellationStopsNormally проверяет, что контроллер в ожидании
// занятой аренды не запускает диспетчер и завершает процесс штатно при остановке.
func TestStandbyLeadershipCancellationStopsNormally(t *testing.T) {
	client := fake.NewSimpleClientset(&coordinationv1.Lease{
		ObjectMeta: metav1.ObjectMeta{Name: "runtime-controller-leader", Namespace: "kodex-system"},
		Spec: coordinationv1.LeaseSpec{
			HolderIdentity: new("other-controller"), LeaseDurationSeconds: new(int32(15)),
			RenewTime: &metav1.MicroTime{Time: time.Now()},
		},
	})
	manager := newTestManager(t, client)
	observed, dispatched := make(chan struct{}, 1), make(chan struct{}, 1)
	client.PrependReactor("get", "leases", func(ktesting.Action) (bool, runtime.Object, error) {
		select {
		case observed <- struct{}{}:
		default:
		}
		return false, nil, nil
	})
	parent, cancel := context.WithCancel(t.Context())
	defer cancel()
	group := serviceruntime.StartWorkers(parent, func(ctx context.Context) error {
		return manager.RunAsLeader(ctx, func(context.Context) error {
			dispatched <- struct{}{}
			return errors.New("standby ran the dispatcher")
		})
	})
	defer group.Stop()
	wait, waitCancel := context.WithTimeout(t.Context(), time.Second)
	defer waitCancel()
	select {
	case <-observed:
	case <-wait.Done():
		t.Fatal("standby did not observe the held lease")
	}
	cancel()
	if err := group.Wait(wait); err != nil {
		t.Fatal(err)
	}
	select {
	case <-dispatched:
		t.Fatal("standby acquired another controller's lease")
	default:
	}
}
