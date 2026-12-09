package runtimecontract

import "slices"

// ModelReasoningEffortPolicy allows only the reviewed Chat Completions effort values for one deployment-owned model.
// ModelReasoningEffortPolicy разрешает только проверенные степени рассуждений Chat Completions для одной модели из конфигурации установки.
type ModelReasoningEffortPolicy struct {
	AllowedEfforts []string `json:"allowed_efforts"`
	DefaultEffort  string   `json:"default_effort"`
}

// validFor checks the implemented protocol and requires an explicit default within a unique supported set.
// validFor проверяет реализованный протокол и требует явное значение по умолчанию из уникального поддерживаемого набора.
func (policy ModelReasoningEffortPolicy) validFor(api string) bool {
	if api != ModelAPIChatCompletions || len(policy.AllowedEfforts) < 1 || len(policy.AllowedEfforts) > 3 || !policy.Allows(policy.DefaultEffort) {
		return false
	}
	for index, effort := range policy.AllowedEfforts {
		if (effort != "low" && effort != "medium" && effort != "high") || slices.Contains(policy.AllowedEfforts[:index], effort) {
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

// MatchesReasoningQualification verifies one broker model observation against the installed descriptor and its complete hash.
// MatchesReasoningQualification сверяет наблюдение брокера по одной модели с установленным дескриптором и его полным хешем.
func (config ModelProviderConfiguration) MatchesReasoningQualification(id, digest, defaultEffort string, efforts []string) bool {
	model, found := config.Model(id)
	if !found || model.ReasoningEffort == nil {
		return digest == ""
	}
	expected, err := config.Digest()
	if err != nil || digest != expected || defaultEffort != model.ReasoningEffort.DefaultEffort || len(efforts) != len(model.ReasoningEffort.AllowedEfforts) {
		return false
	}
	for _, allowed := range model.ReasoningEffort.AllowedEfforts {
		if !slices.Contains(efforts, allowed) {
			return false
		}
	}
	return true
}
