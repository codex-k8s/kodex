package providercredential

import (
	"context"
	"errors"
	"time"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"

	kubernetesstore "github.com/codex-k8s/kodex/services/internal/secret-broker/internal/kubernetes"
)

// ObserveModelCatalogForDefinition ties observation to service/caller lifetime, reads the exact owner-selected
// credential once and clears that copy, then validates observation time and
// method/source/failure/capability consistency. It does not grant account access or refresh tokens;
// invalid or partial results become safe metadata-only failures.
// ObserveModelCatalogForDefinition связывает наблюдение со service/caller lifetime, один раз читает точный выбранный
// владельцем credential и обнуляет копию, затем проверяет время и согласованность
// method/source/failure/capabilities. Доступ account и token refresh не выдаются; неверный или частичный
// результат становится безопасным отказом только с metadata.
// ObserveModelCatalogForDefinition verifies owner-selected engine affinity before reading or dispatching secret material.
// ObserveModelCatalogForDefinition проверяет owner-selected engine affinity до чтения и dispatch secret material.
func (service *Service) ObserveModelCatalogForDefinition(ctx context.Context, accountRef string, descriptor kubernetesstore.ProviderCredentialDescriptor, method, definitionKey string) (ModelCatalog, error) {
	return service.ObserveProviderModels(ctx, accountRef, descriptor, method, definitionKey, "", "")
}

// ObserveProviderModels checks the definition and optional one-model probe pins before reading
// credentials. A probe calls only the requested model on the installed route and never reads the remote listing.
// ObserveProviderModels проверяет определение и привязки необязательной проверки одной модели до чтения
// реквизитов. Проверка вызывает только указанную модель на установленном маршруте и не читает удалённый список.
func (service *Service) ObserveProviderModels(ctx context.Context, accountRef string, descriptor kubernetesstore.ProviderCredentialDescriptor, method, definitionKey, probeModelID, probeConfigurationDigest string) (ModelCatalog, error) {
	if ctx == nil || service == nil || service.lifecycle.Err() != nil || ctx.Err() != nil {
		return ModelCatalog{}, errors.New("provider model catalog lifecycle is unavailable")
	}
	config := service.configuredModelProvider(definitionKey)
	if method != CatalogMethodAPIKey || definitionKey == "" || config == nil || (probeModelID == "") != (probeConfigurationDigest == "") {
		return ModelCatalog{}, ErrInvalidInput
	}
	var model runtimecontract.ModelProviderModel
	if probeModelID != "" {
		selected, found := config.Model(probeModelID)
		digest, err := config.Digest()
		if !found || err != nil || digest != probeConfigurationDigest {
			return ModelCatalog{}, ErrInvalidInput
		}
		if config.ModelProbeLimitField() == "" {
			return catalogFailure(ctx, errModelCatalogUnverified)
		}
		model = selected
	}
	ctx, cancel := context.WithTimeout(ctx, modelCatalogTimeout)
	defer cancel()
	stop := context.AfterFunc(service.lifecycle, cancel)
	defer stop()
	started := time.Now().UTC()
	raw, err := service.store.ReadProviderCredentialExact(ctx, accountRef, descriptor)
	if err != nil {
		return catalogFailure(ctx, atCatalogStage(catalogStageCredential, err))
	}
	defer clear(raw)
	key, decodeErr := runtimecontract.DecodeGatewayProviderAuthentication(raw, definitionKey)
	clear(key)
	if decodeErr != nil {
		return catalogFailure(ctx, errModelCatalogUnverified)
	}
	var result ModelCatalog
	if probeModelID != "" {
		result, err = requestGatewayModelProbe(ctx, service.gatewayHTTP[definitionKey], *config, model, raw)
	} else {
		result, err = service.observeGatewayCatalog(ctx, definitionKey, raw)
	}
	if err != nil {
		return catalogFailure(ctx, err)
	}
	if ctx.Err() != nil {
		return ModelCatalog{}, ctx.Err()
	}
	if result.ObservedAt.IsZero() || result.ObservedAt.Before(started) || result.ObservedAt.After(time.Now().UTC()) {
		return catalogFailure(ctx, atCatalogStage(catalogStageResult, errModelCatalogUnverified))
	}
	if result.Failure == CatalogFailureNone {
		if probeModelID == "" && result.Source != CatalogRemoteAPI ||
			probeModelID != "" && (result.Source != CatalogModelProbe || len(result.Models) != 1 || result.Models[0].ID != probeModelID) ||
			validateCatalogModels(result.Models) != nil {
			return catalogFailure(ctx, atCatalogStage(catalogStageResult, errModelCatalogUnverified))
		}
	} else {
		if result.Source != "" || len(result.Models) != 0 {
			return catalogFailure(ctx, atCatalogStage(catalogStageResult, errModelCatalogUnverified))
		}
		switch result.Failure {
		case CatalogFailureUnavailable, CatalogFailureUnverified, CatalogFailureAuthorization:
		default:
			return catalogFailure(ctx, atCatalogStage(catalogStageResult, errModelCatalogUnverified))
		}
	}
	return result, nil
}
