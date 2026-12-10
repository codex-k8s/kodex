package mattermost

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/libs/go/integrationpackage"
	"github.com/mattermost/mattermost/server/public/model"
)

// ErrNotificationNotAdmitted marks a refused or replayed Begin. The adapter will not send or settle the attempt as a new effect.
// ErrNotificationNotAdmitted обозначает отказ или повтор Begin; адаптер не отправляет сообщение и не закрывает его как новый эффект.
var ErrNotificationNotAdmitted = errors.New("mattermost notification was not admitted")

// NotificationBegin calls the owner for the exact prepared destination under the current fenced lease.
// NotificationBegin вызывает владельца для точного подготовленного назначения под действующей арендой.
type NotificationBegin func(context.Context, *cp.BeginInteractionDeliveryRequest) (*cp.BeginInteractionDeliveryResponse, error)

// DeliverNotification sends one closed template through the existing credential client after fresh owner admission.
// DeliverNotification отправляет один закрытый шаблон штатным клиентом реквизитов после свежего допуска владельца.
func (adapter *Adapter) DeliverNotification(ctx context.Context, claim *cp.InteractionDeliveryClaim, begin NotificationBegin) (receipt *cp.MattermostNotificationReceipt, resultErr error) {
	dispatched := false
	defer func() {
		if resultErr != nil && !dispatched && !errors.Is(resultErr, ErrNotificationNotAdmitted) {
			resultErr = &noEffectError{cause: resultErr}
		}
	}()
	pin := claim.GetMattermostNotification()
	if claim.GetCapabilityKey() != integrationpackage.MattermostNotificationKey || pin == nil || begin == nil ||
		claim.GetTelegram() != nil || claim.GetApprovalGateRef() != "" || claim.GetGateRef() != "" ||
		claim.GetAcceptanceReceiptRef() != "" || claim.GetTemplateData().GetFields() != nil && len(claim.GetTemplateData().GetFields()) != 0 ||
		pin.GetExpiresAt() == nil || pin.GetExpiresAt().CheckValid() != nil || !time.Now().Before(pin.GetExpiresAt().AsTime()) {
		return nil, errConfiguration
	}
	snapshot := integrationpackage.MattermostNotificationSnapshot{
		SubscriptionRef: pin.GetSubscriptionRef(), SubscriptionVersion: pin.GetSubscriptionVersion(),
		ScopeDigest: pin.GetScopeDigest(), EventType: pin.GetEventType(), ProjectRef: pin.GetProjectRef(), RunRef: pin.GetRunRef(),
		GateRef: pin.GetGateRef(), PublicOrigin: pin.GetPublicOrigin(), BotUserID: pin.GetBotUserId(), RecipientUserID: pin.GetRecipientUserId(),
		TeamID: pin.GetTeamId(), ChannelID: pin.GetChannelId(), BindingTeamID: pin.GetBindingTeamId(), BindingChannelID: pin.GetBindingChannelId(),
		ExpiresAt: pin.GetExpiresAt().AsTime(),
	}
	digest, err := integrationpackage.MattermostNotificationDigest(snapshot)
	if err != nil || digest != pin.GetInputDigest() {
		return nil, errConfiguration
	}
	if _, err := adapter.claimDefinition(claim.GetDefinitionPackage(), claim.GetDefinitionKey(), claim.GetDefinitionVersion(), claim.GetDefinitionDigest()); err != nil {
		return nil, err
	}
	client, _, projectChannel, closeClient, err := adapter.client(ctx, claim)
	if err != nil {
		return nil, err
	}
	defer closeClient()
	if projectChannel.Type != model.ChannelTypeOpen && projectChannel.Type != model.ChannelTypePrivate {
		return nil, errResponse
	}
	botID, err := readNotificationBot(ctx, client, snapshot.BotUserID)
	if err != nil {
		return nil, err
	}
	channelID := projectChannel.Id
	if snapshot.RecipientUserID != "" {
		if projectChannel.TeamId != snapshot.BindingTeamID || projectChannel.Id != snapshot.BindingChannelID || botID == snapshot.RecipientUserID {
			return nil, errResponse
		}
		if err := readNotificationRecipient(ctx, client, snapshot.RecipientUserID); err != nil {
			return nil, err
		}
		channelID = snapshot.ChannelID
		if channelID != "" {
			channel, _, err := client.GetChannel(ctx, channelID)
			if err != nil {
				return nil, classify(err)
			}
			if err := verifyNotificationDirectChannel(ctx, client, channel, channelID, botID, snapshot.RecipientUserID); err != nil {
				return nil, err
			}
		}
	} else if (snapshot.TeamID != "" && projectChannel.TeamId != snapshot.TeamID) ||
		(snapshot.ChannelID != "" && projectChannel.Id != snapshot.ChannelID) {
		return nil, errResponse
	}
	lease := claim.GetLease()
	admission, err := begin(ctx, &cp.BeginInteractionDeliveryRequest{DeliveryRef: claim.GetDeliveryRef(),
		LeaseRef: lease.GetRef(), Fence: lease.GetFence(), Generation: lease.GetGeneration(), InputDigest: digest,
		MattermostNotification: &cp.MattermostNotificationObservation{
			BotUserId: botID, TeamId: projectChannel.TeamId, ChannelId: channelID, ProjectChannelId: projectChannel.Id},
	})
	if err != nil || admission == nil || admission.GetDeliveryRef() != claim.GetDeliveryRef() ||
		admission.GetInputDigest() != digest || !admission.GetAllowed() || admission.GetAlreadyStarted() {
		return nil, ErrNotificationNotAdmitted
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if channelID == "" {
		dispatched = true
		channel, err := resolveNotificationDirectChannel(ctx, client, botID, snapshot.RecipientUserID)
		if err != nil {
			return nil, err
		}
		channelID = channel.Id
	}
	dispatched = true
	postID, _, err := createPostBound(ctx, client, channelID, "", notificationMessage(snapshot, claim.GetLocale()), nil, botID)
	if err != nil {
		return nil, err
	}
	return &cp.MattermostNotificationReceipt{BotUserId: botID, TeamId: projectChannel.TeamId, ChannelId: channelID, PostId: postID}, nil
}

// notificationMessage renders a fixed status and a guarded Kodex link without interpolating user-controlled prose.
// notificationMessage показывает фиксированный статус и защищённую ссылку Kodex без пользовательского текста.
func notificationMessage(snapshot integrationpackage.MattermostNotificationSnapshot, locale string) string {
	status := map[string]string{"FINISHED": "Work finished.", "FAILED": "Work ended with an error.",
		"HUMAN_GATE": "Your decision is needed.", "TEST": "Test notification from Kodex."}[snapshot.EventType]
	label := "Open in Kodex"
	if strings.HasPrefix(strings.ToLower(locale), "ru") {
		status = map[string]string{"FINISHED": "Работа завершена.", "FAILED": "Работа завершилась с ошибкой.",
			"HUMAN_GATE": "Требуется ваше решение.", "TEST": "Тестовое уведомление Kodex."}[snapshot.EventType]
		label = "Открыть в Kodex"
	}
	link := snapshot.PublicOrigin + "/projects/" + snapshot.ProjectRef
	if snapshot.RunRef != "" {
		link += "/runs/" + snapshot.RunRef + "?chat=1"
	}
	return fmt.Sprintf("%s\n\n[%s](%s)", status, label, link)
}
