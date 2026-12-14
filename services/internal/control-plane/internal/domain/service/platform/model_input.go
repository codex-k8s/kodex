package platform

import (
	"context"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/query"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// GetRunModelInputs resolves the actor before a sensitive exact-run diagnostic read.
// GetRunModelInputs разрешает вызывающего субъекта до чтения защищённой диагностики точного запуска.
func (service *Service) GetRunModelInputs(ctx context.Context, principal value.Principal, filter query.ModelInputFilter) (entity.ModelInputRead, error) {
	principal, err := service.principal(ctx, principal)
	if err != nil {
		return entity.ModelInputRead{}, err
	}
	return service.repository.GetRunModelInputs(ctx, principal, filter)
}
