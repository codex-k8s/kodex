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
	// providerRouteRegistrationApproveOperation binds a verified installation plan to its own RPC.
	// providerRouteRegistrationApproveOperation связывает проверенный план с отдельным RPC одобрения.
	providerRouteRegistrationApproveOperation = "platform.command.provider-route-registrations.approve"

	// providerRouteRegistrationDeclineOperation rejects a request without installation privileges.
	// providerRouteRegistrationDeclineOperation отклоняет заявку без полномочий установщика.
	providerRouteRegistrationDeclineOperation = "platform.command.provider-route-registrations.decline"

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

// routeApprovalPermission is granted separately from organization membership.
// routeApprovalPermission выдаётся отдельно от членства в организации.
const routeApprovalPermission = "provider.route.approve"

var (
	// queryRouteDecisionAuthority checks the claimed installation before any decision receipt is returned.
	// queryRouteDecisionAuthority проверяет владельца установки до выдачи квитанции о решении.
	//
	//go:embed sql/model_provider_route_installation.sql
	queryRouteDecisionAuthority string

	// queryRouteDecision changes only one pending request under a locked verified plan or rejection.
	// queryRouteDecision изменяет одну ожидающую заявку по заблокированному плану или причине отказа.
	//
	//go:embed sql/model_provider_route_decide.sql
	queryRouteDecision string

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
func (repository *Repository) ListProviderRouteRegistrations(ctx context.Context, principal value.Principal) (entity.ProviderRoutePage, error) {
	if principal.CallerWorkload != "control-api-gateway" || principal.Permission != providerRouteRegistrationListOperation || principal.ProjectRef != "" {
		return entity.ProviderRoutePage{}, errs.ErrForbidden
	}
	current, tx, err := repository.authorizedRead(ctx, principal, "provider.account.manage", func(scope) entity.AccessScope {
		return providerAccountCollectionTarget()
	})
	if err != nil {
		return entity.ProviderRoutePage{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if current.authorityProjectID != "" || current.role == "SYSTEM" {
		return entity.ProviderRoutePage{}, errs.ErrForbidden
	}
	canDecide, err := repository.canDecideProviderRoute(ctx, tx, current)
	if err != nil {
		return entity.ProviderRoutePage{}, err
	}
	rows, err := tx.Query(ctx, queryProviderRouteRegistrationList, pgx.StrictNamedArgs{
		"organization_id": current.organizationID, "row_limit": providerRouteRegistrationPageLimit,
	})
	if err != nil {
		return entity.ProviderRoutePage{}, errs.ErrUnavailable
	}
	defer rows.Close()
	items := make([]entity.ProviderRouteRegistration, 0)
	for rows.Next() {
		var item entity.ProviderRouteRegistration
		var review entity.ProviderRouteReview
		err := rows.Scan(&item.Ref, &item.ProviderID, &item.RegistrationSHA256, &item.State, &item.Version, &item.ProblemCode, &item.SubmittedAt, &item.UpdatedAt,
			&review.Step, &review.BaseURL, &review.Protocol, &review.ModelIDs, &review.Addresses, &review.PlanSHA256, &review.ExpiresAt, &review.ReasonCode)
		item.DefinitionKey = (runtimecontract.ModelProviderConfiguration{ProviderID: item.ProviderID}).DefinitionKey()
		item.Review = &review
		if err != nil {
			return entity.ProviderRoutePage{}, errs.ErrUnavailable
		}
		items = append(items, item)
	}
	if rows.Err() != nil || tx.Commit(ctx) != nil {
		return entity.ProviderRoutePage{}, errs.ErrUnavailable
	}
	return entity.ProviderRoutePage{Items: items, CanDecide: canDecide}, nil
}

// canDecideProviderRoute uses the installation owner claim or an additional organization grant for administrators.
// canDecideProviderRoute проверяет владельца установки либо отдельное право администратора организации.
func (repository *Repository) canDecideProviderRoute(ctx context.Context, tx pgx.Tx, current scope) (bool, error) {
	admin := current.role == "ADMINISTRATOR"
	if !admin && current.role != "OWNER" {
		return false, nil
	}
	if admin {
		err := repository.requireAccess(ctx, tx, current, routeApprovalPermission, organizationTarget(current.organizationRef))
		if errors.Is(err, errs.ErrNotFound) || errors.Is(err, errs.ErrForbidden) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
	}
	var allowed bool
	if err := tx.QueryRow(ctx, queryRouteDecisionAuthority, pgx.StrictNamedArgs{"organization_id": current.organizationID, "actor_id": current.actorID, "is_admin": admin}).Scan(&allowed); err != nil {
		return false, errs.ErrUnavailable
	}
	return allowed, nil
}

// authorizeProviderRouteRegistration verifies the exact application operation and locks the
// existing organization-owned locator before the generic command receipt can be read.
// authorizeProviderRouteRegistration проверяет точную прикладную операцию и блокирует существующую
// заявку организации до чтения общей командной квитанции.
func (repository *Repository) authorizeProviderRouteRegistration(ctx context.Context, tx pgx.Tx, current scope, input command.Command) error {
	if input.Principal.CallerWorkload != "control-api-gateway" || current.authorityProjectID != "" || current.role == "SYSTEM" {
		return errs.ErrForbidden
	}
	var permission string
	switch input.Kind {
	case command.SubmitProviderRouteRegistration:
		permission = providerRouteRegistrationSubmitOperation
	case command.CancelProviderRouteRegistration:
		permission = providerRouteRegistrationCancelOperation
	case command.ApproveProviderRouteRegistration:
		permission = providerRouteRegistrationApproveOperation
	case command.DeclineProviderRouteRegistration:
		permission = providerRouteRegistrationDeclineOperation
	default:
		return errs.ErrForbidden
	}
	if input.Principal.Permission != permission {
		return errs.ErrForbidden
	}
	if err := repository.requireAccess(ctx, tx, current, "provider.account.manage", providerAccountCollectionTarget()); err != nil {
		return err
	}
	payload, ok := input.Payload.(command.ProviderRouteRegistrationInput)
	if !ok {
		return errs.ErrInvalid
	}
	if input.Kind == command.SubmitProviderRouteRegistration {
		registration, err := modelcatalog.DecodeRegistration(payload.Document)
		if err != nil {
			return errs.ErrInvalid
		}
		if runtimecontract.IsLocalModelProviderURL(registration.BaseURL) {
			return repository.requireRouteDecision(ctx, tx, current)
		}
		return nil
	}
	if input.Kind == command.ApproveProviderRouteRegistration || input.Kind == command.DeclineProviderRouteRegistration {
		if err := repository.requireRouteDecision(ctx, tx, current); err != nil {
			return err
		}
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
	case command.ApproveProviderRouteRegistration, command.DeclineProviderRouteRegistration:
		item, err = scanProviderRouteRegistration(tx.QueryRow(ctx, queryRouteDecision, pgx.StrictNamedArgs{
			"organization_id": current.organizationID, "actor_id": current.actorID, "ref": payload.Ref, "expected_version": payload.ExpectedVersion,
			"plan_sha256": payload.PlanSHA256, "reason_code": payload.ReasonCode,
		}))
		if errors.Is(err, pgx.ErrNoRows) {
			return commandOutcome{}, errs.ErrVersionMismatch
		}
		err = mapWriteError(err)
		summary = "i18n:MODEL_PROVIDER_ROUTE_REGISTRATION_APPROVED"
		if input.Kind == command.DeclineProviderRouteRegistration {
			summary = "i18n:MODEL_PROVIDER_ROUTE_REGISTRATION_DECLINED"
		}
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

// requireRouteDecision rechecks installation ownership or the explicit administrator grant before replay.
// requireRouteDecision проверяет владельца установки или отдельное право администратора до повтора команды.
func (repository *Repository) requireRouteDecision(ctx context.Context, tx pgx.Tx, current scope) error {
	allowed, err := repository.canDecideProviderRoute(ctx, tx, current)
	if err != nil {
		return err
	}
	if !allowed {
		return errs.ErrForbidden
	}
	return nil
}
