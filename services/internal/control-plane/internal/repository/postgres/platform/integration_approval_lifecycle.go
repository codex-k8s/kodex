package platform

import (
	"context"
	_ "embed"
	"errors"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/jackc/pgx/v5"
)

// queryStoppedUnstarted locks ordinary writes whose original executor has stopped without issuing an effect lease.
// queryStoppedUnstarted блокирует обычные записи после остановки исполнителя до выдачи аренды действия.
//
//go:embed sql/integration_invocation__stopped_unstarted.sql
var queryStoppedUnstarted string

// integrationNotStarted marks a confirmed refusal before the first external lease.
// integrationNotStarted обозначает подтверждённый отказ до первой внешней аренды.
const integrationNotStarted = "INTEGRATION_NOT_STARTED"

// unstartedInvocation retains only the locked identifiers needed for the continuation, event and audit.
// unstartedInvocation содержит только идентификаторы заблокированных записей для продолжения, события и аудита.
type unstartedInvocation struct{ id, ref, rootID, projectID, nodeRef, reason string }

// settleStoppedInvocationsTx rechecks the full claim predicate on each already locked unissued write.
// A busy worker, an exhausted batch or a transient error never proves loss of dispatch authority.
// settleStoppedInvocationsTx повторяет полную проверку допуска каждой заблокированной невыданной записи.
// Занятость работника, лимит выдачи и временная ошибка не доказывают утрату права на исполнение.
func (repository *Repository) settleStoppedInvocationsTx(ctx context.Context, tx pgx.Tx, current scope, workload, route string) error {
	rows, err := tx.Query(ctx, queryStoppedUnstarted, pgx.StrictNamedArgs{
		"organization_id": current.organizationID, "workload": workload, "route": route,
	})
	if err != nil {
		return serializableTransactionError(err, errs.ErrUnavailable)
	}
	stopped, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (unstartedInvocation, error) {
		item := unstartedInvocation{reason: integrationNotStarted}
		err := row.Scan(&item.id, &item.ref, &item.rootID, &item.projectID, &item.nodeRef)
		return item, err
	})
	if err != nil {
		return serializableTransactionError(err, errs.ErrUnavailable)
	}
	for _, item := range stopped {
		var candidate integrationInvocationCandidate
		err := scanIntegrationInvocationCandidate(tx.QueryRow(ctx, queryWorkersClaimintegrationinvocationsSelectIntegrationInvocationsOrganizationIdState,
			current.organizationID, 1, workload, route, false, item.ref, false, true, false), &candidate)
		if err == nil {
			definition, err := repository.integrationPackage(ctx, tx, current.organizationID, candidate.connectionRef, candidate.definitionKey, candidate.definitionVersion, candidate.definitionDigest)
			if err != nil {
				return err
			}
			actor := current
			actor.actorRef = candidate.initiatorRef
			_, err = repository.requireAccessUntil(ctx, tx, actor, assignedInvocationPermission(definition, candidate.capabilityKey, candidate.credentialPolicy),
				entity.AccessScope{Kind: "RESOURCE_INSTANCE", ResourceKind: "INTEGRATION", ResourceRef: candidate.connectionRef})
			if err == nil {
				continue
			}
			if !runtimeCandidateEligibilityFailure(err) || !(errors.Is(err, errs.ErrNotFound) || errors.Is(err, errs.ErrForbidden)) {
				return err
			}
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return serializableTransactionError(err, errs.ErrUnavailable)
		}
		tag, err := tx.Exec(ctx, queryWorkersCompleteintegrationinvocationUpdateIntegrationInvocationsStateResultSummarySafeErrorCode,
			item.id, "FAILED", "", item.reason, nil)
		if err != nil || tag.RowsAffected() != 1 {
			return errs.ErrUnavailable
		}
		if err := repository.recordUnstartedInvocationTx(ctx, tx, current, item, "platform.runtime.integrations.claim", item.projectID); err != nil {
			return err
		}
	}
	return nil
}

// queryIntegrationApprovalLockCallScope linearizes fresh owner call admission with explicit revoke; a reservation alone does not admit an external call.
// queryIntegrationApprovalLockCallScope упорядочивает свежий owner call admission и explicit revoke; одна reservation не допускает внешний вызов.
//
//go:embed sql/integration_approval__lock_call_scope.sql
var queryIntegrationApprovalLockCallScope string

// queryIntegrationApprovalExpireQueued selects a bounded set of known unstarted mutations or read calls; RUNNING and uncertain effects are never declared absent.
// queryIntegrationApprovalExpireQueued выбирает ограниченные known unstarted mutations либо read calls; RUNNING и uncertain effects не объявляются отсутствующими.
//
//go:embed sql/integration_approval__expire_queued.sql
var queryIntegrationApprovalExpireQueued string

// lockIntegrationApprovalCallTx takes the same durable scope row as revoke, while allowing only server-recorded read-only reconciliation after consent expiry.
// lockIntegrationApprovalCallTx блокирует ту же durable scope row, что revoke; после expiry допускается только server-recorded read-only reconciliation.
func lockIntegrationApprovalCallTx(ctx context.Context, tx pgx.Tx, organizationID, invocationID string) error {
	var id string
	err := tx.QueryRow(ctx, queryIntegrationApprovalLockCallScope, invocationID, organizationID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return errs.ErrForbidden
	}
	if err != nil {
		return serializableTransactionError(err, errs.ErrUnavailable)
	}
	return nil
}

// expireQueuedIntegrationApprovalsTx atomically settles bounded non-started work, schedules existing continuation, and emits the canonical owner event and audit; no provider request or fake effect receipt is created.
// expireQueuedIntegrationApprovalsTx атомарно завершает bounded non-started work, назначает existing continuation и пишет canonical owner event и audit; provider request либо fake effect receipt не создаются.
func (repository *Repository) expireQueuedIntegrationApprovalsTx(ctx context.Context, tx pgx.Tx, current scope, workload, route string, sshLane bool) error {
	rows, err := tx.Query(ctx, queryIntegrationApprovalExpireQueued, current.organizationID, workload, route, sshLane)
	if err != nil {
		return serializableTransactionError(err, errs.ErrUnavailable)
	}
	expired := []unstartedInvocation{}
	for rows.Next() {
		var item unstartedInvocation
		if err := rows.Scan(&item.id, &item.ref, &item.rootID, &item.projectID, &item.nodeRef, &item.reason); err != nil {
			rows.Close()
			return errs.ErrUnavailable
		}
		expired = append(expired, item)
	}
	rows.Close()
	if rows.Err() != nil {
		return errs.ErrUnavailable
	}
	for _, item := range expired {
		if err := repository.recordUnstartedInvocationTx(ctx, tx, current, item, "platform.integration-approvals.expire", nil); err != nil {
			return err
		}
	}
	return nil
}

// recordUnstartedInvocationTx publishes a known failure alongside the owner transition without creating a receipt.
// recordUnstartedInvocationTx публикует подтверждённый отказ вместе с переходом владельца без создания квитанции.
func (repository *Repository) recordUnstartedInvocationTx(ctx context.Context, tx pgx.Tx, current scope, item unstartedInvocation, action string, auditProjectID any) error {
	if _, err := repository.scheduleIntegrationContinuation(ctx, tx, current, item.id, item.projectID); err != nil {
		return err
	}
	if item.reason == integrationNotStarted {
		if _, err := repository.emitRunEventWithBinding(ctx, tx, current, item.projectID, item.rootID, item.ref, "TURN_PROGRESS",
			item.nodeRef, "", "", "", nil, nil, "i18n:"+integrationNotStarted, "", "", item.ref); err != nil {
			return err
		}
	} else if _, err := repository.emitIntegrationActionEvent(ctx, tx, current, item.projectID, item.rootID, item.ref, item.nodeRef, "FAILED"); err != nil {
		return err
	}
	ref, err := newRef("aud")
	if err != nil {
		return errs.ErrUnavailable
	}
	if _, err := tx.Exec(ctx, queryCommandsExecuteInsertAuditEventsRefProjectIdAction, ref, current.organizationID, auditProjectID, current.actorID, action, "INTEGRATION_INVOCATION", item.ref, "i18n:"+item.reason, current.correlationRef); err != nil {
		return errs.ErrUnavailable
	}
	return nil
}
