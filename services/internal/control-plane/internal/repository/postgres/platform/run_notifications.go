package platform

import (
	"context"
	_ "embed"
	"errors"

	"github.com/codex-k8s/kodex/libs/go/integrationpackage"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/jackc/pgx/v5"
)

var (
	// queryTelegramLaunchChannel resolves the exact eligible project and its currently available channel.
	// queryTelegramLaunchChannel разрешает доступный проект и его действующий канал.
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

// telegramLaunchChannelTx uses the same visibility rule for initial readback and admission.
// telegramLaunchChannelTx применяет одинаковое правило видимости при показе и допуске запуска.
func telegramLaunchChannelTx(ctx context.Context, tx pgx.Tx, current scope, projectRef string) (runNotificationPin, error) {
	var pin runNotificationPin
	err := tx.QueryRow(ctx, queryTelegramLaunchChannel, pgx.StrictNamedArgs{
		"organization_id": current.organizationID, "authority_project": current.authorityProjectID,
		"actor_id": current.actorID, "project_ref": projectRef,
	}).Scan(&pin.Ref, &pin.ScopeDigest)
	if errors.Is(err, pgx.ErrNoRows) {
		return runNotificationPin{}, errs.ErrNotFound
	}
	if err != nil {
		return runNotificationPin{}, errs.ErrUnavailable
	}
	return pin, nil
}

// TelegramLaunchChannel returns only a channel reference and only through the signed project query.
// TelegramLaunchChannel возвращает лишь ссылку канала через подписанный проектный запрос.
func (repository *Repository) TelegramLaunchChannel(ctx context.Context, p value.Principal, projectRef string) (string, error) {
	if p.CallerWorkload != "control-api-gateway" || p.Permission != "platform.query.telegram-subscription.get" {
		return "", errs.ErrForbidden
	}
	current, tx, err := repository.beginScopedTransaction(ctx, p, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return "", err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	pin, err := telegramLaunchChannelTx(ctx, tx, current, projectRef)
	if err != nil || integrationpackage.ValidateTelegramPublicOrigin(repository.interactionPublicOrigin) != nil {
		return "", err
	}
	return pin.Ref, nil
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
	if len(selection.ChannelRefs) != 1 || selection.ChannelRefs[0] == "" {
		return nil, errs.ErrInvalid
	}
	if integrationpackage.ValidateTelegramPublicOrigin(repository.interactionPublicOrigin) != nil {
		return nil, errs.ErrUnavailable
	}
	pin, err := telegramLaunchChannelTx(ctx, tx, current, projectRef)
	if err != nil {
		return nil, err
	}
	if pin.Ref != selection.ChannelRefs[0] {
		return nil, errs.ErrConflict
	}
	return asJSON([]runNotificationPin{pin}), nil
}
