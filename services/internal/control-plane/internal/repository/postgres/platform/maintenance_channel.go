package platform

import (
	"context"
	_ "embed"
	"errors"
	"time"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	platformrepo "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	"github.com/jackc/pgx/v5"
)

// queryMaintenanceChannelLock elects one reconciler without waiting on admission changes.
// queryMaintenanceChannelLock выбирает один обработчик без ожидания изменения допуска.
//
//go:embed sql/maintenance_channel_lock.sql
var queryMaintenanceChannelLock string

// maintenanceChannelStore only projects committed mode versions and observes their readiness.
// maintenanceChannelStore проецирует только зафиксированные версии режима и проверяет готовность.
type maintenanceChannelStore interface {
	Services(context.Context) []platformrepo.MaintenanceServiceObservation
	Fingerprint(context.Context, int64) (string, error)
	Reconcile(context.Context, bool, int64) error
}

// ConfigureMaintenanceChannel binds the optional installation profile before workers start.
// ConfigureMaintenanceChannel подключает необязательный профиль установки до запуска обработчиков.
func (r *Repository) ConfigureMaintenanceChannel(store maintenanceChannelStore) {
	r.maintenanceChannel = store
}

// observeChannel checks authority again after external I/O and never attaches proof to a newer mode.
// observeChannel перепроверяет права после внешнего чтения и не переносит свидетельство в другой режим.
func (r *Repository) observeChannel(ctx context.Context, current scope, state *platformrepo.MaintenanceState) (*platformrepo.MaintenanceState, error) {
	var stamp string
	var probeErr error
	if state.Enabled {
		probe, cancel := context.WithTimeout(ctx, 1100*time.Millisecond)
		stamp, probeErr = r.maintenanceChannel.Fingerprint(probe, state.Version)
		cancel()
	}
	probe, cancel := context.WithTimeout(ctx, 900*time.Millisecond)
	services := r.maintenanceChannel.Services(probe)
	cancel()
	latest, err := r.administrationMaintenance(ctx, current)
	if err != nil || latest == nil {
		return nil, err
	}
	if latest.Version == state.Version {
		latest.Services = services
	}
	switch {
	case !latest.Enabled:
		latest.ChannelState = "IDLE"
	case latest.Version != state.Version:
		latest.ChannelState = "PREPARING"
	case probeErr != nil:
		latest.ChannelState = "UNAVAILABLE"
	case stamp == "":
		latest.ChannelState = "PREPARING"
	default:
		latest.ChannelState = "PROBE_REQUIRED"
		latest.ChannelFingerprint = stamp
	}
	return latest, nil
}

// ReconcileMaintenanceChannel serializes one bounded projection with mode changes while allowing admissions.
// ReconcileMaintenanceChannel согласует один короткий шаг со сменой режима, сохраняя параллельный допуск запусков.
func (r *Repository) ReconcileMaintenanceChannel(ctx context.Context) error {
	if r.maintenanceChannel == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return errs.ErrUnavailable
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var enabled bool
	var version int64
	err = tx.QueryRow(ctx, queryMaintenanceChannelLock).Scan(&enabled, &version)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return errs.ErrUnavailable
	}
	if err := r.maintenanceChannel.Reconcile(ctx, enabled, version); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
