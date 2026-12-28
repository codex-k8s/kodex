package platform

import (
	"context"
	_ "embed"
	"errors"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/jackc/pgx/v5"
)

// workMessageLockSession serializes a user control decision with runtime claim for one session.
// workMessageLockSession сериализует действие пользователя и выдачу аренды для одной сессии.
//
//go:embed sql/work_message_lock_session.sql
var workMessageLockSession string

// workMessageTryLockSession lets the scheduler defer a contended session without locking a batch.
// workMessageTryLockSession позволяет планировщику отложить занятую сессию без простоя пакета.
//
//go:embed sql/work_message_try_lock_session.sql
var workMessageTryLockSession string

// workMessageSessionControl reads active turns, writer custody, checkpoint support and queue state.
// workMessageSessionControl читает ходы, владение записывающего процесса, контрольную точку и очередь.
//
//go:embed sql/work_message_session_control.sql
var workMessageSessionControl string

// workMessagePaused checks the persisted control-plane pause independently of a specific Run.
// workMessagePaused проверяет сохранённую паузу сессии независимо от физического запуска.
//
//go:embed sql/work_message_paused.sql
var workMessagePaused string

// workMessageMarkPump marks a newly created owner continuation before its first runtime claim.
// workMessageMarkPump отмечает новое продолжение владельца до первой выдачи аренды.
//
//go:embed sql/work_message_mark_pump.sql
var workMessageMarkPump string

// workMessageWorkflowCoordinator resolves a real, compatible manager session and its pinned version.
// workMessageWorkflowCoordinator разрешает реальную сессию координатора и её закреплённую версию.
//
//go:embed sql/work_message_workflow_coordinator.sql
var workMessageWorkflowCoordinator string

// workMessageResolveStops records quiescence for STOP requests whose old writer already left.
// workMessageResolveStops отмечает остановку для запросов, прежний исполнитель которых завершил работу.
//
//go:embed sql/work_message_resolve_stops.sql
var workMessageResolveStops string

// workMessageControlState describes whether the exact session may be paused, resumed or reopened.
// unconfirmedStop marks retained writer custody after its active lease ends.
// workMessageControlState описывает допустимость паузы, возобновления и нового хода точной сессии.
// unconfirmedStop обозначает сохранённое владение записью после завершения активной аренды.
type workMessageControlState struct {
	paused, hasTurn, hasWriter, unconfirmedStop, hasCheckpoint, hasPending, hasWorkflowExecution, workspaceSnapshotFailed bool
}

// readWorkMessageControlState reads current owner facts after the caller has resolved session scope.
// readWorkMessageControlState читает текущие данные после разрешения области сессии.
func readWorkMessageControlState(ctx context.Context, tx pgx.Tx, current scope, sessionID string) (workMessageControlState, error) {
	var state workMessageControlState
	err := tx.QueryRow(ctx, workMessageSessionControl, pgx.StrictNamedArgs{
		"organization_id": current.organizationID, "session_id": sessionID, "native_version": runtimecontract.OpenCodeVersion,
	}).Scan(&state.paused, &state.hasTurn, &state.hasWriter, &state.unconfirmedStop, &state.hasCheckpoint, &state.hasPending, &state.hasWorkflowExecution, &state.workspaceSnapshotFailed)
	if errors.Is(err, pgx.ErrNoRows) {
		return workMessageControlState{}, errs.ErrNotFound
	}
	if err != nil {
		return workMessageControlState{}, errs.ErrUnavailable
	}
	return state, nil
}

// selectWorkMessageControl keeps administrative actions separate from model input. A user resume
// can unblock an existing queued turn or schedule a delivery-only continuation from a checkpoint.
// selectWorkMessageControl обрабатывает действия без передачи текста модели. Возобновление снимает
// паузу существующего хода или создаёт продолжение доставки из контрольной точки.
func selectWorkMessageControl(recipient *workMessageAdmission, control workMessageControlState, mode string) {
	switch mode {
	case "STOP":
		if !control.hasWriter {
			recipient.state = "STOPPED"
		}
	case "RESUME":
		switch {
		case !control.paused:
			recipient.state, recipient.reason = "FAILED", "SESSION_NOT_PAUSED"
		case control.hasWriter:
			recipient.state, recipient.reason = "FAILED", "SESSION_STOP_PENDING"
		case control.workspaceSnapshotFailed:
			recipient.state, recipient.reason = "FAILED", errs.WorkspaceSnapshotFailedReason
		case control.hasTurn:
			recipient.state = "RESUMED"
		case !control.hasPending && control.hasCheckpoint && recipient.canReopen:
			// Unpause an idle conversation without replaying the interrupted task or starting a model request.
			// Снимаем паузу в свободной сессии без повтора прерванной задачи и запроса к модели.
			recipient.state = "RESUMED"
		case !control.hasPending:
			recipient.state, recipient.reason = "FAILED", "SESSION_NO_PENDING_DELIVERY"
		case !control.hasCheckpoint || !recipient.canReopen:
			recipient.state, recipient.reason = "FAILED", "SESSION_NOT_RESUMABLE"
		default:
			recipient.state, recipient.needsPump = "RESUMED", true
		}
	}
}

// startWorkMessagePump creates one ordinary authority-checked continuation with a private runtime
// directive. The runner obtains immutable message payloads only from the fenced delivery ledger.
// startWorkMessagePump создаёт продолжение с обычными проверками полномочий и закрытым признаком.
// Среда исполнения получает сообщения через журнал доставки по точной аренде.
func (repository *Repository) startWorkMessagePump(ctx context.Context, tx pgx.Tx, current scope, recipient workMessageAdmission) (string, error) {
	if !recipient.canReopen {
		return "", errs.ErrConflict
	}
	halted, err := lockMaintenanceAdmission(ctx, tx)
	if err != nil {
		return "", err
	}
	if halted {
		return "", errs.ErrConflict
	}
	var outcome commandOutcome
	if recipient.targetType == "WORKFLOW" {
		outcome, err = repository.startCoordinatorWorkMessagePump(ctx, tx, current, recipient)
	} else {
		outcome, err = repository.addSessionTurn(ctx, tx, current, command.Command{
			Kind: command.AddSessionTurn, Payload: command.SessionTurnInput{
				RunRef: recipient.runRef, SessionRef: recipient.sessionRef, Task: "i18n:WORK_MESSAGE_PUMP",
			},
		})
	}
	if err != nil {
		return "", err
	}
	if outcome.result.Run == nil || outcome.result.Run.SessionRef != recipient.sessionRef {
		return "", errs.ErrUnavailable
	}
	tag, err := tx.Exec(ctx, workMessageMarkPump, pgx.StrictNamedArgs{
		"organization_id": current.organizationID, "run_ref": outcome.result.Run.Ref, "session_id": recipient.sessionID,
	})
	if err != nil || tag.RowsAffected() != 1 {
		return "", errs.ErrUnavailable
	}
	return outcome.result.Run.Ref, nil
}

// workMessageCoordinator binds the confirmed manager to the exact continuation and exposes its
// current artifact opt-in before a new lease is issued.
// workMessageCoordinator связывает подтверждённого координатора с точным продолжением и его
// текущим допуском к файлам до выдачи новой аренды.
type workMessageCoordinator struct {
	launch                       command.LaunchRunInput
	agentRef, agentID, projectID string
	artifactCapability           bool
}

// resolveWorkMessageCoordinator checks the exact checkpoint and the actor's current coordinator
// launch permission. A changed publication, a synthetic root or an incompatible actor cannot reopen.
// resolveWorkMessageCoordinator сверяет контрольную точку и текущее право запускать координатора.
// Смена публикации, технический корень и смена инициатора закрывают продолжение.
func (repository *Repository) resolveWorkMessageCoordinator(ctx context.Context, tx pgx.Tx, current scope, recipient workMessageAdmission) (workMessageCoordinator, error) {
	var coordinator workMessageCoordinator
	payload := &coordinator.launch
	err := tx.QueryRow(ctx, workMessageWorkflowCoordinator, pgx.StrictNamedArgs{
		"organization_id": current.organizationID, "actor_id": current.actorID,
		"run_ref": recipient.runRef, "session_id": recipient.sessionID, "native_version": runtimecontract.OpenCodeVersion,
	}).Scan(&payload.ProjectRef, &payload.Target.Ref, &payload.ExpectedWorkflowRevisionRef,
		&coordinator.agentRef, &coordinator.agentID, &coordinator.projectID, &coordinator.artifactCapability)
	if errors.Is(err, pgx.ErrNoRows) {
		return workMessageCoordinator{}, errs.ErrNotFound
	}
	if err != nil {
		return workMessageCoordinator{}, errs.ErrUnavailable
	}
	agentLaunch := command.Command{Kind: command.LaunchRun, Payload: command.LaunchRunInput{
		ProjectRef: payload.ProjectRef, Target: entity.RunTarget{Type: "AGENT", Ref: coordinator.agentRef},
	}}
	if err := repository.authorizeCommand(ctx, tx, current, agentLaunch); err != nil {
		return workMessageCoordinator{}, err
	}
	payload.Target.Type = "WORKFLOW"
	payload.SessionRef = recipient.sessionRef
	payload.Title = "i18n:SESSION_CONTINUATION"
	payload.Task = "i18n:WORK_MESSAGE_PUMP"
	return coordinator, nil
}

// startCoordinatorWorkMessagePump materializes a single execution on the original manager session.
// It retains version custody and has no workflow stage, delegation or new business-input replay.
// startCoordinatorWorkMessagePump создаёт одно исполнение в прежней сессии координатора.
// Версия сохраняется без этапа процесса, делегирования и повторной обработки входных данных.
func (repository *Repository) startCoordinatorWorkMessagePump(ctx context.Context, tx pgx.Tx, current scope, recipient workMessageAdmission) (commandOutcome, error) {
	coordinator, err := repository.resolveWorkMessageCoordinator(ctx, tx, current, recipient)
	if err != nil {
		return commandOutcome{}, err
	}
	launch := command.Command{Kind: command.LaunchRun, Payload: coordinator.launch}
	if err := repository.authorizeCommand(ctx, tx, current, launch); err != nil {
		return commandOutcome{}, err
	}
	outcome, err := repository.launchRunWithAttachmentPolicy(ctx, tx, current, launch, false, runNotificationPolicy{}, true)
	if err != nil {
		return commandOutcome{}, err
	}
	if outcome.result.Run == nil {
		return commandOutcome{}, errs.ErrUnavailable
	}
	if err := repository.linkSessionContinuation(ctx, tx, current, outcome.projectID, recipient.runRef, recipient.sessionRef, outcome.result.Run.Ref); err != nil {
		return commandOutcome{}, err
	}
	return outcome, nil
}

// startWorkMessageContinuations materializes each admitted reopen before publishing the message.
// A business refusal affects that recipient. Infrastructure failure rolls back the entire send.
// startWorkMessageContinuations создаёт продолжения до публикации сообщения. Отказ по условиям
// относится к адресату. Сбой инфраструктуры откатывает всю отправку.
func (repository *Repository) startWorkMessageContinuations(ctx context.Context, tx pgx.Tx, current scope, recipients []workMessageAdmission) error {
	for index := range recipients {
		recipient := &recipients[index]
		if recipient.state == "FAILED" || !recipient.needsPump {
			continue
		}
		savepoint, err := tx.Begin(ctx)
		if err != nil {
			return errs.ErrUnavailable
		}
		runRef, err := repository.startWorkMessagePump(ctx, savepoint, current, *recipient)
		if err == nil {
			if savepoint.Commit(ctx) != nil {
				return errs.ErrUnavailable
			}
			recipient.recoveryRunRef = runRef
			continue
		}
		if savepoint.Rollback(ctx) != nil {
			return errs.ErrUnavailable
		}
		if !continuationIneligible(err) {
			return err
		}
		recipient.state, recipient.reason = "FAILED", "SESSION_NOT_RESUMABLE"
		if errors.Is(err, errs.ErrWorkspaceSnapshotFailed) {
			recipient.reason = errs.WorkspaceSnapshotFailedReason
		}
	}
	return nil
}

// workMessageRuntimeClaimAllowed serializes candidate dispatch with a user pause and refreshes the
// pause after taking the lock. A busy session is retried by the next scheduler pass.
// workMessageRuntimeClaimAllowed согласует выдачу с пользовательской паузой и перечитывает её
// после получения блокировки. Занятую сессию подберёт следующий цикл планировщика.
func workMessageRuntimeClaimAllowed(ctx context.Context, tx pgx.Tx, sessionID string) (bool, error) {
	var locked, paused bool
	if tx.QueryRow(ctx, workMessageTryLockSession, sessionID).Scan(&locked) != nil {
		return false, errs.ErrUnavailable
	}
	if !locked {
		return false, nil
	}
	if tx.QueryRow(ctx, workMessagePaused, sessionID).Scan(&paused) != nil {
		return false, errs.ErrUnavailable
	}
	return !paused, nil
}
