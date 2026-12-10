package grpc

import (
	"context"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/libs/go/integrationpackage"
	port "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// castMattermostSubscription excludes the external recipient and all projected credentials.
// castMattermostSubscription исключает внешнего получателя и все спроецированные реквизиты.
func castMattermostSubscription(item entity.MattermostSubscription) *cp.MattermostSubscription {
	return &cp.MattermostSubscription{Ref: item.Ref, ProjectRef: item.ProjectRef, ConnectionRef: item.ConnectionRef,
		Version: item.Version, State: item.State, EventTypes: item.EventTypes, Personal: item.Personal, Enabled: item.Enabled,
		UpdatedAt: timestamppb.New(item.UpdatedAt)}
}

// GetMattermostSubscription reads only the checked actor's requested project and audience.
// GetMattermostSubscription читает только проект и аудиторию проверенного пользователя.
func (server *Server) GetMattermostSubscription(ctx context.Context, request *cp.GetMattermostSubscriptionRequest) (*cp.GetMattermostSubscriptionResponse, error) {
	p, err := principal(ctx, cp.PlatformQueryService_GetMattermostSubscription_FullMethodName)
	if err != nil {
		return nil, err
	}
	item, canManage, err := server.service.GetMattermostSubscription(ctx, p, request.GetProjectRef(), request.GetPersonal())
	if err != nil {
		return nil, transportError(err)
	}
	out := &cp.GetMattermostSubscriptionResponse{CanManage: canManage, Personal: request.GetPersonal()}
	if item != nil {
		out.Subscription = castMattermostSubscription(*item)
		if item.State == "ACTIVE" {
			out.LaunchChannels = []*cp.RunNotificationChannel{{Ref: item.Ref, Kind: "MATTERMOST"}}
		}
	}
	return out, nil
}

// ConfigureMattermostSubscription hands the typed proposal to its exact owner command.
// ConfigureMattermostSubscription передаёт типизированное предложение точной команде владельца.
func (server *Server) ConfigureMattermostSubscription(ctx context.Context, request *cp.ConfigureMattermostSubscriptionRequest) (*cp.ConfigureMattermostSubscriptionResponse, error) {
	p, err := principal(ctx, cp.PlatformCommandService_ConfigureMattermostSubscription_FullMethodName)
	if err != nil {
		return nil, err
	}
	result, err := server.service.ConfigureMattermostSubscription(ctx, p, mutation(request.GetMutation()), port.MattermostSubscriptionConfigure{
		ProjectRef: request.GetProjectRef(), ConnectionRef: request.GetConnectionRef(), Action: request.GetAction(),
		EventTypes: request.GetEventTypes(), Personal: request.GetPersonal(), RecipientUserID: request.GetRecipientUserId(),
	})
	if err != nil {
		return nil, transportError(err)
	}
	return &cp.ConfigureMattermostSubscriptionResponse{Subscription: castMattermostSubscription(result)}, nil
}

// castMattermostNotificationPin materializes the private delivery input and digest for its leased worker.
// castMattermostNotificationPin материализует закрытый ввод и дайджест для исполнителя аренды.
func castMattermostNotificationPin(input integrationpackage.MattermostNotificationSnapshot, digest string) *cp.MattermostNotificationPin {
	return &cp.MattermostNotificationPin{SubscriptionRef: input.SubscriptionRef, SubscriptionVersion: input.SubscriptionVersion,
		ScopeDigest: input.ScopeDigest, InputDigest: digest, EventType: input.EventType, ProjectRef: input.ProjectRef,
		RunRef: input.RunRef, GateRef: input.GateRef, PublicOrigin: input.PublicOrigin, BotUserId: input.BotUserID,
		RecipientUserId: input.RecipientUserID, TeamId: input.TeamID, ChannelId: input.ChannelID,
		BindingTeamId: input.BindingTeamID, BindingChannelId: input.BindingChannelID, ExpiresAt: timestamppb.New(input.ExpiresAt)}
}
