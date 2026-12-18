package platform

import (
	"context"
	_ "embed"
	"errors"
	"slices"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/jackc/pgx/v5"
)

// workMessageRecoveryCandidates lists checkpointed idle sessions with work that never reached a lease.
// workMessageRecoveryCandidates выбирает свободные сессии с контрольной точкой и ещё не выданным сообщением.
//
//go:embed sql/work_message_recovery_candidates.sql
var workMessageRecoveryCandidates string

// workMessageIdleCancelCandidates finds issued cancellations with no running or scheduled
// execution. A paused session with a confirmed checkpoint remains eligible for explicit resume.
// workMessageIdleCancelCandidates выбирает выданные отмены без работающего или назначенного
// исполнения. Сессия на паузе с подтверждённой контрольной точкой сохраняет явное возобновление.
//
//go:embed sql/work_message_idle_cancel_candidates.sql
var workMessageIdleCancelCandidates string

// workMessageIdleCancelSettle records an unknown outcome and advances the message version atomically.
// workMessageIdleCancelSettle атомарно записывает неизвестный исход и повышает версию сообщения.
//
//go:embed sql/work_message_idle_cancel_settle.sql
var workMessageIdleCancelSettle string

// workMessageUnissuedPumpFailureCandidates proves a failed preparation without a native writer on the exact continuation.
// workMessageUnissuedPumpFailureCandidates подтверждает отказ подготовки без записывающего процесса в точном продолжении.
//
//go:embed sql/work_message_unissued_pump_failure_candidates.sql
var workMessageUnissuedPumpFailureCandidates string

// workMessageUnissuedPumpFailureSettle records the recipient failure without changing the address or payload identity.
// workMessageUnissuedPumpFailureSettle фиксирует отказ адресата, сохраняя адресацию и идентификаторы сообщения.
//
//go:embed sql/work_message_unissued_pump_failure_settle.sql
var workMessageUnissuedPumpFailureSettle string

// workMessageIdleCancelGraceSeconds gives runtime polling and in-flight receipts time before an idle
// cancellation loses the chance to settle through its normal owner path.
// workMessageIdleCancelGraceSeconds оставляет исполнителю время на опрос и приём ожидаемой квитанции
// до завершения бездействующей отмены по таймауту.
const workMessageIdleCancelGraceSeconds = 120

// workMessageRecoveryOrigin locks and rechecks the exact stored original author and message.
// workMessageRecoveryOrigin блокирует и повторно проверяет сохранённые сообщение и автора.
//
//go:embed sql/work_message_recovery_origin.sql
var workMessageRecoveryOrigin string

// workMessageRecoveryReceipt records a single reopen or a closed per-recipient refusal.
// workMessageRecoveryReceipt сохраняет одну попытку продолжения либо отказ для точного адресата.
//
//go:embed sql/work_message_recovery_receipt.sql
var workMessageRecoveryReceipt string

// workMessageRecoveryCandidate carries an internal session selector produced by the owner query.
// workMessageRecoveryCandidate содержит внутренний локатор сессии из запроса владельца.
type workMessageRecoveryCandidate struct {
	deliveryRef, sessionID string
}

// recoverIdleWorkMessages performs bounded owner reconciliation. Unissued messages need the
// author's fresh authority before scheduling. Stranded cancels only record an unknown outcome.
// recoverIdleWorkMessages выполняет ограниченную сверку. Для продолжения невыданных сообщений
// нужны актуальные права автора. У выданной отмены без исполнителя фиксируется неопределённый исход.
func (repository *Repository) recoverIdleWorkMessages(ctx context.Context, tx pgx.Tx, current scope, limit int32) error {
	halted, err := lockMaintenanceAdmission(ctx, tx)
	if halted || err != nil {
		return err
	}
	limit = min(limit, 4)
	if err := settleIdleWorkMessageCancels(ctx, tx, current, limit); err != nil {
		return err
	}
	if err := settleUnissuedWorkMessagePumpFailures(ctx, tx, current, limit); err != nil {
		return err
	}
	candidates, err := listWorkMessageRecoveryCandidates(ctx, tx, workMessageRecoveryCandidates, pgx.StrictNamedArgs{
		"organization_id": current.organizationID, "native_version": runtimecontract.OpenCodeVersion, "limit": limit,
	})
	if err != nil {
		return err
	}
	for _, candidate := range candidates {
		ok, err := workMessageRuntimeClaimAllowed(ctx, tx, candidate.sessionID)
		if err != nil {
			return err
		}
		if ok {
			if err := repository.recoverIdleWorkMessage(ctx, tx, current, candidate); err != nil {
				return err
			}
		}
	}
	return nil
}

// settleUnissuedWorkMessagePumpFailures closes only deliveries that never gained execution authority.
// It rereads after taking the dispatch lock. A paused or already rescheduled session retains its work.
// settleUnissuedWorkMessagePumpFailures закрывает только доставки без выданного допуска исполнения.
// После блокировки выдачи выполняется повторное чтение. Пауза или новый ход сохраняют ожидающую доставку.
func settleUnissuedWorkMessagePumpFailures(ctx context.Context, tx pgx.Tx, current scope, limit int32) error {
	args := pgx.StrictNamedArgs{"organization_id": current.organizationID, "delivery_ref": "", "limit": limit}
	candidates, err := listWorkMessageRecoveryCandidates(ctx, tx, workMessageUnissuedPumpFailureCandidates, args)
	if err != nil {
		return err
	}
	args["limit"] = int32(1)
	for _, candidate := range candidates {
		allowed, err := workMessageRuntimeClaimAllowed(ctx, tx, candidate.sessionID)
		if err != nil {
			return err
		}
		if !allowed {
			continue
		}
		args["delivery_ref"] = candidate.deliveryRef
		confirmed, err := listWorkMessageRecoveryCandidates(ctx, tx, workMessageUnissuedPumpFailureCandidates, args)
		if err != nil {
			return err
		}
		if len(confirmed) == 0 {
			continue
		}
		if _, err := tx.Exec(ctx, workMessageUnissuedPumpFailureSettle, pgx.StrictNamedArgs{
			"organization_id": current.organizationID, "session_id": candidate.sessionID, "delivery_ref": candidate.deliveryRef,
		}); err != nil {
			return errs.ErrUnavailable
		}
	}
	return nil
}

// settleIdleWorkMessageCancels uses the same session locks as admission and dispatch. A fresh
// read under that lock gives a concurrently assigned writer priority. The final compare-and-set
// skips any message currently being changed by a cancellation or an acknowledged receipt.
// settleIdleWorkMessageCancels использует ту же блокировку сессии, что приём и выдача работы.
// Повторное чтение под ней даёт приоритет только что назначенному исполнителю. Итоговое обновление
// пропускает сообщение, которое меняется командой отмены или записью квитанции.
func settleIdleWorkMessageCancels(ctx context.Context, tx pgx.Tx, current scope, limit int32) error {
	args := pgx.StrictNamedArgs{
		"organization_id": current.organizationID, "native_version": runtimecontract.OpenCodeVersion,
		"limit": limit, "delivery_ref": "", "grace_seconds": workMessageIdleCancelGraceSeconds,
	}
	candidates, err := listWorkMessageRecoveryCandidates(ctx, tx, workMessageIdleCancelCandidates, args)
	if err != nil {
		return err
	}
	args["limit"] = int32(1)
	for _, candidate := range candidates {
		var locked bool
		if err := tx.QueryRow(ctx, workMessageTryLockSession, candidate.sessionID).Scan(&locked); err != nil {
			return errs.ErrUnavailable
		}
		if !locked {
			continue
		}
		args["delivery_ref"] = candidate.deliveryRef
		confirmed, err := listWorkMessageRecoveryCandidates(ctx, tx, workMessageIdleCancelCandidates, args)
		if err != nil {
			return err
		}
		if len(confirmed) == 0 {
			continue
		}
		if _, err := tx.Exec(ctx, workMessageIdleCancelSettle, pgx.StrictNamedArgs{
			"organization_id": current.organizationID, "session_id": candidate.sessionID,
			"delivery_ref": candidate.deliveryRef, "grace_seconds": workMessageIdleCancelGraceSeconds,
		}); err != nil {
			return errs.ErrUnavailable
		}
	}
	return nil
}

// listWorkMessageRecoveryCandidates materializes a bounded owner query before borrowing the
// transaction again for synchronization and per-candidate reconciliation.
// listWorkMessageRecoveryCandidates дочитывает ограниченную выборку до блокировок и сверки
// отдельных кандидатов в той же транзакции.
func listWorkMessageRecoveryCandidates(ctx context.Context, tx pgx.Tx, statement string, args pgx.StrictNamedArgs) ([]workMessageRecoveryCandidate, error) {
	rows, err := tx.Query(ctx, statement, args)
	if err != nil {
		return nil, errs.ErrUnavailable
	}
	defer rows.Close()
	var candidates []workMessageRecoveryCandidate
	for rows.Next() {
		var candidate workMessageRecoveryCandidate
		if rows.Scan(&candidate.deliveryRef, &candidate.sessionID) != nil {
			return nil, errs.ErrUnavailable
		}
		candidates = append(candidates, candidate)
	}
	if rows.Err() != nil {
		return nil, errs.ErrUnavailable
	}
	return candidates, nil
}

// recoverIdleWorkMessage resolves the original author and checks the exact recipient within
// its logical work. It records a bounded reopen in the same transaction as the technical Run.
// recoverIdleWorkMessage разрешает исходного автора и проверяет точного адресата внутри работы.
// Продолжение и его запись фиксируются вместе.
func (repository *Repository) recoverIdleWorkMessage(ctx context.Context, tx pgx.Tx, current scope, candidate workMessageRecoveryCandidate) error {
	var messageID, workRef, mode, actorRef, sessionRef string
	var set workMessageAttachmentSet
	err := tx.QueryRow(ctx, workMessageRecoveryOrigin, pgx.StrictNamedArgs{
		"organization_id": current.organizationID, "session_id": candidate.sessionID, "delivery_ref": candidate.deliveryRef,
	}).Scan(&messageID, &workRef, &mode, &actorRef, &set.actorID, &sessionRef, &set.id, &set.projectID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return errs.ErrUnavailable
	}
	author := scope{authorityProjectID: set.projectID, correlationRef: current.correlationRef}
	err = tx.QueryRow(ctx, queryRepositoryResolvescopeSelectMembershipsOrganizationIdSubjectIdActive, actorRef, current.organizationRef).
		Scan(&author.organizationID, &author.organizationRef, &author.actorID, &author.actorRef, &author.actorName, &author.role)
	if errors.Is(err, pgx.ErrNoRows) {
		return recordWorkMessageReopen(ctx, tx, candidate, messageID, "", "ACCESS_REVOKED")
	}
	if err != nil || author.organizationID != current.organizationID || author.actorID != set.actorID {
		return errs.ErrUnavailable
	}
	work, err := readMessageWork(ctx, tx, author, workRef)
	if errors.Is(err, errs.ErrNotFound) {
		return recordWorkMessageReopen(ctx, tx, candidate, messageID, "", "ACCESS_REVOKED")
	}
	if err != nil {
		return err
	}
	index := slices.IndexFunc(work.Sessions, func(session entity.LogicalWorkSession) bool { return session.SessionRef == sessionRef })
	if index < 0 {
		return recordWorkMessageReopen(ctx, tx, candidate, messageID, "", "ACCESS_REVOKED")
	}
	recipient, err := repository.admitWorkMessageTarget(ctx, tx, author, work, work.Sessions[index], mode, false)
	if err != nil {
		return err
	}
	if recipient.reason == errs.WorkspaceSnapshotFailedReason {
		return nil
	}
	if recipient.state == "FAILED" {
		return recordWorkMessageReopen(ctx, tx, candidate, messageID, "", recipient.reason)
	}
	if !recipient.needsPump {
		return nil
	}
	if set.id != "" {
		agentID, reason, err := repository.resolveWorkMessageAttachmentRecipient(ctx, tx, author, set.projectID, recipient)
		if err != nil {
			return err
		}
		if reason == "" {
			_, reason, err = repository.loadWorkMessageAttachmentPins(ctx, tx, author.organizationID, agentID, set)
			if err != nil {
				return err
			}
		}
		if reason != "" {
			return recordWorkMessageReopen(ctx, tx, candidate, messageID, "", reason)
		}
	}
	recipients := []workMessageAdmission{recipient}
	if err := repository.startWorkMessageContinuations(ctx, tx, author, recipients); err != nil {
		return err
	}
	if recipients[0].reason == errs.WorkspaceSnapshotFailedReason {
		return nil
	}
	return recordWorkMessageReopen(ctx, tx, candidate, messageID, recipients[0].recoveryRunRef, recipients[0].reason)
}

// recordWorkMessageReopen compare-and-sets the chosen ledger row and advances public version only
// when admission produced a visible refusal.
// recordWorkMessageReopen фиксирует выбранную строку и увеличивает публичную версию при видимом отказе.
func recordWorkMessageReopen(ctx context.Context, tx pgx.Tx, candidate workMessageRecoveryCandidate, messageID, runRef, reason string) error {
	tag, err := tx.Exec(ctx, workMessageRecoveryReceipt, pgx.StrictNamedArgs{
		"delivery_ref": candidate.deliveryRef, "message_id": messageID, "run_ref": runRef, "reason": reason,
	})
	if err != nil || tag.RowsAffected() != 1 {
		return errs.ErrUnavailable
	}
	if reason != "" {
		if _, err := tx.Exec(ctx, workMessageAdvanceVersion, pgx.StrictNamedArgs{"message_id": messageID}); err != nil {
			return errs.ErrUnavailable
		}
	}
	return nil
}
