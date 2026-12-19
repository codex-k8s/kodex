package workload

import (
	"context"
	"errors"
	"reflect"
	"testing"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes/fake"
	ktesting "k8s.io/client-go/testing"
)

// TestWorkingPodQuotaAdmission retries only an exact temporary refusal and compares both Pod requests.
// TestWorkingPodQuotaAdmission повторяет только точный временный отказ и сверяет оба запроса рабочего Pod.
func TestWorkingPodQuotaAdmission(t *testing.T) {
	const temporary = "exceeded quota: synthetic, requested: requests.cpu=200m, used: requests.cpu=900m, limited: requests.cpu=1"
	for _, tc := range []struct {
		name, cause     string
		prepared, retry bool
	}{
		{"waiting", temporary, false, true},
		{"prepared", temporary, true, true},
		{"impossible", "exceeded quota: synthetic, requested: requests.cpu=2, used: requests.cpu=0, limited: requests.cpu=1", true, false},
		{"policy", "denied by admission", false, false},
		{"different pod", temporary, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := fake.NewSimpleClientset()
			manager := newTestManager(t, client)
			input, binding, err := manager.BuildTurnInput(testExecution(false))
			if err != nil {
				t.Fatal(err)
			}
			credentials := testCredentialProjection(input)
			var creates []*corev1.Pod
			client.PrependReactor("create", "pods", func(action ktesting.Action) (bool, runtime.Object, error) {
				pod := action.(ktesting.CreateAction).GetObject().(*corev1.Pod)
				creates = append(creates, pod.DeepCopy())
				if len(creates) > 1 {
					return false, nil, nil
				}
				name := pod.Name
				if tc.name == "different pod" {
					name += "-other"
				}
				return true, nil, apierrors.NewForbidden(schema.GroupResource{Resource: "pods"}, name, errors.New(tc.cause))
			})
			var retry func(context.Context) error
			guard := func(create func(context.Context) error) error {
				retry = create
				return create(t.Context())
			}
			if tc.prepared {
				err = manager.EnsurePreparedTurnGuarded(t.Context(), input, binding, credentials, guard, "synthetic-node")
			} else {
				err = manager.EnsureTurnGuarded(t.Context(), input, binding, credentials, guard)
			}
			if len(creates) != 1 || err == nil {
				t.Fatal("expected one refused working Pod creation")
			}
			if !tc.retry {
				if !apierrors.IsForbidden(err) {
					t.Fatal("permanent admission refusal lost")
				}
				return
			}
			if !errors.Is(err, ErrTurnPodQuota) {
				t.Fatal("temporary quota was exposed as permanent materialization failure")
			}
			client.ClearActions()
			if err = retry(t.Context()); err != nil || len(creates) != 2 || !reflect.DeepEqual(creates[0], creates[1]) || len(client.Actions()) != 1 {
				t.Fatal("quota retry replaced the immutable Pod, ticket or projection")
			}
		})
	}
}
