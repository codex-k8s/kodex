package platform

import (
	"context"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// ListChatRooms Lists accessible rooms and eligible members for a selected project.
// ListChatRooms Возвращает доступные беседы и участников выбранного проекта.
func (service *Service) ListChatRooms(ctx context.Context, principal value.Principal, projectRef string, cursor string) (entity.ChatRoomPage, error) {
	p, err := service.principal(ctx, principal)
	if err != nil {
		return entity.ChatRoomPage{}, err
	}
	return service.repository.ListChatRooms(ctx, p, projectRef, cursor)
}

// CreateChatRoom Creates a project conversation with its author as a member.
// CreateChatRoom Создаёт беседу проекта с обязательным участием автора.
func (service *Service) CreateChatRoom(ctx context.Context, principal value.Principal, mutation value.Mutation, projectRef string, title string, users []string, agents []string) (entity.ChatRoom, error) {
	p, err := service.principal(ctx, principal)
	if err != nil {
		return entity.ChatRoom{}, err
	}
	return service.repository.CreateChatRoom(ctx, p, mutation, projectRef, title, users, agents)
}

// ReadChatRoom Reads one window after checking room membership.
// ReadChatRoom Возвращает страницу сообщений после проверки состава беседы.
func (service *Service) ReadChatRoom(ctx context.Context, principal value.Principal, roomRef string, cursor string) (entity.ChatRoomHistory, error) {
	p, err := service.principal(ctx, principal)
	if err != nil {
		return entity.ChatRoomHistory{}, err
	}
	return service.repository.ReadChatRoom(ctx, p, roomRef, cursor)
}

// ReplaceChatRoomMembers Replaces the audience at an exact version.
// ReplaceChatRoomMembers Заменяет состав беседы по версии.
func (service *Service) ReplaceChatRoomMembers(ctx context.Context, principal value.Principal, mutation value.Mutation, roomRef string, users []string, agents []string) (entity.ChatRoom, error) {
	p, err := service.principal(ctx, principal)
	if err != nil {
		return entity.ChatRoom{}, err
	}
	return service.repository.ReplaceChatRoomMembers(ctx, p, mutation, roomRef, users, agents)
}

// SendChatRoomMessage Saves a message and dispatches explicitly addressed agents once.
// SendChatRoomMessage Сохраняет сообщение и однократно запускает адресованных сотрудников.
func (service *Service) SendChatRoomMessage(ctx context.Context, principal value.Principal, mutation value.Mutation, roomRef string, text string, replyRef string, mentions []string, attachmentSetRef string) (entity.ChatRoomReceipt, error) {
	p, err := service.principal(ctx, principal)
	if err != nil {
		return entity.ChatRoomReceipt{}, err
	}
	return service.repository.SendChatRoomMessage(ctx, p, mutation, roomRef, text, replyRef, mentions, attachmentSetRef)
}

// GetSupportView Checks the active support session and its remaining lifetime.
// GetSupportView Проверяет действующий режим просмотра и срок действия.
func (service *Service) GetSupportView(ctx context.Context, principal value.Principal) (entity.SupportView, error) {
	p, err := service.principal(ctx, principal)
	if err != nil {
		return entity.SupportView{}, err
	}
	return service.repository.GetSupportView(ctx, p)
}

// StartSupportView Starts audited read-only access after fresh authentication.
// StartSupportView Открывает просмотр с аудитом после повторной аутентификации.
func (service *Service) StartSupportView(ctx context.Context, principal value.Principal, mutation value.Mutation, subjectRef string, reason string) (entity.SupportView, error) {
	p, err := service.principal(ctx, principal)
	if err != nil {
		return entity.SupportView{}, err
	}
	return service.repository.StartSupportView(ctx, p, mutation, subjectRef, reason)
}

// StopSupportView Ends the current support session without acting as its subject.
// StopSupportView Закрывает просмотр от имени исходной учётной записи.
func (service *Service) StopSupportView(ctx context.Context, principal value.Principal, mutation value.Mutation, viewRef string) (entity.SupportView, error) {
	p, err := service.principal(ctx, principal)
	if err != nil {
		return entity.SupportView{}, err
	}
	return service.repository.StopSupportView(ctx, p, mutation, viewRef)
}
