package platform

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"time"

	"github.com/codex-k8s/kodex/libs/go/integrationpackage"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	port "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/jackc/pgx/v5"
)

var (
	// mattermostNotificationClaim reserves a bounded attempt without yet allowing a provider post.
	// mattermostNotificationClaim резервирует ограниченную попытку без допуска внешней отправки.
	//go:embed sql/mattermost_notification_claim.sql
	mattermostNotificationClaim string

	// mattermostNotificationLease resolves the full active owner tuple and locks its current consent.
	// mattermostNotificationLease разрешает полную активную аренду и блокирует текущее согласие.
	//go:embed sql/mattermost_notification_lease.sql
	mattermostNotificationLease string

	// mattermostNotificationBegin writes the one-time authorization for a possible external send.
	// mattermostNotificationBegin записывает однократное разрешение возможной внешней отправки.
	//go:embed sql/mattermost_notification_begin.sql
	mattermostNotificationBegin string

	// mattermostNotificationComplete releases a fenced attempt and stores only confirmed provider coordinates.
	// mattermostNotificationComplete освобождает попытку и сохраняет только подтверждённые координаты поставщика.
	//go:embed sql/mattermost_notification_complete.sql
	mattermostNotificationComplete string

	// mattermostSubscriptionVerified binds the tested provider account and destination to one unchanged consent.
	// mattermostSubscriptionVerified закрепляет проверенные аккаунт и назначение за неизменившимся согласием.
	//go:embed sql/mattermost_subscription_verified.sql
	mattermostSubscriptionVerified string
)

// mattermostNotificationAttempt is the fenced owner-side state used for both one-time Begin and completion.
// mattermostNotificationAttempt хранит состояние точной аренды для однократного Begin и завершения.
type mattermostNotificationAttempt struct {
	id, subscriptionID, digest string
	snapshot                   integrationpackage.MattermostNotificationSnapshot
	observation                entity.MattermostNotificationObservation
	started                    *time.Time
	version                    int64
	attempt, maxAttempts       int
	eligible                   bool
}

// claimMattermostNotificationsTx returns a private projection alongside existing channel claims.
// claimMattermostNotificationsTx выдаёт закрытую проекцию вместе с действующими доставками других каналов.
func (repository *Repository) claimMattermostNotificationsTx(ctx context.Context, tx pgx.Tx, current scope, instance string, limit int32) ([]map[string]any, error) {
	if limit <= 0 {
		return nil, nil
	}
	rows, err := tx.Query(ctx, mattermostNotificationClaim, pgx.StrictNamedArgs{"organization_id": current.organizationID, "instance": instance, "limit": limit})
	if err != nil {
		return nil, errs.ErrUnavailable
	}
	defer rows.Close()
	var items []map[string]any
	for rows.Next() {
		var ref, connectionRef, url, teamName, channelName, locale, lease, fence, digest string
		var expiresAt time.Time
		var generation, connectionVersion int64
		var raw []byte
		var credential entity.IntegrationCredentialRevision
		if err := rows.Scan(&ref, &connectionRef, &connectionVersion, &url, &teamName, &channelName, &locale, &lease, &fence,
			&generation, &expiresAt, &raw, &digest, &credential.Ref, &credential.Revision, &credential.SecretRef, &credential.SecretUID,
			&credential.SecretResourceVersion, &credential.ContentSHA256, &credential.CreatedAt); err != nil {
			return nil, errs.ErrUnavailable
		}
		snapshot, err := decodeMattermostNotification(raw, digest)
		if err != nil {
			return nil, err
		}
		items = append(items, map[string]any{"deliveryRef": ref, "connectionRef": connectionRef, "connectionVersion": connectionVersion,
			"baseURL": url, "teamName": teamName, "channelName": channelName, "locale": locale,
			"capabilityKey": integrationpackage.MattermostNotificationKey, "leaseRef": lease, "fence": fence, "generation": generation,
			"expiresAt": expiresAt, "credential": credential, "mattermostNotification": snapshot, "mattermostInputDigest": digest})
	}
	if rows.Err() != nil {
		return nil, errs.ErrUnavailable
	}
	rows.Close()
	for _, item := range items {
		connection, definition, err := repository.interactionConnectionPackage(ctx, tx, current.organizationID, stringMap(item, "connectionRef"))
		if err != nil {
			return nil, err
		}
		if err := projectInteractionPackage(item, connection, definition); err != nil {
			return nil, err
		}
	}
	return items, nil
}

// decodeMattermostNotification validates the immutable bytes read from the ledger.
// decodeMattermostNotification проверяет неизменяемые байты, прочитанные из журнала.
func decodeMattermostNotification(raw []byte, digest string) (integrationpackage.MattermostNotificationSnapshot, error) {
	var snapshot integrationpackage.MattermostNotificationSnapshot
	if json.Unmarshal(raw, &snapshot) != nil {
		return snapshot, errs.ErrUnavailable
	}
	actual, err := integrationpackage.MattermostNotificationDigest(snapshot)
	if err != nil || actual != digest {
		return snapshot, errs.ErrUnavailable
	}
	return snapshot, nil
}

// readMattermostNotificationAttempt locks a single live lease for the exact requested input.
// readMattermostNotificationAttempt блокирует одну действующую аренду для точного запроса.
func readMattermostNotificationAttempt(ctx context.Context, tx pgx.Tx, current scope, ref, lease, fence string, generation int64, digest string) (mattermostNotificationAttempt, error) {
	var attempt mattermostNotificationAttempt
	var raw, observation []byte
	err := tx.QueryRow(ctx, mattermostNotificationLease, pgx.StrictNamedArgs{"organization_id": current.organizationID,
		"delivery_ref": ref, "lease_ref": lease, "fence": fence, "generation": generation}).
		Scan(&attempt.id, &attempt.subscriptionID, &attempt.version, &raw, &attempt.digest, &attempt.started, &observation, &attempt.attempt, &attempt.maxAttempts, &attempt.eligible)
	if errors.Is(err, pgx.ErrNoRows) {
		return attempt, errs.ErrConflict
	}
	if err != nil {
		return attempt, errs.ErrUnavailable
	}
	if attempt.digest != digest {
		return attempt, errs.ErrForbidden
	}
	attempt.snapshot, err = decodeMattermostNotification(raw, digest)
	if err != nil || attempt.snapshot.SubscriptionVersion != attempt.version ||
		(attempt.started != nil && json.Unmarshal(observation, &attempt.observation) != nil) {
		return attempt, errs.ErrUnavailable
	}
	return attempt, nil
}

// beginMattermostNotification checks current consent and exact provider readback before allowing one send.
// beginMattermostNotification сверяет текущее согласие и точное чтение поставщика до допуска одной отправки.
func (repository *Repository) beginMattermostNotification(ctx context.Context, principal value.Principal, input port.InteractionDeliveryBeginInput) (entity.InteractionDeliveryBegin, error) {
	result := entity.InteractionDeliveryBegin{DeliveryRef: input.DeliveryRef, InputDigest: input.InputDigest}
	current, tx, err := repository.beginScopedTransaction(ctx, principal, pgx.TxOptions{IsoLevel: pgx.Serializable})
	if err != nil {
		return result, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	attempt, err := readMattermostNotificationAttempt(ctx, tx, current, input.DeliveryRef, input.LeaseRef, input.Fence, input.Generation, input.InputDigest)
	if err != nil {
		return result, err
	}
	if attempt.started != nil {
		result.AlreadyStarted = true
		return result, nil
	}
	if !attempt.eligible || attempt.snapshot.PublicOrigin != repository.interactionPublicOrigin {
		result.SafeErrorCode = "INTERACTION_CONFIGURATION_INVALID"
		return result, nil
	}
	observation := *input.MattermostNotification
	if !validMattermostObservation(attempt.snapshot, observation) {
		return result, errs.ErrForbidden
	}
	tag, err := tx.Exec(ctx, mattermostNotificationBegin, attempt.id, asJSON(observation))
	if err != nil || tag.RowsAffected() != 1 || tx.Commit(ctx) != nil {
		return result, errs.ErrConflict
	}
	result.Allowed = true
	return result, nil
}

// validMattermostObservation checks the approved team and address before recording possible side effects.
// validMattermostObservation сверяет утверждённые команду и назначение до записи возможного эффекта.
func validMattermostObservation(snapshot integrationpackage.MattermostNotificationSnapshot, observed entity.MattermostNotificationObservation) bool {
	validID := integrationpackage.MattermostUserOrChannelID.MatchString
	if !validID(observed.BotUserID) || !validID(observed.TeamID) || !validID(observed.ProjectChannelID) ||
		(snapshot.BotUserID != "" && observed.BotUserID != snapshot.BotUserID) ||
		(snapshot.TeamID != "" && observed.TeamID != snapshot.TeamID) || observed.BotUserID == snapshot.RecipientUserID {
		return false
	}
	if snapshot.RecipientUserID == "" {
		return observed.ChannelID == observed.ProjectChannelID && (snapshot.ChannelID == "" || snapshot.ChannelID == observed.ChannelID)
	}
	return observed.TeamID == snapshot.BindingTeamID && observed.ProjectChannelID == snapshot.BindingChannelID &&
		observed.ChannelID == snapshot.ChannelID
}

// completeMattermostNotificationTx accepts the exact attempt receipt, without modifying its originating Run.
// completeMattermostNotificationTx принимает квитанцию точной попытки, сохраняя исходный Run.
func (repository *Repository) completeMattermostNotificationTx(ctx context.Context, tx pgx.Tx, current scope, payload command.InteractionDeliveryInput) (commandOutcome, error) {
	attempt, err := readMattermostNotificationAttempt(ctx, tx, current, payload.DeliveryRef, payload.LeaseRef, payload.Fence, payload.Generation, payload.InputDigest)
	if err != nil {
		return commandOutcome{}, err
	}
	receipt := *payload.MattermostNotificationReceipt
	if (payload.Success && (payload.ConfirmedNoEffect || payload.UnknownOutcome || attempt.started == nil)) ||
		(payload.ConfirmedNoEffect && payload.UnknownOutcome) || (!payload.Success && receipt != (entity.MattermostNotificationReceipt{})) {
		return commandOutcome{}, errs.ErrInvalid
	}
	state, code := "FAILED", payload.SafeErrorCode
	retry := false
	if payload.Success {
		validID := integrationpackage.MattermostUserOrChannelID.MatchString
		if receipt.BotUserID != attempt.observation.BotUserID || receipt.TeamID != attempt.observation.TeamID ||
			!validID(receipt.PostID) || !validID(receipt.ChannelID) ||
			(attempt.observation.ChannelID != "" && receipt.ChannelID != attempt.observation.ChannelID) || code != "" {
			return commandOutcome{}, errs.ErrForbidden
		}
		state = "SUCCEEDED"
	} else if !validInteractionErrorCode(code) {
		return commandOutcome{}, errs.ErrInvalid
	} else if payload.UnknownOutcome || (attempt.started != nil && !payload.ConfirmedNoEffect) {
		state, code = "UNKNOWN_OUTCOME", "INTERACTION_OUTCOME_UNKNOWN"
	} else if attempt.eligible && attempt.attempt < attempt.maxAttempts && (code == "INTERACTION_RATE_LIMITED" || code == "INTERACTION_UNAVAILABLE") {
		retry = true
	}
	backoff := min(max(payload.RetryAfterSeconds, int32(15*attempt.attempt)), 120)
	tag, err := tx.Exec(ctx, mattermostNotificationComplete, pgx.StrictNamedArgs{
		"id": attempt.id, "state": state, "safe_error_code": code, "team_id": receipt.TeamID,
		"channel_id": receipt.ChannelID, "post_id": receipt.PostID, "retry": retry, "retry_seconds": backoff})
	if err != nil || tag.RowsAffected() != 1 {
		return commandOutcome{}, errs.ErrUnavailable
	}
	if payload.Success && attempt.eligible && attempt.snapshot.EventType == "TEST" {
		if _, err := tx.Exec(ctx, mattermostSubscriptionVerified, attempt.subscriptionID, attempt.version, receipt.BotUserID, receipt.TeamID, receipt.ChannelID); err != nil {
			return commandOutcome{}, errs.ErrUnavailable
		}
	}
	return commandOutcome{result: command.Result{Runtime: map[string]any{"deliveryRef": payload.DeliveryRef, "state": state, "coreRunAffected": false}},
		resourceKind: "INTERACTION_DELIVERY", resourceRef: payload.DeliveryRef, projectRef: attempt.snapshot.ProjectRef, summary: "Mattermost notification delivery recorded"}, nil
}
