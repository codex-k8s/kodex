package providercredential

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	kubernetesstore "github.com/codex-k8s/kodex/services/internal/secret-broker/internal/kubernetes"
)

// TestGatewayModelProbeRequiresExactResponse verifies a bounded POST over a controlled HTTP
// endpoint and rejects a successful response that names another model.
// TestGatewayModelProbeRequiresExactResponse проверяет ограниченный POST на управляемом HTTP
// endpoint и отклоняет успешный ответ, в котором указана другая модель.
func TestGatewayModelProbeRequiresExactResponse(t *testing.T) {
	for _, test := range []struct {
		providerID, baseURL, api, path, limitKey, response string
	}{
		{"openai", "https://api.openai.com/v1", runtimecontract.ModelAPIChatCompletions, "/v1/chat/completions", "max_completion_tokens", `{"object":"chat.completion","id":"fixture","model":"MODEL","choices":[{"finish_reason":"stop","message":{"role":"assistant","content":"OK"}}]}`},
		{"acme", "https://acme.example.org/platform/v2", runtimecontract.ModelAPIChatCompletions, "/platform/v2/chat/completions", "max_completion_tokens", `{"object":"chat.completion","id":"fixture","model":"MODEL","choices":[{"finish_reason":"stop","message":{"role":"assistant","content":"OK"}}]}`},
		{"zai", "https://api.z.ai/api/paas/v4", runtimecontract.ModelAPIChatCompletions, "/api/paas/v4/chat/completions", "max_tokens", `{"id":"fixture","model":"MODEL","choices":[{"finish_reason":"stop","message":{"role":"assistant","content":"OK"}}]}`},
		{"legacy", "https://legacy.example.org/platform/v2", runtimecontract.ModelAPIChatCompletions, "/platform/v2/chat/completions", "max_tokens", `{"id":"fixture","model":"MODEL","choices":[{"finish_reason":"stop","message":{"role":"assistant","content":"OK"}}]}`},
		{"openai", "https://api.openai.com/v1", runtimecontract.ModelAPIResponses, "/v1/responses", "max_output_tokens", `{"object":"response","id":"fixture","model":"MODEL","status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"OK"}]}]}`},
		{"acme", "https://acme.example.org/platform/v2", runtimecontract.ModelAPIResponses, "/platform/v2/responses", "max_output_tokens", `{"object":"response","id":"fixture","model":"MODEL","status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"OK"}]}]}`},
		{"anthropic", "https://api.anthropic.com/v1", runtimecontract.ModelAPIMessages, "/v1/messages", "max_tokens", `{"type":"message","id":"fixture","model":"MODEL","role":"assistant","stop_reason":"end_turn","content":[{"type":"text","text":"OK"}]}`},
		{"alternate", "https://alternate.example.org/platform/v2", runtimecontract.ModelAPIMessages, "/platform/v2/messages", "max_tokens", `{"type":"message","id":"fixture","model":"MODEL","role":"assistant","stop_reason":"end_turn","content":[{"type":"text","text":"OK"}]}`},
	} {
		t.Run(test.providerID+"_"+test.api, func(t *testing.T) {
			config := gatewayCatalogFixture()
			config.ProviderID, config.BaseURL, config.API = test.providerID, test.baseURL, test.api
			if test.providerID == "legacy" {
				config.ProbeMode = "MAX_TOKENS"
			}
			if test.providerID == "zai" {
				config.Models[0].ID = "glm-5.3"
			}
			if test.api == runtimecontract.ModelAPIMessages {
				config.Models[0].MaximumOutputTokens = 32
			}
			model := config.Models[0]
			budget := modelProbeMaximumTokens
			if test.api == runtimecontract.ModelAPIResponses {
				budget = modelProbeReasoningTokens
			}
			raw, err := runtimecontract.EncodeGatewayProviderAuthentication(config.DefinitionKey(), []byte("synthetic-model-probe-key"))
			if err != nil {
				t.Fatal(err)
			}
			var requests atomic.Int32
			remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body map[string]any
				if r.Method != http.MethodPost || r.URL.Path != test.path ||
					json.NewDecoder(io.LimitReader(r.Body, 1024)).Decode(&body) != nil ||
					body["model"] != model.ID || body[test.limitKey] != float64(min(model.MaximumOutputTokens, budget)) ||
					body["tools"] != nil {
					t.Error("model probe crossed its request boundary")
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				for _, field := range []string{"max_tokens", "max_completion_tokens", "max_output_tokens"} {
					if _, present := body[field]; present != (field == test.limitKey) {
						t.Error("model probe sent an unexpected wire token limit field")
					}
				}
				if test.api == runtimecontract.ModelAPIMessages {
					if r.Header.Get("x-api-key") != "synthetic-model-probe-key" || r.Header.Get("anthropic-version") == "" {
						t.Error("Messages request lost exact credentials")
					}
				} else if r.Header.Get("Authorization") != "Bearer synthetic-model-probe-key" {
					t.Error("OpenAI request lost exact credentials")
				}
				modelID := model.ID
				if requests.Add(1) > 1 {
					modelID = "another-model"
				}
				_, _ = io.WriteString(w, strings.ReplaceAll(test.response, "MODEL", modelID))
			}))
			defer remote.Close()
			target, err := url.Parse(remote.URL)
			if err != nil {
				t.Fatal(err)
			}
			installed, err := url.Parse(config.BaseURL)
			if err != nil {
				t.Fatal(err)
			}
			transport := catalogHTTPFunc(func(r *http.Request) (*http.Response, error) {
				if r.URL.Scheme != "https" || r.URL.Host != installed.Host || r.URL.Path != test.path {
					return nil, errors.New("probe target is not the installed fixture")
				}
				// Подмена транспорта ограничена тестом и оставляет исходные method, path, headers и body.
				r.URL.Host, r.URL.Scheme = target.Host, target.Scheme
				return remote.Client().Do(r)
			})
			result, err := requestGatewayModelProbe(t.Context(), transport, config, model, raw)
			if err != nil || result.Source != CatalogModelProbe || len(result.Models) != 1 || result.Models[0].ID != model.ID {
				t.Fatalf("exact model probe failed: %#v %v", result, err)
			}
			wrong, err := requestGatewayModelProbe(t.Context(), transport, config, model, raw)
			if err != nil || wrong.Source != "" || wrong.Failure != CatalogFailureUnverified || len(wrong.Models) != 0 || requests.Load() != 2 {
				t.Fatalf("probe admitted wrong provider response: %#v %v", wrong, err)
			}
		})
	}
}

// TestGatewayModelProbeRejectsUnqualifiedRoutes proves the installed allowlist alone cannot make
// a paid request use an unknown token limit or a tool-only Coding Plan route.
// TestGatewayModelProbeRejectsUnqualifiedRoutes проверяет, что установленный профиль сам по себе
// не разрешает платный запрос с неизвестным лимитом или по маршруту Coding Plan для инструментов.
func TestGatewayModelProbeRejectsUnqualifiedRoutes(t *testing.T) {
	for _, test := range []struct {
		name, providerID, baseURL, api, routeKind, routeVersion string
	}{
		{"disabled", "acme", "https://acme.example.org/v1", runtimecontract.ModelAPIResponses, "DIRECT", ""},
		{"coding-plan", "zai-coding-plan", "https://api.z.ai/api/coding/paas/v4", runtimecontract.ModelAPIChatCompletions, "DIRECT", ""},
		{"coding-plan-with-standard-id", "zai", "https://api.z.ai/api/coding/paas/v4", runtimecontract.ModelAPIChatCompletions, "DIRECT", ""},

		{"proxy-with-native-host", "openai", "https://api.openai.com/v1", runtimecontract.ModelAPIChatCompletions, "LITELLM", "1.0.0"},
	} {
		t.Run(test.name, func(t *testing.T) {
			config := gatewayCatalogFixture()
			config.ProviderID, config.BaseURL, config.API = test.providerID, test.baseURL, test.api
			config.RouteKind, config.RouteVersion = test.routeKind, test.routeVersion
			if test.name == "disabled" {
				config.ProbeMode = "DISABLED"
			}
			digest, err := config.Digest()
			if err != nil {
				t.Fatal(err)
			}
			store := &catalogStoreFixture{read: func(context.Context, string, kubernetesstore.ProviderCredentialDescriptor) ([]byte, error) {
				t.Fatal("unqualified model probe reached the credential store")
				return nil, nil
			}}
			service, err := New(t.Context(), store, NewCredentialClient(), DefaultDeviceAuthorizationTTL())
			if err != nil {
				t.Fatal(err)
			}
			if err := service.ConfigureModelProviderCatalog(gatewayProviderCatalogFixture(config)); err != nil {
				t.Fatal(err)
			}
			service.gatewayHTTP[config.DefinitionKey()] = catalogHTTPFunc(func(*http.Request) (*http.Response, error) {
				t.Fatal("unqualified model probe reached the model endpoint")
				return nil, nil
			})
			result, err := service.ObserveProviderModels(t.Context(), "pacc_fixture01", kubernetesstore.ProviderCredentialDescriptor{},
				CatalogMethodAPIKey, config.DefinitionKey(), config.Models[0].ID, digest)
			if err != nil || result.Failure != CatalogFailureUnverified || result.Source != "" || len(result.Models) != 0 {
				t.Fatalf("unqualified probe did not close safely: %#v %v", result, err)
			}
		})
	}
}

// TestProbeNeverAcceptsTruncatedOutput requires a terminal reply even when partial text is present.
// TestProbeNeverAcceptsTruncatedOutput требует завершения ответа даже при наличии части текста.
func TestProbeNeverAcceptsTruncatedOutput(t *testing.T) {
	for _, test := range []struct{ api, body, want string }{
		{runtimecontract.ModelAPIResponses, `{"object":"response","status":"incomplete","incomplete_details":{"reason":"max_output_tokens"}}`, "BUDGET"},
		{runtimecontract.ModelAPIResponses, `{"object":"response","status":"completed","incomplete_details":{"reason":"max_output_tokens"},"output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"OK"}]}]}`, "INVALID_REPLY"},
		{runtimecontract.ModelAPIChatCompletions, `{"choices":[{"finish_reason":"length","message":{"role":"assistant","content":"part"}}]}`, "BUDGET"},
		{runtimecontract.ModelAPIMessages, `{"type":"message","role":"assistant","stop_reason":"max_tokens","content":[{"type":"text","text":"part"}]}`, "BUDGET"},
		{runtimecontract.ModelAPIMessages, `{"type":"message","role":"assistant","stop_reason":"end_turn","content":[]}`, "INVALID_REPLY"},
	} {
		config := gatewayCatalogFixture()
		config.API = test.api
		raw := []byte(`{"id":"id","model":"test",` + test.body[1:])
		if got := modelProbeReply(config, "test", raw); got != test.want {
			t.Errorf("%s: got %q, want %q", test.api, got, test.want)
		}
		if got := modelProbeReply(config, "another", raw); got != "INVALID_REPLY" {
			t.Error("wrong model accepted")
		}
	}
}

// TestProbeTransportFailureDoesNotRetry checks that one paid attempt yields only bounded diagnostics.
// TestProbeTransportFailureDoesNotRetry проверяет единственный платный запрос и ограниченную диагностику.
func TestProbeTransportFailureDoesNotRetry(t *testing.T) {
	config := gatewayCatalogFixture()
	config.RouteKind = "DIRECT"
	config.API = runtimecontract.ModelAPIResponses
	key, err := runtimecontract.EncodeGatewayProviderAuthentication(config.DefinitionKey(), []byte("synthetic-key-for-probe"))
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		status  int
		failure ModelCatalogFailure
		reason  string
	}{
		{401, CatalogFailureAuthorization, ""}, {403, CatalogFailureAuthorization, ""}, {504, CatalogFailureUnverified, "TIMEOUT"},
		{429, CatalogFailureUnavailable, ""}, {503, CatalogFailureUnavailable, ""}, {200, CatalogFailureUnverified, "INVALID_REPLY"}, {0, CatalogFailureUnavailable, ""},
	} {
		calls := 0
		client := catalogHTTPFunc(func(r *http.Request) (*http.Response, error) {
			calls++
			if test.status == 0 {
				return nil, errors.New("connection refused")
			}
			return &http.Response{StatusCode: test.status, Body: io.NopCloser(strings.NewReader("untrusted remote response"))}, nil
		})
		result, err := requestGatewayModelProbe(t.Context(), client, config, config.Models[0], key)
		if err != nil || calls != 1 || result.Failure != test.failure || result.ProbeFailure != test.reason || len(result.Models) != 0 || result.Source != "" {
			t.Errorf("status %d: unexpected result %+v, calls %d, error %v", test.status, result, calls, err)
		}
	}
}

// TestProbeUntrustedTLS prevents an untrusted server from receiving the credential or claiming a usable model.
// TestProbeUntrustedTLS исключает передачу ключа недоверенному серверу и ложное подтверждение модели.
func TestProbeUntrustedTLS(t *testing.T) {
	t.Parallel()
	config := gatewayCatalogFixture()
	config.RouteKind = "DIRECT"
	config.API = runtimecontract.ModelAPIResponses
	key, err := runtimecontract.EncodeGatewayProviderAuthentication(config.DefinitionKey(), []byte("synthetic-key-for-probe"))
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("TLS verification allowed a request to an untrusted server")
	}))
	defer server.Close()
	client := newGatewayCatalogHTTPClient(config)
	transport := client.Transport.(*http.Transport)
	transport.Proxy = nil
	target, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	result, err := requestGatewayModelProbe(t.Context(), catalogHTTPFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		r.URL.Host = target.Host
		return client.Do(r)
	}), config, config.Models[0], key)
	if err != nil || calls != 1 || result.Failure != CatalogFailureUnavailable || len(result.Models) != 0 || result.Source != "" {
		t.Fatal("untrusted response accepted or retried")
	}
}
