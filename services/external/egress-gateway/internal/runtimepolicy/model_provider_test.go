package runtimepolicy

import (
	"strings"
	"testing"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/external/egress-gateway/internal/policy"
)

// TestRuntimeGatewayGrantRequiresExactDeploymentConfiguration rejects different provider pins and prevents the provider grant from falling back to web destinations.
// TestRuntimeGatewayGrantRequiresExactDeploymentConfiguration отклоняет подмену привязки провайдера и исключает переход с модельного допуска на веб-направления.
func TestRuntimeGatewayGrantRequiresExactDeploymentConfiguration(t *testing.T) {
	base := runtimeBasePolicyFixture(t)
	config := runtimecontract.ModelProviderConfiguration{Schema: runtimecontract.ModelProviderConfigurationSchema, ManagedBy: "git", SourceRevision: strings.Repeat("a", 40), Engine: "opencode", EngineVersion: runtimecontract.OpenCodeVersion, ToolMode: "managed_mcp", ProviderID: "test-gateway", BaseURL: "https://gateway.example.invalid/v1", AddressCIDRs: []string{"192.0.2.4/32"}, Models: []runtimecontract.ModelProviderModel{{ID: "test-model", ContextWindowTokens: 32768, MaximumOutputTokens: 1024}}}
	second, err := config.Clone()
	if err != nil {
		t.Fatal(err)
	}
	second.ProviderID = "second-gateway"
	second.BaseURL = "https://gateway.example.invalid/second/v1"
	second.API = runtimecontract.ModelAPIResponses
	catalog := &runtimecontract.ModelProviderCatalog{
		Schema: runtimecontract.ModelProviderCatalogSchema, ManagedBy: "git", SourceRevision: config.SourceRevision,
		DefaultProvider: config.DefinitionKey(), DefaultModel: config.Models[0].ID,
		Providers: []runtimecontract.ModelProviderConfiguration{config, second},
	}
	providers, err := policy.NewModelProviderAccess(base, catalog)
	if err != nil {
		t.Fatal(err)
	}
	key := []byte(strings.Repeat("synthetic", 8))
	active, err := New(base, key, providers)
	if err != nil {
		t.Fatal(err)
	}
	web := runtimecontract.RuntimeWebAccess{Mode: runtimecontract.RuntimeWebAccessAllowlistReadOnly, Rules: []runtimecontract.RuntimeWebAccessRule{
		{DomainPattern: "other.example.invalid", Protocol: runtimecontract.RuntimeWebProtocolHTTPS, Port: 443, HTTPMethods: []string{"GET"}},
	}}
	grant, err := runtimecontract.SignRuntimeProxyAccessGrant(key, "synthetic-execution", strings.Repeat("a", 64), web, &config)
	if err != nil {
		t.Fatal(err)
	}
	access, ok := active.AuthorizeAuthenticated("gateway.example.invalid", 443, grant)
	if !ok || !access.ProviderAccess || access.ModelProvider == nil || !access.ProviderAllowsRequest("gateway.example.invalid", "/v1/chat/completions", "POST") {
		t.Fatal("approved gateway rejected")
	}
	for _, host := range []string{"api.openai.com", "other.example.invalid"} {
		if _, ok := active.AuthorizeAuthenticated(host, 443, grant); ok {
			t.Fatal("gateway grant fell back")
		}
	}
	webGrant, err := runtimecontract.SignRuntimeWebAccessGrant(key, "synthetic-web-execution", strings.Repeat("a", 64), web)
	if err != nil {
		t.Fatal(err)
	}
	webAccess, ok := active.AuthorizeAuthenticated("other.example.invalid", 443, webGrant)
	if !ok || webAccess.ProviderAccess || !runtimecontract.RuntimeWebAccessAllowsRequest(webAccess.WebAccess, "other.example.invalid", "GET") {
		t.Fatal("separate web grant did not admit its configured HTTPS GET")
	}
	deferred, err := New(base, key, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := deferred.AuthorizeAuthenticated("other.example.invalid", 443, grant); ok {
		t.Fatal("missing model catalog caused a model grant to fall back to web access")
	}
	if _, ok := deferred.AuthorizeAuthenticated("gateway.example.invalid", 443, grant); ok {
		t.Fatal("model grant was accepted without a deployed catalog")
	}
	if _, ok := deferred.AuthorizeAuthenticated("other.example.invalid", 443, webGrant); !ok {
		t.Fatal("deferred model catalog disabled unrelated web access")
	}
	secondGrant, err := runtimecontract.SignRuntimeProxyAccessGrant(key, "synthetic-execution", strings.Repeat("a", 64), web, &second)
	if err != nil {
		t.Fatal(err)
	}
	secondAccess, ok := active.AuthorizeAuthenticated("gateway.example.invalid", 443, secondGrant)
	if !ok || !secondAccess.ProviderAllowsRequest("gateway.example.invalid", "/second/v1/responses", "POST") || secondAccess.ProviderAllowsRequest("gateway.example.invalid", "/v1/chat/completions", "POST") || access.ProviderAllowsRequest("gateway.example.invalid", "/second/v1/responses", "POST") {
		t.Fatal("same-host routes lost exact API/base-path authority")
	}
	forgedRoute, _ := second.Route()
	forgedRoute.API = runtimecontract.ModelAPIChatCompletions
	if providers.MatchesModelProviderRoute("gateway.example.invalid", &forgedRoute) {
		t.Fatal("API substitution accepted under unchanged digest")
	}
	changed := config
	changed.AddressCIDRs = []string{"192.0.2.5/32"}
	wrong, err := runtimecontract.SignRuntimeProxyAccessGrant(key, "synthetic-execution", strings.Repeat("a", 64), web, &changed)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := active.AuthorizeAuthenticated("gateway.example.invalid", 443, wrong); ok {
		t.Fatal("different configuration accepted")
	}
}
