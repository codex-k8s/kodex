package gateway

import (
	"bufio"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/libs/go/dnsresolver"
	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/external/egress-gateway/internal/policy"
	"github.com/codex-k8s/kodex/services/external/egress-gateway/internal/runtimepolicy"
)

// providerGatewayFixture attaches an independently configured model route to the unmodified base policy.
// providerGatewayFixture добавляет отдельно настроенный модельный маршрут к неизменённой базовой политике.
func providerGatewayFixture(t *testing.T, host string) (*policy.Active, *policy.ModelProviderAccess, runtimecontract.ModelProviderConfiguration) {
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
		ProviderID: "synthetic", API: runtimecontract.ModelAPIResponses,
		BaseURL: "https://" + host + "/v1", AddressCIDRs: []string{"93.184.216.34/32"},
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

// providerProxyFixture establishes an authenticated CONNECT tunnel with synthetic downstream and upstream TLS roots.
// providerProxyFixture создаёт аутентифицированный CONNECT-туннель с тестовым TLS-доверием клиента и upstream.
func providerProxyFixture(t *testing.T, host string, access runtimecontract.RuntimeWebAccess, upstreamRoots *x509.CertPool) (securedReader, *fakeResolver, *fakeDialer, <-chan struct{}) {
	t.Helper()
	base, providers, config := providerGatewayFixture(t, host)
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
	resolver := &fakeResolver{err: errors.New("unexpected DNS lookup for a pinned provider")}
	dialer := &fakeDialer{peers: make(chan net.Conn, 1)}
	server, err := NewAuthenticated(t.Context(), ":8084", active, resolver, dialer, readyStub(true), newTestMetrics(t), proxyCA)
	if err != nil {
		t.Fatal(err)
	}
	server.upstreamRoots = upstreamRoots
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
	return securedReader{conn: secured, reader: bufio.NewReader(secured)}, resolver, dialer, done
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
	base, providers, _ := providerGatewayFixture(t, host)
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
