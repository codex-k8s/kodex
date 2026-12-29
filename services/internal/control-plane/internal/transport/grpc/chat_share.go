package grpc

import (
	"context"

	controlplanev1 "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// castChatAudienceMember projects an eligible recipient.
// castChatAudienceMember передаёт доступного получателя.
func castChatAudienceMember(v entity.ChatAudienceMember) *controlplanev1.ChatAudienceMember {
	result := &controlplanev1.ChatAudienceMember{}
	result.Ref = v.Ref
	result.Name = v.Name
	return result
}

// castChatShare projects the current author-controlled audience.
// castChatShare передаёт текущую аудиторию автора.
func castChatShare(v entity.ChatShare) *controlplanev1.ChatShare {
	result := &controlplanev1.ChatShare{}
	result.Version = v.Version
	result.Audience = v.Audience
	result.Recipients = v.Recipients
	for _, item := range v.Members {
		result.Members = append(result.Members, castChatAudienceMember(item))
	}
	return result
}

// castSharedChat projects a shared conversation without execution controls.
// castSharedChat передаёт переписку без управления исполнением.
func castSharedChat(v entity.SharedChat) *controlplanev1.SharedChat {
	result := &controlplanev1.SharedChat{}
	result.SessionRef = v.SessionRef
	result.ProjectRef = v.ProjectRef
	result.ProjectName = v.ProjectName
	result.Title = v.Title
	result.Author = v.Author
	result.Agent = v.Agent
	return result
}

// castSharedChatMessage projects only the visible text of one message.
// castSharedChatMessage передаёт только доступный текст сообщения.
func castSharedChatMessage(v entity.SharedChatMessage) *controlplanev1.SharedChatMessage {
	result := &controlplanev1.SharedChatMessage{}
	result.Ref = v.Ref
	result.Actor = v.Actor
	result.FromUser = v.FromUser
	result.Text = v.Text
	result.OccurredAt = v.OccurredAt
	return result
}

// castSharedChatPage projects one ordered page with an optional cursor.
// castSharedChatPage передаёт страницу с курсором.
func castSharedChatPage(v entity.SharedChatPage) *controlplanev1.SharedChatPage {
	result := &controlplanev1.SharedChatPage{CanOverview: v.CanOverview}
	for _, item := range v.Items {
		result.Items = append(result.Items, castSharedChat(item))
	}
	result.NextCursor = v.NextCursor
	return result
}

// castSharedChatHistory projects the current text window and its origin.
// castSharedChatHistory передаёт видимую часть диалога и её источник.
func castSharedChatHistory(v entity.SharedChatHistory) *controlplanev1.SharedChatHistory {
	result := &controlplanev1.SharedChatHistory{}
	result.Chat = castSharedChat(v.Chat)
	for _, item := range v.Items {
		result.Items = append(result.Items, castSharedChatMessage(item))
	}
	result.NextCursor = v.NextCursor
	return result
}

// ListSharedChats Returns only personal chats currently shared with the actor.
// ListSharedChats Возвращает только личные чаты, доступные читателю.
func (server *Server) ListSharedChats(ctx context.Context, request *controlplanev1.ListSharedChatsRequest) (*controlplanev1.ListSharedChatsResponse, error) {
	return queryResponse(ctx, controlplanev1.PlatformQueryService_ListSharedChats_FullMethodName, func(p value.Principal) (*controlplanev1.ListSharedChatsResponse, error) {
		data, err := server.service.ListSharedChats(ctx, p, request.GetSearch(), request.GetCursor(), request.GetProjectRef(), request.GetOverview())
		if err != nil {
			return nil, err
		}
		return &controlplanev1.ListSharedChatsResponse{Page: castSharedChatPage(data)}, nil
	})
}

// ReadSharedChat Reads a page of conversation text without granting execution access.
// ReadSharedChat Читает страницу переписки без прав на исполнение.
func (server *Server) ReadSharedChat(ctx context.Context, request *controlplanev1.ReadSharedChatRequest) (*controlplanev1.ReadSharedChatResponse, error) {
	return queryResponse(ctx, controlplanev1.PlatformQueryService_ReadSharedChat_FullMethodName, func(p value.Principal) (*controlplanev1.ReadSharedChatResponse, error) {
		data, err := server.service.ReadSharedChat(ctx, p, request.GetSessionRef(), request.GetCursor(), request.GetOverview())
		if err != nil {
			return nil, err
		}
		return &controlplanev1.ReadSharedChatResponse{History: castSharedChatHistory(data)}, nil
	})
}

// GetChatShare Reads the audience of the author's personal chat.
// GetChatShare Показывает автору аудиторию личного чата.
func (server *Server) GetChatShare(ctx context.Context, request *controlplanev1.GetChatShareRequest) (*controlplanev1.GetChatShareResponse, error) {
	return queryResponse(ctx, controlplanev1.PlatformQueryService_GetChatShare_FullMethodName, func(p value.Principal) (*controlplanev1.GetChatShareResponse, error) {
		data, err := server.service.GetChatShare(ctx, p, request.GetSessionRef())
		if err != nil {
			return nil, err
		}
		return &controlplanev1.GetChatShareResponse{Share: castChatShare(data)}, nil
	})
}

// ReplaceChatShare Replaces an author's audience at the expected version.
// ReplaceChatShare Заменяет аудиторию автора по ожидаемой версии.
func (server *Server) ReplaceChatShare(ctx context.Context, request *controlplanev1.ReplaceChatShareRequest) (*controlplanev1.ReplaceChatShareResponse, error) {
	return principalResponse(ctx, controlplanev1.PlatformCommandService_ReplaceChatShare_FullMethodName, principal, func(p value.Principal) (*controlplanev1.ReplaceChatShareResponse, error) {
		data, err := server.service.ReplaceChatShare(ctx, p, request.GetSessionRef(), mutation(request.GetMutation()), request.GetAudience(), request.GetRecipients())
		if err != nil {
			return nil, err
		}
		return &controlplanev1.ReplaceChatShareResponse{Share: castChatShare(data)}, nil
	})
}
