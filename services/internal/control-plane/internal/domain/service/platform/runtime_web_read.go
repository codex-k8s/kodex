package platform

import (
	"context"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// AuthorizeRuntimeWebRead resolves the authenticated service identity before the owner read.
// AuthorizeRuntimeWebRead разрешает аутентифицированную личность сервиса перед чтением владельца.
func (service *Service) AuthorizeRuntimeWebRead(ctx context.Context, principal value.Principal, lease command.LeaseInput, digest, target string) error {
	actual, err := service.principal(ctx, principal)
	if err != nil {
		return err
	}
	return service.repository.AuthorizeRuntimeWebRead(ctx, actual, lease, digest, target)
}
