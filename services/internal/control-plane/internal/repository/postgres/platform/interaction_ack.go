package platform

import (
	"context"
	_ "embed"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/jackc/pgx/v5"
)

// queryInteractionRetireStale closes obsolete acknowledgements and gate notices without deleting receipts.
// queryInteractionRetireStale закрывает устаревшие подтверждения и запросы решений с сохранением квитанций.
//
//go:embed sql/interaction__retire_stale.sql
var queryInteractionRetireStale string

// retireInteractionDeliveries closes obsolete work in the authority transaction. An unscoped
// worker pass handles at most fifty older rows before issuing any new delivery leases.
// retireInteractionDeliveries закрывает утратившие допуск доставки в транзакции изменения прав.
// При опросе очереди обработчик закрывает до пятидесяти старых записей до выдачи новых аренд.
func retireInteractionDeliveries(ctx context.Context, tx pgx.Tx, organizationID, connectionRef, grantRef string) error {
	if _, err := tx.Exec(ctx, queryInteractionRetireStale, pgx.StrictNamedArgs{
		"organization_id": organizationID, "connection_ref": connectionRef, "grant_ref": grantRef,
	}); err != nil {
		return errs.ErrUnavailable
	}
	return nil
}

// retireChangedInteractionDeliveries selects only the connection or grant just changed by the owner.
// retireChangedInteractionDeliveries проверяет только что изменённое владельцем подключение или разрешение.
func retireChangedInteractionDeliveries(ctx context.Context, tx pgx.Tx, organizationID string, input command.Command, result command.Result) error {
	if c := result.Connection; c != nil && c.DefinitionKey == "mattermost" && c.Ref != "" {
		return retireInteractionDeliveries(ctx, tx, organizationID, c.Ref, "")
	}
	if i := result.InteractionIdentity; i != nil && i.ConnectionRef != "" {
		return retireInteractionDeliveries(ctx, tx, organizationID, i.ConnectionRef, "")
	}
	if g, ok := input.Payload.(command.AgentBindingInput); ok && input.Kind == command.ChangeAgentGrant && !g.Enabled && g.BindingRef != "" {
		return retireInteractionDeliveries(ctx, tx, organizationID, "", g.BindingRef)
	}
	return nil
}
