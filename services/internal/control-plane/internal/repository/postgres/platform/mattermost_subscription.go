package platform

import (
	"context"
	_ "embed"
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

const (
	// readMattermostSubscriptionOperation restricts the actor projection to its signed query route.
	// readMattermostSubscriptionOperation ограничивает проекцию подписанной операцией чтения.
	readMattermostSubscriptionOperation = "platform.query.mattermost-subscription.get"
	// configureMattermostSubscriptionOperation restricts consent and test mutations to the signed project route.
	// configureMattermostSubscriptionOperation ограничивает изменения и проверки подписанной командой проекта.
	configureMattermostSubscriptionOperation = "platform.command.mattermost-subscription.configure"
)

var (
	// mattermostSubscriptionRead selects one audience with a derived check state.
	// mattermostSubscriptionRead читает одну аудиторию с вычисленным состоянием проверки.
	//go:embed sql/mattermost_subscription_read.sql
	mattermostSubscriptionRead string

	// mattermostSubscriptionConnection resolves current connection and external identity pins.
	// mattermostSubscriptionConnection разрешает актуальные привязки подключения и внешнего пользователя.
	//go:embed sql/mattermost_subscription_connection.sql
	mattermostSubscriptionConnection string

	// mattermostSubscriptionSave creates or changes only the exact consent revision.
	// mattermostSubscriptionSave создаёт или меняет только точную редакцию согласия.
	//go:embed sql/mattermost_subscription_save.sql
	mattermostSubscriptionSave string

	// mattermostSubscriptionDisable revokes scope under OCC.
	// mattermostSubscriptionDisable отзывает область с проверкой версии.
	//go:embed sql/mattermost_subscription_disable.sql
	mattermostSubscriptionDisable string

	// mattermostSubscriptionCancelQueue closes prior queued attempts without trusting their outcome.
	// mattermostSubscriptionCancelQueue закрывает прежние попытки, отмечая неопределённые эффекты.
	//go:embed sql/mattermost_subscription_cancel_queue.sql
	mattermostSubscriptionCancelQueue string

	// mattermostNotificationEnqueue records one immutable source in the interaction delivery ledger.
	// mattermostNotificationEnqueue сохраняет неизменяемый источник в журнале доставки.
	//go:embed sql/mattermost_notification_enqueue.sql
	mattermostNotificationEnqueue string
)

// mattermostSubscriptionRow keeps provider coordinates out of the public consent projection.
// mattermostSubscriptionRow хранит координаты поставщика вне публичной проекции согласия.
type mattermostSubscriptionRow struct {
	view                                                                                  entity.MattermostSubscription
	id, recipientID, scopeDigest, botID, teamID, channelID, linkedTeamID, linkedChannelID string
}

// mattermostSubscriptionArgs binds the current tenant, project and server-selected subject.
// mattermostSubscriptionArgs связывает tenant, проект и назначенный сервером субъект.
func mattermostSubscriptionArgs(current scope, projectID, subjectID string) pgx.StrictNamedArgs {
	return pgx.StrictNamedArgs{"organization_id": current.organizationID, "project_id": projectID, "subject_id": subjectID}
}

// readMattermostSubscription returns only the exact audience resolved by the caller.
// readMattermostSubscription возвращает только точную аудиторию, разрешённую вызывающим методом.
func readMattermostSubscription(ctx context.Context, tx pgx.Tx, current scope, projectID, projectRef, subjectID string) (mattermostSubscriptionRow, error) {
	row := mattermostSubscriptionRow{view: entity.MattermostSubscription{ProjectRef: projectRef, Personal: subjectID != ""}}
	err := tx.QueryRow(ctx, mattermostSubscriptionRead, mattermostSubscriptionArgs(current, projectID, subjectID)).Scan(
		&row.id, &row.view.Ref, &row.view.ConnectionRef, &row.view.Version, &row.view.EventTypes, &row.view.Enabled, &row.view.UpdatedAt,
		&row.recipientID, &row.scopeDigest, &row.botID, &row.teamID, &row.channelID, &row.linkedTeamID, &row.linkedChannelID, &row.view.State)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return row, nil
	case err != nil:
		return mattermostSubscriptionRow{}, errs.ErrUnavailable
	default:
		return row, nil
	}
}

// GetMattermostSubscription projects authorized consent without revealing external coordinates.
// GetMattermostSubscription показывает разрешённую подписку без внешних координат.
func (repository *Repository) GetMattermostSubscription(ctx context.Context, principal value.Principal, projectRef string, personal bool) (*entity.MattermostSubscription, bool, error) {
	if principal.CallerWorkload != "control-api-gateway" || principal.Permission != readMattermostSubscriptionOperation {
		return nil, false, errs.ErrForbidden
	}
	current, tx, err := repository.beginScopedTransaction(ctx, principal, pgx.TxOptions{IsoLevel: pgx.RepeatableRead})
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	projectID, err := telegramProjectOwnerTx(ctx, tx, current, projectRef, "project.view")
	if err != nil {
		return nil, false, err
	}
	_, subjectID, manageErr := telegramSubscriptionOwnerTx(ctx, tx, current, projectRef, personal)
	if personal && manageErr != nil {
		return nil, false, manageErr
	}
	row, err := readMattermostSubscription(ctx, tx, current, projectID, projectRef, subjectID)
	if err != nil {
		return nil, false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, false, errs.ErrUnavailable
	}
	if row.id == "" {
		return nil, manageErr == nil, nil
	}
	return &row.view, manageErr == nil, nil
}

// ConfigureMattermostSubscription uses the existing owner command receipt and audit transaction.
// ConfigureMattermostSubscription использует действующую транзакцию авторитетной квитанции и аудита.
func (repository *Repository) ConfigureMattermostSubscription(ctx context.Context, principal value.Principal, mutation value.Mutation, payload port.MattermostSubscriptionConfigure) (entity.MattermostSubscription, error) {
	mutation.Operation = configureMattermostSubscriptionOperation
	mutation.IntentDigest = interactionDigest(mutation.Operation, string(asJSON(struct {
		Input    port.MattermostSubscriptionConfigure
		Expected *int64
	}{Input: payload, Expected: mutation.ExpectedVersion})))
	if mutation.Validate() != nil {
		return entity.MattermostSubscription{}, errs.ErrInvalid
	}
	result, err := repository.Execute(ctx, command.Command{Principal: principal, Mutation: mutation, Kind: command.ConfigureMattermostSubscription, Payload: payload})
	if err != nil {
		return entity.MattermostSubscription{}, err
	}
	if result.MattermostSubscription == nil {
		return entity.MattermostSubscription{}, errs.ErrUnavailable
	}
	return *result.MattermostSubscription, nil
}

// authorizeMattermostSubscription rechecks the audience and exact connection before replay.
// authorizeMattermostSubscription повторно проверяет аудиторию и точное подключение до чтения квитанции.
func (repository *Repository) authorizeMattermostSubscription(ctx context.Context, tx pgx.Tx, current scope, input command.Command) error {
	payload, ok := input.Payload.(port.MattermostSubscriptionConfigure)
	if !ok || input.Principal.CallerWorkload != "control-api-gateway" || input.Principal.Permission != configureMattermostSubscriptionOperation {
		return errs.ErrForbidden
	}
	projectID, subjectID, err := telegramSubscriptionOwnerTx(ctx, tx, current, payload.ProjectRef, payload.Personal)
	if err != nil {
		return err
	}
	connectionRef := payload.ConnectionRef
	if payload.Action != "SAVE" {
		row, err := readMattermostSubscription(ctx, tx, current, projectID, payload.ProjectRef, subjectID)
		if err != nil {
			return err
		}
		if row.id == "" {
			return errs.ErrNotFound
		}
		if payload.Action == "DISABLE" {
			return nil
		}
		connectionRef = row.view.ConnectionRef
	}
	permission := "integration.manage"
	if payload.Personal {
		permission = "integration.view"
	}
	return repository.requireAccess(ctx, tx, current, permission,
		entity.AccessScope{Kind: "RESOURCE_INSTANCE", ResourceKind: "INTEGRATION", ResourceRef: connectionRef})
}

// configureMattermostSubscriptionTx applies one typed action and closes superseded delivery eligibility.
// configureMattermostSubscriptionTx выполняет одно типизированное действие и закрывает допуск заменённой подписки.
func (repository *Repository) configureMattermostSubscriptionTx(ctx context.Context, tx pgx.Tx, current scope, input command.Command) (commandOutcome, error) {
	payload := input.Payload.(port.MattermostSubscriptionConfigure)
	projectID, subjectID, err := telegramSubscriptionOwnerTx(ctx, tx, current, payload.ProjectRef, payload.Personal)
	if err != nil {
		return commandOutcome{}, err
	}
	lockScope := current.organizationID + ":" + projectID + ":" + subjectID
	if _, err := tx.Exec(ctx, mattermostSubscriptionLock, lockScope); err != nil {
		return commandOutcome{}, errs.ErrUnavailable
	}
	row, err := readMattermostSubscription(ctx, tx, current, projectID, payload.ProjectRef, subjectID)
	if err != nil {
		return commandOutcome{}, err
	}
	expected := input.Mutation.ExpectedVersion
	if (row.id == "" && expected != nil) || (row.id != "" && (expected == nil || *expected != row.view.Version)) {
		return commandOutcome{}, errs.ErrVersionMismatch
	}
	switch payload.Action {
	case "SAVE":
		id, err := saveMattermostSubscription(ctx, tx, current, row, payload, projectID, subjectID)
		if err != nil {
			return commandOutcome{}, err
		}
		if _, err := tx.Exec(ctx, mattermostSubscriptionCancelQueue, id); err != nil {
			return commandOutcome{}, errs.ErrUnavailable
		}
	case "TEST":
		if row.id == "" || !row.view.Enabled || row.view.State == "CHECKING" {
			return commandOutcome{}, errs.ErrConflict
		}
		if err := repository.enqueueMattermostNotification(ctx, tx, row, "", "", "", "TEST", "test:"+digestBytes([]byte(input.Mutation.IdempotencyKey))); err != nil {
			return commandOutcome{}, err
		}
	case "DISABLE":
		if row.id == "" {
			return commandOutcome{}, errs.ErrNotFound
		}
		if _, err := tx.Exec(ctx, mattermostSubscriptionDisable, row.id, row.view.Version); err != nil {
			return commandOutcome{}, errs.ErrUnavailable
		}
		if _, err := tx.Exec(ctx, mattermostSubscriptionCancelQueue, row.id); err != nil {
			return commandOutcome{}, errs.ErrUnavailable
		}
	default:
		return commandOutcome{}, errs.ErrInvalid
	}
	row, err = readMattermostSubscription(ctx, tx, current, projectID, payload.ProjectRef, subjectID)
	if err != nil {
		return commandOutcome{}, err
	}
	return commandOutcome{result: command.Result{MattermostSubscription: &row.view},
		resourceKind: "MATTERMOST_SUBSCRIPTION", resourceRef: row.view.Ref, projectID: projectID, projectRef: payload.ProjectRef, summary: "Mattermost notification subscription changed"}, nil
}

// mattermostSubscriptionLock serializes owner configuration actions for one exact project and audience.
// mattermostSubscriptionLock сериализует изменения владельца для точных проекта и аудитории.
//
//go:embed sql/mattermost_subscription_lock.sql
var mattermostSubscriptionLock string

// saveMattermostSubscription pins checked connection and user identity within the same owner transaction.
// saveMattermostSubscription закрепляет подключение и привязку пользователя в одной транзакции владельца.
func saveMattermostSubscription(ctx context.Context, tx pgx.Tx, current scope, prior mattermostSubscriptionRow, payload port.MattermostSubscriptionConfigure, projectID, subjectID string) (string, error) {
	var connectionID, credentialID, identityID string
	var connectionVersion, identityVersion int64
	err := tx.QueryRow(ctx, mattermostSubscriptionConnection, pgx.StrictNamedArgs{"organization_id": current.organizationID,
		"connection_ref": payload.ConnectionRef, "subject_id": subjectID, "recipient_user_id": payload.RecipientUserID}).
		Scan(&connectionID, &connectionVersion, &credentialID, &identityID, &identityVersion)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", errs.ErrConflict
	}
	if err != nil {
		return "", errs.ErrUnavailable
	}
	ref := prior.view.Ref
	if ref == "" {
		ref, err = newRef("mns")
		if err != nil {
			return "", errs.ErrUnavailable
		}
	}
	digest := digestBytes(asJSON([]any{ref, prior.view.Version + 1, projectID, subjectID, current.actorID, connectionID, connectionVersion, credentialID, identityID, identityVersion, payload.EventTypes}))
	var id string
	err = tx.QueryRow(ctx, mattermostSubscriptionSave, pgx.StrictNamedArgs{"ref": ref, "organization_id": current.organizationID,
		"project_id": projectID, "subject_id": subjectID, "actor_id": current.actorID, "connection_id": connectionID,
		"connection_version": connectionVersion, "credential_revision_id": credentialID, "identity_id": identityID,
		"identity_version": identityVersion, "recipient_user_id": payload.RecipientUserID, "events": payload.EventTypes,
		"scope_digest": digest, "expected_version": prior.view.Version}).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", errs.ErrVersionMismatch
	}
	if err != nil {
		return "", errs.ErrUnavailable
	}
	return id, nil
}

// enqueueMattermostNotification records one notification without an outbound request.
// enqueueMattermostNotification сохраняет одно уведомление без внешнего запроса.
func (repository *Repository) enqueueMattermostNotification(ctx context.Context, tx pgx.Tx, row mattermostSubscriptionRow, runID, runRef, gateRef, event, sourceKey string) error {
	ref, err := newRef("idl")
	if err != nil {
		return errs.ErrUnavailable
	}
	var now time.Time
	if err := tx.QueryRow(ctx, mattermostNotificationClock).Scan(&now); err != nil {
		return errs.ErrUnavailable
	}
	snapshot := integrationpackage.MattermostNotificationSnapshot{SubscriptionRef: row.view.Ref, SubscriptionVersion: row.view.Version,
		ScopeDigest: row.scopeDigest, EventType: event, ProjectRef: row.view.ProjectRef, RunRef: runRef, GateRef: gateRef,
		PublicOrigin: repository.interactionPublicOrigin, RecipientUserID: row.recipientID, BotUserID: row.botID, TeamID: row.teamID, ChannelID: row.channelID,
		BindingTeamID: row.linkedTeamID, BindingChannelID: row.linkedChannelID, ExpiresAt: now.UTC().Add(24 * time.Hour)}
	digest, err := integrationpackage.MattermostNotificationDigest(snapshot)
	if err != nil {
		return errs.ErrUnavailable
	}
	tag, err := tx.Exec(ctx, mattermostNotificationEnqueue, pgx.StrictNamedArgs{"ref": ref, "run_id": runID, "subscription_id": row.id,
		"version": row.view.Version, "source_key": sourceKey, "event": event, "snapshot": asJSON(snapshot), "input_digest": digest, "expires_at": snapshot.ExpiresAt})
	if err != nil {
		return errs.ErrUnavailable
	}
	if event == "TEST" && tag.RowsAffected() != 1 {
		return errs.ErrConflict
	}
	return nil
}

// mattermostNotificationClock reads the database clock anchoring one delivery's expiry.
// mattermostNotificationClock читает часы базы, определяющие срок доставки.
//
//go:embed sql/mattermost_notification_clock.sql
var mattermostNotificationClock string
