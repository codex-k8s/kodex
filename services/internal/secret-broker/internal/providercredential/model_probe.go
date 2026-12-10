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
	limit := min(model.MaximumOutputTokens, modelProbeMaximumTokens)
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
	return config.BaseURL + path, encoded, err
}

// modelProbeText is the response content read for verification and discarded before returning.
// modelProbeText содержит поля ответа, используемые для проверки и отбрасываемые до возврата.
type modelProbeText struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// modelProbeReply validates the exact model and a bounded ordinary text response for the qualified route.
// The Z.ai general API's documented responses may omit the Chat Completions object field.
// modelProbeReply сверяет точную модель и ограниченный обычный текстовый ответ для допущенного маршрута.
// Документированные ответы общего API Z.ai могут не содержать поле object в Chat Completions.
func modelProbeReply(config runtimecontract.ModelProviderConfiguration, modelID string, raw []byte) bool {
	var response struct {
		Object     string           `json:"object"`
		Type       string           `json:"type"`
		Model      string           `json:"model"`
		ID         string           `json:"id"`
		Role       string           `json:"role"`
		Status     string           `json:"status"`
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
	if json.Unmarshal(raw, &response) != nil || response.ID == "" || response.Model != modelID {
		return false
	}
	switch config.API {
	case "", runtimecontract.ModelAPIChatCompletions:
		chatObject := response.Object == "chat.completion" || response.Object == "" && config.ProviderID == "zai"
		if !chatObject || len(response.Choices) != 1 {
			return false
		}
		choice := response.Choices[0]
		return (choice.FinishReason == "stop" || choice.FinishReason == "length") &&
			choice.Message.Role == "assistant" && strings.TrimSpace(choice.Message.Content) != ""
	case runtimecontract.ModelAPIResponses:
		if response.Object != "response" || response.Status != "completed" {
			return false
		}
		for _, output := range response.Output {
			if output.Type == "message" && output.Role == "assistant" && modelProbeContainsText(output.Content, "output_text") {
				return true
			}
		}
	case runtimecontract.ModelAPIMessages:
		return response.Type == "message" && response.Role == "assistant" &&
			(response.StopReason == "end_turn" || response.StopReason == "max_tokens") &&
			modelProbeContainsText(response.Content, "text")
	}
	return false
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
		return catalogFailure(ctx, errors.New("gateway model probe request failed"))
	}
	if response == nil || response.Body == nil {
		return catalogFailure(ctx, errModelCatalogUnverified)
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusUnauthorized || response.StatusCode == http.StatusForbidden {
		return catalogFailure(ctx, errModelCatalogAuthorization)
	}
	if response.StatusCode != http.StatusOK {
		return catalogFailure(ctx, errors.New("gateway model probe is unavailable"))
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, modelProbeMaximumResponseBytes+1))
	defer clear(body)
	if err != nil || len(body) > modelProbeMaximumResponseBytes || !modelProbeReply(config, model.ID, body) {
		return catalogFailure(ctx, errModelCatalogUnverified)
	}
	return ModelCatalog{ObservedAt: time.Now().UTC(), Source: CatalogModelProbe, Failure: CatalogFailureNone,
		Models: []CatalogModel{qualifiedGatewayModel(config, model.ID)}}, nil
}
