package httptransport

import (
	"encoding/json"
	"io"
	"net/http"
	"strconv"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/libs/go/integrationpackage"
	"github.com/codex-k8s/kodex/libs/go/internalrpcauth"
	generated "github.com/codex-k8s/kodex/services/external/control-api-gateway/internal/transport/http/generated"
)

// GetMattermostSubscription resolves the signed project and returns only explicit safe notification fields.
// GetMattermostSubscription разрешает подписанный проект и возвращает явно заданные безопасные поля уведомлений.
func (server *Server) GetMattermostSubscription(w http.ResponseWriter, r *http.Request, ref generated.ProjectRef, params generated.GetMattermostSubscriptionParams) {
	audience, ok := telegramAudience(r, params.Audience, false)
	if !ok {
		writeLocalProblem(w, http.StatusBadRequest, telegramInvalidRequest, false)
		return
	}
	r, ok = withProjectReference(w, r, ref)
	if !ok {
		return
	}
	personal := audience == generated.TelegramSubscriptionAudiencePERSONAL
	response, err := server.control.Query.GetMattermostSubscription(r.Context(), &cp.GetMattermostSubscriptionRequest{ProjectRef: ref, Personal: personal})
	if err != nil {
		writeRPCProblem(w, err)
		return
	}
	if response == nil || response.GetPersonal() != personal || len(response.GetLaunchChannels()) > 1 {
		writeLocalProblem(w, http.StatusBadGateway, telegramInvalidUpstream, false)
		return
	}
	data := map[string]any{"audience": audience, "canManage": response.GetCanManage()}
	item := response.GetSubscription()
	if item != nil {
		view, valid := mattermostSubscriptionView(item, ref, personal)
		if !valid {
			writeLocalProblem(w, http.StatusBadGateway, telegramInvalidUpstream, false)
			return
		}
		data["subscription"] = view
	}
	if channels := response.GetLaunchChannels(); len(channels) == 1 {
		channel := channels[0]
		if item == nil || item.GetState() != "ACTIVE" || channel.GetRef() != item.GetRef() || channel.GetKind() != "MATTERMOST" {
			writeLocalProblem(w, http.StatusBadGateway, telegramInvalidUpstream, false)
			return
		}
		data["launchChannels"] = []map[string]string{{"ref": channel.GetRef(), "kind": channel.GetKind()}}
	}
	writeTelegramData(w, data)
}

// ConfigureMattermostSubscription accepts one explicit bounded action tied to an exact project and audience.
// ConfigureMattermostSubscription принимает одно ограниченное действие в точных проекте и аудитории.
func (server *Server) ConfigureMattermostSubscription(w http.ResponseWriter, r *http.Request, ref generated.ProjectRef, params generated.ConfigureMattermostSubscriptionParams) {
	audience, ok := telegramAudience(r, params.Audience, false)
	if !ok || !httpIdempotencyKey.MatchString(params.IdempotencyKey) || len(r.Header.Values("Idempotency-Key")) != 1 || len(r.Header.Values("If-Match")) > 1 {
		writeLocalProblem(w, http.StatusBadRequest, telegramInvalidRequest, false)
		return
	}
	r, ok = withProjectReference(w, r, ref)
	if !ok {
		return
	}
	personal := audience == generated.TelegramSubscriptionAudiencePERSONAL
	request, ok := readMattermostSubscriptionProposal(r, personal)
	if !ok {
		writeLocalProblem(w, http.StatusBadRequest, telegramInvalidRequest, false)
		return
	}
	if params.IfMatch == nil && request.GetAction() != "SAVE" {
		writeLocalProblem(w, http.StatusBadRequest, telegramInvalidRequest, false)
		return
	}
	mutation, ok := requireMutation(w, params.IdempotencyKey, stringValue(params.IfMatch))
	if !ok {
		return
	}
	if params.IfMatch != nil {
		mutation, ok = requireVersionedMutation(w, params.IdempotencyKey, *params.IfMatch)
		if !ok {
			return
		}
	}
	request.ProjectRef, request.Mutation = ref, mutation
	response, err := server.control.Command.ConfigureMattermostSubscription(r.Context(), request)
	if err != nil {
		writeRPCProblem(w, err)
		return
	}
	item := response.GetSubscription()
	view, valid := mattermostSubscriptionView(item, ref, personal)
	if !valid {
		writeLocalProblem(w, http.StatusBadGateway, telegramInvalidUpstream, false)
		return
	}
	w.Header().Set("ETag", strconv.Quote(strconv.FormatInt(item.GetVersion(), 10)))
	writeTelegramData(w, view)
}

// readMattermostSubscriptionProposal interprets strictly bounded JSON and never accepts actor authority or arbitrary text.
// readMattermostSubscriptionProposal разбирает ограниченный JSON без полей полномочий пользователя и произвольного текста.
func readMattermostSubscriptionProposal(r *http.Request, personal bool) (*cp.ConfigureMattermostSubscriptionRequest, bool) {
	if r.Body == nil {
		return nil, false
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, 4097))
	var fields map[string]json.RawMessage
	if err != nil || len(raw) > 4096 || internalrpcauth.DecodeStrictJSON(raw, &fields) != nil || fields == nil {
		return nil, false
	}
	for key := range fields {
		switch key {
		case "action", "connectionRef", "recipientUserId", "eventTypes":
		default:
			return nil, false
		}
	}
	var proposal struct {
		Action          string   `json:"action"`
		ConnectionRef   string   `json:"connectionRef"`
		RecipientUserID string   `json:"recipientUserId"`
		EventTypes      []string `json:"eventTypes"`
	}
	if internalrpcauth.DecodeStrictJSON(raw, &proposal) != nil {
		return nil, false
	}
	switch proposal.Action {
	case "SAVE":
		if (personal && (!integrationpackage.MattermostUserOrChannelID.MatchString(proposal.RecipientUserID) || len(fields) != 4)) ||
			(!personal && len(fields) != 3) || (!personal && proposal.RecipientUserID != "") ||
			!opaqueHTTPReference.MatchString(proposal.ConnectionRef) || !telegramPublicEvents(proposal.EventTypes) {
			return nil, false
		}
	case "TEST", "DISABLE":
		if len(fields) != 1 {
			return nil, false
		}
	default:
		return nil, false
	}
	return &cp.ConfigureMattermostSubscriptionRequest{Action: proposal.Action, ConnectionRef: proposal.ConnectionRef, EventTypes: proposal.EventTypes,
		RecipientUserId: proposal.RecipientUserID, Personal: personal}, true
}

// mattermostSubscriptionView builds an explicit public projection without unreviewed private transport values.
// mattermostSubscriptionView строит явную публичную проекцию без закрытых транспортных значений.
func mattermostSubscriptionView(item *cp.MattermostSubscription, projectRef string, personal bool) (map[string]any, bool) {
	if item == nil || item.GetProjectRef() != projectRef || item.GetPersonal() != personal ||
		!opaqueHTTPReference.MatchString(item.GetRef()) || !opaqueHTTPReference.MatchString(item.GetConnectionRef()) ||
		!validManagedVersion(item.GetVersion()) || !telegramPublicEvents(item.GetEventTypes()) ||
		item.GetUpdatedAt() == nil || item.GetUpdatedAt().CheckValid() != nil ||
		(item.GetState() == "DISABLED") == item.GetEnabled() {
		return nil, false
	}
	switch item.GetState() {
	case "ACTIVE", "CHECKING", "CHECK_REQUIRED", "CHECK_FAILED", "DISABLED":
	default:
		return nil, false
	}
	return map[string]any{"ref": item.GetRef(), "projectRef": item.GetProjectRef(), "connectionRef": item.GetConnectionRef(),
		"version": item.GetVersion(), "state": item.GetState(), "eventTypes": item.GetEventTypes(), "personal": personal,
		"enabled": item.GetEnabled(), "updatedAt": item.GetUpdatedAt().AsTime()}, true
}
