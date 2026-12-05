package callback

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	controlplanev1 "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/libs/go/controlplaneclient"
	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"google.golang.org/grpc"
)

// assistantDefinitionCatalogClient captures one typed owner-search request and returns a configured response, replacing only that RPC in catalog tests.
// assistantDefinitionCatalogClient сохраняет типизированный поисковый запрос владельца и возвращает заданный ответ, подменяя только этот RPC в тестах каталога.
type assistantDefinitionCatalogClient struct {
	controlplanev1.RuntimeWorkServiceClient
	request  *controlplanev1.SearchAssistantResourcesRequest
	response *controlplanev1.SearchAssistantResourcesResponse
}

// SearchAssistantResources records the supplied request and returns fixture metadata with no network, credential lookup or persistent owner effect.
// SearchAssistantResources записывает переданный запрос и возвращает тестовые метаданные без сети, поиска учётных данных и устойчивых изменений владельца.
func (client *assistantDefinitionCatalogClient) SearchAssistantResources(_ context.Context, request *controlplanev1.SearchAssistantResourcesRequest, _ ...grpc.CallOption) (*controlplanev1.SearchAssistantResourcesResponse, error) {
	client.request = request
	return client.response, nil
}

// TestAssistantCatalogDiscoversExactIntegrationDefinitionWithoutCredential checks trimmed definition lookup forwards exact lease pins and public configuration fields, including only the credential key name.
// The query remains absent from safe activity parameters, and read access is not coupled to connection-create permission.
// TestAssistantCatalogDiscoversExactIntegrationDefinitionWithoutCredential проверяет передачу точных привязок аренды и публичных полей конфигурации при поиске определения с обрезанным запросом, включая только имя ключа учётных данных.
// Запрос отсутствует в безопасных параметрах активности, а чтение не связывается с правом создания подключения.
func TestAssistantCatalogDiscoversExactIntegrationDefinitionWithoutCredential(t *testing.T) {
	client := &assistantDefinitionCatalogClient{response: &controlplanev1.SearchAssistantResourcesResponse{Definitions: []*controlplanev1.AssistantIntegrationDefinition{{
		Key: "https-json", Name: "HTTPS JSON", Adapter: "HTTPS_JSON_READ", CredentialSecretKey: "token",
		ConfigurationFields: []*controlplanev1.IntegrationConfigurationField{{Key: "base_url", Label: "Base URL", ValueType: "STRING", Format: "HTTPS_ORIGIN", Required: true}},
		CapabilityKeys:      []string{"https_json.resource.read"},
	}}}}
	server := &Server{config: Config{RequestTimeout: time.Second}, control: &controlplaneclient.Client{Runtime: client}}
	input := runtimecontract.RunnerInput{AssistantScope: runtimecontract.AssistantScopeSystem, LeaseRef: "lse_current123", LeaseFence: "private-fence", LeaseGeneration: 4}
	result, err := server.configurationCatalog(t.Context(), input, map[string]any{"operation_types": []any{}, "definition_query": " https-json "})
	if err != nil {
		t.Fatal(err)
	}
	if client.request == nil || !client.request.GetIntegrationDefinitionCatalog() || client.request.GetQuery() != "" ||
		client.request.GetDefinitionQuery() != "https-json" || client.request.GetLeaseRef() != input.LeaseRef ||
		client.request.GetFence() != input.LeaseFence || client.request.GetGeneration() != input.LeaseGeneration {
		t.Fatalf("integration catalog lost fenced server-owned lookup: %#v", client.request)
	}
	definitions := result.(map[string]any)["integration_definitions"].([]map[string]any)
	if len(definitions) != 1 || definitions[0]["key"] != "https-json" || definitions[0]["credential_secret_key"] != "token" ||
		len(definitions[0]["configuration_fields"].([]map[string]any)) != 1 {
		t.Fatalf("integration catalog lost exact public fields: %#v", definitions)
	}
	lookup := map[string]any{"definition_query": "PRIVATE_CATALOG_QUERY"}
	parameters, permission, _, ok := safeToolCallParameters(input, "get_configuration_catalog", lookup)
	if !ok || permission != "platform.configuration.read" || len(parameters) != 1 || parameters["catalogKind"] != "INTEGRATION_DEFINITIONS" {
		t.Fatalf("definition activity did not report only the closed category: %#v %q %v", parameters, permission, ok)
	}
	lookup["operation_types"] = []any{"CREATE_WORKFLOW"}
	mixed, err := server.configurationCatalog(t.Context(), input, lookup)
	if err != nil {
		t.Fatal(err)
	}
	parameters, _, _, _ = safeToolCallParameters(input, "get_configuration_catalog", lookup)
	var activity struct {
		Returned []string `json:"returnedOperationTypes"`
	}
	if err := json.Unmarshal([]byte(assistantCatalogActivityResult(input, parameters, mixed)), &activity); err != nil ||
		parameters["catalogKind"] != "INTEGRATION_DEFINITIONS" || parameters["catalogMode"] != assistantCatalogSchemasMode ||
		len(activity.Returned) != 1 || activity.Returned[0] != "CREATE_WORKFLOW" {
		t.Fatal("an optional definition lookup hid a successfully returned operation schema")
	}
	input.AssistantContext = &runtimecontract.RunnerAssistantContext{AllowedOperations: []string{"TEST_INTEGRATION_CONNECTION"}}
	if _, err := server.configurationCatalog(t.Context(), input, map[string]any{"definition_query": "https-json"}); err != nil {
		t.Fatalf("read-only catalog was incorrectly coupled to create permission: %v", err)
	}
}

// TestAssistantCatalogRejectsUnboundOrMalformedDefinitionLookup checks six cases reject ordinary scope, missing fence, invalid offsets or extra caller fields before returning definition metadata.
// TestAssistantCatalogRejectsUnboundOrMalformedDefinitionLookup проверяет отказ без выдачи метаданных определения в шести случаях: обычная область, нет ограждения, некорректные смещения или лишние поля вызывающей стороны.
func TestAssistantCatalogRejectsUnboundOrMalformedDefinitionLookup(t *testing.T) {
	input := runtimecontract.RunnerInput{AssistantScope: runtimecontract.AssistantScopeSystem, LeaseRef: "lse_current123", LeaseFence: "private-fence", LeaseGeneration: 4}
	for _, test := range []struct {
		name      string
		input     runtimecontract.RunnerInput
		arguments map[string]any
	}{
		{"ordinary agent", runtimecontract.RunnerInput{LeaseRef: input.LeaseRef, LeaseFence: input.LeaseFence, LeaseGeneration: 4}, map[string]any{"definition_query": "https"}},
		{"missing fence", runtimecontract.RunnerInput{AssistantScope: runtimecontract.AssistantScopeSystem, LeaseRef: input.LeaseRef, LeaseGeneration: 4}, map[string]any{"definition_query": "https"}},
		{"offset without query", input, map[string]any{"definition_offset": float64(10)}},
		{"negative offset", input, map[string]any{"definition_query": "https", "definition_offset": float64(-1)}},
		{"fractional offset", input, map[string]any{"definition_query": "https", "definition_offset": 1.5}},
		{"unknown argument", input, map[string]any{"definition_query": "https", "actor": "owner"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			server := &Server{config: Config{RequestTimeout: time.Second}, control: &controlplaneclient.Client{Runtime: &assistantDefinitionCatalogClient{response: &controlplanev1.SearchAssistantResourcesResponse{}}}}
			if result, err := server.configurationCatalog(t.Context(), test.input, test.arguments); err == nil {
				t.Fatalf("accepted invalid definition lookup: %#v", result)
			}
		})
	}
}
