package runtimecontract

import "slices"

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
