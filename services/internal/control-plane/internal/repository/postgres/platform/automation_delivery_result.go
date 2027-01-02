package platform

import (
	"context"
	"github.com/jackc/pgx/v5"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// deliveryState retries only a known non-send, throttling or a deduplicated ambiguous attempt.
// deliveryState допускает повтор только при отсутствии отправки, ограничении частоты или гарантии устранения дублей.
func (b *deliveryBinding) deliveryState(outcome string) string {
	switch outcome {
	case "DELIVERED":
		return "SUCCEEDED"
	case "REJECTED":
		return "REJECTED"
	case "UNKNOWN":
		if !b.idempotent || !b.active || b.attempt.Attempt >= int64(b.definition.MaxAttempts) {
			return "UNKNOWN"
		}
	case "NOT_SENT", "RATE_LIMITED", "EXPIRED":
	default:
		return "FAILED"
	}
	if !b.active && !b.paused {
		return "CANCELLED"
	}
	if b.attempt.Attempt >= int64(b.definition.MaxAttempts) {
		return "DEAD_LETTER"
	}
	return "RETRY_WAIT"
}

// finish closes the exact attempt and commits its branch transition. Expiry never invents a worker receipt.
// finish закрывает точную попытку и фиксирует переход ветки. Истечение не создаёт фиктивную квитанцию.
func (b *deliveryBinding) finish(ctx context.Context, tx pgx.Tx, result value.WorkflowDeliveryResult, expired bool) error {
	state := b.deliveryState(result.Outcome)
	receipt := ""
	if !expired && result.Key != "" {
		receipt = deliveryDigest(asJSON(result))
	}
	delay := int32(1) << min(b.attempt.Attempt, 8)
	if result.RetryAfterSeconds > delay {
		delay = result.RetryAfterSeconds
	}
	if delay > 86400 && state == "RETRY_WAIT" {
		state = "DEAD_LETTER"
	}
	err := writeAutomation(ctx, tx, automationDeliveryComplete, b.id, b.attempt.Generation, result.Outcome, result.HTTPStatus, result.Code, receipt, b.state, expired, state, float64(delay))
	if err != nil {
		return err
	}
	if tx.Commit(ctx) != nil {
		return errs.ErrUnavailable
	}
	return nil
}

// CompleteWorkflowDelivery accepts only the spent attempt or an identical acknowledgement of its receipt.
// CompleteWorkflowDelivery принимает только выданный допуск или идентичное повторное подтверждение квитанции.
func (r *Repository) CompleteWorkflowDelivery(ctx context.Context, p value.Principal, a value.WorkflowDeliveryAttempt, result value.WorkflowDeliveryResult) error {
	worker, tx, err := r.beginScopedTransaction(ctx, p, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	b, err := lockDelivery(ctx, tx, worker, a.Ref)
	if err != nil {
		return err
	}
	if !b.matches(a) {
		return errs.ErrConflict
	}
	if b.receipt != "" {
		if b.receipt == deliveryDigest(asJSON(result)) {
			return nil
		}
		return errs.ErrIdempotencyReuse
	}
	if b.state != "SENDING" || b.outcome != "SENDING" || b.due {
		return errs.ErrConflict
	}
	return b.finish(ctx, tx, result, false)
}
