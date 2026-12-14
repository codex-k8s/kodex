package grpc

import (
	"context"
	"time"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// ListProviderModelOffers reads only the supplied account under the exact query principal.
// ListProviderModelOffers читает только указанный аккаунт от субъекта точного запроса.
func (server *Server) ListProviderModelOffers(ctx context.Context, request *cp.ListProviderModelOffersRequest) (*cp.ListProviderModelOffersResponse, error) {
	return queryResponse(ctx, cp.PlatformQueryService_ListProviderModelOffers_FullMethodName, func(p value.Principal) (*cp.ListProviderModelOffersResponse, error) {
		page, err := server.service.ListProviderModelOffers(ctx, p, request.GetAccountRef())
		if err != nil {
			return nil, err
		}
		result := &cp.ListProviderModelOffersResponse{CanEdit: page.CanEdit}
		for _, offer := range page.Items {
			result.Items = append(result.Items, castProviderModelOffer(offer))
		}
		return result, nil
	})
}

// CreateProviderModelOffer delegates candidate descriptors while the owner resolves account, source and replay.
// CreateProviderModelOffer передаёт кандидаты описателей. Владельцу остаются проверка аккаунта, источника и повтора.
func (server *Server) CreateProviderModelOffer(ctx context.Context, request *cp.CreateProviderModelOfferRequest) (*cp.CreateProviderModelOfferResponse, error) {
	return principalResponse(ctx, cp.PlatformCommandService_CreateProviderModelOffer_FullMethodName, principal, func(p value.Principal) (*cp.CreateProviderModelOfferResponse, error) {
		offer, err := server.service.CreateProviderModelOffer(ctx, p, request.GetAccountRef(), mutation(request.GetMutation()), entity.ProviderModelOfferCreate{
			ModelID: request.GetModelId(), Plan: request.GetPlan(), CatalogProviderID: request.GetCatalogProviderId(),
			CatalogDigest: request.GetCatalogDigest(), Spec: providerModelOfferSpec(request.GetSpec()),
		})
		if err != nil {
			return nil, err
		}
		return &cp.CreateProviderModelOfferResponse{Offer: castProviderModelOffer(offer)}, nil
	})
}

// UpdateProviderModelOffer submits an exact existing offer and expected version under the checked mutation principal.
// UpdateProviderModelOffer передаёт конкретное существующее предложение и ожидаемую версию от проверенного субъекта.
func (server *Server) UpdateProviderModelOffer(ctx context.Context, request *cp.UpdateProviderModelOfferRequest) (*cp.UpdateProviderModelOfferResponse, error) {
	return principalResponse(ctx, cp.PlatformCommandService_UpdateProviderModelOffer_FullMethodName, principal, func(p value.Principal) (*cp.UpdateProviderModelOfferResponse, error) {
		offer, err := server.service.UpdateProviderModelOffer(ctx, p, request.GetAccountRef(), request.GetOfferRef(), mutation(request.GetMutation()), providerModelOfferSpec(request.GetSpec()), request.GetArchived())
		if err != nil {
			return nil, err
		}
		return &cp.UpdateProviderModelOfferResponse{Offer: castProviderModelOffer(offer)}, nil
	})
}

// providerModelOfferSpec preserves optional integer limits and keeps model metadata detached from credentials.
// providerModelOfferSpec сохраняет необязательные числовые лимиты и отделяет описание модели от ключей.
func providerModelOfferSpec(spec *cp.ProviderModelOfferSpec) entity.ProviderModelOfferSpec {
	if spec == nil {
		return entity.ProviderModelOfferSpec{}
	}
	result := entity.ProviderModelOfferSpec{
		Title: spec.Title, Family: spec.Family, ContextTokens: spec.ContextTokens, InputTokens: spec.InputTokens, OutputTokens: spec.OutputTokens,
		InputModalities: spec.InputModalities, OutputModalities: spec.OutputModalities, Tools: spec.Tools, StructuredOutput: spec.StructuredOutput,
		Streaming: spec.Streaming, ReasoningEfforts: spec.ReasoningEfforts, ReasoningBudgetMin: spec.ReasoningBudgetMin, ReasoningBudgetMax: spec.ReasoningBudgetMax,
		PricingKind: spec.PricingKind, Currency: spec.Currency,
	}
	for _, tariff := range spec.Tariffs {
		result.Tariffs = append(result.Tariffs, entity.ModelDiscoveryTariff{Direction: tariff.GetDirection(), Modality: tariff.GetModality(), Unit: tariff.GetUnit(), Amount: tariff.GetAmount(), Cache: tariff.GetCache(), TTL: tariff.GetTtl()})
	}
	return result
}

// castProviderModelOffer exposes persisted account and tariff pins with a version separate from the provider account lifecycle.
// castProviderModelOffer выдаёт сохранённые привязки аккаунта и тарифа с версией, отдельной от жизненного цикла аккаунта.
func castProviderModelOffer(offer entity.ProviderModelOffer) *cp.ProviderModelOffer {
	spec := &cp.ProviderModelOfferSpec{
		Title: offer.Spec.Title, Family: offer.Spec.Family, ContextTokens: offer.Spec.ContextTokens, InputTokens: offer.Spec.InputTokens, OutputTokens: offer.Spec.OutputTokens,
		InputModalities: offer.Spec.InputModalities, OutputModalities: offer.Spec.OutputModalities, Tools: offer.Spec.Tools, StructuredOutput: offer.Spec.StructuredOutput,
		Streaming: offer.Spec.Streaming, ReasoningEfforts: offer.Spec.ReasoningEfforts, ReasoningBudgetMin: offer.Spec.ReasoningBudgetMin, ReasoningBudgetMax: offer.Spec.ReasoningBudgetMax,
		PricingKind: offer.Spec.PricingKind, Currency: offer.Spec.Currency,
	}
	for _, tariff := range offer.Spec.Tariffs {
		spec.Tariffs = append(spec.Tariffs, &cp.ModelDiscoveryTariff{Direction: tariff.Direction, Modality: tariff.Modality, Unit: tariff.Unit, Amount: tariff.Amount, Cache: tariff.Cache, Ttl: tariff.TTL})
	}
	return &cp.ProviderModelOffer{Ref: offer.Ref, AccountRef: offer.AccountRef, ProviderDefinitionKey: offer.DefinitionKey, ModelId: offer.ModelID,
		Plan: offer.Plan, Version: offer.Version, Archived: offer.Archived, Spec: spec,
		CatalogProviderId: offer.CatalogProviderID, CatalogDigest: offer.CatalogDigest, CreatedAt: offer.CreatedAt.UTC().Format(time.RFC3339Nano)}
}
