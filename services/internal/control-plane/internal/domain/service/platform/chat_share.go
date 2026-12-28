package platform

import (
	"context"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// ListSharedChats Returns only personal chats currently shared with the actor.
// ListSharedChats Возвращает только личные чаты, доступные читателю.
func (service *Service) ListSharedChats(ctx context.Context, principal value.Principal, search string, cursor string, projectRef string, overview bool) (entity.SharedChatPage, error) {
	p, err := service.principal(ctx, principal)
	if err != nil {
		return entity.SharedChatPage{}, err
	}
	return service.repository.ListSharedChats(ctx, p, search, cursor, projectRef, overview)
}

// ReadSharedChat Reads a page of conversation text without granting execution access.
// ReadSharedChat Читает страницу переписки без прав на исполнение.
func (service *Service) ReadSharedChat(ctx context.Context, principal value.Principal, sessionRef string, cursor string, overview bool) (entity.SharedChatHistory, error) {
	p, err := service.principal(ctx, principal)
	if err != nil {
		return entity.SharedChatHistory{}, err
	}
	return service.repository.ReadSharedChat(ctx, p, sessionRef, cursor, overview)
}

// GetChatShare Reads the audience of the author's personal chat.
// GetChatShare Показывает автору аудиторию личного чата.
func (service *Service) GetChatShare(ctx context.Context, principal value.Principal, sessionRef string) (entity.ChatShare, error) {
	p, err := service.principal(ctx, principal)
	if err != nil {
		return entity.ChatShare{}, err
	}
	return service.repository.GetChatShare(ctx, p, sessionRef)
}

// ReplaceChatShare Replaces an author's audience at the expected version.
// ReplaceChatShare Заменяет аудиторию автора по ожидаемой версии.
func (service *Service) ReplaceChatShare(ctx context.Context, principal value.Principal, sessionRef string, mutation value.Mutation, audience string, recipients []string) (entity.ChatShare, error) {
	p, err := service.principal(ctx, principal)
	if err != nil {
		return entity.ChatShare{}, err
	}
	return service.repository.ReplaceChatShare(ctx, p, sessionRef, mutation, audience, recipients)
}
