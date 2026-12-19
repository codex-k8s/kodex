package grpc

import (
	"context"

	controlplanev1 "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	platformrepo "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/query"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// ListWorkMessages projects inputs from the work owner after resolving the signed actor.
// ListWorkMessages возвращает сообщения владельца работы после разрешения субъекта.
func (server *Server) ListWorkMessages(ctx context.Context, request *controlplanev1.ListWorkMessagesRequest) (*controlplanev1.ListWorkMessagesResponse, error) {
	return queryResponse(ctx, controlplanev1.PlatformQueryService_ListWorkMessages_FullMethodName, func(p value.Principal) (*controlplanev1.ListWorkMessagesResponse, error) {
		items, err := server.service.ListWorkMessages(ctx, p, query.Filter{
			ResourceRef: request.GetRunRef(), AfterSequence: request.GetAfterSequence(), Limit: request.GetLimit(),
		})
		if err != nil {
			return nil, err
		}
		return &controlplanev1.ListWorkMessagesResponse{Messages: castResponseItems(items, castWorkMessage)}, nil
	})
}

// SendWorkMessage forwards user selectors and a mutation key under the exact signed method.
// SendWorkMessage передаёт пользовательские селекторы и ключ точного метода.
func (server *Server) SendWorkMessage(ctx context.Context, request *controlplanev1.SendWorkMessageRequest) (*controlplanev1.SendWorkMessageResponse, error) {
	return principalResponse(ctx, controlplanev1.PlatformCommandService_SendWorkMessage_FullMethodName, principal, func(p value.Principal) (*controlplanev1.SendWorkMessageResponse, error) {
		input := platformrepo.WorkMessageInput{
			RunRef: request.GetRunRef(), Mode: request.GetMode(), Text: request.GetText(), SessionRefs: request.GetSessionRefs(),
			AttachmentSetRef: request.GetAttachmentSetRef(),
		}
		change := mutation(request.GetMutation())
		if request.GetAttachmentPreflight() {
			preflight, err := server.service.PreflightWorkMessageAttachments(ctx, p, change, input)
			if err != nil {
				return nil, err
			}
			return &controlplanev1.SendWorkMessageResponse{Preflight: &controlplanev1.WorkMessageAttachmentPreflight{
				Reason: preflight.Reason, Recipients: castResponseItems(preflight.Recipients, castWorkMessageRecipient),
			}}, nil
		}
		result, err := server.service.SendWorkMessage(ctx, p, change, input)
		if err != nil {
			return nil, err
		}
		return &controlplanev1.SendWorkMessageResponse{Message: castWorkMessage(result)}, nil
	})
}

// CancelWorkMessage passes an expected version and exact locators to the author-bound owner command.
// CancelWorkMessage передаёт версию и точные локаторы команде автора.
func (server *Server) CancelWorkMessage(ctx context.Context, request *controlplanev1.CancelWorkMessageRequest) (*controlplanev1.CancelWorkMessageResponse, error) {
	return principalResponse(ctx, controlplanev1.PlatformCommandService_CancelWorkMessage_FullMethodName, principal, func(p value.Principal) (*controlplanev1.CancelWorkMessageResponse, error) {
		result, err := server.service.CancelWorkMessage(ctx, p, mutation(request.GetMutation()), request.GetRunRef(), request.GetMessageRef())
		if err != nil {
			return nil, err
		}
		return &controlplanev1.CancelWorkMessageResponse{Message: castWorkMessage(result)}, nil
	})
}

// ClaimSessionDelivery returns only the native intent admitted by the exact worker lease.
// ClaimSessionDelivery возвращает намерение, принятое для точной аренды исполнителя.
func (server *Server) ClaimSessionDelivery(ctx context.Context, request *controlplanev1.ClaimSessionDeliveryRequest) (*controlplanev1.ClaimSessionDeliveryResponse, error) {
	return principalResponse(ctx, controlplanev1.RuntimeWorkService_ClaimSessionDelivery_FullMethodName, principal, func(p value.Principal) (*controlplanev1.ClaimSessionDeliveryResponse, error) {
		item, err := server.service.ClaimSessionDelivery(ctx, p, command.LeaseInput{
			LeaseRef: request.GetLeaseRef(), Fence: request.GetFence(), Generation: request.GetGeneration(),
		})
		if err != nil {
			return nil, err
		}
		result := &controlplanev1.ClaimSessionDeliveryResponse{}
		if item != nil {
			result.Intent = &controlplanev1.SessionDeliveryIntent{
				Ref: item.Ref, SessionRef: item.SessionRef, NativeId: item.NativeID, Mode: item.Mode, NativeMode: item.NativeMode,
				Text: item.Text, Revision: item.Revision, ClaimToken: item.ClaimToken, ReadbackOnly: item.ReadbackOnly,
			}
			for _, attachment := range item.Attachments {
				result.Intent.Attachments = append(result.Intent.Attachments, &controlplanev1.SessionDeliveryAttachment{
					Ref: attachment.Ref, Name: attachment.Name, MediaType: attachment.MediaType, Sha256: attachment.SHA256,
					SizeBytes: attachment.SizeBytes, Revision: attachment.Revision,
				})
			}
		}
		return result, nil
	})
}

// AuthorizeSessionDeliveries checks all submitted native IDs against one actual owner lease.
// AuthorizeSessionDeliveries проверяет native ID по одной действующей аренде владельца.
func (server *Server) AuthorizeSessionDeliveries(ctx context.Context, request *controlplanev1.AuthorizeSessionDeliveriesRequest) (*controlplanev1.AuthorizeSessionDeliveriesResponse, error) {
	return principalResponse(ctx, controlplanev1.RuntimeWorkService_AuthorizeSessionDeliveries_FullMethodName, principal, func(p value.Principal) (*controlplanev1.AuthorizeSessionDeliveriesResponse, error) {
		lease := command.LeaseInput{LeaseRef: request.GetLeaseRef(), Fence: request.GetFence(), Generation: request.GetGeneration()}
		if err := server.service.AuthorizeSessionDeliveries(ctx, p, lease, request.GetPurpose(), request.GetNativeIds()); err != nil {
			return nil, err
		}
		return &controlplanev1.AuthorizeSessionDeliveriesResponse{}, nil
	})
}

// RecordSessionDelivery submits a native observation with its exact runtime lease and claim pins.
// RecordSessionDelivery передаёт наблюдение с точной арендой среды исполнения.
func (server *Server) RecordSessionDelivery(ctx context.Context, request *controlplanev1.RecordSessionDeliveryRequest) (*controlplanev1.RecordSessionDeliveryResponse, error) {
	return principalResponse(ctx, controlplanev1.RuntimeWorkService_RecordSessionDelivery_FullMethodName, principal, func(p value.Principal) (*controlplanev1.RecordSessionDeliveryResponse, error) {
		err := server.service.RecordSessionDelivery(ctx, p, command.LeaseInput{
			LeaseRef: request.GetLeaseRef(), Fence: request.GetFence(), Generation: request.GetGeneration(),
		}, runtimecontract.SessionDeliveryReceipt{
			Ref: request.GetDeliveryRef(), ClaimToken: request.GetClaimToken(), NativeID: request.GetNativeId(),
			State: request.GetState(), Reason: request.GetReason(),
		})
		if err != nil {
			return nil, err
		}
		return &controlplanev1.RecordSessionDeliveryResponse{}, nil
	})
}

// castWorkMessage presents one user message and safe states of its recipients.
// castWorkMessage отображает одно сообщение и безопасные состояния адресатов.
func castWorkMessage(item entity.WorkMessage) *controlplanev1.WorkMessage {
	return &controlplanev1.WorkMessage{
		Ref: item.Ref, RootRunRef: item.RootRunRef, Sequence: item.Sequence, Version: item.Version, AuthorName: item.AuthorName,
		Text: item.Text, Mode: item.Mode, CreatedAt: timestamp(item.CreatedAt), Mine: item.Mine,
		AttachmentSetRef: item.AttachmentSetRef, Recipients: castResponseItems(item.Recipients, castWorkMessageRecipient),
	}
}

// castWorkMessageRecipient preserves the safe closed delivery state for the browser.
// castWorkMessageRecipient передаёт безопасное состояние доставки в браузер.
func castWorkMessageRecipient(item entity.WorkMessageRecipient) *controlplanev1.WorkMessageRecipient {
	return &controlplanev1.WorkMessageRecipient{
		SessionRef: item.SessionRef, Title: item.Title, State: item.State, Reason: item.Reason,
	}
}
