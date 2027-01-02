package grpc

import (
	"context"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// deliveryAttempt copies the full binding without treating a caller timestamp as proof of freshness.
// deliveryAttempt копирует все привязки. Срок, переданный клиентом, не подтверждает действительность аренды.
func deliveryAttempt(in *cp.WorkflowDeliveryAttempt) value.WorkflowDeliveryAttempt {
	lease := in.GetLease()
	return value.WorkflowDeliveryAttempt{Ref: in.GetDeliveryRef(), ID: in.GetDeliveryId(), Attempt: in.GetAttempt(),
		ConnectionRef: in.GetConnectionRef(), ConnectionVersion: in.GetConnectionVersion(), BodySHA256: in.GetBodySha256(),
		Instance: in.GetWorkloadInstance(), LeaseRef: lease.GetRef(), Fence: lease.GetFence(), Generation: lease.GetGeneration(), ExpiresAt: lease.GetExpiresAt().AsTime()}
}

// castDeliveryAttempt returns the owner-issued tuple so the worker can verify the exact permit.
// castDeliveryAttempt возвращает выданный владельцем набор для точной сверки допуска исполнителем.
func castDeliveryAttempt(a value.WorkflowDeliveryAttempt) *cp.WorkflowDeliveryAttempt {
	return &cp.WorkflowDeliveryAttempt{DeliveryRef: a.Ref, DeliveryId: a.ID, Attempt: a.Attempt,
		ConnectionRef: a.ConnectionRef, ConnectionVersion: a.ConnectionVersion, BodySha256: a.BodySHA256, WorkloadInstance: a.Instance,
		Lease: &cp.WorkLease{Ref: a.LeaseRef, Fence: a.Fence, Generation: a.Generation, ExpiresAt: timestamppb.New(a.ExpiresAt)}}
}

// ClaimWorkflowDeliveries issues at most one body without credentials or recipient address.
// ClaimWorkflowDeliveries выдаёт не более одного тела без ключей и адреса назначения.
func (server *Server) ClaimWorkflowDeliveries(ctx context.Context, in *cp.ClaimWorkflowDeliveriesRequest) (*cp.ClaimWorkflowDeliveriesResponse, error) {
	p, err := principal(ctx, cp.WorkflowDeliveryService_ClaimWorkflowDeliveries_FullMethodName)
	if err != nil {
		return nil, err
	}
	if !boundedRPCFields(in) {
		return nil, transportError(errs.ErrInvalid)
	}
	work, err := server.service.ClaimWorkflowDelivery(ctx, p, in.GetWorkloadInstance(), in.GetLimit())
	if err != nil {
		return nil, transportError(err)
	}
	response := &cp.ClaimWorkflowDeliveriesResponse{}
	if work != nil {
		response.Work = []*cp.WorkflowDeliveryWork{{Attempt: castDeliveryAttempt(work.Attempt), BodyJson: work.Body}}
	}
	return response, nil
}

// BeginWorkflowDelivery releases the pinned destination only after a fresh owner decision.
// BeginWorkflowDelivery выдаёт закреплённый адрес только после повторного допуска владельцем.
func (server *Server) BeginWorkflowDelivery(ctx context.Context, in *cp.BeginWorkflowDeliveryRequest) (*cp.BeginWorkflowDeliveryResponse, error) {
	p, err := principal(ctx, cp.WorkflowDeliveryService_BeginWorkflowDelivery_FullMethodName)
	if err != nil {
		return nil, err
	}
	if !boundedRPCFields(in) || in.GetAttempt().GetLease().GetExpiresAt().CheckValid() != nil {
		return nil, transportError(errs.ErrInvalid)
	}
	a := deliveryAttempt(in.GetAttempt())
	permit, err := server.service.BeginWorkflowDelivery(ctx, p, a)
	if err != nil {
		return nil, transportError(err)
	}
	if permit == nil {
		return &cp.BeginWorkflowDeliveryResponse{}, nil
	}
	out := &cp.BeginWorkflowDeliveryResponse{Admitted: true, Attempt: castDeliveryAttempt(a), AuthorizedUntil: timestamppb.New(permit.Until), BaseUrl: permit.Origin, ResourcePath: permit.Path, AuthScheme: permit.AuthScheme, SigningCredential: castIntegrationCredential(permit.Signing)}
	if permit.Bearer != nil {
		out.BearerCredential = castIntegrationCredential(*permit.Bearer)
	}
	return out, nil
}

// CompleteWorkflowDelivery commits the closed outcome and never returns remote response content.
// CompleteWorkflowDelivery фиксирует исход из закрытого списка и не возвращает текст внешнего ответа.
func (server *Server) CompleteWorkflowDelivery(ctx context.Context, in *cp.CompleteWorkflowDeliveryRequest) (*cp.CompleteWorkflowDeliveryResponse, error) {
	p, err := principal(ctx, cp.WorkflowDeliveryService_CompleteWorkflowDelivery_FullMethodName)
	if err != nil {
		return nil, err
	}
	if !boundedRPCFields(in) || in.GetAttempt().GetLease().GetExpiresAt().CheckValid() != nil || in.GetMutation() == nil || in.GetMutation().ExpectedVersion != nil {
		return nil, transportError(errs.ErrInvalid)
	}
	r := value.WorkflowDeliveryResult{Key: in.GetMutation().GetIdempotencyKey(), Outcome: in.GetOutcome(), HTTPStatus: in.GetHttpStatus(), RetryAfterSeconds: in.GetRetryAfterSeconds(), Code: in.GetSafeErrorCode()}
	if err := server.service.CompleteWorkflowDelivery(ctx, p, deliveryAttempt(in.GetAttempt()), r); err != nil {
		return nil, transportError(err)
	}
	return &cp.CompleteWorkflowDeliveryResponse{Accepted: true}, nil
}
