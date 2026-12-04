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

// personalTelegramChatID validates the exact signed decimal string without a lossy numeric conversion in the browser.
// personalTelegramChatID проверяет точную десятичную строку со знаком без потери точности в браузере.
func personalTelegramChatID(raw string) bool {
	chat, err := strconv.ParseInt(raw, 10, 64)
	return err == nil && chat != 0 && chat >= -integrationpackage.TelegramMaximumIdentifier &&
		chat <= integrationpackage.TelegramMaximumIdentifier && strconv.FormatInt(chat, 10) == raw
}

// decodePersonalTelegramDestination admits the two exact field names and never returns user input in a diagnostic.
// decodePersonalTelegramDestination принимает два точных имени полей и не возвращает их содержимое в диагностике.
func decodePersonalTelegramDestination(r *http.Request) (generated.PersonalTelegramDestinationInput, bool) {
	var input generated.PersonalTelegramDestinationInput
	if r.Body == nil {
		return input, false
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, 1025))
	defer clear(raw)
	var fields map[string]json.RawMessage
	if err != nil || len(raw) > 1024 || internalrpcauth.DecodeStrictJSON(raw, &fields) != nil || fields == nil {
		return input, false
	}
	defer func() {
		for _, field := range fields {
			clear(field)
		}
	}()
	for key := range fields {
		if key != "chatId" && key != "botToken" {
			return input, false
		}
	}
	if internalrpcauth.DecodeStrictJSON(raw, &input) != nil || !personalTelegramChatID(input.ChatId) {
		return input, false
	}
	if _, included := fields["botToken"]; included {
		if input.BotToken == nil {
			return input, false
		}
		if _, err := integrationpackage.ParseTelegramBotTokenID(*input.BotToken); err != nil {
			return input, false
		}
	}
	return input, true
}

// personalTelegramDestinationView translates a checked owner result into a closed public response shape with no credential data.
// personalTelegramDestinationView преобразует проверенный ответ владельца в закрытую публичную форму без учётных данных.
func personalTelegramDestinationView(row *cp.PersonalTelegramDestination, projectRef string) (generated.PersonalTelegramDestination, bool) {
	var state generated.PersonalTelegramDestinationState
	switch row.GetState() {
	case cp.PersonalTelegramDestinationState_PERSONAL_TELEGRAM_DESTINATION_STATE_CHECKING:
		state = generated.PersonalTelegramDestinationStateCHECKING
	case cp.PersonalTelegramDestinationState_PERSONAL_TELEGRAM_DESTINATION_STATE_READY:
		state = generated.PersonalTelegramDestinationStateREADY
	case cp.PersonalTelegramDestinationState_PERSONAL_TELEGRAM_DESTINATION_STATE_CHECK_FAILED:
		state = generated.PersonalTelegramDestinationStateCHECKFAILED
	case cp.PersonalTelegramDestinationState_PERSONAL_TELEGRAM_DESTINATION_STATE_DISABLED:
		state = generated.PersonalTelegramDestinationStateDISABLED
	default:
		return generated.PersonalTelegramDestination{}, false
	}
	if row.GetProjectRef() != projectRef || !opaqueHTTPReference.MatchString(row.GetConnectionRef()) ||
		row.GetVersion() < 1 || row.GetVersion() > 9007199254740991 || !personalTelegramChatID(row.GetChatId()) ||
		row.GetCredentialConfigured() != (state != generated.PersonalTelegramDestinationStateDISABLED) {
		return generated.PersonalTelegramDestination{}, false
	}
	return generated.PersonalTelegramDestination{ProjectRef: projectRef, ConnectionRef: row.GetConnectionRef(),
		Version: row.GetVersion(), State: state, ChatId: row.GetChatId(), CredentialConfigured: row.GetCredentialConfigured()}, true
}

// GetPersonalTelegramDestination resolves the signed project and distinguishes an empty setup from an invalid upstream response.
// GetPersonalTelegramDestination разрешает подписанный проект и отличает отсутствие настройки от неверного ответа владельца.
func (server *Server) GetPersonalTelegramDestination(w http.ResponseWriter, r *http.Request, ref generated.ProjectRef) {
	if r.URL.RawQuery != "" {
		writeLocalProblem(w, http.StatusBadRequest, telegramInvalidRequest, false)
		return
	}
	r, ok := withProjectReference(w, r, ref)
	if !ok {
		return
	}
	response, err := server.control.Query.GetPersonalTelegramDestination(r.Context(), &cp.GetPersonalTelegramDestinationRequest{ProjectRef: ref})
	if err != nil {
		writeRPCProblem(w, err)
		return
	}
	if response == nil {
		writeLocalProblem(w, http.StatusBadGateway, telegramInvalidUpstream, false)
		return
	}
	data := generated.PersonalTelegramDestinationReadback{}
	if response.Destination != nil {
		view, valid := personalTelegramDestinationView(response.Destination, ref)
		if !valid {
			writeLocalProblem(w, http.StatusBadGateway, telegramInvalidUpstream, false)
			return
		}
		data.Destination = &view
	}
	writeTelegramData(w, data)
}

// personalTelegramDestinationMutation validates one key and one optional strong version before
// the command or credential decode. No query parameter selects a different owner.
// personalTelegramDestinationMutation проверяет единственный ключ и допустимую версию
// до команды и декодирования реквизитов. Query-параметры не выбирают другого владельца.
func personalTelegramDestinationMutation(w http.ResponseWriter, r *http.Request, key string, etag *string) (*cp.MutationContext, bool) {
	if r.URL.RawQuery != "" || !httpIdempotencyKey.MatchString(key) || len(r.Header.Values("Idempotency-Key")) != 1 ||
		len(r.Header.Values("If-Match")) > 1 {
		writeLocalProblem(w, http.StatusBadRequest, telegramInvalidRequest, false)
		return nil, false
	}
	if etag != nil {
		return requireVersionedMutation(w, key, *etag)
	}
	return requireMutation(w, key, "")
}

// ConfigurePersonalTelegramDestination forwards only project, chat and optional secret bytes
// and verifies the returned checking receipt before replying.
// ConfigurePersonalTelegramDestination передаёт только проект, чат и необязательные реквизиты,
// затем проверяет квитанцию постановки проверки.
func (server *Server) ConfigurePersonalTelegramDestination(w http.ResponseWriter, r *http.Request, ref generated.ProjectRef, params generated.ConfigurePersonalTelegramDestinationParams) {
	mutation, ok := personalTelegramDestinationMutation(w, r, params.IdempotencyKey, params.IfMatch)
	if !ok {
		return
	}
	r, ok = withProjectReference(w, r, ref)
	if !ok {
		return
	}
	input, ok := decodePersonalTelegramDestination(r)
	if !ok {
		writeLocalProblem(w, http.StatusBadRequest, telegramInvalidRequest, false)
		return
	}
	request := &cp.ConfigurePersonalTelegramDestinationRequest{ProjectRef: ref, ChatId: input.ChatId, Mutation: mutation}
	if input.BotToken != nil {
		request.BotToken = []byte(*input.BotToken)
		defer clear(request.BotToken)
	}
	response, err := server.control.Command.ConfigurePersonalTelegramDestination(r.Context(), request)
	if err != nil {
		writeRPCProblem(w, err)
		return
	}
	view, ok := personalTelegramDestinationView(response.GetDestination(), ref)
	if !ok || view.ChatId != input.ChatId || view.State != generated.PersonalTelegramDestinationStateCHECKING {
		writeLocalProblem(w, http.StatusBadGateway, telegramInvalidUpstream, false)
		return
	}
	w.Header().Set("ETag", `"`+strconv.FormatInt(view.Version, 10)+`"`)
	writeTelegramData(w, view)
}

// RevokePersonalTelegramDestination disables the exact current version without accepting a body or an owner selector.
// RevokePersonalTelegramDestination отключает точную текущую версию без тела запроса либо поля выбора владельца.
func (server *Server) RevokePersonalTelegramDestination(w http.ResponseWriter, r *http.Request, ref generated.ProjectRef, params generated.RevokePersonalTelegramDestinationParams) {
	if r.ContentLength != 0 {
		writeLocalProblem(w, http.StatusBadRequest, telegramInvalidRequest, false)
		return
	}
	mutation, ok := personalTelegramDestinationMutation(w, r, params.IdempotencyKey, &params.IfMatch)
	if !ok {
		return
	}
	r, ok = withProjectReference(w, r, ref)
	if !ok {
		return
	}
	response, err := server.control.Command.RevokePersonalTelegramDestination(r.Context(), &cp.RevokePersonalTelegramDestinationRequest{ProjectRef: ref, Mutation: mutation})
	if err != nil {
		writeRPCProblem(w, err)
		return
	}
	view, ok := personalTelegramDestinationView(response.GetDestination(), ref)
	if !ok || view.State != generated.PersonalTelegramDestinationStateDISABLED {
		writeLocalProblem(w, http.StatusBadGateway, telegramInvalidUpstream, false)
		return
	}
	w.Header().Set("ETag", `"`+strconv.FormatInt(view.Version, 10)+`"`)
	writeTelegramData(w, view)
}
