package platform

import (
	"context"
	_ "embed"
	"errors"
	"strings"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/jackc/pgx/v5"
)

// manualModelChoice excludes a published route from automatic selection and recovery.
// manualModelChoice исключает разрешённый маршрут из автоматического выбора и восстановления.
const manualModelChoice = "MANUAL"

// manualRouteAllowed limits explicit selection to the two opt-in modes of a fixed policy.
// manualRouteAllowed разрешает явный выбор только для двух режимов фиксированной политики.
func manualRouteAllowed(candidate entity.ProviderAccountCandidate) bool {
	return candidate.SelectionMode == manualModelChoice || candidate.SelectionMode == "BOTH"
}

// queryManualAccount locks a shared account and the exact enabled provider profile before admission.
// queryManualAccount блокирует общий аккаунт и точный активный профиль провайдера перед запуском.
//
//go:embed sql/runtime_catalog__manual_account.sql
var queryManualAccount string

// queryManualAccountAvailable omits locks when filtering choices in a read-only snapshot.
// queryManualAccountAvailable отбирает доступные модели без блокировок в снимке только для чтения.
//
//go:embed sql/runtime_catalog__manual_account_available.sql
var queryManualAccountAvailable string

// modelChoiceRef binds a UI selection to an actor and immutable publication. It grants no permissions.
// modelChoiceRef связывает выбор с инициатором и неизменяемой публикацией. Ссылка не выдаёт прав.
func modelChoiceRef(current scope, agentRef string, config entity.AgentRuntimeConfiguration, candidate entity.ProviderAccountCandidate) string {
	provider, model, profile := configuredModelRoute(config, candidate)
	return "choice_" + digestBytes([]byte(current.organizationID), []byte(current.actorID), []byte(agentRef), []byte(config.Ref),
		[]byte(candidate.AccountRef), []byte(provider), []byte(profile), []byte(model))
}

// availableModelChoices reads only opted-in routes under the launch query's authorized snapshot.
// availableModelChoices читает только явно разрешённые модели в проверенном снимке формы запуска.
func availableModelChoices(ctx context.Context, tx pgx.Tx, current scope, agentRef, accountRef string, binding sessionCatalogBinding) ([]entity.RunModelChoice, error) {
	config, overlay, err := readRuntimeCatalogConfiguration(ctx, tx, current.organizationID, agentRef, "")
	if err != nil || config.ProviderPolicy.Mode != "FIXED" {
		return nil, err
	}
	var choices []entity.RunModelChoice
	for _, candidate := range config.ProviderPolicy.AccountCandidates {
		if !manualRouteAllowed(candidate) {
			continue
		}
		provider, model, profile := configuredModelRoute(config, candidate)
		var available bool
		if err := tx.QueryRow(ctx, queryManualAccountAvailable, current.organizationID, candidate.AccountRef, provider, profile).Scan(&available); errors.Is(err, pgx.ErrNoRows) {
			continue
		} else if err != nil {
			return nil, errs.ErrUnavailable
		}
		if _, _, err := validateRuntimeCatalogCandidatesSnapshot(ctx, tx, current, config.Provider, config.Model, overlay, []entity.ProviderAccountCandidate{candidate}, false, false); err != nil {
			if continuationIneligible(err) {
				continue
			}
			return nil, err
		}
		selected := accountRef == candidate.AccountRef && (binding.OriginalProfile == "" && candidate.RuntimeProfileRef == "" || binding.OriginalProfile == profile && binding.OriginalModel == model)
		choices = append(choices, entity.RunModelChoice{Ref: modelChoiceRef(current, agentRef, config, candidate), Provider: provider, Model: model, Current: selected})
	}
	return choices, nil
}

// resolveManualModelChoice rechecks the published route, current shared credentials and catalog under lock.
// A stale selection never falls back to a different provider or account.
// resolveManualModelChoice под блокировкой сверяет опубликованный маршрут, общие реквизиты и каталог.
// Устаревший выбор не переключает провайдера или аккаунт автоматически.
func resolveManualModelChoice(ctx context.Context, tx pgx.Tx, current scope, agentRef, choice string) (string, *entity.ProviderAccountCandidate, error) {
	if !strings.HasPrefix(choice, "choice_") || len(choice) != 71 {
		return "", nil, errs.ErrInvalid
	}
	var id string
	if err := tx.QueryRow(ctx, queryRuntimeCatalogLockAgent, current.organizationID, agentRef).Scan(&id); err != nil {
		return "", nil, errs.ErrConflict
	}
	config, overlay, err := readRuntimeCatalogConfiguration(ctx, tx, current.organizationID, agentRef, "")
	if err != nil {
		return "", nil, err
	}
	if config.ProviderPolicy.Mode != "FIXED" {
		return "", nil, errs.ErrVersionMismatch
	}
	for _, candidate := range config.ProviderPolicy.AccountCandidates {
		if !manualRouteAllowed(candidate) || modelChoiceRef(current, agentRef, config, candidate) != choice {
			continue
		}
		provider, _, profile := configuredModelRoute(config, candidate)
		if err := tx.QueryRow(ctx, queryManualAccount, current.organizationID, candidate.AccountRef, provider, profile).Scan(&id); errors.Is(err, pgx.ErrNoRows) {
			return "", nil, errs.ErrConflict
		} else if err != nil {
			return "", nil, errs.ErrUnavailable
		}
		if _, _, err := validateRuntimeCatalogCandidates(ctx, tx, current, config.Provider, config.Model, overlay, []entity.ProviderAccountCandidate{candidate}, false); err != nil {
			return "", nil, err
		}
		return id, &candidate, nil
	}
	return "", nil, errs.ErrVersionMismatch
}
