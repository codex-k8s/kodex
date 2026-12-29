package gateway

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/external/egress-gateway/internal/policy"
	"github.com/codex-k8s/kodex/services/external/egress-gateway/internal/runtimepolicy"
)

// localModelClient runs a real TLS CONNECT client on the broker or runtime profile.
// Its only dialable origin is an in-process HTTP server mapped to the approved private literal.
// localModelClient запускает настоящий CONNECT с TLS через профиль брокера или исполнителя.
// Разрешённому частному IP соответствует единственный доступный тестовый HTTP-сервер.
func localModelClient(t *testing.T, broker bool, config runtimecontract.ModelProviderConfiguration, handler http.HandlerFunc) *http.Client {
	t.Helper()
	origin := httptest.NewServer(handler)
	t.Cleanup(origin.Close)
	client, _ := pinnedModelClient(t, broker, config, origin.Listener.Addr().String())
	return client
}

// pinnedModelClient maps one controlled LAN endpoint to an isolated loopback listener for transport tests.
// pinnedModelClient связывает единственный разрешённый адрес локальной сети с тестовым сервером на loopback.
func pinnedModelClient(t *testing.T, broker bool, config runtimecontract.ModelProviderConfiguration, originAddress string) (*http.Client, []byte) {
	t.Helper()
	ep, err := netip.ParseAddrPort(originAddress)
	if err != nil || !ep.Addr().IsLoopback() || ep.Port() == 0 {
		t.Fatal("test model must listen on loopback")
	}
	base, _, external := providerGatewayFixture(t, "https://external.example.com/api", runtimecontract.ModelAPIChatCompletions)
	providers, err := policy.NewModelProviderAccess(base, &runtimecontract.ModelProviderCatalog{
		Schema: runtimecontract.ModelProviderCatalogSchema, ManagedBy: "git", SourceRevision: config.SourceRevision,
		DefaultProvider: external.DefinitionKey(), DefaultModel: external.Models[0].ID,
		Providers: []runtimecontract.ModelProviderConfiguration{external, config},
	})
	if err != nil {
		t.Fatal(err)
	}
	route, err := config.Route()
	if err != nil {
		t.Fatal(err)
	}
	if providers.Allows(route.ProxyHostname(), 443) || providers.Allows("inference.office.lan", 443) ||
		providers.ModelProviderRoute(route.ProxyHostname()) != nil || providers.LocalModelProviderRoute("external.example.com") != nil {
		t.Fatal("local and external provider policies overlapped")
	}
	resolver := &fakeResolver{err: io.ErrUnexpectedEOF}
	dialer := &continuityDialer{endpoints: map[netip.AddrPort]string{
		netip.MustParseAddrPort("192.168.10.50:8080"): originAddress,
	}}
	authority, roots := proxyAuthorityFixture(t)
	var server *Server
	connectHeaders := make(http.Header)
	if broker {
		server, err = NewLocalModelBroker(t.Context(), "127.0.0.1:0", providers, resolver, dialer, readyStub(true), newTestMetrics(t), authority)
	} else {
		key := []byte(strings.Repeat("synthetic", 8))
		active, policyErr := runtimepolicy.New(base, key, providers)
		if policyErr != nil {
			t.Fatal(policyErr)
		}
		web := runtimecontract.RuntimeWebAccess{Mode: runtimecontract.RuntimeWebAccessNone, Rules: []runtimecontract.RuntimeWebAccessRule{}}
		grant, signErr := runtimecontract.SignRuntimeProxyAccessGrant(key, "synthetic-execution", strings.Repeat("a", 64), web, &config)
		if signErr != nil {
			t.Fatal(signErr)
		}
		connectHeaders.Set("Proxy-Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte("kodex:"+grant)))
		server, err = NewAuthenticated(t.Context(), "127.0.0.1:0", active, resolver, dialer, readyStub(true), newTestMetrics(t), authority)
	}
	if err != nil {
		t.Fatal(err)
	}
	if err := server.Listen(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- server.Serve() }()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if err := server.Shutdown(ctx); err != nil {
			t.Error(err)
		}
		if err := <-done; err != nil {
			t.Error(err)
		}
		if resolver.calls != 0 || dialer.unexpected.Load() != 0 {
			t.Error("provider route consulted DNS or attempted an unapproved address or port")
		}
	})
	return &http.Client{Timeout: 4 * time.Second, Transport: &http.Transport{
		Proxy:              http.ProxyURL(&url.URL{Scheme: "http", Host: server.Address().String()}),
		ProxyConnectHeader: connectHeaders, DisableKeepAlives: true,
		TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS13},
	}, CheckRedirect: func(*http.Request, []*http.Request) error {
		t.Error("local provider redirect escaped the gateway")
		return http.ErrUseLastResponse
	}}, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: authority.certificate.Raw})
}

// localModelConfig returns a local descriptor with the same private pin for literal and DNS tests.
// localModelConfig возвращает дескриптор с одним частным IP для проверки буквального адреса и DNS.
func localModelConfig(host, api string) runtimecontract.ModelProviderConfiguration {
	return runtimecontract.ModelProviderConfiguration{
		Schema: runtimecontract.ModelProviderConfigurationSchema, ManagedBy: "git", SourceRevision: strings.Repeat("b", 40),
		Engine: "opencode", EngineVersion: runtimecontract.OpenCodeVersion, ToolMode: "managed_mcp",
		ProviderID: "office", BaseURL: "http://" + host + ":8080/v1", RouteKind: "DIRECT", API: api,
		AddressCIDRs: []string{"192.168.10.50/32"}, Models: []runtimecontract.ModelProviderModel{},
	}
}

// TestLocalModelProxy uses one pinned destination for discovery, probing and streaming generation.
// No routing headers, proxy grants or cookies reach the private HTTP endpoint.
// TestLocalModelProxy проверяет один закреплённый адрес для списка моделей, проверки и потокового ответа.
// Заголовки смены маршрута, допуски прокси и cookies не попадают на частный HTTP-сервер.
func TestLocalModelProxy(t *testing.T) {
	const payload = `{"model":"office-model","stream":true}`
	const first = "data: {\"choices\":[{\"delta\":{\"content\":\"hello\"}}]}\n\n"
	const last = "data: [DONE]\n\n"
	for _, test := range []struct {
		name, host, api, method, path string
		broker                        bool
	}{
		{"discovery", "192.168.10.50", runtimecontract.ModelAPIChatCompletions, "GET", "/models", true},
		{"probe", "inference.office.lan", runtimecontract.ModelAPIChatCompletions, "POST", "/chat/completions", true},
		{"runtime", "inference.office.lan", runtimecontract.ModelAPIChatCompletions, "POST", "/chat/completions", false},
		{"responses", "192.168.10.50", runtimecontract.ModelAPIResponses, "POST", "/responses", false},
		{"messages", "192.168.10.50", runtimecontract.ModelAPIMessages, "POST", "/messages", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			config := localModelConfig(test.host, test.api)
			received := make(chan struct{})
			var calls atomic.Int32
			wantBody := payload
			if test.method == "GET" {
				wantBody = ""
			}
			client := localModelClient(t, test.broker, config, func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				data, err := io.ReadAll(r.Body)
				if err != nil || string(data) != wantBody || r.Method != test.method || r.RequestURI != "/v1"+test.path ||
					r.Host != test.host+":8080" || r.TLS != nil || r.Header.Get("Cookie") != "" || r.Header.Get("Proxy-Authorization") != "" ||
					r.Header.Get("X-Original-URL") != "" || r.Header.Get("X-HTTP-Method-Override") != "" {
					t.Error("request changed or private header reached local origin")
				}
				if test.api == runtimecontract.ModelAPIMessages {
					if r.Header.Get("X-Api-Key") != "synthetic-api" || r.Header.Get("Anthropic-Version") != "2023-06-01" {
						t.Error("Messages headers changed")
					}
				} else if r.Header.Get("Authorization") != "Bearer synthetic-api" {
					t.Error("provider authentication changed")
				}
				if test.broker {
					w.Header().Set("Content-Type", "application/json")
					fmt.Fprint(w, "{}")
					return
				}
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(w, first)
				w.(http.Flusher).Flush()
				select {
				case <-received:
					fmt.Fprint(w, last)
				case <-time.After(2 * time.Second):
					t.Error("first stream event was buffered")
				case <-r.Context().Done():
					t.Error("provider stream closed early")
				}
			})
			req, err := http.NewRequestWithContext(t.Context(), test.method, config.ProxyBaseURL()+test.path, strings.NewReader(wantBody))
			if err != nil {
				t.Fatal(err)
			}
			if test.api == runtimecontract.ModelAPIMessages {
				req.Header.Set("X-Api-Key", "synthetic-api")
				req.Header.Set("Anthropic-Version", "2023-06-01")
			} else {
				req.Header.Set("Authorization", "Bearer synthetic-api")
			}
			req.Header.Set("Cookie", "synthetic=cookie")
			req.Header.Set("X-Original-URL", "/other")
			req.Header.Set("X-HTTP-Method-Override", "DELETE")
			response, err := client.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer response.Body.Close()
			if response.StatusCode != 200 || response.TLS == nil || calls.Load() != 1 {
				t.Fatal("approved TLS request did not reach provider exactly once")
			}
			want := "{}"
			if !test.broker {
				part := make([]byte, len(first))
				if _, err := io.ReadFull(response.Body, part); err != nil || string(part) != first {
					t.Fatal("missing initial stream event")
				}
				close(received)
				want = last
			}
			if rest, err := io.ReadAll(response.Body); err != nil || string(rest) != want {
				t.Fatal("incomplete provider body")
			}
		})
	}
}

// TestLocalModelBoundaries exercises both CONNECT policies and the shared inner HTTP checks.
// A foreign alias, changed pin or port and an unapproved operation cannot cause a dial.
// TestLocalModelBoundaries проверяет обе политики CONNECT и общие проверки HTTP внутри TLS.
// Чужое имя, подмена IP или порта и неразрешённая операция не приводят к соединению.
func TestLocalModelBoundaries(t *testing.T) {
	config := localModelConfig("inference.office.lan", runtimecontract.ModelAPIChatCompletions)
	for _, broker := range []bool{false, true} {
		t.Run(fmt.Sprintf("broker=%t", broker), func(t *testing.T) {
			client := localModelClient(t, broker, config, func(w http.ResponseWriter, _ *http.Request) {
				t.Error("denied request reached the local provider")
				w.WriteHeader(http.StatusBadRequest)
			})
			changedPort := config
			changedPort.BaseURL = "http://inference.office.lan:8090/v1"
			changedPin := config
			changedPin.AddressCIDRs = []string{"192.168.10.51/32"}
			for _, base := range []string{"https://inference.office.lan", "https://external.example.com", "https://api.openai.com", changedPort.ProxyBaseURL(), changedPin.ProxyBaseURL()} {
				req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, base+"/models", nil)
				if err != nil {
					t.Fatal(err)
				}
				req.Header.Set("Authorization", "Bearer synthetic-api")
				if response, err := client.Do(req); err == nil {
					response.Body.Close()
					t.Fatal("foreign CONNECT accepted")
				}
			}
			for _, test := range []struct{ name, method, path string }{
				{"query", "GET", "/models?other=1"},
				{"empty query", "GET", "/models?"},
				{"encoded", "GET", "/%6dodels"},
				{"foreign API", "POST", "/responses"},
				{"foreign path", "GET", "/other"},
				{"foreign method", "DELETE", "/models"},
				{"wrong host", "GET", "/models"},
				{"missing key", "GET", "/models"},
				{"duplicate key", "GET", "/models"},
				{"upgrade", "GET", "/models"},
				{"hop credential", "GET", "/models"},
				{"body on GET", "GET", "/models"},
			} {
				t.Run(test.name, func(t *testing.T) {
					req, err := http.NewRequestWithContext(t.Context(), test.method, config.ProxyBaseURL()+test.path, nil)
					if err != nil {
						t.Fatal(err)
					}
					req.Header.Set("Authorization", "Bearer synthetic-api")
					switch test.name {
					case "wrong host":
						req.Host = "inference.office.lan:8080"
					case "missing key":
						req.Header.Del("Authorization")
					case "duplicate key":
						req.Header.Add("Authorization", "Bearer synthetic-other")
					case "upgrade":
						req.Header.Set("Upgrade", "websocket")
					case "hop credential":
						req.Header.Set("Connection", "Authorization")
					case "body on GET":
						req.Body = io.NopCloser(strings.NewReader("x"))
						req.ContentLength = 1
					}
					resp, err := client.Do(req)
					if err != nil {
						t.Fatal(err)
					}
					defer resp.Body.Close()
					if resp.StatusCode != http.StatusForbidden {
						t.Fatal("unapproved HTTP operation allowed")
					}
				})
			}
			transport := client.Transport.(*http.Transport)
			if broker {
				transport.ProxyConnectHeader.Set("Proxy-Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte("kodex:synthetic")))
			} else {
				transport.ProxyConnectHeader.Del("Proxy-Authorization")
			}
			if response, err := client.Get(config.ProxyBaseURL() + "/models"); err == nil {
				response.Body.Close()
				t.Fatal("incorrect CONNECT credential profile was accepted")
			}
		})
	}
}

// TestLocalModelResponseIsolation prevents provider errors and redirects from exposing credentials.
// TestLocalModelResponseIsolation исключает отражение ключа в ошибке и переход по ответу провайдера.
func TestLocalModelResponseIsolation(t *testing.T) {
	const reflection = "synthetic-echo-of-request"
	logs := captureProviderResponsesLogs(t)
	for _, status := range []int{301, 302, 307, 308, 401, 403, 404, 429, 500} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			config := localModelConfig("192.168.10.50", runtimecontract.ModelAPIChatCompletions)
			var calls atomic.Int32
			client := localModelClient(t, false, config, func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				w.Header().Set("Location", "https://foreign.example.org/"+reflection)
				w.Header().Set("Set-Cookie", "fixture="+reflection)
				w.Header().Set("X-Reflected", r.Header.Get("Authorization"))
				w.WriteHeader(status)
				fmt.Fprint(w, r.Header.Get("Authorization"))
			})
			req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, config.ProxyBaseURL()+"/chat/completions", strings.NewReader("{}"))
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Authorization", "Bearer "+reflection)
			resp, err := client.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			data, err := io.ReadAll(resp.Body)
			want := status
			if status < 400 {
				want = http.StatusBadGateway
			}
			if err != nil || calls.Load() != 1 || resp.StatusCode != want || resp.Header.Get("Location") != "" ||
				strings.Contains(fmt.Sprint(resp.Header), reflection) || strings.Contains(string(data), reflection) {
				t.Fatal("unsafe local provider response")
			}
		})
	}
	if strings.Contains(logs.String(), reflection) {
		t.Fatal("local provider key appeared in diagnostic output")
	}
}

// TestLocalModelBridge serves the broker or the native runner fixture until its parent closes stdin.
// The ephemeral proxy grant and public CA are delivered over a private pipe, never the build log.
// TestLocalModelBridge обслуживает проверку брокера или исполнителя до закрытия stdin родительским процессом.
// Одноразовый допуск и открытый сертификат передаются по каналу процесса, без вывода в журнал сборки.
func TestLocalModelBridge(t *testing.T) {
	if os.Getenv("KODEX_TEST_MODEL_ORIGIN") == "" {
		t.Skip("requires native model fixture")
	}
	config := localModelConfig("192.168.10.50", runtimecontract.ModelAPIChatCompletions)
	config.BaseURL = "http://192.168.10.50:8080/api/v1"
	broker := os.Getenv("KODEX_TEST_MODEL_CLIENT") == "broker"
	client, ca := pinnedModelClient(t, broker, config, os.Getenv("KODEX_TEST_MODEL_ORIGIN"))
	transport := client.Transport.(*http.Transport)
	proxy, err := transport.Proxy(nil)
	if err != nil {
		t.Fatal("test proxy unavailable")
	}
	ready := map[string]any{"model": config.ProxyBaseURL(), "ca": string(ca)}
	if broker {
		ready["configuration"] = config
	} else {
		h, _ := strings.CutPrefix(transport.ProxyConnectHeader.Get("Proxy-Authorization"), "Basic ")
		token, err := base64.StdEncoding.DecodeString(h)
		user, pass, ok := strings.Cut(string(token), ":")
		if err != nil || !ok || pass == "" {
			t.Fatal("missing test grant")
		}
		proxy.User = url.UserPassword(user, pass)
	}
	ready["proxy"] = proxy.String()
	if err := json.NewEncoder(os.Stdout).Encode(ready); err != nil {
		t.Fatal("cannot start native model fixture")
	}
	if _, err := io.Copy(io.Discard, os.Stdin); err != nil {
		t.Fatal("native fixture control pipe failed")
	}
}
