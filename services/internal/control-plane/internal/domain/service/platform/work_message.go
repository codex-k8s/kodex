package platform

import (
	"context"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	platformrepo "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/query"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// ListWorkMessages resolves the current actor before listing durable input and delivery state.
// ListWorkMessages разрешает субъекта перед чтением сообщений и состояния доставок.
func (service *Service) ListWorkMessages(ctx context.Context, principal value.Principal, filter query.Filter) ([]entity.WorkMessage, error) {
	p, err := service.principal(ctx, principal)
	if err != nil {
		return nil, err
	}
	return service.repository.ListWorkMessages(ctx, p, filter)
}

// SendWorkMessage resolves the current actor before attempting one immutable delivery request.
// SendWorkMessage разрешает субъекта перед сохранением неизменяемого запроса доставки.
func (service *Service) SendWorkMessage(ctx context.Context, principal value.Principal, mutation value.Mutation, input platformrepo.WorkMessageInput) (entity.WorkMessage, error) {
	p, err := service.principal(ctx, principal)
	if err != nil {
		return entity.WorkMessage{}, err
	}
	return service.repository.SendWorkMessage(ctx, p, mutation, input)
}

// PreflightWorkMessageAttachments resolves the current actor for the effect-free validation path.
// PreflightWorkMessageAttachments разрешает текущего субъекта для проверки без отправки.
func (service *Service) PreflightWorkMessageAttachments(ctx context.Context, principal value.Principal, mutation value.Mutation, input platformrepo.WorkMessageInput) (entity.WorkMessageAttachmentPreflight, error) {
	p, err := service.principal(ctx, principal)
	if err != nil {
		return entity.WorkMessageAttachmentPreflight{}, err
	}
	return service.repository.PreflightWorkMessageAttachments(ctx, p, mutation, input)
}

// CancelWorkMessage resolves the current actor before requesting versioned cancellation.
// CancelWorkMessage разрешает субъекта перед отменой по точной версии.
func (service *Service) CancelWorkMessage(ctx context.Context, principal value.Principal, mutation value.Mutation, runRef, messageRef string) (entity.WorkMessage, error) {
	p, err := service.principal(ctx, principal)
	if err != nil {
		return entity.WorkMessage{}, err
	}
	return service.repository.CancelWorkMessage(ctx, p, mutation, runRef, messageRef)
}

// OpenSessionDeliveryArtifact resolves the verified stream caller before checking the delivery claim.
// OpenSessionDeliveryArtifact разрешает проверенного инициатора потока до проверки квитанции доставки.
func (service *Service) OpenSessionDeliveryArtifact(ctx context.Context, principal value.Principal, lease command.LeaseInput, binding runtimecontract.SessionDeliveryArtifactBinding) (platformrepo.DeliveryArtifactTransfer, error) {
	p, err := service.principal(ctx, principal)
	if err != nil {
		return platformrepo.DeliveryArtifactTransfer{}, err
	}
	return service.repository.OpenSessionDeliveryArtifact(ctx, p, lease, binding)
}

// ClaimSessionDelivery resolves the worker before applying live lease and session eligibility.
// ClaimSessionDelivery разрешает исполнителя перед проверкой аренды и сессии.
func (service *Service) ClaimSessionDelivery(ctx context.Context, principal value.Principal, lease command.LeaseInput) (*runtimecontract.SessionDeliveryIntent, error) {
	p, err := service.principal(ctx, principal)
	if err != nil {
		return nil, err
	}
	return service.repository.ClaimSessionDelivery(ctx, p, lease)
}

// AuthorizeSessionDeliveries resolves the worker before checking its exact model or resume batch.
// AuthorizeSessionDeliveries разрешает исполнителя перед проверкой модельного пакета или очереди.
func (service *Service) AuthorizeSessionDeliveries(ctx context.Context, principal value.Principal, lease command.LeaseInput, purpose string, nativeIDs []string) error {
	p, err := service.principal(ctx, principal)
	if err != nil {
		return err
	}
	return service.repository.AuthorizeSessionDeliveries(ctx, p, lease, purpose, nativeIDs)
}

// RecordSessionDelivery resolves the worker before recording its exact native receipt.
// RecordSessionDelivery разрешает исполнителя перед записью нативной квитанции.
func (service *Service) RecordSessionDelivery(ctx context.Context, principal value.Principal, lease command.LeaseInput, receipt runtimecontract.SessionDeliveryReceipt) error {
	p, err := service.principal(ctx, principal)
	if err != nil {
		return err
	}
	return service.repository.RecordSessionDelivery(ctx, p, lease, receipt)
}
