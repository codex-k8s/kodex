package runtimecontract

import "slices"

// MaximumMessagesThinkingBudgetTokens stays within half of OpenCode's default 32k Messages output, including auxiliary requests.
// MaximumMessagesThinkingBudgetTokens остаётся в пределах половины стандартного вывода OpenCode Messages в 32 тыс. токенов, включая вспомогательные запросы.
const MaximumMessagesThinkingBudgetTokens = 16_000

// MinimumMessagesThinkingBudgetTokens is the smallest positive manual budget accepted by the pinned Messages adapter.
// MinimumMessagesThinkingBudgetTokens — минимальный положительный ручной бюджет закреплённого адаптера Messages.
const MinimumMessagesThinkingBudgetTokens = 1024

// ModelThinkingBudgetOverlayKey names the one integer override in the canonical overlay and editor schema.
// ModelThinkingBudgetOverlayKey обозначает целочисленную настройку в каноническом overlay и схеме редактора.
const ModelThinkingBudgetOverlayKey = "model_thinking_budget_tokens"

// ResolveRuntimeThinkingBudget applies only a lowering override to the exact installed Messages model budget.
// ResolveRuntimeThinkingBudget применяет только уменьшающую настройку к бюджету точной установленной модели Messages.
func (config ModelProviderConfiguration) ResolveRuntimeThinkingBudget(modelID, rawOverlay string) (*int32, error) {
	model, found := config.Model(modelID)
	overlay, err := ParseConfigOverlay(rawOverlay)
	if !found || err != nil {
		return nil, ErrModelProviderConfiguration
	}
	ceiling := model.ThinkingBudgetTokens
	if ceiling == nil {
		if overlay.ModelThinkingBudgetTokens != nil {
			return nil, ErrModelProviderConfiguration
		}
		return nil, nil
	}
	if !validMessagesThinkingBudget(config.API, model.MaximumOutputTokens, *ceiling) {
		return nil, ErrModelProviderConfiguration
	}
	budget := *ceiling
	if override := overlay.ModelThinkingBudgetTokens; override != nil {
		if *override > int64(budget) {
			return nil, ErrModelProviderConfiguration
		}
		budget = int32(*override)
	}
	return &budget, nil
}

// validMessagesThinkingBudget keeps the installed default and ceiling inside the supported Messages range and native output limit.
// validMessagesThinkingBudget удерживает значение по умолчанию и потолок установки в диапазоне Messages и пределе вывода OpenCode.
func validMessagesThinkingBudget(api string, maximumOutput int, budget int32) bool {
	return api == ModelAPIMessages && budget >= MinimumMessagesThinkingBudgetTokens &&
		budget <= MaximumMessagesThinkingBudgetTokens && int(budget) <= maximumOutput/2
}

// ModelReasoningEffortPolicy allows only the reviewed effort values of the configured API for one deployment-owned model.
// ModelReasoningEffortPolicy разрешает только проверенные степени рассуждений выбранного API для одной модели из конфигурации установки.
type ModelReasoningEffortPolicy struct {
	AllowedEfforts []string `json:"allowed_efforts"`
	DefaultEffort  string   `json:"default_effort"`
}

// validFor checks the implemented protocol and requires an explicit default within a unique supported set.
// validFor проверяет реализованный протокол и требует явное значение по умолчанию из уникального поддерживаемого набора.
func (policy ModelReasoningEffortPolicy) validFor(api string) bool {
	supported := []string{"low", "medium", "high"}
	switch api {
	case ModelAPIResponses:
		supported = append(supported, "none", "minimal", "xhigh", "max")
	case ModelAPIChatCompletions:
	default:
		return false
	}
	if len(policy.AllowedEfforts) > len(supported) || !policy.Allows(policy.DefaultEffort) {
		return false
	}
	for index, effort := range policy.AllowedEfforts {
		if !slices.Contains(supported, effort) || slices.Contains(policy.AllowedEfforts[:index], effort) {
			return false
		}
	}
	return true
}

// Allows requires an explicit selected effort covered by the exact model policy.
// Allows требует явного значения степени рассуждений, предусмотренного политикой точной модели.
func (policy ModelReasoningEffortPolicy) Allows(effort string) bool {
	return effort != "" && slices.Contains(policy.AllowedEfforts, effort)
}

// MatchesReasoningQualification verifies an observed model's installed reasoning profile, including a fixed Messages budget without named efforts.
// MatchesReasoningQualification сверяет профиль рассуждений наблюдённой модели, включая фиксированный бюджет Messages без именованных уровней.
func (config ModelProviderConfiguration) MatchesReasoningQualification(id, digest, defaultEffort string, efforts []string) bool {
	model, found := config.Model(id)
	if !found || (model.ReasoningEffort == nil && model.ThinkingBudgetTokens == nil) {
		return digest == ""
	}
	expected, err := config.Digest()
	if err != nil || digest != expected {
		return false
	}
	if model.ReasoningEffort == nil {
		return defaultEffort == "" && len(efforts) == 0
	}
	if defaultEffort != model.ReasoningEffort.DefaultEffort || len(efforts) != len(model.ReasoningEffort.AllowedEfforts) {
		return false
	}
	for _, allowed := range model.ReasoningEffort.AllowedEfforts {
		if !slices.Contains(efforts, allowed) {
			return false
		}
	}
	return true
}
