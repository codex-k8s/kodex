package maintenancechannel

import (
	"testing"

	apps "k8s.io/api/apps/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
)

// TestServiceReadiness covers the same preconditions as portable_availability, including unavailable and zero counts.
// TestServiceReadiness проверяет условия portable_availability, включая отсутствие данных и нулевое число реплик.
func TestServiceReadiness(t *testing.T) {
	target := "control-plane"
	zero, one := intstr.FromInt32(0), intstr.FromInt32(1)
	count := int32(2)
	d := &apps.Deployment{ObjectMeta: metav1.ObjectMeta{Name: target, Namespace: namespace, UID: "active", Generation: 3},
		Spec: apps.DeploymentSpec{Replicas: &count, Selector: &metav1.LabelSelector{MatchLabels: map[string]string{label: target}}, MinReadySeconds: 10,
			Strategy: apps.DeploymentStrategy{Type: apps.RollingUpdateDeploymentStrategyType, RollingUpdate: &apps.RollingUpdateDeployment{MaxUnavailable: &zero, MaxSurge: &one}}},
		Status: apps.DeploymentStatus{ObservedGeneration: 3, AvailableReplicas: 2, ReadyReplicas: 2, UpdatedReplicas: 2, Replicas: 2}}
	for _, test := range []struct {
		status string
		change func(*apps.Deployment)
	}{
		{"READY", func(*apps.Deployment) {}},
		{"UNAVAILABLE", func(d *apps.Deployment) { d.Namespace = "foreign" }},
		{"UNSTABLE", func(d *apps.Deployment) { d.Generation++ }},
		{"UNSTABLE", func(d *apps.Deployment) { d.Status.TerminatingReplicas = &count }},
		{"UNSTABLE", func(d *apps.Deployment) { d.Status.AvailableReplicas = 0 }},
		{"STRATEGY", func(d *apps.Deployment) { d.Spec.Paused = true }},
		{"STRATEGY", func(d *apps.Deployment) { d.Spec.Strategy.RollingUpdate.MaxUnavailable = &one }},
		{"STRATEGY", func(d *apps.Deployment) { d.Spec.ProgressDeadlineSeconds = &count }},
		{"INTERVAL", func(d *apps.Deployment) { d.Spec.MinReadySeconds = 0 }},
	} {
		item := d.DeepCopy()
		test.change(item)
		row := observeService(target, item)
		if row.Status != test.status || row.Service != target {
			t.Fatalf("expected %s, got %+v", test.status, row)
		}
		if row.Status == "UNAVAILABLE" {
			if row.Desired != nil || row.Available != nil || row.MinReadySeconds != nil {
				t.Fatal("unobserved counts reported")
			}
		} else if row.Available == nil || *row.Available != item.Status.AvailableReplicas || row.MinReadySeconds == nil || *row.MinReadySeconds != item.Spec.MinReadySeconds {
			t.Fatal("missing counters")
		}
	}
}
