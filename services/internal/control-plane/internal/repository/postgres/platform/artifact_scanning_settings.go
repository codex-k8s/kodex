package platform

import (
	"context"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/clamavsettings"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/jackc/pgx/v5"
)

// ConfigureClamAVSettings connects the optional UI-owned projection at process startup.
// ConfigureClamAVSettings подключает опциональную UI-проекцию при запуске процесса.
func (repository *Repository) ConfigureClamAVSettings(store *clamavsettings.Store) {
	repository.clamavSettings = store
}

// UpdateArtifactScanning requires the installation's human administrator rather than a project
// role. The Kubernetes resource version protects the single externally visible state transition.
// UpdateArtifactScanning требует администратора установки. Изменение одного ресурса защищено
// ожидаемой версией Kubernetes и квитанцией повтора.
func (repository *Repository) UpdateArtifactScanning(ctx context.Context, principal value.Principal, mutation value.Mutation, spec entity.ArtifactScanningSpec) (entity.ArtifactScanningSettings, error) {
	if principal.CallerWorkload != "control-api-gateway" || principal.Permission != "platform.command.artifact-scanning.set" {
		return entity.ArtifactScanningSettings{}, errs.ErrForbidden
	}
	current, err := repository.resolveScope(ctx, principal)
	if err != nil {
		return entity.ArtifactScanningSettings{}, err
	}
	tx, err := repository.pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return entity.ArtifactScanningSettings{}, errs.ErrUnavailable
	}
	defer func() { _ = tx.Rollback(ctx) }()
	deadline, err := repository.maintenanceAuthority(ctx, tx, current)
	if err != nil {
		return entity.ArtifactScanningSettings{}, err
	}
	if repository.clamavSettings == nil {
		return entity.ArtifactScanningSettings{}, errs.ErrUnavailable
	}
	if mutation.ExpectedVersion == nil {
		return entity.ArtifactScanningSettings{}, errs.ErrInvalid
	}
	if err := tx.Commit(ctx); err != nil {
		return entity.ArtifactScanningSettings{}, errs.ErrUnavailable
	}
	if accessDeadlineExpired(deadline) {
		return entity.ArtifactScanningSettings{}, errs.ErrForbidden
	}
	if !deadline.IsZero() {
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadline(ctx, deadline)
		defer cancel()
	}
	settings, err := repository.clamavSettings.Update(ctx, spec, *mutation.ExpectedVersion, current.actorID, mutation.IdempotencyKey)
	if err == nil {
		repository.observeArtifactScanner(ctx, &settings)
	}
	return settings, err
}

// observeArtifactScanner adds local diagnostics only after the administration permission check.
// observeArtifactScanner добавляет локальную диагностику после проверки права администрирования.
func (repository *Repository) observeArtifactScanner(ctx context.Context, settings *entity.ArtifactScanningSettings) {
	if settings.Version == 0 {
		return
	}
	settings.Scanner = value.ArtifactScannerStatus{ScannerStatus: "UNAVAILABLE", UpdaterStatus: "UNKNOWN"}
	if probe, ok := repository.artifactScanner.(interface {
		Status(context.Context) value.ArtifactScannerStatus
	}); ok {
		settings.Scanner = probe.Status(ctx)
	}
}
