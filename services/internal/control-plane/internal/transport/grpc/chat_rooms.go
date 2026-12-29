package grpc

import (
	"context"

	controlplanev1 "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// castChatRoomMember projects a user or employee currently visible to this reader.
// castChatRoomMember передаёт видимого читателю участника или сотрудника.
func castChatRoomMember(v entity.ChatRoomMember) *controlplanev1.ChatRoomMember {
	result := &controlplanev1.ChatRoomMember{}
	result.Ref = v.Ref
	result.Name = v.Name
	return result
}

// castChatRoom projects the current audience and concurrency version.
// castChatRoom передаёт состав беседы и версию для записи.
func castChatRoom(v entity.ChatRoom) *controlplanev1.ChatRoom {
	result := &controlplanev1.ChatRoom{}
	result.Ref = v.Ref
	result.ProjectRef = v.ProjectRef
	result.Title = v.Title
	result.Version = v.Version
	result.CanManage = v.CanManage
	result.LaunchableAgentRefs = v.LaunchableAgentRefs
	for _, item := range v.Users {
		result.Users = append(result.Users, castChatRoomMember(item))
	}
	for _, item := range v.Agents {
		result.Agents = append(result.Agents, castChatRoomMember(item))
	}
	return result
}

// castChatRoomPage projects one page and optional project invitees.
// castChatRoomPage передаёт страницу бесед и доступных участников проекта.
func castChatRoomPage(v entity.ChatRoomPage) *controlplanev1.ChatRoomPage {
	result := &controlplanev1.ChatRoomPage{}
	for _, item := range v.Items {
		result.Items = append(result.Items, castChatRoom(item))
	}
	result.NextCursor = v.NextCursor
	for _, item := range v.Users {
		result.Users = append(result.Users, castChatRoomMember(item))
	}
	return result
}

// castChatRoomMessage projects a human entry or a linked agent response.
// castChatRoomMessage передаёт сообщение человека либо связанный ответ сотрудника.
func castChatRoomMessage(v entity.ChatRoomMessage) *controlplanev1.ChatRoomMessage {
	result := &controlplanev1.ChatRoomMessage{}
	result.Ref = v.Ref
	result.AuthorRef = v.AuthorRef
	result.AuthorName = v.AuthorName
	result.FromAgent = v.FromAgent
	result.Text = v.Text
	result.OccurredAt = v.OccurredAt
	result.ReplyRef = v.ReplyRef
	result.Mentions = v.Mentions
	result.Artifacts = v.Artifacts
	result.ArtifactRevisionRefs = v.ArtifactRevisionRefs
	result.State = v.State
	return result
}

// castChatRoomHistory projects a newest-first window for a verified participant.
// castChatRoomHistory передаёт страницу от новых к старым для подтверждённого участника.
func castChatRoomHistory(v entity.ChatRoomHistory) *controlplanev1.ChatRoomHistory {
	result := &controlplanev1.ChatRoomHistory{}
	result.Room = castChatRoom(v.Room)
	for _, item := range v.Items {
		result.Items = append(result.Items, castChatRoomMessage(item))
	}
	result.NextCursor = v.NextCursor
	return result
}

// castChatRoomReceipt projects the idempotent message reference.
// castChatRoomReceipt передаёт ссылку на сообщение с защитой от дублей.
func castChatRoomReceipt(v entity.ChatRoomReceipt) *controlplanev1.ChatRoomReceipt {
	result := &controlplanev1.ChatRoomReceipt{}
	result.Ref = v.Ref
	return result
}

// castSupportView projects the current support state without credentials.
// castSupportView передаёт состояние просмотра без данных аутентификации.
func castSupportView(v entity.SupportView) *controlplanev1.SupportView {
	result := &controlplanev1.SupportView{}
	result.Ref = v.Ref
	result.SubjectRef = v.SubjectRef
	result.SubjectName = v.SubjectName
	result.ExpiresAt = v.ExpiresAt
	result.State = v.State
	result.CanStart = v.CanStart
	return result
}

// ListChatRooms Lists accessible rooms and eligible members for a selected project.
// ListChatRooms Возвращает доступные беседы и участников выбранного проекта.
func (server *Server) ListChatRooms(ctx context.Context, request *controlplanev1.ListChatRoomsRequest) (*controlplanev1.ListChatRoomsResponse, error) {
	return queryResponse(ctx, controlplanev1.PlatformQueryService_ListChatRooms_FullMethodName, func(p value.Principal) (*controlplanev1.ListChatRoomsResponse, error) {
		data, err := server.service.ListChatRooms(ctx, p, request.GetProjectRef(), request.GetCursor())
		if err != nil {
			return nil, err
		}
		return &controlplanev1.ListChatRoomsResponse{Data: castChatRoomPage(data)}, nil
	})
}

// CreateChatRoom Creates a project conversation with its author as a member.
// CreateChatRoom Создаёт беседу проекта с обязательным участием автора.
func (server *Server) CreateChatRoom(ctx context.Context, request *controlplanev1.CreateChatRoomRequest) (*controlplanev1.CreateChatRoomResponse, error) {
	return principalResponse(ctx, controlplanev1.PlatformCommandService_CreateChatRoom_FullMethodName, principal, func(p value.Principal) (*controlplanev1.CreateChatRoomResponse, error) {
		data, err := server.service.CreateChatRoom(ctx, p, mutation(request.GetMutation()), request.GetProjectRef(), request.GetTitle(), request.GetUsers(), request.GetAgents())
		if err != nil {
			return nil, err
		}
		return &controlplanev1.CreateChatRoomResponse{Data: castChatRoom(data)}, nil
	})
}

// ReadChatRoom Reads one window after checking room membership.
// ReadChatRoom Возвращает страницу сообщений после проверки состава беседы.
func (server *Server) ReadChatRoom(ctx context.Context, request *controlplanev1.ReadChatRoomRequest) (*controlplanev1.ReadChatRoomResponse, error) {
	return queryResponse(ctx, controlplanev1.PlatformQueryService_ReadChatRoom_FullMethodName, func(p value.Principal) (*controlplanev1.ReadChatRoomResponse, error) {
		data, err := server.service.ReadChatRoom(ctx, p, request.GetRoomRef(), request.GetCursor())
		if err != nil {
			return nil, err
		}
		return &controlplanev1.ReadChatRoomResponse{Data: castChatRoomHistory(data)}, nil
	})
}

// ReplaceChatRoomMembers Replaces the audience at an exact version.
// ReplaceChatRoomMembers Заменяет состав беседы по версии.
func (server *Server) ReplaceChatRoomMembers(ctx context.Context, request *controlplanev1.ReplaceChatRoomMembersRequest) (*controlplanev1.ReplaceChatRoomMembersResponse, error) {
	return principalResponse(ctx, controlplanev1.PlatformCommandService_ReplaceChatRoomMembers_FullMethodName, principal, func(p value.Principal) (*controlplanev1.ReplaceChatRoomMembersResponse, error) {
		data, err := server.service.ReplaceChatRoomMembers(ctx, p, mutation(request.GetMutation()), request.GetRoomRef(), request.GetUsers(), request.GetAgents())
		if err != nil {
			return nil, err
		}
		return &controlplanev1.ReplaceChatRoomMembersResponse{Data: castChatRoom(data)}, nil
	})
}

// SendChatRoomMessage Saves a message and dispatches explicitly addressed agents once.
// SendChatRoomMessage Сохраняет сообщение и однократно запускает адресованных сотрудников.
func (server *Server) SendChatRoomMessage(ctx context.Context, request *controlplanev1.SendChatRoomMessageRequest) (*controlplanev1.SendChatRoomMessageResponse, error) {
	return principalResponse(ctx, controlplanev1.PlatformCommandService_SendChatRoomMessage_FullMethodName, principal, func(p value.Principal) (*controlplanev1.SendChatRoomMessageResponse, error) {
		data, err := server.service.SendChatRoomMessage(ctx, p, mutation(request.GetMutation()), request.GetRoomRef(), request.GetText(), request.GetReplyRef(), request.GetMentions(), request.GetAttachmentSetRef())
		if err != nil {
			return nil, err
		}
		return &controlplanev1.SendChatRoomMessageResponse{Data: castChatRoomReceipt(data)}, nil
	})
}

// GetSupportView Checks the active support session and its remaining lifetime.
// GetSupportView Проверяет действующий режим просмотра и срок действия.
func (server *Server) GetSupportView(ctx context.Context, request *controlplanev1.GetSupportViewRequest) (*controlplanev1.GetSupportViewResponse, error) {
	return queryResponse(ctx, controlplanev1.PlatformQueryService_GetSupportView_FullMethodName, func(p value.Principal) (*controlplanev1.GetSupportViewResponse, error) {
		data, err := server.service.GetSupportView(ctx, p)
		if err != nil {
			return nil, err
		}
		return &controlplanev1.GetSupportViewResponse{Data: castSupportView(data)}, nil
	})
}

// StartSupportView Starts audited read-only access after fresh authentication.
// StartSupportView Открывает просмотр с аудитом после повторной аутентификации.
func (server *Server) StartSupportView(ctx context.Context, request *controlplanev1.StartSupportViewRequest) (*controlplanev1.StartSupportViewResponse, error) {
	return principalResponse(ctx, controlplanev1.PlatformCommandService_StartSupportView_FullMethodName, principal, func(p value.Principal) (*controlplanev1.StartSupportViewResponse, error) {
		data, err := server.service.StartSupportView(ctx, p, mutation(request.GetMutation()), request.GetSubjectRef(), request.GetReason())
		if err != nil {
			return nil, err
		}
		return &controlplanev1.StartSupportViewResponse{Data: castSupportView(data)}, nil
	})
}

// StopSupportView Ends the current support session without acting as its subject.
// StopSupportView Закрывает просмотр от имени исходной учётной записи.
func (server *Server) StopSupportView(ctx context.Context, request *controlplanev1.StopSupportViewRequest) (*controlplanev1.StopSupportViewResponse, error) {
	return principalResponse(ctx, controlplanev1.PlatformCommandService_StopSupportView_FullMethodName, principal, func(p value.Principal) (*controlplanev1.StopSupportViewResponse, error) {
		data, err := server.service.StopSupportView(ctx, p, mutation(request.GetMutation()), request.GetViewRef())
		if err != nil {
			return nil, err
		}
		return &controlplanev1.StopSupportViewResponse{Data: castSupportView(data)}, nil
	})
}
