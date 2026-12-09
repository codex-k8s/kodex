package httptransport

import (
	"net/http"

	controlplanev1 "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/services/external/control-api-gateway/internal/transport/http/generated"
)

// SetProjectIcon binds the project scope and forwards the selected file and compare-and-swap pins.
// SetProjectIcon закрепляет область проекта и передаёт выбранный файл с версией и ключом повтора.
func (server *Server) SetProjectIcon(w http.ResponseWriter, r *http.Request, projectRef generated.ProjectRef, params generated.SetProjectIconParams) {
	r, ok := withProjectReference(w, r, projectRef)
	if !ok {
		return
	}
	body, mutation, ok := decodeMutationBody[generated.ChatResourceIconInput](w, r, params.IdempotencyKey, params.IfMatch)
	if !ok {
		return
	}
	request := &controlplanev1.SetProjectIconRequest{Mutation: mutation, ProjectRef: projectRef}
	if body.ArtifactRef != nil {
		request.ArtifactRef = *body.ArtifactRef
	}
	response, err := server.control.Command.SetProjectIcon(r.Context(), request)
	writeRPCResult(w, http.StatusOK, response, err, "project", "")
}

// SetWorkflowIcon forwards the exact parent and workflow with the validated mutation envelope.
// SetWorkflowIcon передаёт точный проект и процесс в проверенной оболочке команды.
func (server *Server) SetWorkflowIcon(w http.ResponseWriter, r *http.Request, projectRef generated.ProjectRef, workflowRef generated.WorkflowRef, params generated.SetWorkflowIconParams) {
	r, ok := withProjectReference(w, r, projectRef)
	if !ok {
		return
	}
	body, mutation, ok := decodeMutationBody[generated.ChatResourceIconInput](w, r, params.IdempotencyKey, params.IfMatch)
	if !ok {
		return
	}
	request := &controlplanev1.SetWorkflowIconRequest{Mutation: mutation, ProjectRef: projectRef, WorkflowRef: workflowRef}
	if body.ArtifactRef != nil {
		request.ArtifactRef = *body.ArtifactRef
	}
	response, err := server.control.Command.SetWorkflowIcon(r.Context(), request)
	writeRPCResult(w, http.StatusOK, response, err, "workflow", "")
}
