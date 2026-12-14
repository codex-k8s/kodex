package platform

import (
	"context"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// ListProviderModelOffers binds the authenticated principal before reading any account metadata.
// ListProviderModelOffers связывает проверенного субъекта до чтения метаданных аккаунта.
func (service *Service) ListProviderModelOffers(ctx context.Context, principal value.Principal, accountRef string) (entity.ProviderModelOfferPage, error) {
	p, err := service.principal(ctx, principal)
	if err != nil {
		return entity.ProviderModelOfferPage{}, err
	}
	return service.repository.ListProviderModelOffers(ctx, p, accountRef)
}

// CreateProviderModelOffer resolves the principal and delegates identity assignment to the account owner.
// CreateProviderModelOffer проверяет субъекта и передаёт назначение идентичности владельцу аккаунта.
func (service *Service) CreateProviderModelOffer(ctx context.Context, principal value.Principal, accountRef string, mutation value.Mutation, input entity.ProviderModelOfferCreate) (entity.ProviderModelOffer, error) {
	p, err := service.principal(ctx, principal)
	if err != nil {
		return entity.ProviderModelOffer{}, err
	}
	return service.repository.CreateProviderModelOffer(ctx, p, accountRef, mutation, input)
}

// UpdateProviderModelOffer delegates a versioned append after resolving the authenticated principal.
// UpdateProviderModelOffer передаёт добавление редакции после проверки субъекта.
func (service *Service) UpdateProviderModelOffer(ctx context.Context, principal value.Principal, accountRef, offerRef string, mutation value.Mutation, spec entity.ProviderModelOfferSpec, archived bool) (entity.ProviderModelOffer, error) {
	p, err := service.principal(ctx, principal)
	if err != nil {
		return entity.ProviderModelOffer{}, err
	}
	return service.repository.UpdateProviderModelOffer(ctx, p, accountRef, offerRef, mutation, spec, archived)
}
