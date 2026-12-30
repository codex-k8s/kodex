package platform

import (
	"context"

	"github.com/codex-k8s/kodex/libs/go/repositorybundle/gittransfer"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	repo "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// TransferWorkspaceGit binds each direction to its sole caller and a fixed mutation key for staged parts.
// TransferWorkspaceGit закрепляет для каждого направления единственного отправителя и точный ключ записи части.
func (s *Service) TransferWorkspaceGit(ctx context.Context, p value.Principal, input repo.WorkspaceGitTransfer) (gittransfer.Response, error) {
	var empty gittransfer.Response
	p, err := s.principal(ctx, p)
	if err != nil {
		return empty, err
	}
	if p.ProjectRef != "" {
		return empty, errs.ErrForbidden
	}
	if input.Lease == "" || input.Fence == "" || input.Generation <= 0 {
		return empty, errs.ErrInvalid
	}
	r := input.Request
	stage := r.Part != nil
	if stage && (!r.Part.Valid() || r.Ref != "" || r.Offset != 0) || !stage && (input.Key != "" || r.Target != "" || !gittransfer.ValidRef(r.Ref) || r.Offset < 0 || r.Offset >= gittransfer.MaximumBytes || r.Offset%gittransfer.PartSize != 0) {
		return empty, errs.ErrInvalid
	}
	valid := false
	switch p.CallerWorkload {
	case "runtime-controller":
		if r.Grant == "" || input.Instance != "" {
			return empty, errs.ErrInvalid
		}
		valid = stage && p.Permission == "platform.workspace-git.push.stage" && r.Invocation == "" && gittransfer.ValidDigest(r.Target) && input.Key == r.Part.Key(input.Lease, r.Grant, r.Target) ||
			!stage && p.Permission == "platform.workspace-git.fetch.read" && r.Invocation != ""
	case "integration-gateway":
		if r.Grant != "" || r.Target != "" || r.Invocation == "" || validatePlatformClaimBatch(input.Instance, 1) != nil {
			return empty, errs.ErrInvalid
		}
		valid = stage && p.Permission == "platform.workspace-git.fetch.stage" && input.Key == r.Part.Key(input.Lease, r.Invocation, "") ||
			!stage && p.Permission == "platform.workspace-git.push.read"
	}
	if !valid {
		return empty, errs.ErrForbidden
	}
	owner, ok := s.repository.(repo.WorkspaceGitRepository)
	if !ok {
		return empty, errs.ErrUnavailable
	}
	return owner.TransferWorkspaceGit(ctx, p, input)
}
