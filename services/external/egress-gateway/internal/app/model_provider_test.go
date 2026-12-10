package app

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
)

// TestModelProviderCatalogRequiresACompleteIndependentPin covers the configured and deferred profiles.
// TestModelProviderCatalogRequiresACompleteIndependentPin проверяет режимы с каталогом и без него.
func TestModelProviderCatalogRequiresACompleteIndependentPin(t *testing.T) {
	config := nativeConfigurationFixture()
	if err := config.validate(); err != nil {
		t.Fatal(err)
	}
	config.ModelProviderConfigurationFile = "/synthetic/catalog.json"
	if err := config.validate(); err == nil {
		t.Fatal("configured catalog file without a digest was accepted")
	}
	config.ModelProviderConfigurationSHA256 = strings.Repeat("A", 64)
	if err := config.validate(); err == nil {
		t.Fatal("uppercase catalog digest was accepted")
	}
	config.ModelProviderConfigurationSHA256 = strings.Repeat("a", 64)
	if err := config.validate(); err != nil {
		t.Fatal(err)
	}
	config.ModelProviderConfigurationFile = "catalog.json"
	if err := config.validate(); err == nil {
		t.Fatal("relative catalog path was accepted")
	}
	config.ModelProviderConfigurationFile = ""
	if err := config.validate(); err == nil {
		t.Fatal("configured catalog digest without a file was accepted")
	}
}

// TestLoadModelProviderAccessProvesExactMountedBytes verifies bounded file handling and base isolation.
// TestLoadModelProviderAccessProvesExactMountedBytes проверяет чтение точного файла и изоляцию базовой политики.
func TestLoadModelProviderAccessProvesExactMountedBytes(t *testing.T) {
	base := loadRepositoryPolicy(t)
	if providers, err := loadModelProviderAccess(Config{}, base); providers != nil || err != nil {
		t.Fatalf("unexpected deferred profile: %v", err)
	}

	route := runtimecontract.ModelProviderConfiguration{
		Schema: runtimecontract.ModelProviderConfigurationSchema, ManagedBy: "git", SourceRevision: strings.Repeat("a", 40),
		Engine: "opencode", EngineVersion: runtimecontract.OpenCodeVersion, ToolMode: "managed_mcp",
		ProviderID: "synthetic-gateway", BaseURL: "https://provider.example.invalid/v1", AddressCIDRs: []string{"192.0.2.4/32"},
		Models: []runtimecontract.ModelProviderModel{{ID: "synthetic-model", ContextWindowTokens: 32768, MaximumOutputTokens: 1024}},
	}
	raw, err := json.Marshal(runtimecontract.ModelProviderCatalog{
		Schema: runtimecontract.ModelProviderCatalogSchema, ManagedBy: "git", SourceRevision: route.SourceRevision,
		DefaultProvider: route.DefinitionKey(), DefaultModel: route.Models[0].ID,
		Providers: []runtimecontract.ModelProviderConfiguration{route},
	})
	if err != nil {
		t.Fatal(err)
	}
	catalogPath := filepath.Join(t.TempDir(), "catalog.json")
	if err := os.WriteFile(catalogPath, raw, 0444); err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(raw)
	config := Config{ModelProviderConfigurationFile: catalogPath, ModelProviderConfigurationSHA256: hex.EncodeToString(digest[:])}
	providers, err := loadModelProviderAccess(config, base)
	if err != nil {
		t.Fatal(err)
	}
	if providers.Digest() != base.Digest() || base.Allows("provider.example.invalid", 443) ||
		!providers.Allows("provider.example.invalid", 443) {
		t.Fatal("catalog was not isolated from the base policy")
	}

	config.ModelProviderConfigurationSHA256 = strings.Repeat("b", 64)
	if providers, err := loadModelProviderAccess(config, base); providers != nil || err == nil {
		t.Fatal("catalog with a different digest was accepted")
	}
	config.ModelProviderConfigurationSHA256 = hex.EncodeToString(digest[:])
	if err := os.Chmod(catalogPath, 0644); err != nil {
		t.Fatal(err)
	}
	if providers, err := loadModelProviderAccess(config, base); providers != nil || err == nil {
		t.Fatal("writable catalog file was accepted")
	}

	malformed := []byte("{}")
	if err := os.WriteFile(catalogPath, malformed, 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(catalogPath, 0444); err != nil {
		t.Fatal(err)
	}
	digest = sha256.Sum256(malformed)
	config.ModelProviderConfigurationSHA256 = hex.EncodeToString(digest[:])
	if providers, err := loadModelProviderAccess(config, base); providers != nil || err == nil {
		t.Fatal("invalid catalog was accepted with the expected digest")
	}
}
