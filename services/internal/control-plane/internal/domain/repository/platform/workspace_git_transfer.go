package platform

import (
	"context"

	"github.com/codex-k8s/kodex/libs/go/repositorybundle/gittransfer"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// WorkspaceGitTransfer pins either a live execution or the current generation of a provider call.
// The tenant, project and object keys are always resolved by the owner.
// WorkspaceGitTransfer закрепляет живое исполнение либо текущее поколение вызова провайдера.
// Организацию, проект и ключи объектов всегда разрешает владелец.
type WorkspaceGitTransfer struct {
	Lease, Fence, Instance, Key string
	Generation                  int64
	Request                     gittransfer.Request
}

// WorkspaceGitRepository owns both directions of the private, versioned data path.
// WorkspaceGitRepository владеет обоими направлениями закрытой передачи версий объектов.
type WorkspaceGitRepository interface {
	// TransferWorkspaceGit validates the full authorization tuple before and after each storage request.
	// TransferWorkspaceGit проверяет полный набор полномочий до и после каждого обращения к хранилищу.
	TransferWorkspaceGit(context.Context, value.Principal, WorkspaceGitTransfer) (gittransfer.Response, error)
}
