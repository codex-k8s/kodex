package gateway

import (
	"context"
	"crypto/tls"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/libs/go/dnsresolver"
	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
)

// webRedirectResolver returns public or private fixture addresses while recording every lookup.
// webRedirectResolver возвращает тестовые публичные или частные адреса и учитывает обращения к DNS.
type webRedirectResolver struct{ queries atomic.Int32 }

// Resolve never accesses DNS. The private fixture simulates an allowed name resolving to a private IP.
// Resolve не использует DNS. Частный адрес имитирует разрешённый домен, который резолвится во внутренний адрес.
func (resolver *webRedirectResolver) Resolve(_ context.Context, host string) (dnsresolver.Snapshot, error) {
	resolver.queries.Add(1)
	address := netip.MustParseAddr("93.184.216.34")
	if host == "private.example.org" {
		address = netip.MustParseAddr("10.42.0.40")
	}
	return dnsresolver.Snapshot{Addresses: []netip.Addr{address}, ExpiresAt: time.Now().Add(time.Minute)}, nil
}

// TestRuntimeWebRedirectsRetainPolicy exercises automatic redirects over the actual authenticated TLS proxy.
// TestRuntimeWebRedirectsRetainPolicy проверяет автоматические перенаправления через штатный TLS-прокси с подписанным допуском.
func TestRuntimeWebRedirectsRetainPolicy(t *testing.T) {
	active, key := authenticatedRuntimePolicyFixture(t)
	proxyCA, proxyRoots := proxyAuthorityFixture(t)
	upstreamCertificate, upstreamRoots := serverCertificateFixture(t, "example.com")
	access := runtimecontract.RuntimeWebAccess{Mode: runtimecontract.RuntimeWebAccessAllowlistReadOnly, Rules: []runtimecontract.RuntimeWebAccessRule{
		{DomainPattern: "example.com", Protocol: runtimecontract.RuntimeWebProtocolHTTPS, Port: 443, HTTPMethods: []string{http.MethodGet}},
		{DomainPattern: "private.example.org", Protocol: runtimecontract.RuntimeWebProtocolHTTPS, Port: 443, HTTPMethods: []string{http.MethodGet}},
	}}
	grant, err := runtimecontract.SignRuntimeWebAccessGrant(key, "synthetic-web-redirect", strings.Repeat("a", 64), access)
	if err != nil {
		t.Fatal(err)
	}
	var upstreamRequests atomic.Int32
	upstream := httptest.NewUnstartedServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		upstreamRequests.Add(1)
		if request.Method != http.MethodGet || request.Host != "example.com" || request.Header.Get("Proxy-Authorization") != "" {
			t.Error("request crossed web policy or exposed proxy credentials")
			writer.WriteHeader(http.StatusBadRequest)
			return
		}
		switch request.URL.Path {
		case "/same":
			http.Redirect(writer, request, "/result", http.StatusFound)
		case "/other":
			http.Redirect(writer, request, "https://other.example.org/result", http.StatusFound)
		case "/private":
			http.Redirect(writer, request, "https://private.example.org/result", http.StatusFound)
		case "/result":
			_, _ = io.WriteString(writer, "allowed result")
		default:
			http.NotFound(writer, request)
		}
	}))
	upstream.TLS = &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{upstreamCertificate}}
	upstream.StartTLS()
	defer upstream.Close()
	resolver := &webRedirectResolver{}
	dialer := discoveryHTTP2Dialer{address: upstream.Listener.Addr().String()}
	server, err := NewAuthenticated(t.Context(), "127.0.0.1:0", active, resolver, dialer, readyStub(true), newTestMetrics(t), proxyCA)
	if err != nil {
		t.Fatal(err)
	}
	server.upstreamRoots = upstreamRoots
	if err := server.Listen(); err != nil {
		t.Fatal(err)
	}
	serveDone := make(chan error, 1)
	go func() { serveDone <- server.Serve() }()
	defer func() {
		shutdown, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), time.Second)
		defer cancel()
		if err := server.Shutdown(shutdown); err != nil {
			t.Error(err)
		}
		if err := <-serveDone; err != nil {
			t.Error(err)
		}
	}()
	proxy := &url.URL{Scheme: "http", Host: server.Address().String(), User: url.UserPassword("kodex", grant)}
	transport := &http.Transport{Proxy: http.ProxyURL(proxy), TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: proxyRoots}}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 3 * time.Second}

	for _, step := range []struct {
		path                      string
		status                    int
		queries, upstreamRequests int32
	}{
		{path: "/same", status: http.StatusOK, queries: 2, upstreamRequests: 2},
		{path: "/other", queries: 1, upstreamRequests: 1},
		{path: "/private", status: http.StatusBadGateway, queries: 2, upstreamRequests: 1},
	} {
		t.Run(strings.TrimPrefix(step.path, "/"), func(t *testing.T) {
			beforeDNS, beforeUpstream := resolver.queries.Load(), upstreamRequests.Load()
			request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://example.com"+step.path, nil)
			if err != nil {
				t.Fatal(err)
			}
			response, err := client.Do(request)
			if response != nil && err == nil {
				body, readErr := io.ReadAll(response.Body)
				_ = response.Body.Close()
				if response.StatusCode != step.status || readErr != nil ||
					(response.StatusCode == http.StatusOK && string(body) != "allowed result") {
					t.Fatalf("unexpected status or response body: status=%d", response.StatusCode)
				}
			} else if err == nil || step.status != 0 {
				t.Fatalf("expected a proxy response with status %d", step.status)
			}
			if resolver.queries.Load()-beforeDNS != step.queries || upstreamRequests.Load()-beforeUpstream != step.upstreamRequests {
				t.Fatal("redirect crossed the expected DNS or upstream boundary")
			}
		})
	}
}
