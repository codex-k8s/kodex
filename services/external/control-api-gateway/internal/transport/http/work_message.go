package httptransport

import (
	"net/http"

	controlplanev1 "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	generated "github.com/codex-k8s/kodex/services/external/control-api-gateway/internal/transport/http/generated"
)

// ListWorkMessages reads a bounded page of submitted user messages and per-recipient outcomes.
// ListWorkMessages читает ограниченную страницу сообщений и результатов по адресатам.
func (server *Server) ListWorkMessages(w http.ResponseWriter, r *http.Request, ref generated.RunRef, p generated.ListWorkMessagesParams) {
	limit := 100
	if p.Limit != nil {
		limit = *p.Limit
	}
	after := int64(0)
	if p.AfterSequence != nil {
		after = *p.AfterSequence
	}
	if limit < 1 || limit > 200 || after < 0 {
		writeLocalProblem(w, http.StatusBadRequest, "INVALID_REQUEST", false)
		return
	}
	response, err := server.control.Query.ListWorkMessages(r.Context(), &controlplanev1.ListWorkMessagesRequest{
		RunRef: ref, AfterSequence: after, Limit: int32(limit),
	})
	writeReadRPCResult(w, response, err, "", "messages")
}

// SendWorkMessage returns HTTP Accepted only after the owner has committed the immutable input.
// SendWorkMessage отвечает Accepted только после сохранения неизменяемого сообщения.
func (server *Server) SendWorkMessage(w http.ResponseWriter, r *http.Request, ref generated.RunRef, p generated.SendWorkMessageParams) {
	body, ok := decodeJSONWithLimit[generated.SendWorkMessageJSONRequestBody](w, r, 224<<10)
	if !ok {
		return
	}
	mutation, ok := requireMutation(w, p.IdempotencyKey, "")
	if !ok {
		return
	}
	request := &controlplanev1.SendWorkMessageRequest{
		Mutation: mutation, RunRef: ref, Mode: string(body.Mode), Text: stringValue(body.Text),
		AttachmentSetRef: stringValue(body.AttachmentSetRef),
	}
	if body.SessionRefs != nil {
		request.SessionRefs = *body.SessionRefs
	}
	response, err := server.control.Command.SendWorkMessage(r.Context(), request)
	if err == nil && response.GetMessage() == nil {
		writeLocalProblem(w, http.StatusBadGateway, "INVALID_UPSTREAM_RESPONSE", false)
		return
	}
	writeRPCResult(w, http.StatusAccepted, response, err, "message", "")
}

// PreflightWorkMessageAttachments calls the owner validation phase for the exact send contract.
// PreflightWorkMessageAttachments запрашивает у владельца проверку точного запроса отправки.
func (server *Server) PreflightWorkMessageAttachments(w http.ResponseWriter, r *http.Request, ref generated.RunRef, p generated.PreflightWorkMessageAttachmentsParams) {
	body, ok := decodeJSONWithLimit[generated.PreflightWorkMessageAttachmentsJSONRequestBody](w, r, 12<<10)
	if !ok {
		return
	}
	mutation, ok := requireMutation(w, p.IdempotencyKey, "")
	if !ok {
		return
	}
	request := &controlplanev1.SendWorkMessageRequest{
		Mutation: mutation, RunRef: ref, Mode: string(body.Mode), AttachmentSetRef: stringValue(body.AttachmentSetRef), AttachmentPreflight: true,
	}
	if body.SessionRefs != nil {
		request.SessionRefs = *body.SessionRefs
	}
	response, err := server.control.Command.SendWorkMessage(r.Context(), request)
	if err == nil && response.GetPreflight() == nil {
		writeLocalProblem(w, http.StatusBadGateway, "INVALID_UPSTREAM_RESPONSE", false)
		return
	}
	writeReadRPCResult(w, response, err, "preflight", "")
}

// CancelWorkMessage forwards the expected message version and returns its current cancellation state.
// CancelWorkMessage передаёт версию сообщения и возвращает текущее состояние отмены.
func (server *Server) CancelWorkMessage(w http.ResponseWriter, r *http.Request, ref generated.RunRef, messageRef generated.OpaqueRef, p generated.CancelWorkMessageParams) {
	mutation, ok := requireMutation(w, p.IdempotencyKey, p.IfMatch)
	if !ok {
		return
	}
	response, err := server.control.Command.CancelWorkMessage(r.Context(), &controlplanev1.CancelWorkMessageRequest{
		Mutation: mutation, RunRef: ref, MessageRef: messageRef,
	})
	if err == nil && response.GetMessage() == nil {
		writeLocalProblem(w, http.StatusBadGateway, "INVALID_UPSTREAM_RESPONSE", false)
		return
	}
	writeRPCResult(w, http.StatusAccepted, response, err, "message", "")
}
