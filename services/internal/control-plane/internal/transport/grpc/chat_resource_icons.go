package grpc

import (
	"context"

	controlplanev1 "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
)

// SetProjectIcon dispatches a versioned bind or detach action to the project owner.
// SetProjectIcon передаёт версионную привязку либо отвязку владельцу проекта.
func (server *Server) SetProjectIcon(ctx context.Context, request *controlplanev1.SetProjectIconRequest) (*controlplanev1.SetProjectIconResponse, error) {
	return executeResponse(ctx, server.service, controlplanev1.PlatformCommandService_SetProjectIcon_FullMethodName, command.SetProjectIcon, request.GetMutation(), command.ProjectIconInput{ProjectRef: request.GetProjectRef(), ArtifactRef: request.GetArtifactRef()}, func(result command.Result) *controlplanev1.SetProjectIconResponse {
		return &controlplanev1.SetProjectIconResponse{Project: castProject(*result.Project)}
	})
}

// SetWorkflowIcon passes the exact workflow and enclosing project to the versioned icon command.
// SetWorkflowIcon передаёт точный процесс и его проект версионной команде изображения.
func (server *Server) SetWorkflowIcon(ctx context.Context, request *controlplanev1.SetWorkflowIconRequest) (*controlplanev1.SetWorkflowIconResponse, error) {
	return executeResponse(ctx, server.service, controlplanev1.PlatformCommandService_SetWorkflowIcon_FullMethodName, command.SetWorkflowIcon, request.GetMutation(), command.WorkflowIconInput{ProjectRef: request.GetProjectRef(), WorkflowRef: request.GetWorkflowRef(), ArtifactRef: request.GetArtifactRef()}, func(result command.Result) *controlplanev1.SetWorkflowIconResponse {
		return &controlplanev1.SetWorkflowIconResponse{Workflow: castWorkflow(*result.Workflow)}
	})
}
