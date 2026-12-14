package platform

import (
	"context"
	_ "embed"
	"errors"

	"github.com/codex-k8s/kodex/libs/go/integrationpackage"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	port "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/jackc/pgx/v5"
)

var (
	// queryTelegramLaunchChannel resolves the eligible project and the shared and actor-owned channels.
	// queryTelegramLaunchChannel разрешает доступный проект, его общий и собственный каналы пользователя.
	//go:embed sql/telegram_launch_channel.sql
	queryTelegramLaunchChannel string

	// queryTelegramRetryNotifications inherits the prior root policy inside the retry owner transaction.
	// queryTelegramRetryNotifications наследует политику прежнего корня в транзакции повтора.
	//go:embed sql/telegram_retry_notifications.sql
	queryTelegramRetryNotifications string
)

// runNotificationPin identifies one consented channel revision without carrying recipient coordinates or credentials.
// runNotificationPin закрепляет версию разрешённого канала без координат получателя и реквизитов.
type runNotificationPin struct {
	Ref         string `json:"ref"`
	ScopeDigest string `json:"scopeDigest"`
}

// runNotificationPolicy carries the immutable choices and legacy compatibility of one root run.
// runNotificationPolicy хранит неизменяемый выбор каналов и режим совместимости корневого запуска.
type runNotificationPolicy struct {
	channels         []byte
	explicitPersonal bool
}

// telegramLaunchChannelsTx uses one visibility rule for readback and admission of each audience.
// telegramLaunchChannelsTx применяет одну проверку видимости при показе и допуске обеих областей.
func telegramLaunchChannelsTx(ctx context.Context, tx pgx.Tx, current scope, projectRef string) (shared, personal runNotificationPin, err error) {
	err = tx.QueryRow(ctx, queryTelegramLaunchChannel, pgx.StrictNamedArgs{
		"organization_id": current.organizationID, "authority_project": current.authorityProjectID,
		"actor_id": current.actorID, "project_ref": projectRef,
	}).Scan(&shared.Ref, &shared.ScopeDigest, &personal.Ref, &personal.ScopeDigest)
	if errors.Is(err, pgx.ErrNoRows) {
		return runNotificationPin{}, runNotificationPin{}, errs.ErrNotFound
	}
	if err != nil {
		return runNotificationPin{}, runNotificationPin{}, errs.ErrUnavailable
	}
	return shared, personal, nil
}

// TelegramLaunchChannels returns only references visible through the signed project query.
// TelegramLaunchChannels возвращает только ссылки, видимые через подписанный проектный запрос.
func (repository *Repository) TelegramLaunchChannels(ctx context.Context, p value.Principal, projectRef string) (port.TelegramLaunchChannels, error) {
	if p.CallerWorkload != "control-api-gateway" || p.Permission != "platform.query.telegram-subscription.get" {
		return port.TelegramLaunchChannels{}, errs.ErrForbidden
	}
	current, tx, err := repository.beginScopedTransaction(ctx, p, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return port.TelegramLaunchChannels{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	shared, personal, err := telegramLaunchChannelsTx(ctx, tx, current, projectRef)
	if err != nil || integrationpackage.ValidateTelegramPublicOrigin(repository.interactionPublicOrigin) != nil {
		return port.TelegramLaunchChannels{}, err
	}
	return port.TelegramLaunchChannels{SharedRef: shared.Ref, PersonalRef: personal.Ref}, nil
}

// launchNotificationChannels distinguishes omitted policy from an explicit empty choice, and binds
// the server-resolved channel revision to the new run instead of trusting a caller's scope.
// launchNotificationChannels различает пропущенную политику и пустой выбор, связывает запуск
// с вычисленной сервером версией канала вместо полномочий от вызывающей стороны.
func (repository *Repository) launchNotificationChannels(ctx context.Context, tx pgx.Tx, current scope, projectRef, source string, selection *command.RunNotificationSelection) ([]byte, error) {
	if selection == nil {
		return nil, nil
	}
	if source != "CONTROL_CENTER" {
		return nil, errs.ErrInvalid
	}
	if len(selection.ChannelRefs) == 0 {
		return []byte("[]"), nil
	}
	limit := 2
	if selection.ExplicitPersonal {
		limit = 4
	}
	if len(selection.ChannelRefs) > limit {
		return nil, errs.ErrInvalid
	}
	if integrationpackage.ValidateTelegramPublicOrigin(repository.interactionPublicOrigin) != nil {
		return nil, errs.ErrUnavailable
	}
	shared, personal, err := telegramLaunchChannelsTx(ctx, tx, current, projectRef)
	if err != nil {
		return nil, err
	}
	available := map[string]runNotificationPin{shared.Ref: shared}
	if selection.ExplicitPersonal && personal.Ref != "" {
		available[personal.Ref] = personal
	}
	projectID, err := telegramProjectOwnerTx(ctx, tx, current, projectRef, "project.view")
	if err != nil {
		return nil, err
	}
	subjects := []string{""}
	if selection.ExplicitPersonal && current.actorID != "" && current.role != "SYSTEM" {
		subjects = append(subjects, current.actorID)
	}
	for _, subject := range subjects {
		row, err := readMattermostSubscription(ctx, tx, current, projectID, projectRef, subject)
		if err != nil {
			return nil, err
		}
		if row.view.State == "ACTIVE" {
			available[row.view.Ref] = runNotificationPin{Ref: row.view.Ref, ScopeDigest: row.scopeDigest}
		}
	}
	selected := make([]runNotificationPin, 0, len(selection.ChannelRefs))
	for _, ref := range selection.ChannelRefs {
		if ref == "" {
			return nil, errs.ErrInvalid
		}
		pin, ok := available[ref]
		if !ok {
			return nil, errs.ErrConflict
		}
		selected = append(selected, pin)
		delete(available, ref)
	}
	return asJSON(selected), nil
}
