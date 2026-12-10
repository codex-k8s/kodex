package platform

import (
	"context"
	_ "embed"

	"github.com/codex-k8s/kodex/libs/go/integrationpackage"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/jackc/pgx/v5"
)

// mattermostNotificationSource reads only consented, visible exact origin work and applies the queue budget.
// mattermostNotificationSource читает только доступную исходную работу с действующим согласием и проверяет лимит очереди.
//
//go:embed sql/mattermost_notification_source.sql
var mattermostNotificationSource string

// mattermostNotificationSourceRow holds owner-side selected subscription and event identifiers.
// mattermostNotificationSourceRow хранит идентификаторы подписки и события, выбранные владельцем.
type mattermostNotificationSourceRow struct {
	subscription           mattermostSubscriptionRow
	runRef, gateRef, event string
}

// enqueueMattermostNotificationsTx runs in the existing gate or terminal lifecycle transaction.
// enqueueMattermostNotificationsTx выполняется в действующей транзакции решения либо завершения.
func (repository *Repository) enqueueMattermostNotificationsTx(ctx context.Context, tx pgx.Tx, current scope, projectID, runID, gateID string) error {
	if projectID == "" || integrationpackage.ValidateTelegramPublicOrigin(repository.interactionPublicOrigin) != nil {
		return nil
	}
	rows, err := tx.Query(ctx, mattermostNotificationSource, pgx.StrictNamedArgs{"organization_id": current.organizationID, "project_id": projectID, "run_id": runID, "gate_id": gateID})
	if err != nil {
		return errs.ErrUnavailable
	}
	defer rows.Close()
	var sources []mattermostNotificationSourceRow
	for rows.Next() {
		var source mattermostNotificationSourceRow
		subscription := &source.subscription
		if err := rows.Scan(&subscription.id, &subscription.view.Ref, &subscription.view.Version, &subscription.scopeDigest,
			&subscription.view.ProjectRef, &subscription.recipientID, &subscription.botID, &subscription.teamID, &subscription.channelID, &subscription.linkedTeamID, &subscription.linkedChannelID,
			&source.runRef, &source.gateRef, &source.event); err != nil {
			return errs.ErrUnavailable
		}
		sources = append(sources, source)
	}
	if rows.Err() != nil {
		return errs.ErrUnavailable
	}
	rows.Close()
	for _, source := range sources {
		key := "run:" + source.runRef + ":" + source.event
		if source.gateRef != "" {
			key = "gate:" + source.gateRef
		}
		if err := repository.enqueueMattermostNotification(ctx, tx, source.subscription, runID, source.runRef, source.gateRef, source.event, key); err != nil {
			return err
		}
	}
	return nil
}
