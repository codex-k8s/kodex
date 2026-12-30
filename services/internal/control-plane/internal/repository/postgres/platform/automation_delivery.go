package platform

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value/automation"
)

// deliveryBinding contains only owner-selected identities and the locked attempt, never raw credentials.
// deliveryBinding содержит только выбранные владельцем идентификаторы и заблокированную попытку без самих ключей.
type deliveryBinding struct {
	worker                                                                   scope
	id, project, actor, source, branch, state, outcome, receipt, fenceDigest string
	due, active, paused, test, idempotent                                    bool
	running                                                                  int32
	now                                                                      time.Time
	expires                                                                  *time.Time
	definition                                                               automation.Definition
	attempt                                                                  value.WorkflowDeliveryAttempt
	permit                                                                   entity.WorkflowDeliveryPermit
	files                                                                    []byte
}

// deliveryDigest binds the fence or confirmation without storing the original value.
// deliveryDigest связывает защиту попытки или квитанцию без записи исходного значения.
func deliveryDigest(data []byte) string {
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}

// lockDelivery takes the same project lock as publication before reading the mutable queue.
// An empty ref selects one eligible or expired delivery within the authenticated tenant.
// lockDelivery берёт общую с публикацией блокировку проекта до чтения очереди.
// Пустая ссылка выбирает одну готовую или просроченную доставку проверенной организации.
func lockDelivery(ctx context.Context, tx pgx.Tx, worker scope, ref string) (*deliveryBinding, error) {
	b := &deliveryBinding{worker: worker}
	var err error
	if ref == "" {
		err = tx.QueryRow(ctx, automationDeliveryCandidate, worker.organizationID).Scan(&b.worker.authorityProjectID, &b.project, &ref)
	} else {
		err = tx.QueryRow(ctx, automationDeliveryProject, worker.organizationID, ref).Scan(&b.worker.authorityProjectID, &b.project)
	}
	if err != nil {
		return nil, automationReadError(err)
	}
	if err = lockAutomationGraph(ctx, tx, b.worker, b.project); err != nil {
		return nil, err
	}
	a, p := &b.attempt, &b.permit
	err = tx.QueryRow(ctx, automationDeliveryCurrent, worker.organizationID, b.worker.authorityProjectID, ref).Scan(
		&b.id, &a.Ref, &a.ID, &a.ConnectionRef, &a.ConnectionVersion, &a.Attempt, &a.Generation, &a.BodySHA256,
		&b.state, &b.due, &b.branch, &b.files, &b.active, &b.paused, &b.definition,
		&b.actor, &b.test, &b.source, &p.Origin, &p.Path, &p.AuthScheme, &p.Signing, &p.Bearer, &b.idempotent,
		&a.LeaseRef, &b.fenceDigest, &a.Instance, &b.expires, &b.outcome, &b.receipt, &b.now, &b.running)
	if err != nil {
		return nil, automationReadError(err)
	}
	return b, nil
}

// matches binds every caller-supplied field to the actual attempt, including the immutable payload digest.
// matches сверяет все переданные поля с попыткой, включая хеш неизменяемых данных.
func (b *deliveryBinding) matches(a value.WorkflowDeliveryAttempt) bool {
	if b.expires == nil || !b.expires.Equal(a.ExpiresAt) || deliveryDigest([]byte(a.Fence)) != b.fenceDigest {
		return false
	}
	a.ExpiresAt = time.Time{}
	a.Fence = ""
	return a == b.attempt
}

// authorizeDelivery rechecks all live permissions and file pins before claim and again before send.
// authorizeDelivery перепроверяет действующие права и версии файлов при выдаче и перед отправкой.
func (r *Repository) authorizeDelivery(ctx context.Context, tx pgx.Tx, b *deliveryBinding) error {
	if !b.active || b.actor == "" || b.definition.Validate() != nil || b.definition.Source.Kind != "RUN_FINISHED" || !b.test && b.source == "" {
		return errs.ErrForbidden
	}
	t, err := automationBranch(b.definition, b.branch)
	if err != nil || t.Kind != "WEBHOOK" || t.ConnectionRef != b.attempt.ConnectionRef || t.ConnectionVersion != b.attempt.ConnectionVersion {
		return errs.ErrForbidden
	}
	s, err := r.publishedAuthority(ctx, tx, b.worker, b.actor, b.worker.authorityProjectID, b.project, b.source, true)
	if err != nil {
		return err
	}
	if b.test {
		return nil
	}
	return r.checkAutomationFiles(ctx, tx, s, b.project, b.source, b.files)
}

// ClaimWorkflowDelivery recovers expired work or creates one attempt. A claim alone cannot authorize a POST.
// ClaimWorkflowDelivery закрывает просроченную работу или создаёт попытку. Одной аренды для POST недостаточно.
func (r *Repository) ClaimWorkflowDelivery(ctx context.Context, p value.Principal, instance string) (*entity.WorkflowDeliveryWork, error) {
	worker, tx, err := r.beginScopedTransaction(ctx, p, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if maintenance, err := lockMaintenanceAdmission(ctx, tx); err != nil || maintenance {
		return nil, err
	}
	b, err := lockDelivery(ctx, tx, worker, "")
	if errors.Is(err, errs.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !b.due {
		return nil, nil
	}
	if b.state == "SENDING" || b.state == "CLAIMED" {
		outcome := "EXPIRED"
		if b.state == "SENDING" {
			outcome = "UNKNOWN"
		}
		return nil, b.finish(ctx, tx, value.WorkflowDeliveryResult{Outcome: outcome, Code: "WORKFLOW_DELIVERY_" + outcome}, true)
	}
	if b.paused || b.state != "QUEUED" && b.state != "RETRY_WAIT" || b.active && b.running >= b.definition.MaxConcurrent {
		return nil, nil
	}
	if err = r.authorizeDelivery(ctx, tx, b); err != nil {
		if errors.Is(err, errs.ErrUnavailable) {
			return nil, err
		}
		if err = writeAutomation(ctx, tx, automationDeliveryReject, b.id, b.attempt.Generation); err != nil {
			return nil, err
		}
		if tx.Commit(ctx) != nil {
			return nil, errs.ErrUnavailable
		}
		return nil, nil
	}
	work := entity.WorkflowDeliveryWork{Attempt: b.attempt}
	a := &work.Attempt
	a.Instance = instance
	if a.LeaseRef, err = newRef("wdl"); err != nil {
		return nil, errs.ErrUnavailable
	}
	if a.Fence, err = newRef("wdf"); err != nil {
		return nil, errs.ErrUnavailable
	}
	err = tx.QueryRow(ctx, automationDeliveryLease, b.id, b.attempt.Generation, a.LeaseRef, deliveryDigest([]byte(a.Fence)), instance).Scan(&a.Generation, &a.Attempt, &a.ExpiresAt, &work.Body)
	if err != nil || !a.Valid() || a.BodySHA256 != deliveryDigest(work.Body) || tx.Commit(ctx) != nil {
		return nil, errs.ErrUnavailable
	}
	return &work, nil
}

// BeginWorkflowDelivery spends a valid lease once and durably refuses a revoked destination.
// BeginWorkflowDelivery однократно расходует действующую аренду и фиксирует отказ при отзыве доступа.
func (r *Repository) BeginWorkflowDelivery(ctx context.Context, p value.Principal, a value.WorkflowDeliveryAttempt) (*entity.WorkflowDeliveryPermit, error) {
	worker, tx, err := r.beginScopedTransaction(ctx, p, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if maintenance, err := lockMaintenanceAdmission(ctx, tx); err != nil || maintenance {
		return nil, err
	}
	b, err := lockDelivery(ctx, tx, worker, a.Ref)
	if err != nil {
		return nil, err
	}
	if !b.matches(a) || b.state != "CLAIMED" || b.outcome != "CLAIMED" || b.due {
		return nil, errs.ErrConflict
	}
	if err = r.authorizeDelivery(ctx, tx, b); err != nil {
		if errors.Is(err, errs.ErrUnavailable) {
			return nil, err
		}
		return nil, b.finish(ctx, tx, value.WorkflowDeliveryResult{Outcome: "REJECTED", Code: "DESTINATION_UNAVAILABLE"}, false)
	}
	if err = tx.QueryRow(ctx, automationDeliveryPermit, b.id, a.Generation).Scan(&b.permit.Until); err != nil {
		return nil, automationReadError(err)
	}
	if tx.Commit(ctx) != nil {
		return nil, errs.ErrUnavailable
	}
	return &b.permit, nil
}
