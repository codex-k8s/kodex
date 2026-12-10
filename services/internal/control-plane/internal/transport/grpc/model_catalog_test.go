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
// from an available installed descriptor and that an equivalent key cannot qualify a custom endpoint.
// TestProviderDefinitionProbeBindsExactRoute проверяет, что публичный признак берётся из
// действующего дескриптора, а совпадающий ключ не квалифицирует пользовательский endpoint.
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
	if castProviderDefinition(definition).GetModelProbeAvailable() {
		t.Fatal("custom endpoint inherited the probe capability from its provider key")
	}
	definition.ModelProvider, definition.Available = &profile, false
	if castProviderDefinition(definition).GetModelProbeAvailable() {
		t.Fatal("disabled route exposed model probe capability")
	}
}
