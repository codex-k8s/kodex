package gateway

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/external/egress-gateway/internal/policy"
	"github.com/codex-k8s/kodex/services/external/egress-gateway/internal/runtimepolicy"
)

// providerReplica pairs one authenticated listener and route with a local TLS origin.
// providerReplica связывает один авторизованный вход и маршрут с локальным TLS-сервером.
type providerReplica struct {
	server           *Server
	cancel           context.CancelFunc
	dialer           *continuityDialer
	roots            *x509.CertPool
	host, credential string
	ca               *x509.Certificate
	config           runtimecontract.ModelProviderConfiguration
	requests         atomic.Int32
}

// startProviderReplica binds only loopback sockets and signs a grant for this exact route.
// startProviderReplica слушает только loopback и подписывает разрешение для конкретного маршрута.
func startProviderReplica(t *testing.T, host string, previous *providerReplica, handler http.HandlerFunc) *providerReplica {
	t.Helper()
	p := &providerReplica{host: host}
	certificate, upstream := serverCertificateFixture(t, host)
	ca, err := x509.ParseCertificate(certificate.Certificate[1])
	if err != nil {
		t.Fatal(err)
	}
	p.ca = ca
	origin := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.requests.Add(1)
		body, err := io.ReadAll(r.Body)
		if err != nil || string(body) != "{}" {
			t.Error("unexpected request body")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if r.TLS == nil || r.TLS.ServerName != host || r.Host != host || r.Method != http.MethodPost ||
			r.URL.Path != "/v1/responses" || r.Header.Get("Proxy-Authorization") != "" {
			t.Error("unexpected provider request")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		handler(w, r)
	}))
	origin.TLS = &tls.Config{Certificates: []tls.Certificate{certificate}, MinVersion: tls.VersionTLS13}
	origin.StartTLS()
	t.Cleanup(origin.Close)
	p.dialer = &continuityDialer{endpoints: make(map[netip.AddrPort]string)}
	base, providers, config := providerGatewayFixture(t, "https://"+host+"/v1", runtimecontract.ModelAPIResponses)
	if previous != nil {
		// Online publication appends a route without reissuing existing runtime grants.
		// Штатная публикация добавляет маршрут без перевыпуска действующих разрешений.
		config.ProviderID, config.SourceRevision = "added", strings.Repeat("b", 40)
		config.AddressCIDRs = []string{"93.184.216.35/32"}
		catalog := &runtimecontract.ModelProviderCatalog{
			Schema: runtimecontract.ModelProviderCatalogSchema, ManagedBy: "git", SourceRevision: config.SourceRevision,
			DefaultProvider: previous.config.DefinitionKey(), DefaultModel: previous.config.Models[0].ID,
			Providers: []runtimecontract.ModelProviderConfiguration{previous.config, config},
		}
		providers, err = policy.NewModelProviderAccess(base, catalog)
		if err != nil {
			t.Fatal(err)
		}
		upstream.AddCert(previous.ca)
		maps.Copy(p.dialer.endpoints, previous.dialer.endpoints)
	}
	address := netip.MustParsePrefix(config.AddressCIDRs[0]).Addr()
	p.dialer.endpoints[netip.AddrPortFrom(address, 443)] = origin.Listener.Addr().String()
	p.config = config
	key := []byte(strings.Repeat("synthetic", 8))
	active, err := runtimepolicy.New(base, key, providers)
	if err != nil {
		t.Fatal(err)
	}
	web := runtimecontract.RuntimeWebAccess{Mode: runtimecontract.RuntimeWebAccessNone, Rules: []runtimecontract.RuntimeWebAccessRule{}}
	grant, err := runtimecontract.SignRuntimeProxyAccessGrant(key, "synthetic-execution", strings.Repeat("a", 64), web, &config)
	if err != nil {
		t.Fatal(err)
	}
	p.credential = "Basic " + base64.StdEncoding.EncodeToString([]byte("kodex:"+grant))
	authority, roots := proxyAuthorityFixture(t)
	p.roots = roots
	lifecycle, cancel := context.WithCancel(t.Context())
	p.cancel = cancel
	t.Cleanup(cancel)
	p.server, err = NewAuthenticated(lifecycle, "127.0.0.1:0", active, &fakeResolver{err: io.ErrUnexpectedEOF}, p.dialer, readyStub(true), newTestMetrics(t), authority)
	if err != nil {
		t.Fatal(err)
	}
	p.server.upstreamRoots = upstream
	if err := p.server.Listen(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- p.server.Serve() }()
	t.Cleanup(func() {
		ctx, stop := context.WithTimeout(context.Background(), time.Second)
		defer stop()
		cancel()
		if err := p.server.Shutdown(ctx); err != nil {
			t.Error(err)
		}
		if err := <-done; err != nil {
			t.Error(err)
		}
		if p.dialer.unexpected.Load() != 0 {
			t.Error("unexpected dial outside route")
		}
	})
	return p
}

// post sends one fresh CONNECT with the selected grant and no automatic replay.
// post создаёт новое CONNECT-соединение с выбранным разрешением без автоматического повтора.
func (p *providerReplica) post(route *providerReplica, host string) (*http.Response, error) {
	proxy := &url.URL{Scheme: "http", Host: p.server.Address().String()}
	client := &http.Client{Timeout: 4 * time.Second, Transport: &http.Transport{
		DisableKeepAlives: true, Proxy: http.ProxyURL(proxy),
		ProxyConnectHeader: http.Header{"Proxy-Authorization": {route.credential}},
		TLSClientConfig:    &tls.Config{MinVersion: tls.VersionTLS13, RootCAs: p.roots},
	}}
	return client.Post("https://"+host+"/v1/responses", "application/json", strings.NewReader("{}"))
}

// open requires the first SSE event to be delivered before the lifecycle transition.
// open требует доставки первого события SSE до начала остановки.
func (p *providerReplica) open(t *testing.T, route *providerReplica) io.ReadCloser {
	t.Helper()
	response, err := p.post(route, route.host)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = response.Body.Close() })
	first := make([]byte, len("data: first\n\n"))
	if _, err := io.ReadFull(response.Body, first); err != nil || string(first) != "data: first\n\n" || response.StatusCode != http.StatusOK {
		t.Fatal("provider did not start streaming", err)
	}
	return response.Body
}

// TestProviderRouteContinuity switches traffic while eight POSTs still await their final SSE event.
// TestProviderRouteContinuity переключает трафик, пока восемь POST ждут последнего события SSE.
func TestProviderRouteContinuity(t *testing.T) {
	release := make(chan struct{})
	old := startProviderReplica(t, "previous.example.com", nil, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: first\n\n")
		w.(http.Flusher).Flush()
		select {
		case <-release:
			fmt.Fprint(w, "data: completed\n\n")
		case <-r.Context().Done():
		}
	})
	// count keeps multiple streams active below the per-source connection limit.
	// count удерживает несколько потоков в пределах лимита подключений от одного источника.
	const count = 8
	bodies := make([]io.ReadCloser, count)
	for i := range bodies {
		bodies[i] = old.open(t, old)
	}
	next := startProviderReplica(t, "next.example.com", old, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "data: first\n\ndata: new\n\n")
	})
	if response, err := old.post(next, next.host); err == nil {
		_ = response.Body.Close()
		t.Fatal("old listener admitted an unpublished route")
	} else if !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		t.Fatal("unexpected refusal of unpublished route", err)
	}
	if response, err := next.post(old, next.host); err == nil {
		_ = response.Body.Close()
		t.Fatal("replacement reused a grant for another route")
	} else if !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		t.Fatal("unexpected reason for refusing the old grant", err)
	}
	if next.requests.Load() != 0 {
		t.Fatal("previous route reached the replacement origin")
	}
	checkNext := func() {
		body := next.open(t, next)
		if rest, err := io.ReadAll(body); err != nil || string(rest) != "data: new\n\n" {
			t.Fatal("replacement request failed", err)
		}
	}
	checkNext()
	// Повторяем порядок runtime.shutdown, включая отмену до закрытия входа.
	old.cancel()
	old.server.Drain()
	ctx, stop := context.WithTimeout(t.Context(), 2*time.Second)
	defer stop()
	joined := make(chan error, 1)
	go func() { joined <- old.server.Shutdown(ctx) }()
	if response, err := old.post(old, old.host); err == nil {
		_ = response.Body.Close()
		t.Fatal("draining listener accepted a new request")
	}
	for range count {
		checkNext()
	}
	close(release)
	for _, body := range bodies {
		if rest, err := io.ReadAll(body); err != nil || string(rest) != "data: completed\n\n" {
			t.Errorf("admitted SSE response was interrupted during drain: %v", err)
		}
	}
	if err := <-joined; err != nil {
		t.Fatal(err)
	}
	if rest, err := io.ReadAll(next.open(t, old)); err != nil || string(rest) != "data: completed\n\n" {
		t.Fatal("unchanged route lost its original signed grant", err)
	}
	if old.requests.Load() != count+1 || next.requests.Load() != count+1 {
		t.Fatal("unexpected POST count")
	}
}

// TestProviderRouteCancellation checks both sides of the successful response boundary.
// TestProviderRouteCancellation проверяет отмену до и после успешных заголовков ответа.
func TestProviderRouteCancellation(t *testing.T) {
	t.Run("client disconnect", func(t *testing.T) {
		disconnected := make(chan struct{})
		p := startProviderReplica(t, "previous.example.com", nil, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "data: first\n\n")
			w.(http.Flusher).Flush()
			tick := time.NewTicker(5 * time.Millisecond)
			defer tick.Stop()
			for {
				select {
				case <-r.Context().Done():
					close(disconnected)
					return
				case <-tick.C:
					if _, err := io.WriteString(w, "data: continued\n\n"); err != nil {
						close(disconnected)
						return
					}
					w.(http.Flusher).Flush()
				case <-t.Context().Done():
					return
				}
			}
		})
		body := p.open(t, p)
		p.cancel()
		p.server.Drain()
		_ = body.Close()
		select {
		case <-disconnected:
		case <-time.After(time.Second):
			t.Fatal("upstream kept sending after client disconnect")
		}
	})
	for _, status := range []int{0, http.StatusBadGateway, http.StatusOK} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			received := make(chan struct{})
			disconnected := make(chan struct{})
			p := startProviderReplica(t, "previous.example.com", nil, func(w http.ResponseWriter, r *http.Request) {
				close(received)
				if status != 0 {
					w.Header().Set("Content-Type", "text/event-stream")
					w.WriteHeader(status)
					fmt.Fprint(w, "data: first\n\n")
					w.(http.Flusher).Flush()
				}
				select {
				case <-r.Context().Done():
					close(disconnected)
				case <-t.Context().Done():
				}
			})
			// До заголовков клиент ждёт ответ, поэтому отменяем с отдельной стороны.
			response := make(chan *http.Response, 1)
			go func() {
				result, _ := p.post(p, p.host)
				response <- result
			}()
			select {
			case <-received:
			case <-time.After(time.Second):
				t.Fatal("provider did not receive request")
			}
			var result *http.Response
			if status != 0 {
				result = <-response
				if result == nil || result.StatusCode != status {
					t.Fatal("unexpected response status")
				}
				defer result.Body.Close()
				if _, err := io.CopyN(io.Discard, result.Body, int64(len("data: first\n\n"))); err != nil {
					t.Fatal(err)
				}
			}
			p.cancel()
			ctx, stop := context.WithTimeout(t.Context(), 250*time.Millisecond)
			defer stop()
			err := p.server.Shutdown(ctx)
			if status == http.StatusOK {
				if err == nil || ctx.Err() != context.DeadlineExceeded {
					t.Fatal("stream escaped shutdown deadline")
				}
			} else if err != nil {
				t.Fatal("pending or failed POST consumed drain budget", err)
			}
			if status == 0 {
				if reply := <-response; reply != nil {
					_ = reply.Body.Close()
					if reply.StatusCode != http.StatusBadGateway {
						t.Fatal("pending request succeeded after cancellation")
					}
				}
			} else if _, err := io.ReadAll(result.Body); err == nil {
				t.Fatal("incomplete body reported success")
			}
			select {
			case <-disconnected:
			case <-time.After(time.Second):
				t.Fatal("provider remained connected")
			}
			if p.requests.Load() != 1 {
				t.Fatal("request was replayed")
			}
		})
	}
}
