package app

import (
	"context"
	"log/slog"
	"time"

	"github.com/codex-k8s/kodex/libs/go/observability/errorclass"
	"github.com/codex-k8s/kodex/libs/go/serviceruntime"
)

// runMaintenanceChannel waits for readiness, observes cancellation and reports outages once per episode.
// runMaintenanceChannel ждёт готовности, учитывает отмену и сообщает о сбое один раз за период недоступности.
func runMaintenanceChannel(repo interface{ ReconcileMaintenanceChannel(context.Context) error }, readiness *serviceruntime.Readiness, enabled bool) serviceruntime.Worker {
	return func(ctx context.Context) error {
		if !enabled {
			<-ctx.Done()
			return nil
		}
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		failed := false
		for {
			select {
			case <-ctx.Done():
				return nil
			case <-ticker.C:
				if ok, _ := readiness.Ready(); !ok || ctx.Err() != nil {
					continue
				}
				err := repo.ReconcileMaintenanceChannel(ctx)
				if err != nil && !failed && ctx.Err() == nil {
					slog.Default().With(errorclass.Cause(err)).Warn("Maintenance channel projection failed")
				}
				failed = err != nil
			}
		}
	}
}
