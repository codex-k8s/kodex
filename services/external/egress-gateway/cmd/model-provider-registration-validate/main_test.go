package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
)

// TestPublicRegistrationRoute exercises public selection and the shared runtime address policy
// without networking. A nonpublic historical route does not disqualify an unrelated addition.
// TestPublicRegistrationRoute проверяет публичный маршрут и общую политику адресов без сети.
// Старый непубличный маршрут не закрывает независимое добавление.
func TestPublicRegistrationRoute(t *testing.T) {
	provider := runtimecontract.ModelProviderConfiguration{
		Schema: runtimecontract.ModelProviderConfigurationSchema, ManagedBy: "git", SourceRevision: strings.Repeat("a", 40),
		Engine: "opencode", EngineVersion: runtimecontract.OpenCodeVersion, ToolMode: "managed_mcp",
		ProviderID: "existing", BaseURL: "https://previous.example.invalid/v1", AddressCIDRs: []string{"192.0.2.7/32"},
		Models: []runtimecontract.ModelProviderModel{{ID: "fixture-model", ContextWindowTokens: 32768, MaximumOutputTokens: 1024}},
	}
	for name, test := range map[string]struct {
		addresses []string
		baseURL   string
		want      bool
	}{
		"local_ip":                 {addresses: []string{"192.168.10.50/32"}, baseURL: "http://192.168.10.50:8080/v1", want: true},
		"local_dns":                {addresses: []string{"172.20.4.10/32"}, baseURL: "http://inference.office.lan:8091/api/v1", want: true},
		"local_foreign_pin":        {addresses: []string{"192.168.10.51/32"}, baseURL: "http://192.168.10.50:8080/v1"},
		"local_public":             {addresses: []string{"8.8.8.8/32"}, baseURL: "http://models.example.com:8080/v1"},
		"local_mixed":              {addresses: []string{"192.168.10.50/32", "8.8.8.8/32"}, baseURL: "http://inference.office.lan:8080/v1"},
		"local_loopback":           {addresses: []string{"127.0.0.1/32"}, baseURL: "http://inference.office.lan:8080/v1"},
		"local_link_local":         {addresses: []string{"169.254.1.1/32"}, baseURL: "http://inference.office.lan:8080/v1"},
		"local_metadata":           {addresses: []string{"169.254.169.254/32"}, baseURL: "http://169.254.169.254:80/v1"},
		"local_cluster":            {addresses: []string{"10.43.0.1/32"}, baseURL: "http://kubernetes.default.svc.cluster.local:443/v1"},
		"local_broad":              {addresses: []string{"192.168.10.0/24"}, baseURL: "http://inference.office.lan:8080/v1"},
		"public":                   {addresses: []string{"8.8.8.8/32", "2606:4700:4700::1111/128"}, want: true},
		"private":                  {addresses: []string{"10.12.0.1/32"}},
		"mixed_public_and_special": {addresses: []string{"8.8.8.8/32", "192.31.196.1/32"}},
		"cgnat":                    {addresses: []string{"100.64.0.1/32"}},
		"nat64":                    {addresses: []string{"64:ff9b::808:808/128"}},
		"broad_network":            {addresses: []string{"8.8.8.0/24"}},
		"hostname":                 {addresses: []string{"8.8.8.8/32"}, baseURL: "https://metadata.google.internal/v1"},
	} {
		t.Run(name, func(t *testing.T) {
			candidate := provider
			candidate.ProviderID = "candidate"
			candidate.API = runtimecontract.ModelAPIChatCompletions
			candidate.RouteKind = "DIRECT"
			candidate.BaseURL = "https://models.example.com/v1"
			if test.baseURL != "" {
				candidate.BaseURL = test.baseURL
			}
			if strings.HasPrefix(candidate.BaseURL, "http://") {
				candidate.Models = []runtimecontract.ModelProviderModel{}
			}
			candidate.AddressCIDRs = test.addresses
			catalog := runtimecontract.ModelProviderCatalog{
				Schema: runtimecontract.ModelProviderCatalogSchema, ManagedBy: "git", SourceRevision: strings.Repeat("b", 40),
				DefaultProvider: provider.DefinitionKey(), DefaultModel: provider.Models[0].ID,
				Providers: []runtimecontract.ModelProviderConfiguration{provider, candidate},
			}
			payload, err := json.Marshal(catalog)
			if err != nil {
				t.Fatal(err)
			}
			if got := validRegistrationRoute(bytes.NewReader(payload), candidate.DefinitionKey()); got != test.want {
				t.Fatalf("route eligibility = %t, want %t", got, test.want)
			}
			if validRegistrationRoute(bytes.NewReader(payload), "opencode-unknown") {
				t.Fatal("unknown route selected the catalog default")
			}
		})
	}
}
