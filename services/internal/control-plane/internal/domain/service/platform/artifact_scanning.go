package platform

import (
	"context"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// UpdateArtifactScanning resolves the verified caller before changing installation settings.
// UpdateArtifactScanning разрешает проверенного субъекта перед изменением настроек установки.
func (service *Service) UpdateArtifactScanning(ctx context.Context, p value.Principal, mutation value.Mutation, spec entity.ArtifactScanningSpec) (entity.ArtifactScanningSettings, error) {
	p, err := service.principal(ctx, p)
	if err != nil {
		return entity.ArtifactScanningSettings{}, err
	}
	return service.repository.UpdateArtifactScanning(ctx, p, mutation, spec)
}
