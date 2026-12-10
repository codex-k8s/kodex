package runtimepolicy

import (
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
	base := runtimeBasePolicyFixture(t)
	baseRevision, baseDigest := base.Revision(), base.Digest()
	key := []byte(strings.Repeat("synthetic", 8))
	grantFor := func(config *runtimecontract.ModelProviderConfiguration, signingKey []byte) string {
		t.Helper()
		grant, err := runtimecontract.SignRuntimeProxyAccessGrant(signingKey, "synthetic-execution", strings.Repeat("c", 64), runtimecontract.RuntimeWebAccess{Mode: runtimecontract.RuntimeWebAccessNone, Rules: []runtimecontract.RuntimeWebAccessRule{}}, config)
		if err != nil {
			t.Fatal(err)
		}
		return grant
	}
	setPolicy := func(catalog *runtimecontract.ModelProviderCatalog) (*Active, *policy.ModelProviderAccess) {
		t.Helper()
		providers, err := policy.NewModelProviderAccess(base, catalog)
		if err != nil {
			t.Fatal(err)
		}
		active, err := New(base, key, providers)
		if err != nil {
			t.Fatal(err)
		}
		return active, providers
	}
	oldGrant := grantFor(&first, key)
	original, originalProviders := setPolicy(&catalog)
	if _, ok := original.AuthorizeAuthenticated("a.example.invalid", 443, oldGrant); !ok {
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
	published, publishedProviders := setPolicy(&catalog)
	if base.Digest() != baseDigest || base.Revision() != baseRevision ||
		originalProviders.Digest() != baseDigest || originalProviders.Revision() != baseRevision ||
		publishedProviders.Digest() != baseDigest || publishedProviders.Revision() != baseRevision ||
		original.Digest() != baseDigest || published.Digest() != baseDigest ||
		original.Revision() != published.Revision() {
		t.Fatal("catalog append changed the base policy identity")
	}
	if !base.Allows("github.com", 443) || !publishedProviders.Allows("github.com", 443) ||
		base.Allows("b.example.invalid", 443) || originalProviders.Allows("b.example.invalid", 443) ||
		!publishedProviders.Allows("b.example.invalid", 443) || publishedProviders.Allows("b.example.invalid", 444) ||
		publishedProviders.ModelProviderRoute("github.com") != nil {
		t.Fatal("catalog append changed an unrelated destination or crossed broker policy boundaries")
	}
	if _, ok := published.AuthorizeAuthenticated("b.example.invalid", 443, grantFor(nil, key)); ok {
		t.Fatal("broker catalog alone established runtime provider authority")
	}
	web := runtimecontract.RuntimeWebAccess{Mode: runtimecontract.RuntimeWebAccessAllowlistReadOnly, Rules: []runtimecontract.RuntimeWebAccessRule{
		{DomainPattern: "b.example.invalid", Protocol: runtimecontract.RuntimeWebProtocolHTTPS, Port: 443, HTTPMethods: []string{"GET"}},
	}}
	webGrant, err := runtimecontract.SignRuntimeWebAccessGrant(key, "synthetic-web-execution", strings.Repeat("c", 64), web)
	if err != nil {
		t.Fatal(err)
	}
	webAccess, ok := published.AuthorizeAuthenticated("b.example.invalid", 443, webGrant)
	if !ok || webAccess.ProviderAccess || webAccess.ModelProvider != nil ||
		!runtimecontract.RuntimeWebAccessAllowsRequest(webAccess.WebAccess, "b.example.invalid", "GET") ||
		runtimecontract.RuntimeWebAccessAllowsRequest(webAccess.WebAccess, "b.example.invalid", "POST") {
		t.Fatal("broker catalog changed the authority of an independent web grant")
	}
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
	if _, err := policy.NewModelProviderAccess(base, &bad); err == nil {
		t.Fatal("invalid catalog revision admitted")
	}
	bad = catalog
	bad.Providers = append(bad.Providers, first)
	if _, err := policy.NewModelProviderAccess(base, &bad); err == nil {
		t.Fatal("duplicate route identity admitted")
	}
}
