package httptransport

import (
	"net/http"

	"encoding/json"
	controlplanev1 "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	generated "github.com/codex-k8s/kodex/services/external/control-api-gateway/internal/transport/http/generated"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"strconv"
)

// ListSharedChats Returns only personal chats currently shared with the actor.
// ListSharedChats Возвращает только личные чаты, доступные читателю.
func (server *Server) ListSharedChats(w http.ResponseWriter, r *http.Request, params generated.ListSharedChatsParams) {
	response, err := server.control.Query.ListSharedChats(r.Context(), &controlplanev1.ListSharedChatsRequest{Overview: boolValue(params.Overview), Search: stringValue(params.Search), Cursor: stringValue(params.Cursor), ProjectRef: stringValue(params.ProjectRef)})
	writeSharedChat(w, response.GetPage(), err)
}

// ReadSharedChat Reads a page of conversation text without granting execution access.
// ReadSharedChat Читает страницу переписки без прав на исполнение.
func (server *Server) ReadSharedChat(w http.ResponseWriter, r *http.Request, sessionRef generated.SessionRef, params generated.ReadSharedChatParams) {
	response, err := server.control.Query.ReadSharedChat(r.Context(), &controlplanev1.ReadSharedChatRequest{Overview: boolValue(params.Overview), SessionRef: sessionRef, Cursor: stringValue(params.Cursor)})
	writeSharedChat(w, response.GetHistory(), err)
}

// GetChatShare Reads the audience of the author's personal chat.
// GetChatShare Показывает автору аудиторию личного чата.
func (server *Server) GetChatShare(w http.ResponseWriter, r *http.Request, sessionRef generated.SessionRef) {
	response, err := server.control.Query.GetChatShare(r.Context(), &controlplanev1.GetChatShareRequest{SessionRef: sessionRef})
	writeSharedChat(w, response.GetShare(), err)
}

// ReplaceChatShare Replaces an author's audience at the expected version.
// ReplaceChatShare Заменяет аудиторию автора по ожидаемой версии.
func (server *Server) ReplaceChatShare(w http.ResponseWriter, r *http.Request, sessionRef generated.SessionRef, params generated.ReplaceChatShareParams) {
	body, ok := decodeJSONWithLimit[generated.ReplaceChatShareJSONRequestBody](w, r, 128<<10)
	if !ok {
		return
	}
	m, ok := requireMutation(w, params.IdempotencyKey, params.IfMatch)
	if !ok {
		return
	}
	if m.ExpectedVersion == nil || body.Recipients == nil || len(body.Recipients) > 500 {
		writeLocalProblem(w, http.StatusBadRequest, "INVALID_REQUEST", false)
		return
	}
	response, err := server.control.Command.ReplaceChatShare(r.Context(), &controlplanev1.ReplaceChatShareRequest{SessionRef: sessionRef, Mutation: m, Audience: string(body.Audience), Recipients: body.Recipients})
	writeSharedChat(w, response.GetShare(), err)
}

// writeSharedChat preserves empty arrays, booleans and numeric versions on non-cacheable reads.
// writeSharedChat сохраняет пустые списки, логические поля и числовые версии без кеширования.
func writeSharedChat(w http.ResponseWriter, message proto.Message, err error) {
	w.Header().Set("Cache-Control", "private, no-store")
	if err != nil {
		writeRPCProblem(w, err)
		return
	}
	if !message.ProtoReflect().IsValid() {
		writeLocalProblem(w, http.StatusBadGateway, "INVALID_UPSTREAM_RESPONSE", false)
		return
	}
	raw, err := (protojson.MarshalOptions{EmitDefaultValues: true}).Marshal(message)
	var data map[string]any
	if err != nil || json.Unmarshal(raw, &data) != nil {
		writeLocalProblem(w, http.StatusBadGateway, "INVALID_UPSTREAM_RESPONSE", false)
		return
	}
	if share, ok := message.(*controlplanev1.ChatShare); ok {
		if share.Version < 1 || share.Version > maximumSafeJSONInteger {
			writeLocalProblem(w, http.StatusBadGateway, "INVALID_UPSTREAM_RESPONSE", false)
			return
		}
		data["version"] = share.Version
		w.Header().Set("ETag", strconv.Quote(strconv.FormatInt(share.Version, 10)))
	}
	writeJSON(w, http.StatusOK, data)
}
