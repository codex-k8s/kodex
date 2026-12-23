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
	"github.com/jackc/pgx/v5/pgconn"
)

// queryInstallationBackupStatus excludes operator identity, credentials and storage paths.
// queryInstallationBackupStatus исключает сведения об операторе, реквизиты и пути хранения.
//
//go:embed sql/installation_backup_status.sql
var queryInstallationBackupStatus string

// queryInstallationBackupRequest advances one reviewed offer inside the receipt transaction.
// queryInstallationBackupRequest меняет согласованное предложение в транзакции квитанции.
//
//go:embed sql/installation_backup_request.sql
var queryInstallationBackupRequest string

// installationOperationOwner restricts maintenance administration further to the actual installation claimant.
// installationOperationOwner дополнительно ограничивает права администрирования фактическим владельцем установки.
func installationOperationOwner(ctx context.Context, tx pgx.Tx, current scope) (bool, error) {
	if current.role != "OWNER" || current.authorityProjectID != "" {
		return false, nil
	}
	var allowed bool
	if err := tx.QueryRow(ctx, queryRouteDecisionAuthority, pgx.StrictNamedArgs{"organization_id": current.organizationID, "actor_id": current.actorID, "is_admin": false}).Scan(&allowed); err != nil {
		return false, errs.ErrUnavailable
	}
	return allowed, nil
}

// readInstallationBackup reads the offer after installation ownership has been verified.
// readInstallationBackup читает предложение после проверки владения установкой.
func readInstallationBackup(ctx context.Context, tx pgx.Tx, current scope) (*platformrepo.InstallationBackupStatus, error) {
	var item platformrepo.InstallationBackupStatus
	err := tx.QueryRow(ctx, queryInstallationBackupStatus, current.organizationID).Scan(&item.Version, &item.TargetSHA256, &item.Step, &item.OfferedUntil, &item.UpdatedAt, &item.Action, &item.Problem, &item.ArchiveSHA256, &item.ArchiveBytes, &item.RehearsalUntil)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, errs.ErrUnavailable
	}
	return &item, nil
}

// authorizeInstallationOperation checks the live owner before replaying a receipt or issuing a new request.
// authorizeInstallationOperation проверяет действующего владельца до повтора квитанции и выдачи новой заявки.
func (repository *Repository) authorizeInstallationOperation(ctx context.Context, tx pgx.Tx, current scope, input command.Command, permission string) error {
	if input.Principal.CallerWorkload != "control-api-gateway" || input.Principal.Permission != permission {
		return errs.ErrForbidden
	}
	expires, err := repository.maintenanceAuthority(ctx, tx, current)
	if err != nil {
		return err
	}
	allowed, err := installationOperationOwner(ctx, tx, current)
	if err != nil {
		return err
	}
	if !allowed || accessDeadlineExpired(expires) {
		return errs.ErrForbidden
	}
	var stamp string
	switch payload := input.Payload.(type) {
	case command.InstallationBackupInput:
		stamp = payload.MaintenanceFingerprint
	case command.InstallationAvailabilityInput:
		stamp = payload.MaintenanceFingerprint
	default:
		return errs.ErrInvalid
	}
	if stamp != "" {
		if repository.maintenanceChannel == nil || len(stamp) != 64 {
			return errs.ErrForbidden
		}
		var active bool
		var version int64
		if err := tx.QueryRow(ctx, queryMaintenanceCommandWindow).Scan(&active, &version); err != nil {
			return errs.ErrUnavailable
		}
		if !active {
			return errs.ErrForbidden
		}
		probe, cancel := context.WithTimeout(ctx, 1100*time.Millisecond)
		defer cancel()
		observed, err := repository.maintenanceChannel.Fingerprint(probe, version)
		if err != nil {
			return errs.ErrUnavailable
		}
		if observed != stamp {
			return errs.ErrForbidden
		}
	}
	if accessDeadlineExpired(expires) {
		return errs.ErrForbidden
	}
	return nil
}

// requestInstallationBackup reserves an operation only for a fresh version and an exact target.
// requestInstallationBackup резервирует операцию только при актуальной версии и точном совпадении цели.
func (repository *Repository) requestInstallationBackup(ctx context.Context, tx pgx.Tx, current scope, input command.Command) (commandOutcome, error) {
	payload, ok := input.Payload.(command.InstallationBackupInput)
	if !ok || input.Mutation.ExpectedVersion == nil || *input.Mutation.ExpectedVersion < 1 || !exactSHA256(payload.TargetSHA256) || (payload.Action != "CREATE" && payload.Action != "CREATE_AND_TEST" && payload.Action != "TEST_LATEST") {
		return commandOutcome{}, errs.ErrInvalid
	}
	var version *int64
	err := tx.QueryRow(ctx, queryInstallationBackupRequest, current.organizationID, current.actorID, *input.Mutation.ExpectedVersion, payload.TargetSHA256, payload.Action).Scan(&version)
	var dbErr *pgconn.PgError
	if errors.As(err, &dbErr) && dbErr.Code == "42501" {
		return commandOutcome{}, errs.ErrForbidden
	}
	if err != nil {
		return commandOutcome{}, errs.ErrUnavailable
	}
	if version == nil {
		return commandOutcome{}, errs.ErrVersionMismatch
	}
	return commandOutcome{result: command.Result{BackupVersion: *version}, resourceKind: "ORGANIZATION", resourceRef: current.organizationRef, summary: "i18n:INSTALLATION_BACKUP_REQUESTED"}, nil
}

// queryMaintenanceCommandWindow prevents a mode change between validation and receipt commit.
// queryMaintenanceCommandWindow исключает смену режима между сверкой окна и фиксацией квитанции.
//
//go:embed sql/maintenance_command_window.sql
var queryMaintenanceCommandWindow string
