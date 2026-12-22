package maintenancechannel

import (
	"context"
	"sync"

	platformrepo "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	apps "k8s.io/api/apps/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
)

// Services reads the exact five operator targets concurrently and joins every bounded read before returning.
// Services параллельно читает пять фиксированных целей оператора и дожидается каждого ограниченного по времени чтения.
func (s *Store) Services(ctx context.Context) []platformrepo.MaintenanceServiceObservation {
	targets := [...]string{"control-api-gateway", "control-plane", "secret-broker", "egress-gateway", "staff-control-center"}
	rows := make([]platformrepo.MaintenanceServiceObservation, len(targets))
	var group sync.WaitGroup
	for i, target := range targets {
		group.Go(func() {
			d, err := s.deployments.Get(ctx, target, metav1.GetOptions{})
			if err != nil {
				d = nil
			}
			rows[i] = observeService(target, d)
		})
	}
	group.Wait()
	return rows
}

// observeService mirrors portable_availability.describe without exposing workload details or authorizing a patch.
// observeService повторяет проверку portable_availability.describe без выдачи конфигурации и права изменения.
func observeService(target string, d *apps.Deployment) platformrepo.MaintenanceServiceObservation {
	row := platformrepo.MaintenanceServiceObservation{Service: target, Status: "UNAVAILABLE"}
	if d == nil || d.UID == "" || d.Name != target || d.Namespace != namespace || d.DeletionTimestamp != nil || d.Spec.Replicas == nil ||
		d.Spec.Selector == nil || d.Spec.Selector.MatchLabels[label] != target || d.Generation < 1 {
		return row
	}
	total, ready, seconds := *d.Spec.Replicas, d.Status.AvailableReplicas, d.Spec.MinReadySeconds
	if total < 0 || ready < 0 || seconds < 0 {
		return row
	}
	row.Desired, row.Available, row.MinReadySeconds = &total, &ready, &seconds
	status := d.Status
	rollout := d.Spec.Strategy.RollingUpdate
	const minimum int32 = 10
	switch {
	case total == 0 || d.Generation != status.ObservedGeneration || total != ready || total != status.ReadyReplicas || total != status.UpdatedReplicas || total != status.Replicas || status.TerminatingReplicas != nil && *status.TerminatingReplicas != 0:
		row.Status = "UNSTABLE"
	case d.Spec.Paused || d.Spec.Strategy.Type != apps.RollingUpdateDeploymentStrategyType || rollout == nil ||
		rollout.MaxUnavailable == nil || (*rollout.MaxUnavailable != intstr.FromInt32(0) && *rollout.MaxUnavailable != intstr.FromString("0%")) ||
		rollout.MaxSurge == nil || rollout.MaxSurge.Type != intstr.Int || rollout.MaxSurge.IntVal < 1 ||
		d.Spec.ProgressDeadlineSeconds != nil && *d.Spec.ProgressDeadlineSeconds <= max(seconds, minimum):
		row.Status = "STRATEGY"
	case seconds < minimum:
		row.Status = "INTERVAL"
	default:
		row.Status = "READY"
	}
	return row
}
