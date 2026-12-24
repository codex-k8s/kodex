package runtimecontract

import (
	"regexp"
	"strings"
)

const (
	// ModelAPIChatCompletions selects the upstream OpenAI-compatible chat adapter, without assuming Responses support.
	// ModelAPIChatCompletions выбирает upstream OpenAI-compatible chat adapter без предположения о Responses.
	ModelAPIChatCompletions = "CHAT_COMPLETIONS"
	// ModelAPIResponses selects the bundled upstream OpenAI Responses adapter; OpenAI models remain supported.
	// ModelAPIResponses выбирает bundled upstream OpenAI Responses adapter; модели OpenAI сохраняются.
	ModelAPIResponses = "RESPONSES"
	// ModelAPIMessages selects the bundled upstream Anthropic Messages adapter and its native authentication.
	// ModelAPIMessages выбирает bundled upstream Anthropic Messages adapter и его native authentication.
	ModelAPIMessages = "MESSAGES"
)

// modelRouteVersionPattern bounds a nonsecret operator-declared route version, not remotely observed compatibility.
// modelRouteVersionPattern ограничивает несекретную declared версию маршрута, не подтверждая remote compatibility.
var modelRouteVersionPattern = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(?:[._+-][A-Za-z0-9._+-]+)?$`)

// validModelProviderAPI closes the supported protocols; an omitted API preserves the documented Chat default.
// validModelProviderAPI закрывает набор протоколов; отсутствие API сохраняет документированный Chat default.
func validModelProviderAPI(api string) bool {
	return api == "" || api == ModelAPIChatCompletions || api == ModelAPIResponses || api == ModelAPIMessages
}

// validModelRouteKind separates proxy-only controls from direct providers and requires a version for intermediaries.
// validModelRouteKind отделяет proxy-only controls от direct providers и требует версию посредника.
func validModelRouteKind(kind, version string) bool {
	if kind == "" || kind == "DIRECT" {
		return version == "" || len(version) <= 64 && modelRouteVersionPattern.MatchString(version)
	}
	return (kind == "LITELLM" || kind == "VLLM") && len(version) <= 64 && modelRouteVersionPattern.MatchString(version)
}

// modelProviderAPIPath maps a validated protocol to its only inference endpoint, excluding arbitrary HTTP tools.
// modelProviderAPIPath сопоставляет validated protocol единственному inference endpoint, исключая произвольные HTTP tools.
func modelProviderAPIPath(api string) string {
	switch api {
	case ModelAPIResponses:
		return "/responses"
	case ModelAPIMessages:
		return "/messages"
	default:
		return "/chat/completions"
	}
}

// validProbeMode restricts explicit wire alternatives to direct Chat routes.
// validProbeMode допускает явный выбор поля лимита только для прямого Chat.
func (config ModelProviderConfiguration) validProbeMode() bool {
	switch config.ProbeMode {
	case "", "DISABLED":
		return true
	case "MAX_TOKENS", "MAX_COMPLETION_TOKENS":
		return (config.API == "" || config.API == ModelAPIChatCompletions) && (config.RouteKind == "" || config.RouteKind == "DIRECT")
	}
	return false
}

// ModelProbeLimitField resolves the wire limit before reading credentials. Tool-only
// plans remain excluded, including existing installations without an explicit mode.
// ModelProbeLimitField выбирает поле лимита до чтения ключа. Тарифы только для
// инструментов исключены и в ранее опубликованных установках без явного режима.
func (config ModelProviderConfiguration) ModelProbeLimitField() string {
	if config.Validate() != nil || config.RouteKind != "" && config.RouteKind != "DIRECT" || config.ProbeMode == "DISABLED" {
		return ""
	}
	if strings.HasPrefix(strings.ToLower(config.BaseURL)+"/", "https://api.z.ai/api/coding/") {
		return ""
	}
	switch config.API {
	case ModelAPIResponses:
		return "max_output_tokens"
	case ModelAPIMessages:
		return "max_tokens"
	case "", ModelAPIChatCompletions:
		if config.ProbeMode == "MAX_TOKENS" || config.ProbeMode == "" && config.BaseURL == "https://api.z.ai/api/paas/v4" {
			return "max_tokens"
		}
		return "max_completion_tokens"
	}
	return ""
}

// AdapterPackage selects only a bundled, pinned upstream SDK; configuration cannot name a package or executable.
// AdapterPackage выбирает лишь bundled pinned upstream SDK; конфигурация не может назвать package или executable.
func (config ModelProviderConfiguration) AdapterPackage() string {
	switch config.API {
	case ModelAPIResponses:
		return "@opencode/ai/providers/openai"
	case ModelAPIMessages:
		return "@opencode/ai/providers/anthropic"
	default:
		return "@opencode/ai/providers/openai-compatible"
	}
}
