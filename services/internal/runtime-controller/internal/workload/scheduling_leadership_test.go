package workload

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	coordinationv1 "k8s.io/api/coordination/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes/fake"
	ktesting "k8s.io/client-go/testing"
)

// TestSchedulingLeadershipRecovery runs two client-go election loops against a shared
// synthetic Kubernetes store. The successor must observe the old Lease, wait for drain,
// re-read capacity and create a single credential-free probe after temporary quota pressure.
// TestSchedulingLeadershipRecovery запускает два цикла выборов client-go с общим тестовым
// хранилищем Kubernetes. Преемник должен увидеть занятую аренду, дождаться остановки,
// заново измерить ёмкость и создать одну проверку без секретов после освобождения квоты.
func TestSchedulingLeadershipRecovery(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	first, work := imagePreparationFixture(t)
	second, _ := imagePreparationFixture(t)
	second.config.ControllerPodUID = "30000000-0000-4000-8000-000000000022"
	work.DeadlineUnix = time.Now().Add(time.Minute).Unix()
	work.ActiveBudgetSeconds = 60
	var err error
	work.InputDigest, err = work.Digest()
	if err != nil {
		t.Fatal(err)
	}
	node := schedulingNodeFixture("worker")
	busy := schedulingPodFixture("busy", node.Name)
	primary := fake.NewSimpleClientset(&node, &busy)
	first.client = primary
	primary.PrependReactor("create", "pods", func(action ktesting.Action) (bool, runtime.Object, error) {
		name := action.(ktesting.CreateAction).GetObject().(*corev1.Pod).Name
		return true, nil, apierrors.NewForbidden(schema.GroupResource{Resource: "pods"}, name,
			errors.New("exceeded quota: synthetic, requested: pods=1, used: pods=1, limited: pods=1"))
	})
	standby := fake.NewSimpleClientset()
	second.client = standby
	contested := make(chan struct{}, 1)
	shared := ktesting.ObjectReaction(primary.Tracker())
	standby.PrependReactor("*", "*", func(action ktesting.Action) (bool, runtime.Object, error) {
		handled, object, err := shared(action)
		if lease, ok := object.(*coordinationv1.Lease); ok && action.GetVerb() == "get" &&
			lease.Spec.HolderIdentity != nil && *lease.Spec.HolderIdentity == first.config.ControllerPodUID {
			select {
			case contested <- struct{}{}:
			default:
			}
		}
		return handled, object, err
	})
	leader, stop := context.WithCancel(ctx)
	defer stop()
	paused, drained := make(chan struct{}), make(chan struct{})
	done, resumed := make(chan error, 1), make(chan error, 1)
	go func() {
		done <- first.RunAsLeader(leader, func(active context.Context) error {
			defer close(drained)
			before, err := first.SchedulingCapacity(active)
			if err != nil || len(before.Nodes) != 1 || before.Nodes[0].MemoryBytes != 512<<20 {
				return errors.New("initial leader lost the occupied capacity")
			}
			observed, err := first.ReconcileRuntimeImagePreparation(active, work, time.Now())
			if err != nil || observed == nil || observed.Failure != runtimecontract.RuntimeImagePreparationSchedulingBlocked {
				return errors.New("initial leader did not observe quota pressure")
			}
			close(paused)
			<-active.Done()
			return active.Err()
		})
	}()
	select {
	case <-paused:
	case err := <-done:
		t.Fatal("leader stopped before observing pressure", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	go func() {
		resumed <- second.RunAsLeader(ctx, func(active context.Context) error {
			select {
			case <-drained:
			default:
				return errors.New("second replica dispatched before leadership transfer")
			}
			after, err := second.SchedulingCapacity(active)
			if err != nil || len(after.Nodes) != 1 || after.Nodes[0].MemoryBytes != 1<<30 {
				return errors.New("successor failed to read fresh capacity")
			}
			observed, err := second.ReconcileRuntimeImagePreparation(active, work, time.Now())
			if err != nil || observed != nil {
				return errors.New("successor did not retry the credential-free probe")
			}
			return nil
		})
	}()
	select {
	case <-contested:
	case err := <-resumed:
		t.Fatal("standby did not observe the held lease", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if err := primary.CoreV1().Pods(busy.Namespace).Delete(ctx, busy.Name, metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	stop()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatal("first controller did not stop gracefully", err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	select {
	case err := <-resumed:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	pods, err := primary.CoreV1().Pods(first.config.RuntimeNamespace).List(ctx, metav1.ListOptions{})
	if err != nil || len(pods.Items) != 1 || pods.Items[0].Annotations[runtimeImagePreparationDigestAnnotation] != work.InputDigest {
		t.Fatal("unexpected preparation after leadership transfer", err)
	}
	for _, action := range append(primary.Actions(), standby.Actions()...) {
		if action.GetResource().Resource == "secrets" {
			t.Fatal("preparation crossed the credential boundary")
		}
	}
}
