package providercredential

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
)

const (
	// modelProbeMaximumTokens bounds generation independently from the remote response size.
	// modelProbeMaximumTokens ограничивает генерацию независимо от размера ответа.
	modelProbeMaximumTokens = 64
	// modelProbeReasoningTokens leaves room for internal reasoning without using the full model budget.
	// modelProbeReasoningTokens оставляет место для рассуждения, ограничивая стоимость запроса.
	modelProbeReasoningTokens = 1024
	// modelProbeMaximumResponseBytes bounds the body read before checking the fixed reply shape.
	// modelProbeMaximumResponseBytes ограничивает чтение тела перед проверкой фиксированной структуры ответа.
	modelProbeMaximumResponseBytes = 128 << 10
	// modelProbePrompt supplies fixed text without transferring user or workspace contents.
	// modelProbePrompt задаёт фиксированный текст без передачи пользовательских данных или рабочей области.
	modelProbePrompt = "Reply with OK."
	// catalogModelProbe identifies one exact model observation produced by a model request.
	// catalogModelProbe обозначает наблюдение одной точной модели, полученное модельным запросом.
	CatalogModelProbe ModelCatalogSource = "MODEL_PROBE"
)

// modelProbeMessage represents an input turn with the single fixed text and no tools.
// modelProbeMessage описывает входной ход с одним фиксированным текстом без инструментов.
type modelProbeMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// modelProbeInput maps the installed protocol to a fixed bounded request without transport overrides.
// modelProbeInput сопоставляет установленный протокол с ограниченным запросом без изменения сетевых параметров.
func modelProbeInput(config runtimecontract.ModelProviderConfiguration, model runtimecontract.ModelProviderModel) (string, []byte, error) {
	limitField := config.ModelProbeLimitField()
	budget := modelProbeMaximumTokens
	if config.API == runtimecontract.ModelAPIResponses || model.ReasoningEffort != nil || model.ThinkingBudgetTokens != nil {
		budget = modelProbeReasoningTokens
	}
	limit := min(model.MaximumOutputTokens, budget)
	if limitField == "" || limit < 1 {
		return "", nil, ErrInvalidInput
	}
	input := map[string]any{"model": model.ID, limitField: limit}
	message := []modelProbeMessage{{Role: "user", Content: modelProbePrompt}}
	var path string
	switch config.API {
	case "", runtimecontract.ModelAPIChatCompletions:
		path = "/chat/completions"
		input["messages"] = message
	case runtimecontract.ModelAPIResponses:
		path = "/responses"
		input["input"], input["store"] = message, false
	case runtimecontract.ModelAPIMessages:
		path = "/messages"
		input["messages"] = message
	default:
		return "", nil, ErrInvalidInput
	}
	endpoint, err := url.Parse(config.BaseURL)
	if err != nil || !config.AllowsRequest(endpoint.Hostname(), endpoint.Path+path, http.MethodPost) {
		return "", nil, ErrInvalidInput
	}
	encoded, err := json.Marshal(input)
	return config.ProxyBaseURL() + path, encoded, err
}

// modelProbeText is the response content read for verification and discarded before returning.
// modelProbeText содержит поля ответа, используемые для проверки и отбрасываемые до возврата.
type modelProbeText struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// modelProbeReply returns a closed diagnostic code, or an empty string for a complete exact-model reply.
// modelProbeReply возвращает код отказа либо пустую строку для завершённого ответа выбранной модели.
func modelProbeReply(config runtimecontract.ModelProviderConfiguration, modelID string, raw []byte) string {
	const invalid = "INVALID_REPLY"
	var response struct {
		Object     string `json:"object"`
		Type       string `json:"type"`
		Model      string `json:"model"`
		ID         string `json:"id"`
		Role       string `json:"role"`
		Status     string `json:"status"`
		Incomplete *struct {
			Reason string `json:"reason"`
		} `json:"incomplete_details"`
		Error      json.RawMessage  `json:"error"`
		StopReason string           `json:"stop_reason"`
		Content    []modelProbeText `json:"content"`
		Choices    []struct {
			FinishReason string            `json:"finish_reason"`
			Message      modelProbeMessage `json:"message"`
		} `json:"choices"`
		Output []struct {
			Type    string           `json:"type"`
			Role    string           `json:"role"`
			Content []modelProbeText `json:"content"`
		} `json:"output"`
	}
	if json.Unmarshal(raw, &response) != nil || response.ID == "" || response.Model != modelID || (len(response.Error) != 0 && string(response.Error) != "null") {
		return invalid
	}
	switch config.API {
	case "", runtimecontract.ModelAPIChatCompletions:
		if response.Object != "" && response.Object != "chat.completion" || len(response.Choices) != 1 {
			return invalid
		}
		choice := response.Choices[0]
		if choice.FinishReason == "length" {
			return "BUDGET"
		}
		if choice.FinishReason == "stop" && choice.Message.Role == "assistant" && strings.TrimSpace(choice.Message.Content) != "" {
			return ""
		}
	case runtimecontract.ModelAPIResponses:
		if response.Object != "response" {
			return invalid
		}
		if response.Status == "incomplete" && response.Incomplete != nil && response.Incomplete.Reason == "max_output_tokens" {
			return "BUDGET"
		}
		if response.Status != "completed" || response.Incomplete != nil {
			return invalid
		}
		for _, output := range response.Output {
			if output.Type == "message" && output.Role == "assistant" && modelProbeContainsText(output.Content, "output_text") {
				return ""
			}
		}
	case runtimecontract.ModelAPIMessages:
		if response.Type != "message" || response.Role != "assistant" {
			return invalid
		}
		if response.StopReason == "max_tokens" {
			return "BUDGET"
		}
		if response.StopReason == "end_turn" && modelProbeContainsText(response.Content, "text") {
			return ""
		}
	}
	return invalid
}

// probeFailure retains only a bounded cause and no provider response, URL or credential.
// probeFailure оставляет только категорию отказа без ответа провайдера, адреса или ключа.
func probeFailure(ctx context.Context, reason string) (ModelCatalog, error) {
	result, err := catalogFailure(ctx, errModelCatalogUnverified)
	if err == nil {
		result.ProbeFailure = reason
	}
	return result, err
}

// modelProbeContainsText recognizes nonempty text without returning or persisting it.
// modelProbeContainsText распознаёт непустой текст без его возврата или сохранения.
func modelProbeContainsText(content []modelProbeText, kind string) bool {
	for _, block := range content {
		if block.Type == kind && strings.TrimSpace(block.Text) != "" {
			return true
		}
	}
	return false
}

// requestGatewayModelProbe sends one bounded model request through the already configured HTTP client.
// It returns only the account observation and distinguishes rejected authorization from unavailable evidence.
// requestGatewayModelProbe выполняет один ограниченный запрос через настроенный HTTP-клиент.
// Он возвращает только наблюдение аккаунта и различает отказ авторизации и отсутствие подтверждения.
func requestGatewayModelProbe(ctx context.Context, client modelCatalogHTTPClient, config runtimecontract.ModelProviderConfiguration, model runtimecontract.ModelProviderModel, rawCredential []byte) (ModelCatalog, error) {
	endpoint, payload, err := modelProbeInput(config, model)
	if client == nil || err != nil {
		return catalogFailure(ctx, errModelCatalogUnverified)
	}
	key, err := runtimecontract.DecodeGatewayProviderAuthentication(rawCredential, config.DefinitionKey())
	if err != nil {
		return catalogFailure(ctx, errModelCatalogUnverified)
	}
	defer clear(key)
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return catalogFailure(ctx, errModelCatalogUnverified)
	}
	if config.API == runtimecontract.ModelAPIMessages && config.RouteKind != "LITELLM" {
		request.Header.Set("x-api-key", string(key))
		request.Header.Set("anthropic-version", "2023-06-01")
	} else {
		request.Header.Set("Authorization", "Bearer "+string(key))
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json")
	response, err := client.Do(request)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return probeFailure(ctx, "TIMEOUT")
		}
		if runtimecontract.IsLocalModelProviderURL(config.BaseURL) {
			return probeFailure(ctx, "NETWORK")
		}
		return catalogFailure(ctx, errors.New("gateway model probe request failed"))
	}
	if response == nil || response.Body == nil {
		return catalogFailure(ctx, errModelCatalogUnverified)
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusUnauthorized || response.StatusCode == http.StatusForbidden {
		return catalogFailure(ctx, errModelCatalogAuthorization)
	}
	if response.StatusCode == http.StatusRequestTimeout || response.StatusCode == http.StatusGatewayTimeout {
		return probeFailure(ctx, "TIMEOUT")
	}
	if response.StatusCode != http.StatusOK {
		if runtimecontract.IsLocalModelProviderURL(config.BaseURL) {
			if response.StatusCode >= 500 {
				return probeFailure(ctx, "NETWORK")
			}
			if response.StatusCode != http.StatusBadRequest && response.StatusCode != http.StatusNotFound {
				return probeFailure(ctx, "INVALID_REPLY")
			}
		}
		return catalogFailure(ctx, errors.New("gateway model probe is unavailable"))
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, modelProbeMaximumResponseBytes+1))
	defer clear(body)
	if errors.Is(err, context.DeadlineExceeded) {
		return probeFailure(ctx, "TIMEOUT")
	}
	if err != nil || len(body) > modelProbeMaximumResponseBytes {
		return probeFailure(ctx, "INVALID_REPLY")
	}
	if reason := modelProbeReply(config, model.ID, body); reason != "" {
		return probeFailure(ctx, reason)
	}
	return ModelCatalog{ObservedAt: time.Now().UTC(), Source: CatalogModelProbe, Failure: CatalogFailureNone,
		Models: []CatalogModel{qualifiedGatewayModel(config, model.ID)}}, nil
}
