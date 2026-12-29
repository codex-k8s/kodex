package grpc

import (
	"strings"
	"testing"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
)

// TestModelCatalogCasterPinsEmptyAndNonemptyPages checks empty and populated model pages preserve
// catalog revision/digest, total, continuation token and model count.
// TestModelCatalogCasterPinsEmptyAndNonemptyPages проверяет сохранение catalog revision и digest,
// общего числа, токена продолжения и числа моделей пустой и заполненной страницами.
func TestModelCatalogCasterPinsEmptyAndNonemptyPages(t *testing.T) {
	for _, models := range [][]entity.ModelCapability{nil, {{ID: "model", Available: true}}} {
		v := entity.ModelCatalog{Models: models, Total: int64(len(models)), NextPageToken: "next", Revision: "mcat_" + strings.Repeat("a", 64), Digest: strings.Repeat("a", 64)}
		result := castModelCatalog(v)
		if result.CatalogRevision != v.Revision || result.CatalogDigest != v.Digest || result.Total != v.Total || result.Page.NextPageToken != "next" || len(result.Models) != len(models) {
			t.Fatal("catalog pin lost in transport")
		}
	}
}

// TestProviderDefinitionProbeBindsExactRoute checks that the public capability derives
// from an available installed descriptor and that a compatible custom endpoint uses the same protocol.
// TestProviderDefinitionProbeBindsExactRoute проверяет, что публичный признак берётся из
// действующего дескриптора, а совместимый пользовательский адрес использует тот же протокол.
func TestProviderDefinitionProbeBindsExactRoute(t *testing.T) {
	profile := runtimecontract.ModelProviderConfiguration{
		Schema: runtimecontract.ModelProviderConfigurationSchema, ManagedBy: "git",
		SourceRevision: strings.Repeat("a", 40), Engine: "opencode", EngineVersion: runtimecontract.OpenCodeVersion,
		ToolMode: "managed_mcp", ProviderID: "openai", BaseURL: "https://api.openai.com/v1",
		API: runtimecontract.ModelAPIChatCompletions, RouteKind: "DIRECT",
		AddressCIDRs: []string{"192.0.2.40/32"},
		Models:       []runtimecontract.ModelProviderModel{{ID: "model-a", ContextWindowTokens: 32768, MaximumOutputTokens: 1024}},
	}
	definition := entity.ProviderDefinition{Key: profile.DefinitionKey(), ModelProvider: &profile, Available: true}
	if !castProviderDefinition(definition).GetModelProbeAvailable() {
		t.Fatal("qualified direct route did not expose model probe capability")
	}
	custom := profile
	custom.BaseURL = "https://gateway.example.invalid/v1"
	definition.ModelProvider = &custom
	if !castProviderDefinition(definition).GetModelProbeAvailable() {
		t.Fatal("custom direct route not qualified")
	}
	custom.ProbeMode = "DISABLED"
	if castProviderDefinition(definition).GetModelProbeAvailable() {
		t.Fatal("disabled probe is available")
	}
	definition.ModelProvider, definition.Available = &profile, false
	if castProviderDefinition(definition).GetModelProbeAvailable() {
		t.Fatal("disabled route exposed model probe capability")
	}
}

// TestProviderDefinitionRegistrationBindsExactActiveProfile checks that only the enabled matching key can carry a fingerprint derived from the published configuration.
// TestProviderDefinitionRegistrationBindsExactActiveProfile проверяет, что отпечаток опубликованной конфигурации получает только включённое определение с совпадающим ключом.
func TestProviderDefinitionRegistrationBindsExactActiveProfile(t *testing.T) {
	profile := runtimecontract.ModelProviderConfiguration{
		Schema: runtimecontract.ModelProviderConfigurationSchema, ManagedBy: "git",
		SourceRevision: strings.Repeat("a", 40), Engine: "opencode", EngineVersion: runtimecontract.OpenCodeVersion,
		ToolMode: "managed_mcp", ProviderID: "test-provider", BaseURL: "https://api.example.com:443/custom/v1",
		API: runtimecontract.ModelAPIResponses, RouteKind: "LITELLM", RouteVersion: "1.12.3-rc5",
		AddressCIDRs: []string{"8.8.8.8/32"},
		Models: []runtimecontract.ModelProviderModel{
			{ID: "research/model:7b", ContextWindowTokens: 32_768, MaximumOutputTokens: 8_192},
			{ID: "large/tool-model", ContextWindowTokens: 2_000_000, MaximumOutputTokens: 1},
		},
	}
	item := entity.ProviderDefinition{Key: profile.DefinitionKey(), ModelProvider: &profile, Available: true}
	const expected = "15d34bd6edd07a82fc81cc5ce9ad006cbe23bbb7b05b83d1808e5245e3ee9899"
	if got := castProviderDefinition(item).GetRegistrationSha256(); got != expected {
		t.Fatalf("expected registration fixture fingerprint, got %q", got)
	}
	item.Available = false
	if castProviderDefinition(item).GetRegistrationSha256() != "" {
		t.Fatal("inactive definition exposed a registration fingerprint")
	}
	item.Available, item.Key = true, "opencode-other"
	if castProviderDefinition(item).GetRegistrationSha256() != "" {
		t.Fatal("another definition exposed the registration fingerprint")
	}
}

// TestProviderDefinitionLocalPolicy distinguishes observed model characteristics from conservative execution limits.
// TestProviderDefinitionLocalPolicy отделяет наблюдаемые характеристики модели от консервативных лимитов исполнения.
func TestProviderDefinitionLocalPolicy(t *testing.T) {
	profile := runtimecontract.ModelProviderConfiguration{
		Schema: runtimecontract.ModelProviderConfigurationSchema, ManagedBy: "git",
		SourceRevision: strings.Repeat("c", 40), Engine: "opencode", EngineVersion: runtimecontract.OpenCodeVersion,
		ToolMode: "managed_mcp", ProviderID: "lan-http", BaseURL: "http://192.168.10.50:8080/api/v1",
		API: runtimecontract.ModelAPIChatCompletions, RouteKind: "DIRECT", ProbeMode: "MAX_TOKENS",
		AddressCIDRs: []string{"192.168.10.50/32"}, Models: []runtimecontract.ModelProviderModel{},
	}
	contextTokens := int32(65536)
	item := entity.ProviderDefinition{Key: profile.DefinitionKey(), ModelProvider: &profile, Available: true,
		Models: []entity.ModelCapability{
			{ID: "model-a", ProviderDefinitionKey: profile.DefinitionKey(), Available: true, ContextWindowTokens: &contextTokens, InputModalities: []string{"text"}},
			{ID: "model-b", ProviderDefinitionKey: profile.DefinitionKey()},
		}}
	result := castProviderDefinition(item)
	if !result.LocalHttp || !result.ModelProbeAvailable || result.RegistrationSha256 == "" || len(result.RuntimePolicies) != 1 || len(profile.Models) != 0 {
		t.Fatal("wrong published local configuration")
	}
	observed, policy := result.Models[0], result.RuntimePolicies[0]
	if observed.GetContextWindowTokens() != contextTokens || observed.MaximumOutputTokens != nil || len(observed.InputModalities) != 1 ||
		policy.ModelId != observed.Id || policy.ContextWindowTokens != 8192 || policy.MaximumOutputTokens != 1024 || !policy.Eligible {
		t.Fatal("local capabilities and execution policy were conflated")
	}
}
