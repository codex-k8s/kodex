package platform

import (
	"context"
	"crypto/sha256"
	"fmt"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// ListSearchServices resolves the authenticated browser identity before accessing installation state.
// ListSearchServices разрешает проверенного пользователя браузера перед чтением состояния установки.
func (service *Service) ListSearchServices(ctx context.Context, p value.Principal) ([]entity.SearchServiceStatus, error) {
	current, err := service.principal(ctx, p)
	if err != nil {
		return nil, err
	}
	return service.repository.ListSearchServices(ctx, current)
}

// SetSearchService binds a validated intent to an installation service, incarnation and generation.
// SetSearchService привязывает проверенное намерение к службе установки, экземпляру и поколению.
func (service *Service) SetSearchService(ctx context.Context, p value.Principal, m value.Mutation, c entity.SearchServiceChange) (entity.SearchServiceStatus, error) {
	var zero entity.SearchServiceStatus
	current, err := service.principal(ctx, p)
	if err != nil {
		return zero, err
	}
	if m.ExpectedVersion == nil || (c.Service != "searxng" && c.Service != "crawl4ai") || !validIntegrationCredentialDigest(c.Revision) {
		return zero, errs.ErrInvalid
	}
	m.Operation = "search-service.scale.admit"
	m.IntentDigest = fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%s/%s/%d/%t", c.Service, c.Revision, *m.ExpectedVersion, c.Enabled))))
	if m.Validate() != nil {
		return zero, errs.ErrInvalid
	}
	return service.repository.SetSearchService(ctx, current, m, c)
}
