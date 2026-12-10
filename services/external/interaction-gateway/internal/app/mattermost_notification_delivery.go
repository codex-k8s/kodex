package app

import (
	"context"
	"errors"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/services/external/interaction-gateway/internal/mattermost"
)

// mattermostNotificationSender exposes only the closed notification path and its owner callback.
// mattermostNotificationSender открывает только закрытую доставку уведомлений и вызов владельца.
type mattermostNotificationSender interface {
	// DeliverNotification returns one exact provider receipt after admission and dispatch.
	// DeliverNotification возвращает одну точную квитанцию поставщика после допуска и отправки.
	DeliverNotification(context.Context, *cp.InteractionDeliveryClaim, mattermost.NotificationBegin) (*cp.MattermostNotificationReceipt, error)
}

// processMattermostNotification settles one leased notification without reissuing an uncertain post.
// processMattermostNotification закрывает одну доставку по аренде без повтора неопределённой отправки.
func processMattermostNotification(ctx context.Context, control cp.InteractionWorkServiceClient, adapter mattermostNotificationSender, claim *cp.InteractionDeliveryClaim, config Config) error {
	operation, cancel, err := deliveryContext(ctx, claim, config.RequestTimeout)
	if err != nil {
		return err
	}
	receipt, sendErr := adapter.DeliverNotification(operation, claim, func(ctx context.Context, request *cp.BeginInteractionDeliveryRequest) (*cp.BeginInteractionDeliveryResponse, error) {
		return control.BeginInteractionDelivery(ctx, request)
	})
	cancel()
	if errors.Is(sendErr, mattermost.ErrNotificationNotAdmitted) {
		return nil
	}
	if sendErr == nil && receipt == nil || sendErr != nil && receipt != nil {
		return errDeliveryResponse
	}
	success, code := mattermost.Outcome(sendErr)
	noEffect := mattermost.ConfirmedNoEffect(sendErr)
	if receipt == nil {
		receipt = &cp.MattermostNotificationReceipt{}
	}
	lease := claim.GetLease()
	completion, cancel := context.WithTimeout(ctx, config.RequestTimeout)
	defer cancel()
	response, err := control.CompleteInteractionDelivery(completion, &cp.CompleteInteractionDeliveryRequest{
		Mutation:    &cp.MutationContext{IdempotencyKey: workCompletionKey(claim.GetDeliveryRef(), lease)},
		DeliveryRef: claim.GetDeliveryRef(), LeaseRef: lease.GetRef(), Fence: lease.GetFence(), Generation: lease.GetGeneration(),
		InputDigest: claim.GetMattermostNotification().GetInputDigest(), Success: success, ConfirmedNoEffect: noEffect,
		UnknownOutcome: !success && !noEffect, SafeErrorCode: code, MattermostNotificationReceipt: receipt,
	})
	if err != nil {
		return err
	}
	state := "SUCCEEDED"
	if !success && noEffect {
		state = "FAILED"
	} else if !success {
		state = "UNKNOWN_OUTCOME"
	}
	if response.GetDeliveryRef() != claim.GetDeliveryRef() || response.GetCoreRunAffected() || response.GetState() != state {
		return errDeliveryResponse
	}
	return nil
}
