package gateway

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/external/egress-gateway/internal/connect"
)

// TestRuntimeExactWebReadUsesOneTarget proves that an authenticated TLS GET preserves escapes, and a redirect cannot reuse the old scope.
// TestRuntimeExactWebReadUsesOneTarget доказывает сохранение экранирования в аутентифицированном TLS GET и запрет повтора допуска при редиректе.
func TestRuntimeExactWebReadUsesOneTarget(t *testing.T) {
	active, key := authenticatedRuntimePolicyFixture(t)
	proxyCA, proxyRoots := proxyAuthorityFixture(t)
	upstreamCertificate, upstreamRoots := serverCertificateFixture(t, "example.com")
	const requestURI = "/a%2Fb?sample=x%2By"
	var upstreamRequests atomic.Int32
	upstream := httptest.NewUnstartedServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		upstreamRequests.Add(1)
		if request.UserAgent() != "KodexBot/0.1 (+https://github.com/codex-k8s/kodex)" {
			t.Error("public reader must identify the project to the publisher")
		}
		if request.Method != http.MethodGet || request.Host != "example.com" || request.RequestURI != requestURI ||
			request.Header.Get("Authorization") != "" || request.Header.Get("Proxy-Authorization") != "" || request.Header.Get("Cookie") != "" {
			t.Error("exact GET was changed or exposed credentials")
			writer.WriteHeader(http.StatusBadRequest)
			return
		}
		http.Redirect(writer, request, "/other", http.StatusFound)
	}))
	upstream.TLS = &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{upstreamCertificate}}
	upstream.StartTLS()
	defer upstream.Close()
	plainOrigin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamRequests.Add(1)
		if r.TLS != nil || r.Host != "example.com" || r.Method != http.MethodGet || r.RequestURI != requestURI || r.Header.Get("X-Synthetic") != "" || r.Header.Get("Proxy-Authorization") != "" || r.Header.Get("Accept-Encoding") != "identity" {
			t.Error("wrong plaintext request")
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer plainOrigin.Close()
	resolver := &webRedirectResolver{}
	dialer := webOriginDialer{plain: plainOrigin.Listener.Addr().String(), secure: upstream.Listener.Addr().String()}
	server, err := NewPublicWebReadServer(t.Context(), "127.0.0.1:0", active, resolver, dialer, readyStub(true), newTestMetrics(t), proxyCA)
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
	signedURL := "https://example.com" + requestURI
	for _, step := range []struct {
		name, grantURL, requestURL      string
		age                             time.Duration
		status                          int
		dns, upstream                   int32
		plain, wrongIdentity, untrusted bool
	}{
		{name: "explicit_http", grantURL: "http://example.com" + requestURI, requestURL: signedURL, status: http.StatusOK, dns: 1, upstream: 1},
		{name: "private_http", grantURL: "http://private.example.org/", requestURL: "https://private.example.org/", status: http.StatusBadGateway, dns: 1},
		{name: "unauthorized_redirect", grantURL: signedURL, requestURL: signedURL, status: http.StatusForbidden, dns: 1, upstream: 1},
		{name: "wrong_host", grantURL: signedURL, requestURL: "https://example.org" + requestURI},
		{name: "expired_connect", grantURL: signedURL, requestURL: signedURL, age: time.Minute},
		{name: "private_dns", grantURL: "https://private.example.org/", requestURL: "https://private.example.org/", status: http.StatusBadGateway, dns: 1},
		{name: "plaintext_proxy", grantURL: signedURL, requestURL: signedURL, plain: true},
		{name: "wrong_proxy_identity", grantURL: signedURL, requestURL: signedURL, wrongIdentity: true},
		{name: "untrusted_proxy", grantURL: signedURL, requestURL: signedURL, untrusted: true},
	} {
		t.Run(step.name, func(t *testing.T) {
			grant, err := runtimecontract.SignRuntimeWebReadGrant(key, "synthetic-web-read", strings.Repeat("a", 64),
				step.grantURL, time.Now().Add(-step.age))
			if err != nil {
				t.Fatal(err)
			}
			scheme, host, roots := "https", runtimecontract.RuntimeWebReadProxyHost, proxyRoots
			if step.plain {
				scheme = "http"
			}
			if step.wrongIdentity {
				host = "other.example.com"
			}
			if step.untrusted {
				roots = x509.NewCertPool()
			}
			proxy := &url.URL{Scheme: scheme, Host: net.JoinHostPort(host, runtimecontract.RuntimeWebReadProxyPort), User: url.UserPassword("kodex", grant)}
			transport := &http.Transport{
				Proxy:           http.ProxyURL(proxy),
				TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13, RootCAs: roots},
				DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
					if address != proxy.Host {
						t.Error("transport attempted to bypass the proxy")
						return nil, net.ErrClosed
					}
					return (&net.Dialer{}).DialContext(ctx, network, server.Address().String())
				},
			}
			defer transport.CloseIdleConnections()
			client := &http.Client{Transport: transport, Timeout: 3 * time.Second}
			beforeDNS, beforeUpstream := resolver.queries.Load(), upstreamRequests.Load()
			request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, step.requestURL, nil)
			if err != nil {
				t.Fatal(err)
			}
			request.Header.Set("X-Synthetic", "not-forwarded")
			request.Header.Set("Accept-Encoding", "identity")
			response, err := client.Do(request)
			if response != nil {
				_ = response.Body.Close()
			}
			if step.status == 0 && err == nil || step.status != 0 && (err != nil || response == nil || response.StatusCode != step.status) {
				t.Fatal("proxy did not enforce the expected HTTPS read status")
			}
			if resolver.queries.Load()-beforeDNS != step.dns || upstreamRequests.Load()-beforeUpstream != step.upstream {
				t.Fatal("a rejected target crossed the expected DNS or upstream boundary")
			}
		})
	}
}

// TestExactWebReadRequestChecksInnerEnvelope rejects credential-bearing, body-bearing, non-exact and expired inner requests.
// TestExactWebReadRequestChecksInnerEnvelope отклоняет внутренние запросы с реквизитами, телом, несовпадением адреса или истёкшим сроком.
func TestExactWebReadRequestChecksInnerEnvelope(t *testing.T) {
	_, key := authenticatedRuntimePolicyFixture(t)
	for _, request := range []struct {
		name, method, uri, host, headers string
		expired, allowed                 bool
	}{
		{name: "exact", allowed: true},
		{name: "explicit_default_port", host: "example.com:443", allowed: true},
		{name: "alternate_port", host: "example.com:444"},
		{name: "foreign_host", host: "other.example.com"},
		{name: "trailing_dot", host: "example.com."},
		{name: "other_path", uri: "/a/b?x=1"},
		{name: "escape_spelling", uri: "/a%2fb?x=1"},
		{name: "other_query", uri: "/a%2Fb?x=2"},
		{name: "absolute_request_target", uri: "https://example.com/a%2Fb?x=1"},
		{name: "foreign_method", method: http.MethodHead},
		{name: "authorization", headers: "Authorization: Bearer synthetic\r\n"},
		{name: "cookie", headers: "Cookie: synthetic=yes\r\n"},
		{name: "inner_proxy_authorization", headers: "Proxy-Authorization: Basic synthetic\r\n"},
		{name: "upgrade", headers: "Upgrade: arbitrary\r\n"},
		{name: "connection_upgrade", headers: "Connection: Keep-Alive, UpGrade\r\n"},
		{name: "length", headers: "Content-Length: 1\r\n"},
		{name: "transfer_encoding", headers: "Transfer-Encoding: chunked\r\n"},
		{name: "expires_after_connect", expired: true},
	} {
		t.Run(request.name, func(t *testing.T) {
			requestMethod, requestURI, requestHost := request.method, request.uri, request.host
			if requestMethod == "" {
				requestMethod = http.MethodGet
			}
			if requestURI == "" {
				requestURI = "/a%2Fb?x=1"
			}
			if requestHost == "" {
				requestHost = "example.com"
			}
			inbound := requestMethod + " " + requestURI + " HTTP/1.1\r\nHost: " + requestHost + "\r\n" + request.headers + "\r\n"
			parsed, err := http.ReadRequest(bufio.NewReader(strings.NewReader(inbound)))
			if err != nil {
				t.Fatal(err)
			}
			now := time.Now()
			if request.expired {
				now = now.Add(-time.Minute)
			}
			token, err := runtimecontract.SignRuntimeWebReadGrant(key, "synthetic-web-read", strings.Repeat("a", 64),
				"https://example.com/a%2Fb?x=1", now)
			if err != nil {
				t.Fatal(err)
			}
			claims, err := runtimecontract.VerifyRuntimeWebAccessGrant(key, token)
			if err != nil {
				t.Fatal(err)
			}
			access := runtimecontract.RuntimeProxyAccess{WebRead: claims.WebRead}
			if proxyRequestAllowed(parsed, connect.Target{Hostname: "example.com", Port: 443}, access) != request.allowed {
				t.Fatal("inner request disagreed with the signed scope")
			}
		})
	}
}

// webOriginDialer distinguishes the signed port while keeping all traffic on local fixtures.
// webOriginDialer различает подписанный порт и оставляет весь трафик на локальных стендах.
type webOriginDialer struct{ plain, secure string }

// DialContext rejects every address except the synthetic public DNS answer and the two web ports.
// DialContext отклоняет все адреса кроме тестового публичного ответа DNS и двух веб-портов.
func (dialer webOriginDialer) DialContext(ctx context.Context, target netip.AddrPort) (net.Conn, error) {
	if target.Addr().String() != "93.184.216.34" {
		return nil, net.ErrClosed
	}
	switch target.Port() {
	case 80:
		return (&net.Dialer{}).DialContext(ctx, "tcp", dialer.plain)
	case 443:
		return (&net.Dialer{}).DialContext(ctx, "tcp", dialer.secure)
	default:
		return nil, net.ErrClosed
	}
}
