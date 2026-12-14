package platform

import (
	"context"
	_ "embed"
	"errors"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/modelcatalog"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/jackc/pgx/v5"
)

const (
	// providerRouteRegistrationListOperation selects the authenticated collection read.
	// providerRouteRegistrationListOperation обозначает авторизованное чтение коллекции заявок.
	providerRouteRegistrationListOperation = "platform.query.provider-route-registrations.list"

	// providerRouteRegistrationSubmitOperation selects the only application authority for submission.
	// providerRouteRegistrationSubmitOperation обозначает прикладное полномочие подачи заявки.
	providerRouteRegistrationSubmitOperation = "platform.command.provider-route-registrations.submit"

	// providerRouteRegistrationCancelOperation selects the only application authority for withdrawal.
	// providerRouteRegistrationCancelOperation обозначает прикладное полномочие отзыва заявки.
	providerRouteRegistrationCancelOperation = "platform.command.provider-route-registrations.cancel"

	// providerRouteRegistrationPageLimit bounds the organization-visible recent history response.
	// providerRouteRegistrationPageLimit ограничивает ответ с недавней историей организации.
	providerRouteRegistrationPageLimit = 100
)

var (
	// queryProviderRouteRegistrationInsert stores immutable bytes under server-selected scope.
	// queryProviderRouteRegistrationInsert сохраняет неизменяемые байты в назначенной сервером области.
	//
	//go:embed sql/model_provider_route_registration_insert.sql
	queryProviderRouteRegistrationInsert string

	// queryProviderRouteRegistrationList reads recent receipts from one organization.
	// queryProviderRouteRegistrationList читает недавние квитанции одной организации.
	//
	//go:embed sql/model_provider_route_registration_list.sql
	queryProviderRouteRegistrationList string

	// queryProviderRouteRegistrationOwner locks the organization-owned request before receipt replay.
	// queryProviderRouteRegistrationOwner блокирует заявку организации до возврата квитанции.
	//
	//go:embed sql/model_provider_route_registration_owner.sql
	queryProviderRouteRegistrationOwner string

	// queryProviderRouteRegistrationCancel conditionally withdraws a still pending version.
	// queryProviderRouteRegistrationCancel отзывает ожидающую заявку при совпадении её версии.
	//
	//go:embed sql/model_provider_route_registration_cancel.sql
	queryProviderRouteRegistrationCancel string
)

// ListProviderRouteRegistrations returns a bounded recent history through the organization-level
// managed-account permission. No configured account or model catalog is changed by a read.
// ListProviderRouteRegistrations возвращает ограниченную недавнюю историю по полномочию управления
// аккаунтами в организации. Чтение не изменяет подключения и каталог.
func (repository *Repository) ListProviderRouteRegistrations(ctx context.Context, principal value.Principal) ([]entity.ProviderRouteRegistration, error) {
	if principal.CallerWorkload != "control-api-gateway" || principal.Permission != providerRouteRegistrationListOperation || principal.ProjectRef != "" {
		return nil, errs.ErrForbidden
	}
	current, tx, err := repository.authorizedRead(ctx, principal, "provider.account.manage", func(scope) entity.AccessScope {
		return providerAccountCollectionTarget()
	})
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if current.authorityProjectID != "" || current.role == "SYSTEM" {
		return nil, errs.ErrForbidden
	}
	rows, err := tx.Query(ctx, queryProviderRouteRegistrationList, pgx.StrictNamedArgs{
		"organization_id": current.organizationID, "row_limit": providerRouteRegistrationPageLimit,
	})
	if err != nil {
		return nil, errs.ErrUnavailable
	}
	defer rows.Close()
	items := make([]entity.ProviderRouteRegistration, 0)
	for rows.Next() {
		item, err := scanProviderRouteRegistration(rows)
		if err != nil {
			return nil, errs.ErrUnavailable
		}
		items = append(items, item)
	}
	if rows.Err() != nil || tx.Commit(ctx) != nil {
		return nil, errs.ErrUnavailable
	}
	return items, nil
}

// authorizeProviderRouteRegistration verifies the exact application operation and locks the
// existing organization-owned locator before the generic command receipt can be read.
// authorizeProviderRouteRegistration проверяет точную прикладную операцию и блокирует существующую
// заявку организации до чтения общей командной квитанции.
func (repository *Repository) authorizeProviderRouteRegistration(ctx context.Context, tx pgx.Tx, current scope, input command.Command) error {
	if input.Principal.CallerWorkload != "control-api-gateway" || current.authorityProjectID != "" || current.role == "SYSTEM" {
		return errs.ErrForbidden
	}
	permission := providerRouteRegistrationSubmitOperation
	if input.Kind == command.CancelProviderRouteRegistration {
		permission = providerRouteRegistrationCancelOperation
	}
	if input.Principal.Permission != permission {
		return errs.ErrForbidden
	}
	if err := repository.requireAccess(ctx, tx, current, "provider.account.manage", providerAccountCollectionTarget()); err != nil {
		return err
	}
	if input.Kind == command.SubmitProviderRouteRegistration {
		return nil
	}
	payload, ok := input.Payload.(command.ProviderRouteRegistrationInput)
	if !ok {
		return errs.ErrInvalid
	}
	_, err := lockedProviderRouteRegistrationVersion(ctx, tx, current, payload.Ref)
	return err
}

// lockedProviderRouteRegistrationVersion resolves and locks an organization-owned registration.
// A version read after a failed cancellation can distinguish a stale precondition from a current
// registration that the operator has already claimed.
// lockedProviderRouteRegistrationVersion разрешает заявку внутри организации и блокирует строку.
// После отказа при отмене версия позволяет различить устаревшее предусловие и текущую заявку,
// которую уже принял оператор.
func lockedProviderRouteRegistrationVersion(ctx context.Context, tx pgx.Tx, current scope, ref string) (int64, error) {
	var version int64
	err := tx.QueryRow(ctx, queryProviderRouteRegistrationOwner, pgx.StrictNamedArgs{
		"organization_id": current.organizationID, "ref": ref,
	}).Scan(&version)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, errs.ErrNotFound
	}
	if err != nil {
		return 0, errs.ErrUnavailable
	}
	return version, nil
}

// changeProviderRouteRegistration persists a proposed route or cancels an unclaimed proposal.
// The shared command transaction records the audit event and idempotent receipt. Catalog readers
// do not subscribe to these application transitions.
// changeProviderRouteRegistration сохраняет проект маршрута или отзывает заявку до её принятия
// оператором. Общая транзакция команды записывает аудит и идемпотентную квитанцию. Потребители
// каталога не подписаны на эти переходы.
func (repository *Repository) changeProviderRouteRegistration(ctx context.Context, tx pgx.Tx, current scope, input command.Command) (commandOutcome, error) {
	payload, ok := input.Payload.(command.ProviderRouteRegistrationInput)
	if !ok {
		return commandOutcome{}, errs.ErrInvalid
	}
	var item entity.ProviderRouteRegistration
	var err error
	var summary string
	switch input.Kind {
	case command.SubmitProviderRouteRegistration:
		item, err = repository.submitProviderRouteRegistration(ctx, tx, current, payload.Document)
		summary = "i18n:MODEL_PROVIDER_ROUTE_REGISTRATION_SUBMITTED"
	case command.CancelProviderRouteRegistration:
		item, err = scanProviderRouteRegistration(tx.QueryRow(ctx, queryProviderRouteRegistrationCancel, pgx.StrictNamedArgs{
			"organization_id": current.organizationID, "ref": payload.Ref, "expected_version": payload.ExpectedVersion,
		}))
		if errors.Is(err, pgx.ErrNoRows) {
			version, readErr := lockedProviderRouteRegistrationVersion(ctx, tx, current, payload.Ref)
			if readErr != nil {
				return commandOutcome{}, readErr
			}
			if version != payload.ExpectedVersion {
				return commandOutcome{}, errs.ErrVersionMismatch
			}
			return commandOutcome{}, errs.ErrConflict
		}
		err = mapWriteError(err)
		summary = "i18n:MODEL_PROVIDER_ROUTE_REGISTRATION_CANCELLED"
	default:
		return commandOutcome{}, errs.ErrInvalid
	}
	if err != nil {
		return commandOutcome{}, err
	}
	return commandOutcome{
		result: command.Result{ProviderRouteRegistration: &item}, resourceKind: "MODEL_PROVIDER_ROUTE_REGISTRATION",
		resourceRef: item.Ref, summary: summary,
	}, nil
}

// submitProviderRouteRegistration binds canonical bytes and digest inside the owner transaction.
// An existing installed definition requires its own separate lifecycle.
// submitProviderRouteRegistration связывает канонические байты и дайджест в транзакции владельца.
// Изменение уже установленного определения проходит отдельный жизненный цикл.
func (repository *Repository) submitProviderRouteRegistration(ctx context.Context, tx pgx.Tx, current scope, raw []byte) (entity.ProviderRouteRegistration, error) {
	registration, err := modelcatalog.DecodeRegistration(raw)
	if err != nil {
		return entity.ProviderRouteRegistration{}, errs.ErrInvalid
	}
	document, digest, err := registration.Canonical()
	if err != nil {
		return entity.ProviderRouteRegistration{}, errs.ErrInvalid
	}
	definition := runtimecontract.ModelProviderConfiguration{ProviderID: registration.ProviderID}
	if repository.configuredModelProvider(definition.DefinitionKey()) != nil {
		return entity.ProviderRouteRegistration{}, errs.ErrConflict
	}
	ref, err := newRef("preg")
	if err != nil {
		return entity.ProviderRouteRegistration{}, errs.ErrUnavailable
	}
	item, err := scanProviderRouteRegistration(tx.QueryRow(ctx, queryProviderRouteRegistrationInsert, pgx.StrictNamedArgs{
		"ref": ref, "organization_id": current.organizationID, "actor_id": current.actorID,
		"provider_id": registration.ProviderID, "registration": document, "registration_sha256": digest,
	}))
	return item, mapWriteError(err)
}

// scanProviderRouteRegistration projects receipt metadata; proposal bytes and installer evidence
// stay on their respective protected read paths.
// scanProviderRouteRegistration возвращает метаданные квитанции. Байты заявки и доказательства
// установки остаются на своих защищённых путях чтения.
func scanProviderRouteRegistration(row rowScanner) (entity.ProviderRouteRegistration, error) {
	var item entity.ProviderRouteRegistration
	err := row.Scan(&item.Ref, &item.ProviderID, &item.RegistrationSHA256, &item.State,
		&item.Version, &item.ProblemCode, &item.SubmittedAt, &item.UpdatedAt)
	definition := runtimecontract.ModelProviderConfiguration{ProviderID: item.ProviderID}
	item.DefinitionKey = definition.DefinitionKey()
	return item, err
}
