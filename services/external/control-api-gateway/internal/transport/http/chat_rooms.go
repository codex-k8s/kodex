package httptransport

import (
	"net/http"

	controlplanev1 "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	generated "github.com/codex-k8s/kodex/services/external/control-api-gateway/internal/transport/http/generated"
)

// ListChatRooms Lists accessible rooms and eligible members for a selected project.
// ListChatRooms Возвращает доступные беседы и участников выбранного проекта.
func (server *Server) ListChatRooms(w http.ResponseWriter, r *http.Request, params generated.ListChatRoomsParams) {
	response, err := server.control.Query.ListChatRooms(r.Context(), &controlplanev1.ListChatRoomsRequest{ProjectRef: stringValue(params.ProjectRef), Cursor: stringValue(params.Cursor)})
	writeSharedChat(w, response.GetData(), err)
}

// CreateChatRoom Creates a project conversation with its author as a member.
// CreateChatRoom Создаёт беседу проекта с обязательным участием автора.
func (server *Server) CreateChatRoom(w http.ResponseWriter, r *http.Request, params generated.CreateChatRoomParams) {
	body, ok := decodeJSONWithLimit[generated.CreateChatRoomJSONRequestBody](w, r, 256<<10)
	if !ok {
		return
	}
	m, ok := requireMutation(w, params.IdempotencyKey, "")
	if !ok {
		return
	}
	if body.Users == nil || body.Agents == nil {
		writeLocalProblem(w, http.StatusBadRequest, "INVALID_REQUEST", false)
		return
	}
	response, err := server.control.Command.CreateChatRoom(r.Context(), &controlplanev1.CreateChatRoomRequest{Mutation: m, ProjectRef: body.ProjectRef, Title: body.Title, Users: body.Users, Agents: body.Agents})
	writeSharedChat(w, response.GetData(), err)
}

// ReadChatRoom Reads one window after checking room membership.
// ReadChatRoom Возвращает страницу сообщений после проверки состава беседы.
func (server *Server) ReadChatRoom(w http.ResponseWriter, r *http.Request, roomRef generated.OpaqueRef, params generated.ReadChatRoomParams) {
	response, err := server.control.Query.ReadChatRoom(r.Context(), &controlplanev1.ReadChatRoomRequest{RoomRef: roomRef, Cursor: stringValue(params.Cursor)})
	writeSharedChat(w, response.GetData(), err)
}

// ReplaceChatRoomMembers Replaces the audience at an exact version.
// ReplaceChatRoomMembers Заменяет состав беседы по версии.
func (server *Server) ReplaceChatRoomMembers(w http.ResponseWriter, r *http.Request, roomRef generated.OpaqueRef, params generated.ReplaceChatRoomMembersParams) {
	body, ok := decodeJSONWithLimit[generated.ReplaceChatRoomMembersJSONRequestBody](w, r, 256<<10)
	if !ok {
		return
	}
	m, ok := requireMutation(w, params.IdempotencyKey, params.IfMatch)
	if !ok {
		return
	}
	if body.Users == nil || body.Agents == nil || m.ExpectedVersion == nil {
		writeLocalProblem(w, http.StatusBadRequest, "INVALID_REQUEST", false)
		return
	}
	response, err := server.control.Command.ReplaceChatRoomMembers(r.Context(), &controlplanev1.ReplaceChatRoomMembersRequest{Mutation: m, RoomRef: roomRef, Users: body.Users, Agents: body.Agents})
	writeSharedChat(w, response.GetData(), err)
}

// SendChatRoomMessage Saves a message and dispatches explicitly addressed agents once.
// SendChatRoomMessage Сохраняет сообщение и однократно запускает адресованных сотрудников.
func (server *Server) SendChatRoomMessage(w http.ResponseWriter, r *http.Request, roomRef generated.OpaqueRef, params generated.SendChatRoomMessageParams) {
	body, ok := decodeJSONWithLimit[generated.SendChatRoomMessageJSONRequestBody](w, r, 256<<10)
	if !ok {
		return
	}
	m, ok := requireMutation(w, params.IdempotencyKey, params.IfMatch)
	if !ok {
		return
	}
	if body.Mentions == nil || m.ExpectedVersion == nil {
		writeLocalProblem(w, http.StatusBadRequest, "INVALID_REQUEST", false)
		return
	}
	response, err := server.control.Command.SendChatRoomMessage(r.Context(), &controlplanev1.SendChatRoomMessageRequest{Mutation: m, RoomRef: roomRef, Text: body.Text, ReplyRef: stringValue(body.ReplyRef), Mentions: body.Mentions, AttachmentSetRef: stringValue(body.AttachmentSetRef)})
	writeSharedChat(w, response.GetData(), err)
}

// GetSupportView Checks the active support session and its remaining lifetime.
// GetSupportView Проверяет действующий режим просмотра и срок действия.
func (server *Server) GetSupportView(w http.ResponseWriter, r *http.Request) {
	response, err := server.control.Query.GetSupportView(r.Context(), &controlplanev1.GetSupportViewRequest{})
	writeSharedChat(w, response.GetData(), err)
}

// StartSupportView Starts audited read-only access after fresh authentication.
// StartSupportView Открывает просмотр с аудитом после повторной аутентификации.
func (server *Server) StartSupportView(w http.ResponseWriter, r *http.Request, params generated.StartSupportViewParams) {
	body, ok := decodeJSONWithLimit[generated.StartSupportViewJSONRequestBody](w, r, 256<<10)
	if !ok {
		return
	}
	m, ok := requireMutation(w, params.IdempotencyKey, "")
	if !ok {
		return
	}
	response, err := server.control.Command.StartSupportView(r.Context(), &controlplanev1.StartSupportViewRequest{Mutation: m, SubjectRef: body.SubjectRef, Reason: body.Reason})
	writeSharedChat(w, response.GetData(), err)
}

// StopSupportView Ends the current support session without acting as its subject.
// StopSupportView Закрывает просмотр от имени исходной учётной записи.
func (server *Server) StopSupportView(w http.ResponseWriter, r *http.Request, viewRef generated.OpaqueRef, params generated.StopSupportViewParams) {
	m, ok := requireMutation(w, params.IdempotencyKey, "")
	if !ok {
		return
	}
	response, err := server.control.Command.StopSupportView(r.Context(), &controlplanev1.StopSupportViewRequest{Mutation: m, ViewRef: viewRef})
	writeSharedChat(w, response.GetData(), err)
}
