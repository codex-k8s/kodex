package providercredential

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	kubernetesstore "github.com/codex-k8s/kodex/services/internal/secret-broker/internal/kubernetes"
)

// TestGatewayModelReasoningRequiresExactQualifiedRoute checks both enabled aliases and keeps
// lookalike or incompatible provider configurations outside the advertised reasoning profile.
// TestGatewayModelReasoningRequiresExactQualifiedRoute проверяет обе модели и исключает похожие
// или несовместимые конфигурации из поддержанного профиля рассуждения.
func TestGatewayModelReasoningRequiresExactQualifiedRoute(t *testing.T) {
	config := runtimecontract.ModelProviderConfiguration{
		ProviderID: "zai-coding-plan", BaseURL: "https://api.z.ai/api/coding/paas/v4",
		RouteKind: "DIRECT", API: runtimecontract.ModelAPIChatCompletions,
	}
	for _, id := range []string{"glm-5.3", "glm-5.3-flash"} {
		model := qualifiedGatewayModel(config, id)
		if model.ID != id || model.DefaultReasoningEffort != "high" || !slices.Equal(model.ReasoningEfforts, []string{"low", "high"}) {
			t.Fatalf("qualified Coding Plan alias %s lost its reasoning preferences", id)
		}
	}
	if model := qualifiedGatewayModel(config, "glm-5.1"); model.DefaultReasoningEffort != "" || len(model.ReasoningEfforts) != 0 {
		t.Fatal("an unqualified model inherited reasoning preferences")
	}
	for _, change := range []func(*runtimecontract.ModelProviderConfiguration){
		func(test *runtimecontract.ModelProviderConfiguration) { test.ProviderID = "other-gateway" },
		func(test *runtimecontract.ModelProviderConfiguration) {
			test.BaseURL = "https://gateway.example.invalid/v1"
		},
		func(test *runtimecontract.ModelProviderConfiguration) { test.RouteKind = "LITELLM" },
		func(test *runtimecontract.ModelProviderConfiguration) { test.API = runtimecontract.ModelAPIResponses },
	} {
		test := config
		change(&test)
		if model := qualifiedGatewayModel(test, "glm-5.3"); model.DefaultReasoningEffort != "" || len(model.ReasoningEfforts) != 0 {
			t.Fatal("an unqualified route inherited reasoning preferences")
		}
	}
}

// TestGatewayCatalogServiceIntersectsApprovedModelsBeforeAliasValidation exercises the real credential service and HTTP parser with unrelated aliases, approved duplicates and malformed/partial bounded responses; it never invents capabilities or issues an inference request.
// TestGatewayCatalogServiceIntersectsApprovedModelsBeforeAliasValidation проверяет реальный credential service и HTTP parser с посторонними aliases, повторами approved модели и неверными/неполными bounded ответами; capabilities не выдумываются, inference не вызывается.
func TestGatewayCatalogServiceIntersectsApprovedModelsBeforeAliasValidation(t *testing.T) {
	for _, test := range []struct {
		name, body string
		failure    ModelCatalogFailure
		models     int
	}{
		{"unrelated-aliases", `{"data":[{"id":"allowed-model"},{"id":"unrelated alias with spaces"},{"id":"unrelated alias with spaces"},{"id":"unrelated@alias"}]}`, CatalogFailureNone, 1},
		{"remote-effort-is-ignored", `{"data":[{"id":"allowed-model","reasoning_efforts":["adaptive"],"default_reasoning_effort":"adaptive"}]}`, CatalogFailureNone, 1},
		{"fixed-messages-budget", `{"data":[{"id":"allowed-model","reasoning_efforts":["adaptive"],"thinking_budget_tokens":99999}]}`, CatalogFailureNone, 1},
		{"approved-missing", `{"data":[{"id":"unrelated alias"}]}`, CatalogFailureNone, 0},
		{"approved-duplicate", `{"data":[{"id":"allowed-model"},{"id":"allowed-model"}]}`, CatalogFailureUnverified, 0},
		{"malformed-id", `{"data":[{"id":"allowed-model"},{"id":12}]}`, CatalogFailureUnverified, 0},
		{"partial", `{"data":[{"id":"allowed-model"}],"has_more":true}`, CatalogFailureUnverified, 0},
		{"supported-slug", `{"models":[{"slug":"allowed-model","supported_in_api":true},{"slug":"other","supported_in_api":true}]}`, CatalogFailureNone, 1},
		{"unsupported-slug", `{"models":[{"slug":"allowed-model","supported_in_api":false}]}`, CatalogFailureNone, 0},
		{"unknown-slug", `{"models":[{"slug":"allowed-model"}]}`, CatalogFailureUnverified, 0},
		{"duplicate-slug", `{"models":[{"slug":"allowed-model","supported_in_api":false},{"slug":"allowed-model","supported_in_api":true}]}`, CatalogFailureUnverified, 0},
		{"cursor-page", `{"models":[{"slug":"allowed-model","supported_in_api":true}],"next_cursor":"opaque"}`, CatalogFailureUnverified, 0},
		{"ambiguous-data", `{"models":[],"data":[]}`, CatalogFailureUnverified, 0},
		{"null-data", `{"data":null}`, CatalogFailureUnverified, 0},
		{"record-budget", `{"data":[` + strings.Repeat(`{"id":"unrelated"},`, maximumAPIModelRecords) + `{"id":"allowed-model"}]}`, CatalogFailureUnverified, 0},
		{"body-budget", strings.Repeat(" ", maximumModelCatalogBytes+1), CatalogFailureUnverified, 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			config := gatewayCatalogFixture()
			var digest, defaultEffort string
			var choices []string
			switch test.name {
			case "remote-effort-is-ignored":
				defaultEffort, choices = "high", []string{"low", "high"}
				config.API = runtimecontract.ModelAPIChatCompletions
				config.Models[0].ReasoningEffort = &runtimecontract.ModelReasoningEffortPolicy{AllowedEfforts: choices, DefaultEffort: defaultEffort}
			case "fixed-messages-budget":
				budget := int32(2048)
				config.API = runtimecontract.ModelAPIMessages
				config.Models[0].MaximumOutputTokens = 4096
				config.Models[0].ThinkingBudgetTokens = &budget
			}
			if config.Models[0].ReasoningEffort != nil || config.Models[0].ThinkingBudgetTokens != nil {
				var err error
				digest, err = config.Digest()
				if err != nil {
					t.Fatal(err)
				}
			}
			material, err := runtimecontract.EncodeGatewayProviderAuthentication(config.DefinitionKey(), []byte("synthetic-gateway-key"))
			if err != nil {
				t.Fatal(err)
			}
			descriptor := kubernetesstore.ProviderCredentialDescriptor{SecretName: "fixture", SecretUID: "fixture-uid", SecretResourceVersion: "13", ContentSHA256: "fixture-digest"}
			reads, requests := 0, 0
			store := &catalogStoreFixture{read: func(_ context.Context, account string, got kubernetesstore.ProviderCredentialDescriptor) ([]byte, error) {
				reads++
				if account != "pacc_fixture01" || got != descriptor {
					t.Fatal("exact credential affinity changed")
				}
				return material, nil
			}}
			service, err := New(t.Context(), store, NewCredentialClient(), DefaultDeviceAuthorizationTTL())
			if err != nil {
				t.Fatal(err)
			}
			if err := service.ConfigureModelProviderCatalog(gatewayProviderCatalogFixture(config)); err != nil {
				t.Fatal(err)
			}
			service.gatewayHTTP[config.DefinitionKey()] = catalogHTTPFunc(func(request *http.Request) (*http.Response, error) {
				requests++
				if request.URL.String() != config.BaseURL+"/models" || request.Method != http.MethodGet {
					t.Fatal("gateway request boundary changed")
				}
				if config.API == runtimecontract.ModelAPIMessages {
					if request.Header.Get("x-api-key") != "synthetic-gateway-key" || request.Header.Get("anthropic-version") != "2023-06-01" ||
						request.Header.Get("Authorization") != "" {
						t.Fatal("Messages catalog authentication changed")
					}
				} else if request.Header.Get("Authorization") != "Bearer synthetic-gateway-key" || request.Header.Get("x-api-key") != "" {
					t.Fatal("OpenAI catalog authentication changed")
				}
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(test.body))}, nil
			})
			result, err := service.ObserveModelCatalogForDefinition(t.Context(), "pacc_fixture01", descriptor, CatalogMethodAPIKey, config.DefinitionKey())
			if err != nil || result.Failure != test.failure || len(result.Models) != test.models || reads != 1 || requests != 1 {
				t.Fatal("gateway catalog outcome or single-call boundary changed")
			}
			for _, model := range result.Models {
				if model.ID != "allowed-model" || !slices.Equal(model.ReasoningEfforts, choices) || model.DefaultReasoningEffort != defaultEffort ||
					model.ReasoningQualificationSHA256 != digest || model.IsDefault {
					t.Fatal("unapproved model or unsupported capability escaped the allowlist")
				}
			}
			if !bytes.Equal(material, make([]byte, len(material))) {
				t.Fatal("credential material survived observation")
			}
		})
	}
}

// gatewayCatalogFixture supplies synthetic Git-owned routing without any real provider credential.
// gatewayCatalogFixture задаёт synthetic Git-owned routing без real provider credential.
func gatewayCatalogFixture() runtimecontract.ModelProviderConfiguration {
	return runtimecontract.ModelProviderConfiguration{Schema: runtimecontract.ModelProviderConfigurationSchema, ManagedBy: "git", SourceRevision: strings.Repeat("a", 40), Engine: "opencode", EngineVersion: runtimecontract.OpenCodeVersion, ToolMode: "managed_mcp", ProviderID: "test-gateway", BaseURL: "https://gateway.example.invalid/v1", AddressCIDRs: []string{"192.0.2.4/32"}, Models: []runtimecontract.ModelProviderModel{{ID: "allowed-model", ContextWindowTokens: 32768, MaximumOutputTokens: 1024}}}
}

// TestGatewayCatalogRejectsAffinityBeforeCredentialRead rejects missing, foreign and retired
// routes before the exact secret store or the provider transport can observe any request.
// TestGatewayCatalogRejectsAffinityBeforeCredentialRead отклоняет отсутствующий, чужой и снятый
// маршрут до обращения к точному secret store либо транспорту провайдера.
func TestGatewayCatalogRejectsAffinityBeforeCredentialRead(t *testing.T) {
	for _, mode := range []string{"missing_configuration", "missing_definition", "foreign_definition", "retired_definition", "device_method"} {
		t.Run(mode, func(t *testing.T) {
			store := &catalogStoreFixture{read: func(context.Context, string, kubernetesstore.ProviderCredentialDescriptor) ([]byte, error) {
				t.Fatal("invalid affinity reached secret store")
				return nil, nil
			}}
			service, err := New(t.Context(), store, NewCredentialClient(), DefaultDeviceAuthorizationTTL())
			if err != nil {
				t.Fatal(err)
			}
			config := gatewayCatalogFixture()
			if mode != "missing_configuration" {
				if err := service.ConfigureModelProviderCatalog(gatewayProviderCatalogFixture(config)); err != nil {
					t.Fatal(err)
				}
			}
			definition, method := config.DefinitionKey(), CatalogMethodAPIKey
			switch mode {
			case "missing_definition":
				definition = ""
			case "foreign_definition":
				definition = "opencode-foreign"
			case "retired_definition":
				definition = "openai-codex"
			case "device_method":
				method = "DEVICE_CODE"
			}
			if _, err := service.ObserveModelCatalogForDefinition(t.Context(), "pacc_fixture01", kubernetesstore.ProviderCredentialDescriptor{}, method, definition); !errors.Is(err, ErrInvalidInput) {
				t.Fatal("invalid provider affinity accepted")
			}
		})
	}
}

// TestGatewayCatalogKeepsCredentialAndModelAffinity rejects other definitions and never invents reasoning capabilities.
// TestGatewayCatalogKeepsCredentialAndModelAffinity отклоняет другие definitions и не выдумывает reasoning capabilities.
func TestGatewayCatalogKeepsCredentialAndModelAffinity(t *testing.T) {
	config := gatewayCatalogFixture()
	service := &Service{}
	if err := service.ConfigureModelProviderCatalog(gatewayProviderCatalogFixture(config)); err != nil {
		t.Fatal(err)
	}
	calls := 0
	service.gatewayHTTP[config.DefinitionKey()] = catalogHTTPFunc(func(request *http.Request) (*http.Response, error) {
		calls++
		if request.URL.String() != config.BaseURL+"/models" || request.Method != "GET" || request.Header.Get("Authorization") != "Bearer synthetic-gateway-key" {
			t.Fatal("gateway request boundary changed")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"data":[{"id":"allowed-model"},{"id":"other-model"}]}`))}, nil
	})
	raw, err := runtimecontract.EncodeGatewayProviderAuthentication(config.DefinitionKey(), []byte("synthetic-gateway-key"))
	if err != nil {
		t.Fatal(err)
	}
	result, err := service.observeGatewayCatalog(t.Context(), config.DefinitionKey(), raw)
	if err != nil || result.Failure != CatalogFailureNone || len(result.Models) != 1 || result.Models[0].ID != "allowed-model" || len(result.Models[0].ReasoningEfforts) != 0 {
		t.Fatal("gateway intersection failed")
	}
	wrong, _ := runtimecontract.EncodeGatewayProviderAuthentication("opencode-other-gateway", []byte("synthetic-gateway-key"))
	rejected, err := service.observeGatewayCatalog(t.Context(), config.DefinitionKey(), wrong)
	if err != nil || rejected.Failure == CatalogFailureNone || calls != 1 {
		t.Fatal("foreign definition reached gateway")
	}
}

// TestGatewayCatalogRejectsAuthorizationAndPartialResponses maps safe failures without retry or fallback.
// TestGatewayCatalogRejectsAuthorizationAndPartialResponses отображает safe failures без retry или fallback.
func TestGatewayCatalogRejectsAuthorizationAndPartialResponses(t *testing.T) {
	for _, test := range []struct {
		name, body string
		status     int
		failure    ModelCatalogFailure
	}{
		{"revoked", `{}`, 401, CatalogFailureAuthorization}, {"forbidden", `{}`, 403, CatalogFailureAuthorization},
		{"redirect", `{}`, 302, CatalogFailureUnavailable}, {"partial", `{"data":[],"has_more":true}`, 200, CatalogFailureUnverified},
		{"duplicate", `{"data":[{"id":"allowed-model"},{"id":"allowed-model"}]}`, 200, CatalogFailureUnverified},
	} {
		t.Run(test.name, func(t *testing.T) {
			config := gatewayCatalogFixture()
			service := &Service{}
			if err := service.ConfigureModelProviderCatalog(gatewayProviderCatalogFixture(config)); err != nil {
				t.Fatal(err)
			}
			calls := 0
			service.gatewayHTTP[config.DefinitionKey()] = catalogHTTPFunc(func(*http.Request) (*http.Response, error) {
				calls++
				return &http.Response{StatusCode: test.status, Body: io.NopCloser(strings.NewReader(test.body))}, nil
			})
			raw, _ := runtimecontract.EncodeGatewayProviderAuthentication(config.DefinitionKey(), []byte("synthetic-gateway-key"))
			result, err := service.observeGatewayCatalog(t.Context(), config.DefinitionKey(), raw)
			if err != nil || result.Failure != test.failure || len(result.Models) != 0 || calls != 1 {
				t.Fatal("gateway failure boundary changed")
			}
		})
	}
}

// TestGatewayMaterializationRejectsWrongDefinitionBeforeStorage prevents a provider switch through a key upload.
// TestGatewayMaterializationRejectsWrongDefinitionBeforeStorage запрещает provider switch через key upload.
func TestGatewayMaterializationRejectsWrongDefinitionBeforeStorage(t *testing.T) {
	service := &Service{}
	if err := service.ConfigureModelProviderCatalog(gatewayProviderCatalogFixture(gatewayCatalogFixture())); err != nil {
		t.Fatal(err)
	}
	for _, definition := range []string{"", "openai-codex", "opencode-foreign"} {
		_, _, err := service.MaterializeGatewayAPIKey(t.Context(), "pauth_fixture0001", "pacc_fixture0001", definition, []byte("synthetic-gateway-key"))
		if !errors.Is(err, ErrInvalidInput) {
			t.Fatal("foreign or missing definition accepted")
		}
	}
}

// gatewayProviderCatalogFixture wraps explicit synthetic routes with a fixed default for startup tests.
// gatewayProviderCatalogFixture объединяет явные synthetic routes с фиксированным default для startup tests.
func gatewayProviderCatalogFixture(providers ...runtimecontract.ModelProviderConfiguration) runtimecontract.ModelProviderCatalog {
	return runtimecontract.ModelProviderCatalog{Schema: runtimecontract.ModelProviderCatalogSchema, ManagedBy: "git", SourceRevision: providers[0].SourceRevision, DefaultProvider: providers[0].DefinitionKey(), DefaultModel: providers[0].Models[0].ID, Providers: providers}
}

// TestGatewayCatalogMultipleDefinitionsKeepsExactCredentials tests both direct Messages and proxy accounts sharing an alias, with cross-definition refusal before HTTP.
// TestGatewayCatalogMultipleDefinitionsKeepsExactCredentials проверяет direct Messages и proxy accounts с общим alias и отказ подмены definition до HTTP.
func TestGatewayCatalogMultipleDefinitionsKeepsExactCredentials(t *testing.T) {
	first := gatewayCatalogFixture()
	first.API = runtimecontract.ModelAPIMessages
	first.RouteKind = "DIRECT"
	second, err := first.Clone()
	if err != nil {
		t.Fatal(err)
	}
	second.ProviderID = "second-gateway"
	second.BaseURL = "https://second.example.invalid/v1"
	second.AddressCIDRs = []string{"192.0.2.5/32"}
	second.RouteKind = "LITELLM"
	second.RouteVersion = "1.0.0"
	service := &Service{}
	catalog := gatewayProviderCatalogFixture(first, second)
	if err := service.ConfigureModelProviderCatalog(catalog); err != nil {
		t.Fatal(err)
	}
	// Startup retains its own immutable copy.
	// Startup сохраняет собственную immutable копию.
	catalog.Providers[0].BaseURL = second.BaseURL
	calls := map[string]int{}
	for _, provider := range []runtimecontract.ModelProviderConfiguration{first, second} {
		service.gatewayHTTP[provider.DefinitionKey()] = catalogHTTPFunc(func(request *http.Request) (*http.Response, error) {
			calls[provider.DefinitionKey()]++
			if request.URL.String() != provider.BaseURL+"/models" {
				t.Fatal("credential routed to another endpoint")
			}
			expected := "synthetic-" + provider.ProviderID
			if provider.RouteKind == "DIRECT" {
				if request.Header.Get("x-api-key") != expected || request.Header.Get("anthropic-version") != "2023-06-01" || request.Header.Get("Authorization") != "" {
					t.Fatal("direct Messages authentication is invalid")
				}
			} else if request.Header.Get("Authorization") != "Bearer "+expected || request.Header.Get("x-api-key") != "" {
				t.Fatal("proxy authentication is invalid")
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"data":[{"id":"allowed-model"}],"has_more":false}`))}, nil
		})
		raw, err := runtimecontract.EncodeGatewayProviderAuthentication(provider.DefinitionKey(), []byte("synthetic-"+provider.ProviderID))
		if err != nil {
			t.Fatal(err)
		}
		result, err := service.observeGatewayCatalog(t.Context(), provider.DefinitionKey(), raw)
		if err != nil || result.Failure != CatalogFailureNone || len(result.Models) != 1 {
			t.Fatal("exact provider observation failed", err)
		}
	}
	wrong, _ := runtimecontract.EncodeGatewayProviderAuthentication(first.DefinitionKey(), []byte("synthetic-"+first.ProviderID))
	result, err := service.observeGatewayCatalog(t.Context(), second.DefinitionKey(), wrong)
	if err != nil || result.Failure == CatalogFailureNone || calls[first.DefinitionKey()] != 1 || calls[second.DefinitionKey()] != 1 {
		t.Fatal("cross-definition credential reached HTTP")
	}
}
