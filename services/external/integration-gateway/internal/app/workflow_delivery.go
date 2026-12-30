package app

import (
	"context"
	"errors"
	"fmt"
	"time"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/services/external/integration-gateway/internal/integration"
	"google.golang.org/protobuf/proto"
)

// errWorkflowDelivery rejects invalid owner messages without exposing the selected payload or credentials.
// errWorkflowDelivery отклоняет ошибочные сообщения владельца без раскрытия тела и данных подключения.
var errWorkflowDelivery = errors.New("invalid workflow delivery owner response")

// workflowSend performs a single authorized attempt without retaining a queue or choosing a recipient.
// workflowSend выполняет одну разрешённую попытку без ведения очереди и выбора получателя.
type workflowSend func(context.Context, *cp.WorkflowDeliveryWork, *cp.BeginWorkflowDeliveryResponse) integration.WorkflowDeliveryResult

// processWorkflowDelivery consumes one owner-issued lease, reserving completion time and requiring a fresh permit.
// A failed completion never starts another HTTP call. The owner resolves the durable attempt after lease expiry.
// processWorkflowDelivery расходует одну аренду владельца, оставляет время на завершение и требует свежий допуск.
// Ошибка завершения не вызывает повтор HTTP. После истечения аренды попытку разрешает владелец.
func processWorkflowDelivery(ctx context.Context, owner cp.WorkflowDeliveryServiceClient, config Config, send workflowSend, observe func(bool, bool)) (int, error) {
	if owner == nil || send == nil || observe == nil || config.InstanceID == "" || config.RequestTimeout <= 0 {
		return 0, errWorkflowDelivery
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	request, cancel := context.WithTimeout(ctx, config.RequestTimeout)
	claimed, err := owner.ClaimWorkflowDeliveries(request, &cp.ClaimWorkflowDeliveriesRequest{WorkloadInstance: config.InstanceID, Limit: 1})
	cancel()
	if err != nil {
		return 0, err
	}
	if !integration.OwnerWireKnown(claimed) || len(claimed.GetWork()) > 1 {
		return 0, errWorkflowDelivery
	}
	if len(claimed.GetWork()) == 0 {
		return 0, nil
	}
	work := claimed.GetWork()[0]
	if !integration.ValidWorkflowDelivery(work, config.InstanceID) {
		return 0, errWorkflowDelivery
	}
	attempt := work.GetAttempt()
	expiry := attempt.GetLease().GetExpiresAt().AsTime()
	if deadline, ok := ctx.Deadline(); ok && deadline.Before(expiry) {
		expiry = deadline
	}
	latest := expiry.Add(-config.RequestTimeout)
	if ctx.Err() != nil || config.OperationTimeout <= 0 || !latest.After(time.Now().Add(config.RequestTimeout)) {
		return 0, errWorkflowDelivery
	}
	request, cancel = context.WithTimeout(ctx, config.RequestTimeout)
	permit, err := owner.BeginWorkflowDelivery(request, &cp.BeginWorkflowDeliveryRequest{Attempt: proto.CloneOf(attempt)})
	cancel()
	if err != nil {
		return 0, err
	}
	if !integration.OwnerWireKnown(permit) {
		return 0, errWorkflowDelivery
	}
	if !permit.GetAdmitted() {
		return 1, nil
	}
	if !proto.Equal(permit.GetAttempt(), attempt) || permit.GetAuthorizedUntil().CheckValid() != nil {
		return 0, errWorkflowDelivery
	}
	if deadline := time.Now().Add(config.OperationTimeout); deadline.Before(latest) {
		latest = deadline
	}
	if until := permit.GetAuthorizedUntil().AsTime(); until.Before(latest) {
		latest = until
	}
	operation, stop := context.WithDeadline(ctx, latest)
	result := integration.WorkflowDeliveryResult{Outcome: integration.WorkflowNotSent}
	if operation.Err() == nil {
		result = send(operation, work, permit)
	}
	stop()
	success := result.Outcome == integration.WorkflowDelivered
	observe(success, result.Outcome == integration.WorkflowUnknown)
	code := ""
	if !success {
		code = "WORKFLOW_DELIVERY_" + result.Outcome
	}
	key := stableKey(attempt.GetDeliveryRef(), fmt.Sprintf("workflow:%d:%d", attempt.GetAttempt(), attempt.GetLease().GetGeneration()))
	request, cancel = context.WithTimeout(ctx, config.RequestTimeout)
	defer cancel()
	completion, err := owner.CompleteWorkflowDelivery(request, &cp.CompleteWorkflowDeliveryRequest{
		Mutation: &cp.MutationContext{IdempotencyKey: key}, Attempt: proto.CloneOf(attempt), Outcome: result.Outcome, SafeErrorCode: code,
		HttpStatus: result.HTTPStatus, RetryAfterSeconds: result.RetryAfterSeconds,
	})
	if err != nil {
		return 0, err
	}
	if !integration.OwnerWireKnown(completion) || !completion.GetAccepted() {
		return 0, errWorkflowDelivery
	}
	return 1, nil
}
