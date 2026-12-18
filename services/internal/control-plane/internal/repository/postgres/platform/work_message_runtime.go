package platform

import (
	"context"
	"errors"
	"time"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/jackc/pgx/v5"
)

// ClaimSessionDelivery serves one recipient for the live, exact session lease. Repeated polls
// after native admission request readback under the same claim token.
// ClaimSessionDelivery выдаёт одного адресата точной активной аренде сессии. После
// нативного принятия повтор запрашивает сверку с тем же claim token.
func (repository *Repository) ClaimSessionDelivery(ctx context.Context, principal value.Principal, input command.LeaseInput) (*runtimecontract.SessionDeliveryIntent, error) {
	if principal.CallerWorkload != "runtime-controller" || principal.Permission != "platform.runtime.session-deliveries.claim" {
		return nil, errs.ErrForbidden
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	current, tx, err := repository.beginScopedTransaction(ctx, principal, pgx.TxOptions{})
	if err != nil {
		return nil, err
	}
	defer rollbackWorkMessageTx(ctx, tx)
	lease, err := repository.resolveDeliveryLease(ctx, tx, current, input)
	if err != nil {
		return nil, err
	}
	token, err := newRef("dlc")
	if err != nil {
		return nil, errs.ErrUnavailable
	}
	intent := &runtimecontract.SessionDeliveryIntent{Revision: 1}
	var messageID string
	var maySend, stateChanged, hadClaim, hasCancelWriter, custodyAmbiguous bool
	var attachments workMessageAttachmentSet
	err = tx.QueryRow(ctx, workMessageClaimRecipient, pgx.StrictNamedArgs{
		"organization_id": current.organizationID, "session_id": lease.sessionID, "lease_id": lease.leaseID, "run_id": lease.runID,
		"generation": input.Generation, "claim_token": token,
	}).Scan(&intent.Ref, &intent.SessionRef, &intent.NativeID, &intent.Mode, &intent.NativeMode, &intent.Text,
		&intent.ClaimToken, &intent.ReadbackOnly, &messageID, &maySend, &stateChanged,
		&attachments.id, &attachments.actorID, &attachments.projectID, &hadClaim, &hasCancelWriter, &custodyAmbiguous)
	if errors.Is(err, pgx.ErrNoRows) {
		if err := tx.Commit(ctx); err != nil {
			return nil, errs.ErrUnavailable
		}
		return nil, nil
	}
	if err != nil || intent.SessionRef != lease.sessionRef || maySend && intent.ClaimToken == "" {
		return nil, errs.ErrUnavailable
	}
	if maySend && attachments.id != "" {
		files, reason, err := repository.claimWorkMessageAttachments(ctx, tx, current, lease, attachments)
		if err != nil {
			return nil, err
		}
		if reason != "" {
			tag, err := tx.Exec(ctx, workMessageAttachmentDeny, pgx.StrictNamedArgs{
				"delivery_ref": intent.Ref, "message_id": messageID, "reason": reason, "had_claim": hadClaim,
			})
			if err != nil {
				return nil, errs.ErrUnavailable
			}
			stateChanged = stateChanged || tag.RowsAffected() == 1
			if hadClaim && hasCancelWriter {
				intent.Mode, intent.Text, intent.ReadbackOnly = "CANCEL_PENDING", "", custodyAmbiguous
			} else {
				intent.ClaimToken = ""
			}
		} else {
			intent.Attachments = files
		}
	}
	if stateChanged {
		if _, err := tx.Exec(ctx, workMessageAdvanceVersion, pgx.StrictNamedArgs{"message_id": messageID}); err != nil {
			return nil, errs.ErrUnavailable
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, errs.ErrUnavailable
	}
	if intent.ClaimToken == "" {
		return nil, nil
	}
	return intent, nil
}

// claimWorkMessageAttachments rechecks sender and actual node capability before reading exact
// bytes. It records an audited handoff only under a lease still active after storage I/O.
// claimWorkMessageAttachments повторно проверяет автора и точный узел до чтения байтов.
// После чтения фиксирует аудит выдачи только при действующей аренде.
func (repository *Repository) claimWorkMessageAttachments(ctx context.Context, tx pgx.Tx, current scope, lease deliveryLease, set workMessageAttachmentSet) ([]runtimecontract.SessionDeliveryAttachment, string, error) {
	agentID, reason, err := resolveWorkMessageAttachmentAgent(ctx, tx, current.organizationID, set.projectID, lease.sessionID, "", lease.leaseID)
	if reason != "" || err != nil {
		return nil, reason, err
	}
	files, reason, err := repository.loadWorkMessageAttachmentPins(ctx, tx, current.organizationID, agentID, set)
	if reason != "" || err != nil {
		return nil, reason, err
	}
	attachments, reason, err := repository.materializeWorkMessageAttachments(ctx, files)
	if reason != "" || err != nil {
		return nil, reason, err
	}
	currentAgentID, reason, err := resolveWorkMessageAttachmentAgent(ctx, tx, current.organizationID, set.projectID, lease.sessionID, "", lease.leaseID)
	if reason != "" || err != nil {
		return nil, reason, err
	}
	if currentAgentID != agentID {
		return nil, workMessageAttachmentSessionUnavailable, nil
	}
	set.count = int64(len(files))
	_, reason, err = repository.loadWorkMessageAttachmentPins(ctx, tx, current.organizationID, agentID, set)
	if reason != "" || err != nil {
		return nil, reason, err
	}
	for _, file := range attachments {
		auditRef, err := newRef("aud")
		if err != nil {
			return nil, "", errs.ErrUnavailable
		}
		tag, err := tx.Exec(ctx, workMessageAttachmentAudit, pgx.StrictNamedArgs{
			"audit_ref": auditRef, "actor_id": set.actorID, "artifact_ref": file.Ref,
			"organization_id": current.organizationID, "lease_id": lease.leaseID, "correlation": current.correlationRef,
		})
		if err != nil || tag.RowsAffected() != 1 {
			return nil, "", errs.ErrUnavailable
		}
	}
	return attachments, "", nil
}

// RecordSessionDelivery compares the exact owner claim and preserves the observed per-recipient
// state. A cancellation racing admission remains pending until evidence resolves it.
// RecordSessionDelivery сверяет точный claim и сохраняет наблюдение по адресату. Отмена
// при одновременном принятии ждёт подтверждения.
func (repository *Repository) RecordSessionDelivery(ctx context.Context, principal value.Principal, input command.LeaseInput, receipt runtimecontract.SessionDeliveryReceipt) error {
	if principal.CallerWorkload != "runtime-controller" || principal.Permission != "platform.runtime.session-deliveries.record" {
		return errs.ErrForbidden
	}
	if !validChatPinRef(receipt.Ref) || !validChatPinRef(receipt.NativeID) || !validChatPinRef(receipt.ClaimToken) {
		return errs.ErrInvalid
	}
	current, tx, err := repository.beginScopedTransaction(ctx, principal, pgx.TxOptions{})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	lease, err := repository.resolveDeliveryLease(ctx, tx, current, input)
	if err != nil {
		return err
	}
	var messageID, mode, previous string
	err = tx.QueryRow(ctx, workMessageReceiptLock, pgx.StrictNamedArgs{
		"organization_id": current.organizationID, "session_id": lease.sessionID, "lease_id": lease.leaseID,
		"generation": input.Generation, "delivery_ref": receipt.Ref, "native_id": receipt.NativeID, "claim_token": receipt.ClaimToken,
	}).Scan(&messageID, &mode, &previous)
	if errors.Is(err, pgx.ErrNoRows) {
		return errs.ErrNotFound
	}
	if err != nil {
		return errs.ErrUnavailable
	}
	next, reason, err := nextWorkMessageDeliveryState(mode, previous, receipt.State)
	if err != nil {
		return err
	}
	if next == "FAILED" {
		switch receipt.Reason {
		case "ATTACHMENT_UNAVAILABLE":
			reason = workMessageAttachmentSessionUnavailable
		case workMessageAttachmentAccessDenied:
			reason = workMessageAttachmentAccessDenied
		}
	}
	if previous == "CANCEL_PENDING" && next == "FAILED" && receipt.Reason == runtimecontract.SessionDeliveryCancelOutcomeUnknown {
		reason = runtimecontract.SessionDeliveryCancelOutcomeUnknown
	}
	if previous != next {
		tag, err := tx.Exec(ctx, workMessageReceiptApply, pgx.StrictNamedArgs{
			"message_id": messageID, "delivery_ref": receipt.Ref, "previous_state": previous,
			"state": next, "reason": reason,
		})
		if err != nil {
			return errs.ErrUnavailable
		}
		if tag.RowsAffected() != 1 {
			return errs.ErrConflict
		}
		if _, err := tx.Exec(ctx, workMessageAdvanceVersion, pgx.StrictNamedArgs{"message_id": messageID}); err != nil {
			return errs.ErrUnavailable
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return errs.ErrUnavailable
	}
	return nil
}

// deliveryLease is the private identity of the worker lease and its server-resolved session.
// deliveryLease содержит закрытую идентичность аренды и сессии, разрешённой владельцем.
type deliveryLease struct {
	leaseID, runID, sessionID, sessionRef string
}

// resolveDeliveryLease locks and checks the owner lease and the current deadline before deriving
// its session from the node and turn. Request selectors cannot choose another session.
// resolveDeliveryLease блокирует точную аренду, проверяет срок и разрешает сессию из
// узла и хода. Поля запроса не могут выбрать другую сессию.
func (repository *Repository) resolveDeliveryLease(ctx context.Context, tx pgx.Tx, current scope, input command.LeaseInput) (deliveryLease, error) {
	var resolved deliveryLease
	lease, err := repository.lease(ctx, tx, current, input, true)
	if err != nil {
		return resolved, err
	}
	_, expired, err := readRuntimeExecutionDeadline(ctx, tx, current.organizationID, stringMap(lease, "runID"))
	if err != nil {
		return resolved, err
	}
	if expired {
		return resolved, errs.ErrForbidden
	}
	resolved.leaseID = stringMap(lease, "leaseID")
	resolved.runID = stringMap(lease, "runID")
	err = tx.QueryRow(ctx, workMessageLeaseSession, pgx.StrictNamedArgs{
		"organization_id": current.organizationID, "lease_id": resolved.leaseID,
	}).Scan(&resolved.sessionID, &resolved.sessionRef)
	if errors.Is(err, pgx.ErrNoRows) {
		return deliveryLease{}, errs.ErrForbidden
	}
	if err != nil {
		return deliveryLease{}, errs.ErrUnavailable
	}
	return resolved, nil
}

// nextWorkMessageDeliveryState admits only native observations consistent with message mode and
// the current phase. Terminal outcomes are immutable except for exact duplicate receipts.
// nextWorkMessageDeliveryState допускает только согласованные с режимом и состоянием
// наблюдения. Итоговое состояние допускает лишь точный повтор.
func nextWorkMessageDeliveryState(mode, previous, observation string) (string, string, error) {
	if previous == "DELIVERED" || previous == "FAILED" || previous == "CANCELLED" || previous == "STOPPED" {
		if previous == observation {
			return previous, "", nil
		}
		return "", "", errs.ErrConflict
	}
	switch observation {
	case "ADMITTED":
		if mode == "STOP" {
			return "", "", errs.ErrInvalid
		}
		if previous == "CANCEL_PENDING" {
			return previous, "", nil
		}
		if mode == "QUEUE" {
			return "WAIT_TASK", "", nil
		}
		return "WAIT_STEP", "", nil
	case "DELIVERED":
		if mode != "STOP" {
			return observation, "", nil
		}
	case "STOPPED":
		if mode == "STOP" {
			return observation, "", nil
		}
	case "CANCELLED":
		if previous == "CANCEL_PENDING" && mode != "STOP" {
			return observation, "", nil
		}
	case "FAILED":
		return observation, "DELIVERY_UNAVAILABLE", nil
	}
	return "", "", errs.ErrInvalid
}
