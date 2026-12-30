package runtimecontract

import (
	"strconv"
	"strings"
)

const (
	// LocalWindowsInputFeature binds per-model overrides to a compatible runner.
	// LocalWindowsInputFeature связывает индивидуальные окна с поддерживающим их исполнителем.
	LocalWindowsInputFeature = "context.local_windows"
	// LocalFallbackWindow is used when the local model has no declared window.
	// LocalFallbackWindow применяется при отсутствии настройки для локальной модели.
	LocalFallbackWindow = 8192
	// LocalOutputLimit reserves response tokens independently of the context size.
	// LocalOutputLimit резервирует токены ответа независимо от размера контекста.
	LocalOutputLimit = 1024
)

// localWindowField pins the editor revision to the exact local provider and model.
// localWindowField привязывает ревизию редактора к конкретному провайдеру и модели.
func localWindowField(model ModelProviderModel) ConfigOverlayField {
	return ConfigOverlayField{
		Key: LocalWindowsInputFeature, ValueType: "integer", AllowedValues: []string{},
		DefaultValue: strconv.Itoa(LocalFallbackWindow), Minimum: LocalOutputLimit + 1, Maximum: MaximumModelContextWindowTokens,
		Description: "Окно локальной модели, токены",
		Completion:  LocalWindowsInputFeature + "." + strconv.Quote(model.localDefinition+"/"+model.ID) + " = ",
		Hover:       "Укажите фактическое окно загруженной модели. Значение для этой пары провайдера и модели имеет приоритет над общим окном.",
	}
}

// validLocalWindows checks all entries, including dormant selections, without granting model access.
// validLocalWindows проверяет также отложенные настройки и не даёт прав на модели.
func validLocalWindows(value any) bool {
	windows, ok := value.(map[string]any)
	if !ok || len(windows) == 0 || len(windows) > 128 {
		return false
	}
	for key, v := range windows {
		definition, model, found := strings.Cut(key, "/")
		provider, hasPrefix := strings.CutPrefix(definition, "opencode-")
		n, integer := v.(int64)
		if !found || !hasPrefix || len(provider) > 63 || !ValidDNSLabel(provider) || !ValidModelProviderModelID(model) || !integer || n <= LocalOutputLimit || n > MaximumModelContextWindowTokens {
			return false
		}
	}
	return true
}
