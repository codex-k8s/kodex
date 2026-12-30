package platform

import (
	"context"
	_ "embed"
	"errors"
	"time"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	platformrepo "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/jackc/pgx/v5"
)

// queryMaintenanceAdmissionLock holds the singleton admission row through the owner transaction.
// queryMaintenanceAdmissionLock удерживает строку допуска до завершения транзакции владельца.
//
//go:embed sql/maintenance_admission_lock.sql
var queryMaintenanceAdmissionLock string

// queryMaintenanceChangeLock reserves the admission row exclusively before the final authorization and version checks.
// queryMaintenanceChangeLock резервирует строку допуска перед итоговой проверкой полномочий и версии.
//
//go:embed sql/maintenance_change_lock.sql
var queryMaintenanceChangeLock string

// queryMaintenanceAuthorize resolves the installation organization and the current human actor together.
// queryMaintenanceAuthorize совместно проверяет организацию установки и текущего пользователя.
//
//go:embed sql/maintenance_authorize.sql
var queryMaintenanceAuthorize string

// queryMaintenanceUpdate changes the installation mode only at the expected version.
// queryMaintenanceUpdate изменяет режим установки только в указанной версии.
//
//go:embed sql/maintenance_update.sql
var queryMaintenanceUpdate string

// queryMaintenanceState reads only the installation mode and its version stamps.
// queryMaintenanceState читает только режим установки, версию и время изменения.
//
//go:embed sql/maintenance_state.sql
var queryMaintenanceState string

// queryMaintenanceRunCounts distinguishes roots with a recorded execution lease from waiting roots.
// queryMaintenanceRunCounts различает корневые запуски с сохранённой арендой исполнения и ожидающие запуски.
//
//go:embed sql/maintenance_run_counts.sql
var queryMaintenanceRunCounts string

// installationMaintenanceChanged is the committed admission-mode version change registered in the platform outbox.
// installationMaintenanceChanged обозначает зарегистрированное в outbox изменение версии режима допуска.
const installationMaintenanceChanged = "INSTALLATION_MAINTENANCE_CHANGED"

// lockMaintenanceAdmission reads the current mode under a shared lock held until commit or rollback.
// lockMaintenanceAdmission читает текущий режим под общей блокировкой до фиксации или отката.
func lockMaintenanceAdmission(ctx context.Context, tx pgx.Tx) (bool, error) {
	var enabled bool
	if err := tx.QueryRow(ctx, queryMaintenanceAdmissionLock).Scan(&enabled); err != nil {
		return false, errs.ErrUnavailable
	}
	return enabled, nil
}

// lockMaintenanceCommand orders admission before project and graph locks and classifies new root requests.
// Locking does not reject a request until its authorization and existing receipt have been checked.
// lockMaintenanceCommand блокирует допуск раньше проекта и графа и выделяет запросы новых запусков.
// Отказ выдаётся только после проверки полномочий и имеющейся квитанции.
func lockMaintenanceCommand(ctx context.Context, tx pgx.Tx, kind command.Kind) (bool, error) {
	switch kind {
	case command.LaunchRun, command.AddSessionTurn, command.AddAssistantTurn, command.RetryRun, command.RetryRunNode:
		return lockMaintenanceAdmission(ctx, tx)
	case command.AcceptInteractionMessage, command.ClaimExecution:
		// В этих обработчиках допуск зависит от типа входящего события или истории корневого запуска.
		_, err := lockMaintenanceAdmission(ctx, tx)
		return false, err
	default:
		return false, nil
	}
}

// maintenanceAuthority requires the installation's human administrator and returns the finite grant deadline.
// maintenanceAuthority требует администратора организации установки и возвращает срок выданного права.
func (repository *Repository) maintenanceAuthority(ctx context.Context, tx pgx.Tx, current scope) (time.Time, error) {
	if current.authorityProjectID != "" || current.role == "SYSTEM" {
		return time.Time{}, errs.ErrForbidden
	}
	var eligible bool
	if err := tx.QueryRow(ctx, queryMaintenanceAuthorize, current.organizationID, current.actorID).Scan(&eligible); err != nil {
		return time.Time{}, errs.ErrUnavailable
	}
	if !eligible {
		return time.Time{}, errs.ErrForbidden
	}
	return repository.requireAccessUntil(ctx, tx, current, "organization.manage", organizationTarget(current.organizationRef))
}

// authorizeMaintenanceChange verifies the caller before taking the exclusive admission lock and rechecks access after waiting.
// authorizeMaintenanceChange проверяет полномочия перед исключительной блокировкой допуска и повторяет проверку после ожидания.
func (repository *Repository) authorizeMaintenanceChange(ctx context.Context, tx pgx.Tx, current scope, input command.Command) error {
	if input.Principal.CallerWorkload != "control-api-gateway" || input.Principal.Permission != "platform.command.maintenance.set" {
		return errs.ErrForbidden
	}
	first, err := repository.maintenanceAuthority(ctx, tx, current)
	if err != nil {
		return err
	}
	var singleton bool
	if err := tx.QueryRow(ctx, queryMaintenanceChangeLock).Scan(&singleton); err != nil || !singleton {
		return errs.ErrUnavailable
	}
	deadline, err := repository.maintenanceAuthority(ctx, tx, current)
	if err != nil {
		return err
	}
	if accessDeadlineExpired(earlierAccessDeadline(first, deadline)) {
		return errs.ErrForbidden
	}
	return nil
}

// setMaintenanceMode writes the authorized configuration, returning its version for replay and an outbox wake only when the mode changed.
// setMaintenanceMode сохраняет разрешённое состояние, возвращает версию для повтора и создаёт сигнал outbox при изменении режима.
func (repository *Repository) setMaintenanceMode(ctx context.Context, tx pgx.Tx, current scope, input command.Command) (commandOutcome, error) {
	payload, ok := input.Payload.(command.MaintenanceModeInput)
	if !ok || input.Mutation.ExpectedVersion == nil || *input.Mutation.ExpectedVersion < 1 {
		return commandOutcome{}, errs.ErrInvalid
	}
	var state platformrepo.MaintenanceState
	err := tx.QueryRow(ctx, queryMaintenanceUpdate, *input.Mutation.ExpectedVersion, payload.Enabled).
		Scan(&state.Enabled, &state.Version, &state.ChangedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return commandOutcome{}, errs.ErrVersionMismatch
	}
	if err != nil {
		return commandOutcome{}, errs.ErrUnavailable
	}
	outcome := commandOutcome{
		result: command.Result{MaintenanceVersion: state.Version}, resourceKind: "ORGANIZATION",
		resourceRef: current.organizationRef, summary: "i18n:" + installationMaintenanceChanged,
	}
	if state.Version > *input.Mutation.ExpectedVersion {
		outcome.platformEvent = installationMaintenanceChanged
		outcome.platformAggregateVersion = state.Version
	}
	return outcome, nil
}

// administrationMaintenance reads the mode and queue counts in one authorized snapshot.
// administrationMaintenance читает режим и числа запусков в одном снимке после проверки полномочий.
func (repository *Repository) administrationMaintenance(ctx context.Context, current scope) (*platformrepo.MaintenanceState, error) {
	tx, err := repository.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, errs.ErrUnavailable
	}
	defer func() { _ = tx.Rollback(ctx) }()
	expires, err := repository.maintenanceAuthority(ctx, tx, current)
	if errors.Is(err, errs.ErrNotFound) || errors.Is(err, errs.ErrForbidden) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var state platformrepo.MaintenanceState
	if err := tx.QueryRow(ctx, queryMaintenanceState).Scan(&state.Enabled, &state.Version, &state.ChangedAt); err != nil {
		return nil, errs.ErrUnavailable
	}
	if err := tx.QueryRow(ctx, queryMaintenanceRunCounts).Scan(&state.ActiveRuns, &state.QueuedRuns); err != nil {
		return nil, errs.ErrUnavailable
	}
	owner, err := installationOperationOwner(ctx, tx, current)
	if err != nil {
		return nil, err
	}
	if owner {
		if state.Backup, err = readInstallationBackup(ctx, tx, current); err != nil {
			return nil, err
		}
		if state.Availability, err = readInstallationAvailability(ctx, tx, current); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(ctx); err != nil || ctx.Err() != nil {
		return nil, errs.ErrUnavailable
	}
	if !expires.IsZero() && !time.Now().Before(expires) {
		return nil, nil
	}
	return &state, nil
}
