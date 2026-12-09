package grpc

import (
	"context"

	controlplanev1 "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// ListChatPins resolves the exact method principal and returns current eligible pins.
// ListChatPins разрешает субъекта точного метода и возвращает доступные закрепления.
func (server *Server) ListChatPins(ctx context.Context, _ *controlplanev1.ListChatPinsRequest) (*controlplanev1.ListChatPinsResponse, error) {
	return queryResponse(ctx, controlplanev1.PlatformQueryService_ListChatPins_FullMethodName, func(p value.Principal) (*controlplanev1.ListChatPinsResponse, error) {
		page, err := server.service.ListChatPins(ctx, p)
		if err != nil {
			return nil, err
		}
		return &controlplanev1.ListChatPinsResponse{Pins: castChatPinPage(page)}, nil
	})
}

// ReplaceChatPins binds one complete authorized replacement to the command principal and
// forwards only candidate locators, the version and the replay key.
// ReplaceChatPins связывает полную замену с субъектом команды и передаёт только локаторы,
// версию и ключ повтора.
func (server *Server) ReplaceChatPins(ctx context.Context, request *controlplanev1.ReplaceChatPinsRequest) (*controlplanev1.ReplaceChatPinsResponse, error) {
	return principalResponse(ctx, controlplanev1.PlatformCommandService_ReplaceChatPins_FullMethodName, principal, func(p value.Principal) (*controlplanev1.ReplaceChatPinsResponse, error) {
		items := make([]entity.ChatPinIdentity, 0, len(request.GetItems()))
		for _, pin := range request.GetItems() {
			items = append(items, entity.ChatPinIdentity{Kind: pin.GetKind(), Ref: pin.GetRef(), ProjectRef: pin.GetProjectRef(), WorkRef: pin.GetWorkRef()})
		}
		page, err := server.service.ReplaceChatPins(ctx, p, mutation(request.GetMutation()), items)
		if err != nil {
			return nil, err
		}
		return &controlplanev1.ReplaceChatPinsResponse{Pins: castChatPinPage(page)}, nil
	})
}

// castChatPinPage maps the owner-resolved labels and stable navigation references.
// castChatPinPage отображает проверенные названия и устойчивые ссылки навигации.
func castChatPinPage(page entity.ChatPinPage) *controlplanev1.ChatPinPage {
	result := &controlplanev1.ChatPinPage{Version: page.Version}
	for _, pin := range page.Items {
		result.Items = append(result.Items, &controlplanev1.ChatPin{
			Kind: pin.Kind, Ref: pin.Ref, ProjectRef: pin.ProjectRef, WorkRef: pin.WorkRef,
			Title: pin.Title, ProjectName: pin.ProjectName,
		})
	}
	return result
}
