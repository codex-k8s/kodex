package runtimepolicy

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/external/egress-gateway/internal/policy"
)

// TestCatalogAppendKeepsExistingSignedRuntimeGrant drives the production policy loader and
// signed grant verifier with an existing route, a new published route and unapproved mutations.
// TestCatalogAppendKeepsExistingSignedRuntimeGrant проверяет штатный загрузчик политики и
// проверку подписи допуска на прежнем маршруте, новом опубликованном маршруте и подменах.
func TestCatalogAppendKeepsExistingSignedRuntimeGrant(t *testing.T) {
	firstRevision := strings.Repeat("a", 40)
	nextRevision := strings.Repeat("b", 40)
	first := runtimecontract.ModelProviderConfiguration{Schema: runtimecontract.ModelProviderConfigurationSchema, ManagedBy: "git", SourceRevision: firstRevision,
		Engine: "opencode", EngineVersion: runtimecontract.OpenCodeVersion, ToolMode: "managed_mcp", ProviderID: "provider-a", BaseURL: "https://a.example.invalid/v1", API: runtimecontract.ModelAPIChatCompletions, AddressCIDRs: []string{"192.0.2.1/32", "192.0.2.3/32"},
		Models: []runtimecontract.ModelProviderModel{{ID: "model-a", ContextWindowTokens: 32768, MaximumOutputTokens: 1024}}}
	catalog := runtimecontract.ModelProviderCatalog{Schema: runtimecontract.ModelProviderCatalogSchema, ManagedBy: "git", SourceRevision: firstRevision, DefaultProvider: first.DefinitionKey(), DefaultModel: "model-a", Providers: []runtimecontract.ModelProviderConfiguration{first}}
	key := []byte(strings.Repeat("synthetic", 8))
	grantFor := func(config *runtimecontract.ModelProviderConfiguration, signingKey []byte) string {
		t.Helper()
		grant, err := runtimecontract.SignRuntimeProxyAccessGrant(signingKey, "synthetic-execution", strings.Repeat("c", 64), runtimecontract.RuntimeWebAccess{Mode: runtimecontract.RuntimeWebAccessNone, Rules: []runtimecontract.RuntimeWebAccessRule{}}, config)
		if err != nil {
			t.Fatal(err)
		}
		return grant
	}
	setPolicy := func(catalog runtimecontract.ModelProviderCatalog) *Active {
		t.Helper()
		path := filepath.Join("..", "..", "..", "..", "..", "deploy/k8s/base/egress-gateway/policy.json")
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var document policy.Document
		if err := json.Unmarshal(raw, &document); err != nil {
			t.Fatal(err)
		}
		document.Spec.ModelProviderCatalog = &catalog
		document.Spec.Destinations = append(document.Spec.Destinations, policy.Destination{Hostname: "a.example.invalid", Port: 443}, policy.Destination{Hostname: "b.example.invalid", Port: 443})
		raw, err = json.Marshal(document)
		if err != nil {
			t.Fatal(err)
		}
		path = filepath.Join(t.TempDir(), "policy.json")
		if err := os.WriteFile(path, raw, 0600); err != nil {
			t.Fatal(err)
		}
		digest, err := policy.DigestFile(path)
		if err != nil {
			t.Fatal(err)
		}
		base, err := policy.LoadFile(path, document.Metadata.Revision, digest)
		if err != nil {
			t.Fatal(err)
		}
		active, err := New(base, key)
		if err != nil {
			t.Fatal(err)
		}
		return active
	}
	oldGrant := grantFor(&first, key)
	if _, ok := setPolicy(catalog).AuthorizeAuthenticated("a.example.invalid", 443, oldGrant); !ok {
		t.Fatal("original runtime grant was not eligible")
	}
	added := first
	added.ProviderID, added.BaseURL, added.AddressCIDRs = "provider-b", "https://b.example.invalid/v1", []string{"192.0.2.2/32"}
	added.SourceRevision = nextRevision
	catalog.SourceRevision = nextRevision
	catalog.Providers = append(catalog.Providers, added)
	if err := catalog.Validate(); err != nil {
		t.Fatal("append refused unchanged route provenance")
	}
	published := setPolicy(catalog)
	selected, ok := catalog.Provider(first.DefinitionKey())
	if !ok {
		t.Fatal("old definition disappeared")
	}
	oldDigest, err := first.Digest()
	if err != nil {
		t.Fatal(err)
	}
	selectedDigest, err := selected.Digest()
	if err != nil || oldDigest != selectedDigest {
		t.Fatal("old configuration digest changed")
	}
	if _, ok := published.AuthorizeAuthenticated("a.example.invalid", 443, oldGrant); !ok {
		t.Fatal("append invalidated an existing grant")
	}
	if _, ok := published.AuthorizeAuthenticated("b.example.invalid", 443, grantFor(&added, key)); !ok {
		t.Fatal("published new route stayed unavailable")
	}
	if _, ok := published.AuthorizeAuthenticated("b.example.invalid", 443, oldGrant); ok {
		t.Fatal("old grant crossed provider boundary")
	}
	access, ok := published.AuthorizeAuthenticated("a.example.invalid", 443, oldGrant)
	if !ok || !access.ModelProvider.AllowsRequest("a.example.invalid", "/v1/chat/completions", "POST") || access.ModelProvider.AllowsRequest("a.example.invalid", "/wrong/chat/completions", "POST") {
		t.Fatal("provider URL tuple lost its exact request boundary")
	}
	if _, ok := published.AuthorizeAuthenticated("a.example.invalid", 443, grantFor(&first, []byte(strings.Repeat("unauthorized", 6)))); ok {
		t.Fatal("untrusted signer admitted")
	}
	for name, mutate := range map[string]func(*runtimecontract.ModelProviderConfiguration){
		"path": func(config *runtimecontract.ModelProviderConfiguration) {
			config.BaseURL = "https://a.example.invalid/v2"
		},
		"api": func(config *runtimecontract.ModelProviderConfiguration) {
			config.API = runtimecontract.ModelAPIResponses
		},
		"address": func(config *runtimecontract.ModelProviderConfiguration) {
			config.AddressCIDRs = []string{"192.0.2.4/32"}
		},
		"address order": func(config *runtimecontract.ModelProviderConfiguration) {
			config.AddressCIDRs = []string{"192.0.2.3/32", "192.0.2.1/32"}
		},
		"model":        func(config *runtimecontract.ModelProviderConfiguration) { config.Models[0].ID = "other-model" },
		"route source": func(config *runtimecontract.ModelProviderConfiguration) { config.SourceRevision = nextRevision },
	} {
		t.Run(name, func(t *testing.T) {
			candidate, err := first.Clone()
			if err != nil {
				t.Fatal(err)
			}
			mutate(&candidate)
			if _, ok := published.AuthorizeAuthenticated("a.example.invalid", 443, grantFor(&candidate, key)); ok {
				t.Fatal("uninstalled signed route qualified")
			}
		})
	}
	bad := catalog
	bad.SourceRevision = "not-a-commit"
	if bad.Validate() == nil {
		t.Fatal("invalid catalog revision admitted")
	}
	bad = catalog
	bad.Providers = append(bad.Providers, first)
	if bad.Validate() == nil {
		t.Fatal("duplicate route identity admitted")
	}
}
