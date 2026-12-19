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

// SetFileLimits resolves the authenticated administrator before updating the installation's file limits.
// SetFileLimits определяет проверенного администратора перед изменением системных лимитов файлов.
func (service *Service) SetFileLimits(ctx context.Context, p value.Principal, mutation value.Mutation, limits entity.FileLimits) (entity.FileLimits, error) {
	p, err := service.principal(ctx, p)
	if err != nil {
		return entity.FileLimits{}, err
	}
	return service.repository.SetFileLimits(ctx, p, mutation, limits)
}
