package integration

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"strconv"
	"strings"

	"github.com/codex-k8s/kodex/libs/go/integrationpackage"
)

// executeOpenAPI fills only path, query and body from model input under the verified package binding; host, method, authentication and idempotency remain fixed, while the result hashes raw response bytes and projects bounded canonical JSON.
// executeOpenAPI заполняет из входа модели только путь, параметры и тело согласно проверенной привязке пакета; узел, метод, авторизация и идемпотентность закреплены, результат хеширует исходные байты ответа и выдаёт ограниченный канонический JSON.
func (adapter *Adapter) executeOpenAPI(ctx context.Context, request Request, capability integrationpackage.Capability,
	configuration map[string]string, canonicalInput []byte) (Result, error) {
	binding := capability.OpenAPI
	if binding == nil || binding.ServerOrigin == "" || configuration["base_url"] != binding.ServerOrigin {
		return Result{}, &SafeError{Code: "INTEGRATION_CONFIGURATION_INVALID"}
	}
	decoder := json.NewDecoder(bytes.NewReader(canonicalInput))
	decoder.UseNumber()
	var input map[string]any
	if decoder.Decode(&input) != nil || input == nil || decoder.Decode(&struct{}{}) != io.EOF {
		return Result{}, &SafeError{Code: "INTEGRATION_REQUEST_REJECTED"}
	}
	path, err := openAPIRequestPath(binding.Path, input["path"])
	if err != nil {
		return Result{}, &SafeError{Code: "INTEGRATION_REQUEST_REJECTED"}
	}
	query, err := openAPIRequestQuery(input["query"])
	if err != nil {
		return Result{}, &SafeError{Code: "INTEGRATION_REQUEST_REJECTED"}
	}
	client := adapter.openAPIClient(binding.ServerOrigin)
	if integrationpackage.ManagedSearchOrigin(binding.ServerOrigin) {
		if request.Credential == nil || !integrationpackage.ManagedSearchOperation(capability) || path != binding.Path {
			return Result{}, &SafeError{Code: providerConfigurationInvalidCode}
		}
		client, err = searchClient(binding.ServerOrigin, managedSearchCA, adapter.timeout)
		if err != nil {
			return Result{}, &SafeError{Code: providerConfigurationInvalidCode}
		}
		defer client.CloseIdleConnections()
	}
	response, err := adapter.callProviderResponse(ctx, providerCall{
		BaseURL: configuration["base_url"], Method: binding.Method, Path: path,
		Query: query, Body: input["body"], AuthScheme: binding.AuthScheme, AuthHeader: binding.AuthHeader,
		Credential: request.Credential, Capability: capability, EffectKey: request.EffectKey,
		IdempotencyHeader: binding.IdempotencyHeader,
		Client:            client,
	})
	if err != nil {
		return Result{}, err
	}
	return projectOpenAPIResponse(request, capability, response.Body)
}

// projectOpenAPIResponse applies the operation limit to both received bytes and the canonical JSON embedded in the tool result.
// projectOpenAPIResponse проверяет предел операции для полученных байтов и канонического JSON, вложенного в ответ инструмента.
func projectOpenAPIResponse(request Request, capability integrationpackage.Capability, body []byte) (Result, error) {
	limit := openAPIResponseLimit(capability)
	if len(body) > limit {
		return Result{}, &SafeError{Code: "INTEGRATION_RESPONSE_INVALID"}
	}
	var document any
	if len(body) != 0 {
		decoder := json.NewDecoder(bytes.NewReader(body))
		decoder.UseNumber()
		if decoder.Decode(&document) != nil || decoder.Decode(&struct{}{}) != io.EOF {
			return Result{}, &SafeError{Code: "INTEGRATION_RESPONSE_INVALID"}
		}
	}
	canonicalResponse, err := json.Marshal(document)
	if err != nil || len(canonicalResponse) > limit {
		return Result{}, &SafeError{Code: "INTEGRATION_RESPONSE_INVALID"}
	}
	digest := sha256.Sum256(body)
	return providerResult(request, "openapi:"+capability.OpenAPI.OperationID+":"+hex.EncodeToString(digest[:]),
		map[string]any{"body_json": string(canonicalResponse)})
}

// openAPIRequestPath replaces complete template segments with bounded escaped primitive values, rejecting separators, dot traversal, controls and oversized paths; unused parameters are not checked here.
// openAPIRequestPath заменяет целые сегменты шаблона ограниченными экранированными примитивами, отклоняя разделители, переходы через точки, управляющие символы и длинные пути; лишние параметры здесь не проверяются.
func openAPIRequestPath(template string, raw any) (string, error) {
	parameters := map[string]any{}
	if raw != nil {
		var ok bool
		parameters, ok = raw.(map[string]any)
		if !ok {
			return "", errors.New("OpenAPI path parameters are invalid")
		}
	}
	segments := strings.Split(template, "/")
	for index, segment := range segments {
		if !strings.HasPrefix(segment, "{") || !strings.HasSuffix(segment, "}") {
			continue
		}
		value, ok := parameters[segment[1:len(segment)-1]]
		if !ok {
			return "", errors.New("OpenAPI path parameter is missing")
		}
		text, err := openAPIPrimitiveText(value)
		if err != nil || len(text) > 256 || text == "." || text == ".." || strings.ContainsAny(text, "/\\\x00\r\n") {
			return "", errors.New("OpenAPI path parameter is invalid")
		}
		segments[index] = url.PathEscape(text)
	}
	path := strings.Join(segments, "/")
	if len(path) > 2048 || !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") {
		return "", errors.New("OpenAPI path is invalid")
	}
	return path, nil
}

// openAPIRequestQuery encodes at most twenty-four primitive-valued parameters with per-value and total URL budgets; schema-specific names and required fields are checked outside this encoder.
// openAPIRequestQuery кодирует не более двадцати четырёх параметров-примитивов с ограничением каждого значения и общей длины URL; имена и обязательные поля схемы проверяются вне кодировщика.
func openAPIRequestQuery(raw any) (url.Values, error) {
	query := url.Values{}
	if raw == nil {
		return query, nil
	}
	parameters, ok := raw.(map[string]any)
	if !ok || len(parameters) > 24 {
		return nil, errors.New("OpenAPI query parameters are invalid")
	}
	for key, value := range parameters {
		text, err := openAPIPrimitiveText(value)
		if err != nil || len(text) > 2048 {
			return nil, errors.New("OpenAPI query parameter is invalid")
		}
		query.Set(key, text)
	}
	if len(query.Encode()) > 8192 {
		return nil, errors.New("OpenAPI query is too large")
	}
	return query, nil
}

// openAPIPrimitiveText formats nonempty strings, JSON numbers and booleans without accepting objects, arrays, null or empty string parameters.
// openAPIPrimitiveText форматирует непустые строки, JSON-числа и логические значения, не принимая объекты, массивы, null и пустые строковые параметры.
func openAPIPrimitiveText(value any) (string, error) {
	switch item := value.(type) {
	case string:
		if item == "" {
			return "", errors.New("OpenAPI parameter is empty")
		}
		return item, nil
	case json.Number:
		return item.String(), nil
	case bool:
		return strconv.FormatBool(item), nil
	default:
		return "", errors.New("OpenAPI parameter type is unsupported")
	}
}
