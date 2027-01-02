package gateway

import (
	"bufio"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/netip"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/codex-k8s/kodex/libs/go/dnsresolver"
	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/external/egress-gateway/internal/observability"
	"github.com/codex-k8s/kodex/services/external/egress-gateway/internal/policy"
	"github.com/codex-k8s/kodex/services/external/egress-gateway/internal/runtimepolicy"
)

// providerGatewayFixture attaches an independently configured model route to the unmodified base policy.
// providerGatewayFixture добавляет отдельно настроенный модельный маршрут к неизменённой базовой политике.
func providerGatewayFixture(t *testing.T, baseURL, api string) (*policy.Active, *policy.ModelProviderAccess, runtimecontract.ModelProviderConfiguration) {
	t.Helper()
	path := filepath.Join("..", "..", "..", "..", "..", "deploy/k8s/base/egress-gateway/policy.json")
	digest, err := policy.DigestFile(path)
	if err != nil {
		t.Fatal(err)
	}
	base, err := policy.LoadFile(path, "2026-09-05.1", digest)
	if err != nil {
		t.Fatal(err)
	}
	config := runtimecontract.ModelProviderConfiguration{
		Schema: runtimecontract.ModelProviderConfigurationSchema, ManagedBy: "git", SourceRevision: strings.Repeat("a", 40),
		Engine: "opencode", EngineVersion: runtimecontract.OpenCodeVersion, ToolMode: "managed_mcp",
		ProviderID: "synthetic", API: api,
		BaseURL: baseURL, AddressCIDRs: []string{"93.184.216.34/32"},
		Models: []runtimecontract.ModelProviderModel{{ID: "synthetic", ContextWindowTokens: 32768, MaximumOutputTokens: 1024}},
	}
	catalog := &runtimecontract.ModelProviderCatalog{
		Schema: runtimecontract.ModelProviderCatalogSchema, ManagedBy: "git", SourceRevision: config.SourceRevision,
		DefaultProvider: config.DefinitionKey(), DefaultModel: config.Models[0].ID,
		Providers: []runtimecontract.ModelProviderConfiguration{config},
	}
	providers, err := policy.NewModelProviderAccess(base, catalog)
	if err != nil {
		t.Fatal(err)
	}
	return base, providers, config
}

// providerProxyFixture establishes a signed Responses route with isolated synthetic transport dependencies.
// providerProxyFixture создаёт подписанный маршрут Responses с изолированным тестовым транспортом.
func providerProxyFixture(t *testing.T, host string, access runtimecontract.RuntimeWebAccess, upstreamRoots *x509.CertPool) (securedReader, *fakeResolver, *fakeDialer, <-chan struct{}) {
	t.Helper()
	resolver := &fakeResolver{err: errors.New("unexpected DNS lookup for a pinned provider")}
	dialer := &fakeDialer{peers: make(chan net.Conn, 1)}
	client, done := connectProviderProxyFixture(t, host, access, providerProxyTransportFixture{
		basePath: "/v1", api: runtimecontract.ModelAPIResponses, upstreamRoots: upstreamRoots,
		resolver: resolver, dialer: dialer, metrics: newTestMetrics(t),
	})
	return client, resolver, dialer, done
}

// providerTimingPolicy shortens only the two waits under test while preserving the signed route.
// providerTimingPolicy сокращает только два проверяемых срока и сохраняет проверку подписанного маршрута.
type providerTimingPolicy struct {
	AuthenticatedAccessPolicy
}

// Limits separates the short CONNECT budget from the longer model idle interval in tests.
// Limits разделяет короткий срок приёма CONNECT и более долгий срок ожидания модели в тестах.
func (p providerTimingPolicy) Limits() policy.Limits {
	limits := p.AuthenticatedAccessPolicy.Limits()
	limits.HeaderTimeoutMilliseconds = 500
	limits.IdleTimeoutMilliseconds = 1500
	return limits
}

// providerProxyTransportFixture keeps catalog routing and observability independent of real DNS, sockets and registries.
// providerProxyTransportFixture отделяет тестовые маршрутизацию и метрики от внешних DNS, сокетов и реестров.
type providerProxyTransportFixture struct {
	basePath      string
	api           string
	upstreamRoots *x509.CertPool
	resolver      Resolver
	dialer        LiteralDialer
	metrics       *observability.Metrics
	shortWaits    bool
}

// connectProviderProxyFixture exercises CONNECT authorization and downstream TLS with a signed synthetic route.
// connectProviderProxyFixture проверяет авторизацию CONNECT и клиентский TLS на подписанном тестовом маршруте.
func connectProviderProxyFixture(t *testing.T, host string, access runtimecontract.RuntimeWebAccess, fixture providerProxyTransportFixture) (securedReader, <-chan struct{}) {
	t.Helper()
	base, providers, config := providerGatewayFixture(t, "https://"+host+fixture.basePath, fixture.api)
	key := []byte(strings.Repeat("synthetic", 8))
	active, err := runtimepolicy.New(base, key, providers)
	if err != nil {
		t.Fatal(err)
	}
	grant, err := runtimecontract.SignRuntimeProxyAccessGrant(key, "synthetic-execution", strings.Repeat("a", 64), access, &config)
	if err != nil {
		t.Fatal(err)
	}
	proxyCA, roots := proxyAuthorityFixture(t)
	var route AuthenticatedAccessPolicy = active
	if fixture.shortWaits {
		route = providerTimingPolicy{active}
	}
	server, err := NewAuthenticated(t.Context(), ":8084", route, fixture.resolver, fixture.dialer, readyStub(true), fixture.metrics, proxyCA)
	if err != nil {
		t.Fatal(err)
	}
	server.upstreamRoots = fixture.upstreamRoots
	serverSide, clientSide := net.Pipe()
	t.Cleanup(func() { _ = clientSide.Close(); server.cancel() })
	_ = clientSide.SetDeadline(time.Now().Add(5 * time.Second))
	done := make(chan struct{})
	go func() { defer close(done); defer serverSide.Close(); server.handle(serverSide) }()
	credential := base64.StdEncoding.EncodeToString([]byte("kodex:" + grant))
	_, err = io.WriteString(clientSide, "CONNECT "+host+":443 HTTP/1.1\r\nHost: "+host+":443\r\nProxy-Authorization: Basic "+credential+"\r\n\r\n")
	if err != nil {
		t.Fatal(err)
	}
	response, err := http.ReadResponse(bufio.NewReader(clientSide), nil)
	if err != nil || response.StatusCode != http.StatusOK {
		t.Fatal("synthetic CONNECT failed")
	}
	secured := tls.Client(clientSide, &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots, ServerName: host, NextProtos: []string{"http/1.1"}})
	if err := secured.HandshakeContext(t.Context()); err != nil {
		t.Fatal(err)
	}
	return securedReader{conn: secured, reader: bufio.NewReader(secured)}, done
}

// TestProviderPOSTIsIndependentOfUserReadOnlyAndPreservesSSE keeps provider POST available and SSE unbuffered.
// TestProviderPOSTIsIndependentOfUserReadOnlyAndPreservesSSE сохраняет POST провайдера и потоковую передачу SSE.
func TestProviderPOSTIsIndependentOfUserReadOnlyAndPreservesSSE(t *testing.T) {
	logs := captureProviderResponsesLogs(t)
	access := runtimecontract.RuntimeWebAccess{Mode: runtimecontract.RuntimeWebAccessAllowlistReadOnly, Rules: []runtimecontract.RuntimeWebAccessRule{{DomainPattern: "example.org", Protocol: "HTTPS", Port: 443, HTTPMethods: []string{"GET"}}}}
	const host = "api.openai.com"
	certificate, roots := serverCertificateFixture(t, host)
	client, resolver, dialer, done := providerProxyFixture(t, host, access, roots)
	upstreamResult := make(chan error, 1)
	firstReceived := make(chan struct{})
	go func() {
		var peer net.Conn
		select {
		case peer = <-dialer.peers:
		case <-t.Context().Done():
			upstreamResult <- t.Context().Err()
			return
		}
		defer peer.Close()
		upstream := tls.Server(peer, &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{certificate}})
		request, err := http.ReadRequest(bufio.NewReader(upstream))
		if err != nil {
			upstreamResult <- err
			return
		}
		body, err := io.ReadAll(request.Body)
		if err != nil || request.Method != "POST" || request.URL.Path != "/v1/responses" || string(body) != "synthetic-payload" || request.Header.Get("Authorization") != "Bearer synthetic" || request.Header.Get("Proxy-Authorization") != "" {
			upstreamResult <- io.ErrUnexpectedEOF
			return
		}
		_, err = io.WriteString(upstream, "HTTP/1.1 200 OK\r\nContent-Type: text/event-stream\r\nConnection: close\r\n\r\ndata: first\n\n")
		if err != nil {
			upstreamResult <- err
			return
		}
		select {
		case <-firstReceived:
		case <-t.Context().Done():
			upstreamResult <- t.Context().Err()
			return
		case <-time.After(time.Second):
			upstreamResult <- io.ErrNoProgress
			return
		}
		_, err = io.WriteString(upstream, "data: completed\n\n")
		upstreamResult <- err
	}()
	request, _ := http.NewRequest("POST", "https://"+host+"/v1/responses", strings.NewReader("synthetic-payload"))
	request.Header.Set("Authorization", "Bearer synthetic")
	if err := request.Write(client.conn); err != nil {
		t.Fatal(err)
	}
	response, err := http.ReadResponse(client.reader, request)
	if err != nil {
		t.Fatal(err)
	}
	first := make([]byte, len("data: first\n\n"))
	if _, err := io.ReadFull(response.Body, first); err != nil || string(first) != "data: first\n\n" {
		t.Fatal("provider SSE was buffered until completion")
	}
	close(firstReceived)
	contents, err := io.ReadAll(response.Body)
	_ = response.Body.Close()
	if err != nil || response.StatusCode != 200 || string(contents) != "data: completed\n\n" {
		t.Fatal("provider streaming response changed")
	}
	if err := <-upstreamResult; err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("provider proxy did not join")
	}
	if resolver.calls != 0 || len(dialer.targets) != 1 || dialer.targets[0] != netip.MustParseAddrPort("93.184.216.34:443") {
		t.Fatal("runtime provider request crossed the catalog's exact literal boundary")
	}
	assertProviderResponsesEvents(t, logs.String(), "HTTP", "event=POLICY outcome=ALLOWED", "event=UPSTREAM outcome=RESPONSE status_class=2XX http_status=200", "event=UPSTREAM_BODY outcome=COMPLETED status_class=2XX http_status=200")
}

// TestBrokerModelCatalogCONNECTUsesExactProviderPins proves a catalog-only host reaches the static broker listener over end-to-end TLS.
// TestBrokerModelCatalogCONNECTUsesExactProviderPins проверяет сквозной TLS на статическом входе брокера для хоста из отдельного каталога.
func TestBrokerModelCatalogCONNECTUsesExactProviderPins(t *testing.T) {
	const host = "models.example.com"
	base, providers, _ := providerGatewayFixture(t, "https://"+host+"/v1", runtimecontract.ModelAPIResponses)
	if base.Allows(host, 443) {
		t.Fatal("fixture model host already exists in the base allowlist")
	}
	resolver := &fakeResolver{
		snapshot: dnsresolver.Snapshot{Addresses: []netip.Addr{netip.MustParseAddr("1.1.1.1")}, ExpiresAt: time.Now().Add(time.Minute)},
	}
	dialer := &fakeDialer{peers: make(chan net.Conn, 1)}
	server, err := New(t.Context(), ":8080", providers, resolver, dialer, readyStub(true), newTestMetrics(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.cancel)
	serverSide, client := net.Pipe()
	t.Cleanup(func() { _ = client.Close(); _ = serverSide.Close() })
	deadline := time.Now().Add(5 * time.Second)
	_ = client.SetDeadline(deadline)
	done := make(chan struct{})
	go func() { defer close(done); defer serverSide.Close(); server.handle(serverSide) }()
	if _, err := io.WriteString(client, "CONNECT "+host+":443 HTTP/1.1\r\nHost: "+host+":443\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	connect, err := http.ReadResponse(bufio.NewReader(client), &http.Request{Method: http.MethodConnect})
	if err != nil || connect.StatusCode != http.StatusOK || connect.Header.Get("X-Kodex-Egress-Digest") != base.Digest() {
		t.Fatal("broker CONNECT did not report the base policy identity", err)
	}

	certificate, roots := serverCertificateFixture(t, host)
	upstreamResult := make(chan error, 1)
	go func() {
		select {
		case <-t.Context().Done():
			upstreamResult <- t.Context().Err()
		case <-time.After(5 * time.Second):
			upstreamResult <- io.ErrNoProgress
		case peer := <-dialer.peers:
			defer peer.Close()
			_ = peer.SetDeadline(deadline)
			upstream := tls.Server(peer, &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{certificate}})
			request, err := http.ReadRequest(bufio.NewReader(upstream))
			if err != nil {
				upstreamResult <- err
				return
			}
			_ = request.Body.Close()
			if request.Method != http.MethodGet || request.Host != host || request.URL.Path != "/v1/models" {
				upstreamResult <- errors.New("unexpected catalog request")
				return
			}
			_, err = io.WriteString(upstream, "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: 11\r\nConnection: close\r\n\r\n{\"data\":[]}")
			upstreamResult <- err
		}
	}()
	secured := tls.Client(client, &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots, ServerName: host})
	if err := secured.HandshakeContext(t.Context()); err != nil {
		t.Fatal(err)
	}
	request, _ := http.NewRequest(http.MethodGet, "https://"+host+"/v1/models", nil)
	if err := request.Write(secured); err != nil {
		t.Fatal(err)
	}
	response, err := http.ReadResponse(bufio.NewReader(secured), request)
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(response.Body)
	_ = response.Body.Close()
	if err != nil || response.StatusCode != http.StatusOK || string(body) != `{"data":[]}` {
		t.Fatal("broker did not receive the upstream catalog response", err)
	}
	if err := <-upstreamResult; err != nil {
		t.Fatal(err)
	}
	_ = client.Close()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("broker connection did not join")
	}
	if resolver.calls != 0 || len(dialer.targets) != 1 || dialer.targets[0] != netip.MustParseAddrPort("93.184.216.34:443") {
		t.Fatal("broker reached a destination outside the exact literal catalog")
	}
}

// TestRuntimeModelCatalogCONNECTRejectsForeignProviderPath keeps inner HTTP authorization independent of broker host access.
// TestRuntimeModelCatalogCONNECTRejectsForeignProviderPath проверяет отдельный допуск HTTP-пути при разрешённом хосте брокера.
func TestRuntimeModelCatalogCONNECTRejectsForeignProviderPath(t *testing.T) {
	const host = "models.example.com"
	web := runtimecontract.RuntimeWebAccess{Mode: runtimecontract.RuntimeWebAccessNone, Rules: []runtimecontract.RuntimeWebAccessRule{}}
	client, resolver, dialer, done := providerProxyFixture(t, host, web, nil)
	request, _ := http.NewRequest(http.MethodPost, "https://"+host+"/other/responses", nil)
	if err := request.Write(client.conn); err != nil {
		t.Fatal(err)
	}
	response, err := http.ReadResponse(client.reader, request)
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusForbidden {
		t.Fatalf("unexpected status for a foreign provider path: %d", response.StatusCode)
	}
	_ = client.conn.NetConn().Close()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("rejected provider request did not join")
	}
	if resolver.calls != 0 || len(dialer.targets) != 0 {
		t.Fatal("foreign provider path caused DNS or a dial")
	}
}

// TestModelPOSTOutcomes verifies terminal and upstream HTTP error counters independently on the signed proxy path.
// TestModelPOSTOutcomes раздельно проверяет итоговые счётчики и HTTP-отказы upstream на подписанном маршруте.
func TestModelPOSTOutcomes(t *testing.T) {
	const (
		host       = "models.example.com"
		basePath   = "/api/coding/paas/v4"
		modelPath  = basePath + "/chat/completions"
		outcomes   = "kodex_egress_gateway_model_post_outcomes_total"
		httpErrors = "kodex_egress_gateway_model_post_http_errors_total"
	)
	certificate, roots := serverCertificateFixture(t, host)
	for _, test := range []struct {
		name, method, path, outcome, statusClass, httpErrorCode string
		upstreamStatus, downstreamStatus                        int
		failDial, failTLS, truncate                             bool
		headerDelay                                             time.Duration
	}{
		{name: "slow model headers", method: "POST", path: modelPath, headerDelay: 900 * time.Millisecond, upstreamStatus: 200, downstreamStatus: 200, outcome: "forwarded", statusClass: "2XX"},
		{name: "slow catalog headers", method: "GET", path: basePath + "/models", headerDelay: 900 * time.Millisecond, upstreamStatus: 200, downstreamStatus: 502},
		{name: "slow model beyond idle budget", method: "POST", path: modelPath, headerDelay: 2100 * time.Millisecond, upstreamStatus: 200, downstreamStatus: 502, outcome: "upstream_timeout", statusClass: "NONE"},
		{name: "forwarded success", method: "POST", path: modelPath, upstreamStatus: 200, downstreamStatus: 200, outcome: "forwarded", statusClass: "2XX"},
		{name: "forwarded redirect", method: "POST", path: modelPath, upstreamStatus: 302, downstreamStatus: 302, outcome: "forwarded", statusClass: "3XX"},
		{name: "forwarded bad request", method: "POST", path: modelPath, upstreamStatus: 400, downstreamStatus: 400, outcome: "forwarded", statusClass: "4XX", httpErrorCode: "400"},
		{name: "forwarded rate limit", method: "POST", path: modelPath, upstreamStatus: 429, downstreamStatus: 429, outcome: "forwarded", statusClass: "4XX", httpErrorCode: "429"},
		{name: "unlisted upstream refusal", method: "POST", path: modelPath, upstreamStatus: 418, downstreamStatus: 418, outcome: "forwarded", statusClass: "4XX", httpErrorCode: "OTHER"},
		{name: "forwarded upstream 503", method: "POST", path: modelPath, upstreamStatus: 503, downstreamStatus: 503, outcome: "forwarded", statusClass: "5XX", httpErrorCode: "503"},
		{name: "literal dial failure", method: "POST", path: modelPath, downstreamStatus: 502, failDial: true, outcome: "upstream_dial", statusClass: "NONE"},
		{name: "upstream TLS failure", method: "POST", path: modelPath, downstreamStatus: 502, failTLS: true, outcome: "upstream_tls", statusClass: "NONE"},
		{name: "proxy stream failure", method: "POST", path: modelPath, upstreamStatus: 200, downstreamStatus: 200, truncate: true, outcome: "proxy_io", statusClass: "2XX"},
		{name: "upstream 503 was received before stream failure", method: "POST", path: modelPath, upstreamStatus: 503, downstreamStatus: 503, truncate: true, outcome: "proxy_io", statusClass: "5XX", httpErrorCode: "503"},
		{name: "denied foreign POST", method: "POST", path: basePath + "/other", downstreamStatus: 403},
		{name: "catalog GET rejected upstream", method: "GET", path: basePath + "/models", upstreamStatus: 429, downstreamStatus: 429},
	} {
		t.Run(test.name, func(t *testing.T) {
			registry := prometheus.NewRegistry()
			metrics, err := observability.New(func(collectors ...prometheus.Collector) error {
				registry.MustRegister(collectors...)
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			resolver := &fakeResolver{err: errors.New("synthetic DNS should not be used by a pinned model route")}
			pipeDialer := &fakeDialer{peers: make(chan net.Conn, 1)}
			fixture := providerProxyTransportFixture{basePath: basePath, api: runtimecontract.ModelAPIChatCompletions,
				upstreamRoots: roots, resolver: resolver, dialer: pipeDialer, metrics: metrics, shortWaits: test.headerDelay > 0}
			if test.failDial {
				fixture.dialer = &operatorPinsDialer{}
			}
			if test.failTLS {
				fixture.upstreamRoots = x509.NewCertPool()
			}
			web := runtimecontract.RuntimeWebAccess{Mode: runtimecontract.RuntimeWebAccessNone, Rules: []runtimecontract.RuntimeWebAccessRule{}}
			client, done := connectProviderProxyFixture(t, host, web, fixture)
			if test.upstreamStatus != 0 || test.failTLS {
				go func() {
					var peer net.Conn
					select {
					case peer = <-pipeDialer.peers:
					case <-t.Context().Done():
						return
					}
					defer peer.Close()
					_ = peer.SetDeadline(time.Now().Add(3 * time.Second))
					upstream := tls.Server(peer, &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{certificate}})
					request, err := http.ReadRequest(bufio.NewReader(upstream))
					if err != nil {
						return
					}
					_, _ = io.Copy(io.Discard, request.Body)
					_ = request.Body.Close()
					if test.headerDelay > 0 {
						select {
						case <-time.After(test.headerDelay):
						case <-t.Context().Done():
							return
						}
					}
					upstreamBody := "synthetic private diagnostic body"
					length := len(upstreamBody)
					if test.truncate {
						length++
					}
					_, _ = fmt.Fprintf(upstream, "HTTP/1.1 %d %s\r\nContent-Type: text/plain\r\nConnection: close\r\nContent-Length: %d\r\n\r\n%s",
						test.upstreamStatus, http.StatusText(test.upstreamStatus), length, upstreamBody)
				}()
			}
			request, err := http.NewRequest(test.method, "https://"+host+test.path, nil)
			if err != nil {
				t.Fatal(err)
			}
			request.Header.Set("Authorization", "Bearer synthetic-private-test-token")
			if err := request.Write(client.conn); err != nil {
				t.Fatal(err)
			}
			response, err := http.ReadResponse(client.reader, request)
			if err != nil {
				t.Fatal(err)
			}
			_, readErr := io.Copy(io.Discard, response.Body)
			_ = response.Body.Close()
			if response.StatusCode != test.downstreamStatus || (readErr != nil) != test.truncate {
				t.Fatalf("downstream status=%d stream_failed=%t", response.StatusCode, readErr != nil)
			}
			select {
			case <-done:
			case <-time.After(time.Second):
				t.Fatal("model proxy did not complete")
			}
			if resolver.calls != 0 {
				t.Fatal("pinned model route used DNS")
			}
			if test.upstreamStatus == 0 && !test.failDial && !test.failTLS && len(pipeDialer.targets) != 0 {
				t.Fatal("denied model request reached upstream")
			}
			families, err := registry.Gather()
			if err != nil {
				t.Fatal(err)
			}
			expected := map[string]map[string]string{}
			if test.outcome != "" {
				expected[outcomes] = map[string]string{"outcome": test.outcome, "status_class": test.statusClass}
			}
			if test.httpErrorCode != "" {
				expected[httpErrors] = map[string]string{"status_class": test.statusClass, "code": test.httpErrorCode}
			}
			for _, family := range families {
				name := family.GetName()
				if name != outcomes && name != httpErrors {
					continue
				}
				want, ok := expected[name]
				if !ok || len(family.GetMetric()) != 1 {
					t.Fatalf("unexpected model metric series for %s", name)
				}
				metric := family.GetMetric()[0]
				labels := make(map[string]string, len(metric.GetLabel()))
				for _, label := range metric.GetLabel() {
					labels[label.GetName()] = label.GetValue()
				}
				if !maps.Equal(labels, want) || metric.GetCounter().GetValue() != 1 {
					t.Fatalf("model metric %s did not contain exactly the expected closed labels", name)
				}
				delete(expected, name)
			}
			if len(expected) != 0 {
				t.Fatalf("model metric series missing: %v", expected)
			}
		})
	}
}
