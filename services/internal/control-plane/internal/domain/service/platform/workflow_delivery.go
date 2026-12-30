package platform

import (
	"context"
	"strings"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	repo "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// deliveryOwner requires the exact service permission without taking a project identity from the gateway.
// deliveryOwner требует точного служебного права без получения идентификатора проекта от шлюза.
func (s *Service) deliveryOwner(ctx context.Context, p value.Principal, op string) (repo.WorkflowDeliveryRepository, value.Principal, error) {
	p, err := s.principal(ctx, p)
	if err != nil {
		return nil, p, err
	}
	if p.CallerWorkload != "integration-gateway" || p.Permission != "platform.workflow-deliveries.work."+op || p.ProjectRef != "" || p.SupportActorID != "" || p.SupportViewRef != "" {
		return nil, p, errs.ErrForbidden
	}
	owner, ok := s.repository.(repo.WorkflowDeliveryRepository)
	if !ok {
		return nil, p, errs.ErrUnavailable
	}
	return owner, p, nil
}

// ClaimWorkflowDelivery requests a single immutable payload to fit the authenticated RPC boundary.
// ClaimWorkflowDelivery запрашивает одно неизменяемое тело в пределах защищённого RPC.
func (s *Service) ClaimWorkflowDelivery(ctx context.Context, p value.Principal, instance string, limit int32) (*entity.WorkflowDeliveryWork, error) {
	owner, p, err := s.deliveryOwner(ctx, p, "claim")
	if err != nil {
		return nil, err
	}
	if limit != 1 || validatePlatformClaimBatch(instance, limit) != nil || strings.TrimSpace(instance) != instance || len(instance) > 253 || strings.ContainsAny(instance, "\x00\r\n") {
		return nil, errs.ErrInvalid
	}
	return owner.ClaimWorkflowDelivery(ctx, p, instance)
}

// BeginWorkflowDelivery obtains a one-use permit from the state owner, never from the claim itself.
// BeginWorkflowDelivery получает разовый допуск у владельца состояния. Одной аренды для отправки недостаточно.
func (s *Service) BeginWorkflowDelivery(ctx context.Context, p value.Principal, a value.WorkflowDeliveryAttempt) (*entity.WorkflowDeliveryPermit, error) {
	owner, p, err := s.deliveryOwner(ctx, p, "begin")
	if err != nil {
		return nil, err
	}
	if !a.Valid() {
		return nil, errs.ErrInvalid
	}
	return owner.BeginWorkflowDelivery(ctx, p, a)
}

// CompleteWorkflowDelivery accepts only the closed result vocabulary, including unknown outcomes.
// CompleteWorkflowDelivery принимает только конечный перечень исходов, включая неопределённые.
func (s *Service) CompleteWorkflowDelivery(ctx context.Context, p value.Principal, a value.WorkflowDeliveryAttempt, result value.WorkflowDeliveryResult) error {
	owner, p, err := s.deliveryOwner(ctx, p, "complete")
	if err != nil {
		return err
	}
	if !a.Valid() || !result.Valid() {
		return errs.ErrInvalid
	}
	return owner.CompleteWorkflowDelivery(ctx, p, a, result)
}
