package platform

import (
	"context"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// ListChatPins resolves the authenticated subject before reading its personal preferences.
// ListChatPins разрешает проверенного субъекта перед чтением его персональных настроек.
func (service *Service) ListChatPins(ctx context.Context, principal value.Principal) (entity.ChatPinPage, error) {
	p, err := service.principal(ctx, principal)
	if err != nil {
		return entity.ChatPinPage{}, err
	}
	return service.repository.ListChatPins(ctx, p)
}

// ReplaceChatPins changes only the authenticated subject's versioned personal collection.
// ReplaceChatPins меняет только персональную коллекцию проверенного субъекта с учётом версии.
func (service *Service) ReplaceChatPins(ctx context.Context, principal value.Principal, mutation value.Mutation, items []entity.ChatPinIdentity) (entity.ChatPinPage, error) {
	p, err := service.principal(ctx, principal)
	if err != nil {
		return entity.ChatPinPage{}, err
	}
	return service.repository.ReplaceChatPins(ctx, p, mutation, items)
}
