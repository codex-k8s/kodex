package platform

import (
	"context"
	_ "embed"
	"errors"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	platformrepo "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// queryInstallationAvailabilityStatus excludes target identity and operator credentials.
// queryInstallationAvailabilityStatus исключает идентификатор подключения и реквизиты оператора.
//
//go:embed sql/installation_availability_status.sql
var queryInstallationAvailabilityStatus string

// queryInstallationAvailabilityRequest records a reviewed offer within the receipt transaction.
// queryInstallationAvailabilityRequest принимает проверенный план в транзакции квитанции.
//
//go:embed sql/installation_availability_request.sql
var queryInstallationAvailabilityRequest string

// readInstallationAvailability maps the operator's fixed service order and rejects inconsistent progress.
// readInstallationAvailability учитывает фиксированный порядок служб и отклоняет противоречивый прогресс.
func readInstallationAvailability(ctx context.Context, tx pgx.Tx, current scope) (*platformrepo.InstallationAvailabilityStatus, error) {
	var plan platformrepo.InstallationAvailabilityStatus
	var intervals []int32
	var verified int
	var checking bool
	err := tx.QueryRow(ctx, queryInstallationAvailabilityStatus, current.organizationID).Scan(
		&plan.Version, &plan.PlanSHA256, &plan.Step, &plan.OfferedUntil, &plan.UpdatedAt, &plan.Problem, &intervals, &verified, &checking)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	services := [...]string{"control-api-gateway", "control-plane", "secret-broker", "egress-gateway", "staff-control-center"}
	if err != nil || len(intervals) != len(services) {
		return nil, errs.ErrUnavailable
	}
	for i, seconds := range intervals {
		if seconds >= 10 {
			continue
		}
		status := "PENDING"
		if len(plan.Changes) < verified {
			status = "VERIFIED"
		} else if checking && len(plan.Changes) == verified {
			status = "CHECKING"
		}
		plan.Changes = append(plan.Changes, platformrepo.AvailabilityChange{Service: services[i], BeforeSeconds: seconds, AfterSeconds: 10, Status: status})
	}
	if verified > len(plan.Changes) || (checking && verified == len(plan.Changes)) || (plan.Step == "SUCCEEDED" && verified != len(plan.Changes)) {
		return nil, errs.ErrUnavailable
	}
	return &plan, nil
}

// requestInstallationAvailability reserves an operation only for a fresh version and an exact target.
// requestInstallationAvailability резервирует операцию только при актуальной версии и точном совпадении цели.
func (repository *Repository) requestInstallationAvailability(ctx context.Context, tx pgx.Tx, current scope, input command.Command) (commandOutcome, error) {
	payload, ok := input.Payload.(command.InstallationAvailabilityInput)
	if !ok || input.Mutation.ExpectedVersion == nil || *input.Mutation.ExpectedVersion < 1 || !exactSHA256(payload.PlanSHA256) {
		return commandOutcome{}, errs.ErrInvalid
	}
	var version *int64
	err := tx.QueryRow(ctx, queryInstallationAvailabilityRequest, current.organizationID, current.actorID, *input.Mutation.ExpectedVersion, payload.PlanSHA256).Scan(&version)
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
	return commandOutcome{result: command.Result{AvailabilityVersion: *version}, resourceKind: "ORGANIZATION", resourceRef: current.organizationRef, summary: "i18n:INSTALLATION_AVAILABILITY_REQUESTED"}, nil
}
