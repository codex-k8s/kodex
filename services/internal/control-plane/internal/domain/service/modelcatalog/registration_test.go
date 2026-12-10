package modelcatalog

import (
	"strings"
	"testing"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
)

// registrationProfileFixture supplies an installed public route without reading configuration or DNS.
// registrationProfileFixture задаёт установленный публичный маршрут без чтения конфигурации или DNS.
func registrationProfileFixture() runtimecontract.ModelProviderConfiguration {
	return runtimecontract.ModelProviderConfiguration{
		Schema: runtimecontract.ModelProviderConfigurationSchema, ManagedBy: "git", SourceRevision: strings.Repeat("a", 40),
		Engine: "opencode", EngineVersion: runtimecontract.OpenCodeVersion, ToolMode: "managed_mcp",
		ProviderID: "test-provider", BaseURL: "https://api.example.com/v1", API: runtimecontract.ModelAPIChatCompletions,
		RouteKind: "DIRECT", AddressCIDRs: []string{"8.8.8.8/32"},
		Models: []runtimecontract.ModelProviderModel{{ID: "research/model:7b", ContextWindowTokens: 32_768, MaximumOutputTokens: 8_192}},
	}
}

// TestRegistrationSHA256MatchesBrowser compares JSON.stringify digests built by registration.ts.
// TestRegistrationSHA256MatchesBrowser сверяет дайджесты JSON.stringify, полученные из registration.ts.
func TestRegistrationSHA256MatchesBrowser(t *testing.T) {
	for _, test := range []struct {
		name   string
		digest string
		setup  func(*runtimecontract.ModelProviderConfiguration)
	}{
		{
			name:   "explicit port and route version",
			digest: "15d34bd6edd07a82fc81cc5ce9ad006cbe23bbb7b05b83d1808e5245e3ee9899",
			setup: func(profile *runtimecontract.ModelProviderConfiguration) {
				profile.BaseURL = "https://api.example.com:443/custom/v1"
				profile.API, profile.RouteKind, profile.RouteVersion = runtimecontract.ModelAPIResponses, "LITELLM", "1.12.3-rc5"
				profile.Models = append(profile.Models, runtimecontract.ModelProviderModel{
					ID: "large/tool-model", ContextWindowTokens: 2_000_000, MaximumOutputTokens: 1,
				})
			},
		},
		{
			name:   "efforts and ASCII escaping",
			digest: "7bce4db1916c737cb5ba7afdd4bd9458ea162058bccbebfa13dca304e66c5b8b",
			setup: func(profile *runtimecontract.ModelProviderConfiguration) {
				profile.BaseURL, profile.API = "https://api.example.com/llm&tools/v1", runtimecontract.ModelAPIResponses
				profile.Models[0].ReasoningEffort = &runtimecontract.ModelReasoningEffortPolicy{
					AllowedEfforts: []string{"none", "low", "max"}, DefaultEffort: "max",
				}
				profile.Models = append(profile.Models,
					runtimecontract.ModelProviderModel{ID: "research/another", ContextWindowTokens: 32_768, MaximumOutputTokens: 8_192,
						ReasoningEffort: &runtimecontract.ModelReasoningEffortPolicy{AllowedEfforts: []string{"minimal", "xhigh"}, DefaultEffort: "minimal"}},
					runtimecontract.ModelProviderModel{ID: "research/no-effort", ContextWindowTokens: 32_768, MaximumOutputTokens: 8_192})
			},
		},
		{
			name:   "Messages budget",
			digest: "59dbee83fb40a57df6c3653f5767cb4c7c7ba5b2bf4de742f57ebcef93c91676",
			setup: func(profile *runtimecontract.ModelProviderConfiguration) {
				profile.API = runtimecontract.ModelAPIMessages
				budget := int32(16_000)
				profile.Models[0].MaximumOutputTokens = 32_000
				profile.Models[0].ThinkingBudgetTokens = &budget
			},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			profile := registrationProfileFixture()
			test.setup(&profile)
			if got := RegistrationSHA256(profile); got != test.digest {
				t.Fatalf("registration fingerprint = %q, want %q", got, test.digest)
			}
		})
	}
}

// TestRegistrationSHA256OrderAndInstallationMetadata verifies that order is bound and public pins are only validated.
// TestRegistrationSHA256OrderAndInstallationMetadata проверяет привязку порядка и отсутствие публичных pins в отпечатке.
func TestRegistrationSHA256OrderAndInstallationMetadata(t *testing.T) {
	profile := registrationProfileFixture()
	profile.Models[0].ReasoningEffort = &runtimecontract.ModelReasoningEffortPolicy{
		AllowedEfforts: []string{"low", "high"}, DefaultEffort: "high",
	}
	profile.Models = append(profile.Models, runtimecontract.ModelProviderModel{
		ID: "another", ContextWindowTokens: 32_768, MaximumOutputTokens: 8_192,
	})
	digest := RegistrationSHA256(profile)
	if digest == "" {
		t.Fatal("registration fingerprint is empty")
	}
	profile.SourceRevision = strings.Repeat("b", 40)
	profile.AddressCIDRs = []string{"1.1.1.1/32", "2606:4700:4700::1111/128"}
	if got := RegistrationSHA256(profile); got != digest {
		t.Fatal("installation metadata changed the registration fingerprint")
	}
	profile.Models[0], profile.Models[1] = profile.Models[1], profile.Models[0]
	if got := RegistrationSHA256(profile); got == "" || got == digest {
		t.Fatal("model order was lost")
	}
	profile.Models[0], profile.Models[1] = profile.Models[1], profile.Models[0]
	profile.Models[0].ReasoningEffort.AllowedEfforts = []string{"high", "low"}
	if got := RegistrationSHA256(profile); got == "" || got == digest {
		t.Fatal("reasoning effort order was lost")
	}
}

// TestRegistrationSHA256RejectsUnsupportedProfiles rejects valid installation profiles outside the browser contract.
// TestRegistrationSHA256RejectsUnsupportedProfiles отклоняет допустимые профили установки за пределами контракта заявки.
func TestRegistrationSHA256RejectsUnsupportedProfiles(t *testing.T) {
	for _, test := range []struct {
		name  string
		setup func(*runtimecontract.ModelProviderConfiguration)
	}{
		{"implicit API", func(p *runtimecontract.ModelProviderConfiguration) { p.API = "" }},
		{"implicit route kind", func(p *runtimecontract.ModelProviderConfiguration) { p.RouteKind = "" }},
		{"direct version", func(p *runtimecontract.ModelProviderConfiguration) { p.RouteVersion = "1.2.3" }},
		{"noncanonical scheme", func(p *runtimecontract.ModelProviderConfiguration) { p.BaseURL = "HTTPS://api.example.com/v1" }},
		{"private hostname", func(p *runtimecontract.ModelProviderConfiguration) { p.BaseURL = "https://api.example.internal/v1" }},
		{"one private pin", func(p *runtimecontract.ModelProviderConfiguration) {
			p.AddressCIDRs = append(p.AddressCIDRs, "10.1.2.3/32")
		}},
		{"reserved pin", func(p *runtimecontract.ModelProviderConfiguration) { p.AddressCIDRs = []string{"192.0.2.1/32"} }},
		{"explicit context policy", func(p *runtimecontract.ModelProviderConfiguration) {
			p.Models[0].ContextPolicy = &runtimecontract.ModelContextPolicy{Revision: 1}
		}},
		{"explicit cache policy", func(p *runtimecontract.ModelProviderConfiguration) {
			p.Models[0].CachePolicy = &runtimecontract.ModelCachePolicy{
				Revision: 1, Optimization: "NO_HINTS", ReuseScope: "SESSION",
				Qualification: runtimecontract.ModelCacheQualification{Mechanism: "NONE", Status: "UNKNOWN", Source: "NONE"},
			}
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			profile := registrationProfileFixture()
			test.setup(&profile)
			if profile.Validate() != nil {
				t.Fatal("fixture must pass common installed profile validation")
			}
			if got := RegistrationSHA256(profile); got != "" {
				t.Fatal("unsupported profile received a registration fingerprint")
			}
		})
	}
}
