package httptransport

import (
	"net/http"

	controlplanev1 "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	generated "github.com/codex-k8s/kodex/services/external/control-api-gateway/internal/transport/http/generated"
	"google.golang.org/protobuf/proto"
)

// ListChatPins reads the authenticated actor's personal preference collection.
// ListChatPins читает персональную коллекцию проверенного пользователя.
func (server *Server) ListChatPins(w http.ResponseWriter, r *http.Request) {
	response, err := server.control.Query.ListChatPins(r.Context(), &controlplanev1.ListChatPinsRequest{})
	writeChatPinPage(w, response, response.GetPins(), err)
}

// ReplaceChatPins forwards bounded locators with If-Match and Idempotency-Key to their owner.
// ReplaceChatPins передаёт владельцу ограниченный список локаторов с If-Match и Idempotency-Key.
func (server *Server) ReplaceChatPins(w http.ResponseWriter, r *http.Request, parameters generated.ReplaceChatPinsParams) {
	const maxBytes = 32 << 10
	body, ok := decodeJSONWithLimit[generated.ReplaceChatPinsJSONRequestBody](w, r, maxBytes)
	if !ok {
		return
	}
	m, ok := requireMutation(w, parameters.IdempotencyKey, parameters.IfMatch)
	if !ok {
		return
	}
	if m.ExpectedVersion == nil || len(parameters.IdempotencyKey) < 8 || body.Items == nil || len(body.Items) > 50 {
		writeLocalProblem(w, http.StatusBadRequest, "INVALID_REQUEST", false)
		return
	}
	request := &controlplanev1.ReplaceChatPinsRequest{Mutation: m}
	for _, pin := range body.Items {
		request.Items = append(request.Items, &controlplanev1.ChatPinIdentity{
			Kind: string(pin.Kind), Ref: pin.Ref, ProjectRef: stringValue(pin.ProjectRef), WorkRef: stringValue(pin.WorkRef),
		})
	}
	response, err := server.control.Command.ReplaceChatPins(r.Context(), request)
	writeChatPinPage(w, response, response.GetPins(), err)
}

// writeChatPinPage keeps owner errors distinct from an empty collection and emits its version ETag.
// writeChatPinPage сохраняет ошибки владельца и возвращает ETag версии коллекции.
func writeChatPinPage(w http.ResponseWriter, response proto.Message, page *controlplanev1.ChatPinPage, err error) {
	if err != nil {
		writeRPCProblem(w, err)
		return
	}
	if page.GetVersion() < 1 || page.GetVersion() > maximumSafeJSONInteger || len(page.GetItems()) > 50 {
		writeLocalProblem(w, http.StatusBadGateway, "INVALID_UPSTREAM_RESPONSE", false)
		return
	}
	writeMessage(w, http.StatusOK, response, "pins", "")
}
