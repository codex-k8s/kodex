package platform

import (
	"context"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// GetVFSUploadTarget returns the upload hint from the same authorized owner as the folder listing.
func (service *Service) GetVFSUploadTarget(ctx context.Context, principal value.Principal, projectRef, path string) (*entity.VFSUploadTarget, error) {
	current, err := service.principal(ctx, principal)
	if err != nil {
		return nil, err
	}
	return service.repository.GetVFSUploadTarget(ctx, current, projectRef, path)
}
