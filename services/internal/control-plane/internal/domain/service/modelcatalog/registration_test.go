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
			name:   "image input",
			digest: "439a26e71fcdf79e50f881383f99210faa3b6081617c359d070bfe2f2c8252cd",
			setup: func(profile *runtimecontract.ModelProviderConfiguration) {
				profile.Models[0].ImageInput = true
			},
		},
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

// TestDecodeRegistrationCanonicalBoundaries proves that the creator and installed-route readback bind
// the same semantics, and that unauthorized fields cannot enter the canonical registration.
// TestDecodeRegistrationCanonicalBoundaries проверяет, что подача заявки и чтение установленного
// маршрута связывают одни поля. Поля вне заявки не попадают в канонический документ.
func TestDecodeRegistrationCanonicalBoundaries(t *testing.T) {
	const document = `{
	  "models":[{"maximum_output_tokens":8192,"context_window_tokens":32768,"id":"research/model:7b"}],
	  "api":"CHAT_COMPLETIONS","route_kind":"DIRECT","provider_id":"test-provider",
	  "base_url":"https://api.example.com/v1","schema":"kodex.model-provider-registration/v1"
	}`
	registration, err := DecodeRegistration([]byte(document))
	if err != nil {
		t.Fatal(err)
	}
	raw, digest, err := registration.Canonical()
	const canonical = `{"schema":"kodex.model-provider-registration/v1","provider_id":"test-provider","base_url":"https://api.example.com/v1","api":"CHAT_COMPLETIONS","route_kind":"DIRECT","models":[{"id":"research/model:7b","context_window_tokens":32768,"maximum_output_tokens":8192}]}`
	if err != nil || string(raw) != canonical || digest == "" || digest != RegistrationSHA256(registrationProfileFixture()) {
		t.Fatalf("canonical registration does not match installed route: err=%v", err)
	}

	for _, test := range []struct {
		name, from, to string
	}{
		{"duplicate provider", `"provider_id":"test-provider"`, `"provider_id":"test-provider","provider_id":"other"`},
		{"case alias", `"schema":`, `"Schema":`},
		{"operator pins", `"schema":`, `"address_cidrs":["8.8.8.8/32"],"schema":`},
		{"operator source", `"schema":`, `"source_revision":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","schema":`},
		{"credential", `"schema":`, `"api_key":"synthetic-input","schema":`},
		{"unreviewed model fields", `"id":`, `"cache_policy":{"revision":1},"id":`},
		{"null optional field", `"id":`, `"reasoning_effort":null,"id":`},
		{"null element", `[{"maximum_output_tokens"`, `[null,{"maximum_output_tokens"`},
		{"trailing document", `"schema":"kodex.model-provider-registration/v1"`, `"schema":"kodex.model-provider-registration/v1"} {}`},
		{"direct empty version", `"route_kind":"DIRECT"`, `"route_kind":"DIRECT","route_version":""`},
		{"intermediary without version", `"route_kind":"DIRECT"`, `"route_kind":"VLLM"`},
		{"private DNS suffix", `api.example.com`, `api.example.internal`},
		{"literal address", `api.example.com`, `127.0.0.1`},
		{"URL authentication", `api.example.com`, `name@api.example.com`},
		{"URL query", `api.example.com/v1`, `api.example.com/v1?query=value`},
		{"unknown protocol", `CHAT_COMPLETIONS`, `CHAT_STREAM`},
		{"output above context", `8192`, `32769`},
		{"malformed provider ID", `test-provider`, `test/provider`},
	} {
		t.Run(test.name, func(t *testing.T) {
			bad := strings.Replace(document, test.from, test.to, 1)
			if bad == document {
				t.Fatal("negative fixture did not change")
			}
			if _, err := DecodeRegistration([]byte(bad)); err != ErrInvalidRegistration {
				t.Fatalf("invalid request crossed the boundary: %v", err)
			}
		})
	}
	if _, err := DecodeRegistration([]byte(strings.Repeat(" ", maximumRegistrationBytes) + document)); err != ErrInvalidRegistration {
		t.Fatalf("oversized request crossed the boundary: %v", err)
	}
}

// TestLocalRegistrationBindsExactPublishedRoute requires an explicit empty discovery list and a matching private pin.
// TestLocalRegistrationBindsExactPublishedRoute требует явного пустого списка поиска и точного частного адреса.
func TestLocalRegistrationBindsExactPublishedRoute(t *testing.T) {
	const document = `{"schema":"kodex.model-provider-registration/v1","provider_id":"lan-http","base_url":"http://192.168.10.50:8080/v1","api":"CHAT_COMPLETIONS","route_kind":"DIRECT","probe_mode":"MAX_TOKENS","models":[]}`
	input, err := DecodeRegistration([]byte(document))
	if err != nil {
		t.Fatal(err)
	}
	body, digest, err := input.Canonical()
	// This value is computed independently by tools/install/provider_catalog_rollout.py.
	// Это значение независимо вычисляет tools/install/provider_catalog_rollout.py.
	const expected = "f53ce8d5c2c706fb46ba92685c0543699f9eca5e0af373e033b9c207a44a13ae"
	if err != nil || string(body) != document || digest != expected {
		t.Fatal("local proposal changed during canonicalization", err)
	}
	profile := registrationProfileFixture()
	profile.ProviderID, profile.BaseURL, profile.ProbeMode = input.ProviderID, input.BaseURL, input.ProbeMode
	profile.AddressCIDRs = []string{"192.168.10.50/32"}
	profile.Models = []runtimecontract.ModelProviderModel{}
	if got := RegistrationSHA256(profile); got != digest {
		t.Fatal("local provider fingerprint mismatch")
	}
	profile.AddressCIDRs = []string{"192.168.10.51/32"}
	if RegistrationSHA256(profile) != "" {
		t.Fatal("mismatched LAN pin accepted")
	}
	for _, raw := range []string{
		strings.Replace(document, `,"models":[]`, "", 1), strings.Replace(document, `"models":[]`, `"models":null`, 1),
		strings.Replace(document, `"models":[]`, `"models":[],"api_key":"forbidden"`, 1),
		strings.Replace(document, "192.168.10.50", "127.0.0.1", 1), strings.Replace(document, "192.168.10.50", "169.254.169.254", 1),
		strings.Replace(document, "192.168.10.50", "8.8.8.8", 1), strings.Replace(document, "192.168.10.50", "kubernetes.default.svc", 1),
	} {
		if _, err := DecodeRegistration([]byte(raw)); err == nil {
			t.Fatal("invalid local route accepted")
		}
	}
}
