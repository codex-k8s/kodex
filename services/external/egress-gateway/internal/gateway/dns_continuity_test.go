package gateway

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"sync/atomic"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/libs/go/dnsresolver"
	shared "github.com/codex-k8s/kodex/libs/go/integrationegresspolicy"
	"github.com/codex-k8s/kodex/services/external/egress-gateway/internal/integrationpolicy"
	"github.com/codex-k8s/kodex/services/external/egress-gateway/internal/policy"
	"github.com/miekg/dns"
)

// continuityHealthy names the origin with healthy DNS during the outage.
// continuityHealthy обозначает адресат с исправным DNS на всём протяжении отказа.
const continuityHealthy = "a.example.test"

// continuityFaulty names the only origin with DNS loss and a subsequent unpinned address.
// continuityFaulty обозначает единственный адресат с потерей DNS и последующим посторонним адресом.
const continuityFaulty = "b.example.test"

// continuityDNS maps the configured resolver to a private, unprivileged UDP port.
// continuityDNS переносит настроенный DNS на непривилегированный порт тестового сервера.
type continuityDNS struct {
	endpoint string
	drop     atomic.Bool
	rebind   atomic.Bool
	timeouts atomic.Int32
	rebound  atomic.Int32
}

// Exchange refuses all other resolvers and preserves the production per-query deadline.
// Exchange запрещает остальные DNS и сохраняет штатный срок каждого запроса.
func (d *continuityDNS) Exchange(ctx context.Context, query *dns.Msg, server netip.AddrPort, network string) (*dns.Msg, error) {
	if server != netip.MustParseAddrPort("127.0.0.1:53") || network != "udp" {
		return nil, errors.New("unexpected DNS route")
	}
	answer, _, err := (&dns.Client{Net: "udp"}).ExchangeContext(ctx, query, d.endpoint)
	return answer, err
}

// ServeDNS returns one-second records and can drop or replace only the second origin's answer.
// ServeDNS выдаёт записи на секунду и может потерять или подменить ответ только второго адресата.
func (d *continuityDNS) ServeDNS(w dns.ResponseWriter, query *dns.Msg) {
	if len(query.Question) != 1 {
		return
	}
	q := query.Question[0]
	address := "8.8.8.8"
	switch q.Name {
	case continuityHealthy + ".":
	case continuityFaulty + ".":
		if d.drop.Load() {
			return
		}
		address = "9.9.9.9"
		if d.rebind.Load() {
			address = "1.1.1.1"
		}
	default:
		return
	}
	reply := new(dns.Msg).SetReply(query)
	reply.Authoritative = true
	if q.Qtype == dns.TypeA {
		reply.Answer = []dns.RR{&dns.A{Hdr: dns.RR_Header{Name: q.Name, Rrtype: dns.TypeA, Class: dns.ClassINET, Ttl: 1}, A: net.ParseIP(address).To4()}}
	}
	// The production resolver only asks for AAAA after receiving A.
	// Штатный резолвер запрашивает AAAA только после получения A.
	if w.WriteMsg(reply) == nil && q.Qtype == dns.TypeAAAA && address == "1.1.1.1" {
		d.rebound.Add(1)
	}
}

// continuityResolver starts the local DNS server and keeps real TTL, timeout and cache handling.
// continuityResolver запускает локальный DNS с настоящей обработкой TTL, таймаута и кэша.
func continuityResolver(t *testing.T, base *policy.Active) (*dnsresolver.Resolver, *continuityDNS) {
	t.Helper()
	conn, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	d := &continuityDNS{endpoint: conn.LocalAddr().String()}
	started := make(chan struct{})
	server := &dns.Server{PacketConn: conn, Handler: d, NotifyStartedFunc: func() { close(started) }}
	done := make(chan error, 1)
	go func() { done <- server.ActivateAndServe() }()
	select {
	case <-started:
	case err := <-done:
		t.Fatalf("DNS did not start: %v", err)
	}
	t.Cleanup(func() {
		if err := server.Shutdown(); err != nil {
			t.Error(err)
		}
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	resolver, err := dnsresolver.New(base.DNS(), []netip.AddrPort{netip.MustParseAddrPort("127.0.0.1:53")}, d, func(_ string, reason dnsresolver.Reason) {
		if reason == dnsresolver.ReasonTimeout {
			d.timeouts.Add(1)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	return resolver, d
}

// continuityDialer only connects exact policy pins to the two loopback TLS endpoints.
// continuityDialer соединяет только закреплённые адреса с двумя локальными TLS-серверами.
type continuityDialer struct {
	endpoints  map[netip.AddrPort]string
	unexpected atomic.Int32
}

// DialContext fails the test if a rejected address reaches the dial boundary.
// DialContext фиксирует ошибку проверки, если отклонённый адрес достиг подключения.
func (d *continuityDialer) DialContext(ctx context.Context, target netip.AddrPort) (net.Conn, error) {
	local, ok := d.endpoints[target]
	if !ok {
		d.unexpected.Add(1)
		return nil, errors.New("unexpected literal dial")
	}
	return (&net.Dialer{}).DialContext(ctx, "tcp4", local)
}

// continuityClient counts each request exactly once and verifies end-to-end TLS through a proxy.
// continuityClient считает каждое обращение ровно один раз и проверяет сквозной TLS через прокси.
func continuityClient(t *testing.T, d *continuityDialer, proxy *url.URL, host, ip string) *http.Client {
	t.Helper()
	var received atomic.Int64
	cert, roots := serverCertificateFixture(t, host)
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != host || r.TLS == nil || r.TLS.ServerName != host {
			t.Error("wrong TLS origin")
		}
		fmt.Fprint(w, received.Add(1))
	}))
	server.TLS = &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS13}
	server.StartTLS()
	t.Cleanup(server.Close)
	d.endpoints[netip.MustParseAddrPort(ip+":443")] = server.Listener.Addr().String()
	transport := &http.Transport{Proxy: http.ProxyURL(proxy), TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS13}}
	t.Cleanup(transport.CloseIdleConnections)
	return &http.Client{Transport: transport, Timeout: 1500 * time.Millisecond}
}

// TestIntegrationDNSContinuity preserves an established TLS session and new CONNECT requests
// while another origin times out, loses its pin, and eventually recovers.
// TestIntegrationDNSContinuity сохраняет действующий TLS-сеанс и новые CONNECT при таймауте,
// смене адреса за пределы допуска и последующем восстановлении второго адресата.
func TestIntegrationDNSContinuity(t *testing.T) {
	path := "../../../../../deploy/k8s/base/egress-gateway/policy.json"
	digest, err := policy.DigestFile(path)
	if err != nil {
		t.Fatal(err)
	}
	base, err := policy.LoadFile(path, "2026-09-05.1", digest)
	if err != nil {
		t.Fatal(err)
	}
	doc := shared.Document{Schema: shared.Schema, Generation: 1, GatewayPolicyDigest: digest,
		SourceDigest: shared.SourceDigest([]string{continuityHealthy, continuityFaulty}),
		Destinations: []shared.Destination{
			{Hostname: continuityHealthy, Port: 443, Addresses: []string{"8.8.8.8"}},
			{Hostname: continuityFaulty, Port: 443, Addresses: []string{"9.9.9.9"}},
		}}
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	active, err := integrationpolicy.Load(raw, doc.Digest(), base)
	if err != nil {
		t.Fatal(err)
	}
	resolver, dnsFault := continuityResolver(t, base)
	ready := integrationpolicy.NewReadiness(active, resolver)
	dialer := &continuityDialer{endpoints: make(map[netip.AddrPort]string)}
	gateway, err := New(t.Context(), "127.0.0.1:0", active, resolver, dialer, ready, newTestMetrics(t))
	if err != nil {
		t.Fatal(err)
	}
	if err := gateway.Listen(); err != nil {
		t.Fatal(err)
	}
	proxy := &url.URL{Scheme: "http", Host: gateway.Address().String()}
	healthy := continuityClient(t, dialer, proxy, continuityHealthy, "8.8.8.8")
	faulty := continuityClient(t, dialer, proxy, continuityFaulty, "9.9.9.9")
	fresh := healthy.Transport.(*http.Transport).Clone()
	fresh.DisableKeepAlives = true
	newConnection := &http.Client{Transport: fresh, Timeout: healthy.Timeout}
	ctx, cancel := context.WithCancel(t.Context())
	run := ready.Run(time.Duration(base.DNS().MinimumTTLSeconds) * time.Second)
	workers, served := make(chan error, 1), make(chan error, 1)
	go func() { workers <- run(ctx) }()
	go func() { served <- gateway.Serve() }()
	defer func() {
		fresh.CloseIdleConnections()
		healthy.CloseIdleConnections()
		faulty.CloseIdleConnections()
		cancel()
		deadline, stop := context.WithTimeout(t.Context(), 3*time.Second)
		defer stop()
		if err := gateway.Shutdown(deadline); err != nil {
			t.Error(err)
		}
		if err := <-served; err != nil {
			t.Error(err)
		}
		if err := <-workers; !errors.Is(err, context.Canceled) {
			t.Errorf("worker exit: %v", err)
		}
		if ok, _ := ready.Ready(); ok {
			t.Error("readiness survived shutdown")
		}
	}()
	allowed := func(host string) bool { ok, _ := ready.ReadyFor(host); return ok }
	start := time.Now()
	for !allowed(continuityHealthy) || !allowed(continuityFaulty) {
		if time.Since(start) > time.Second {
			t.Fatal("initial routes did not become ready")
		}
		time.Sleep(10 * time.Millisecond)
	}
	assertRejected := func() {
		t.Helper()
		var status atomic.Int32
		transport := faulty.Transport.(*http.Transport).Clone()
		defer transport.CloseIdleConnections()
		transport.OnProxyConnectResponse = func(_ context.Context, _ *url.URL, _ *http.Request, resp *http.Response) error {
			status.Store(int32(resp.StatusCode))
			return nil
		}
		client := &http.Client{Transport: transport, Timeout: faulty.Timeout}
		if response, err := client.Get("https://" + continuityFaulty + "/"); err == nil {
			response.Body.Close()
			t.Fatal("unavailable origin accepted")
		}
		if status.Load() != http.StatusServiceUnavailable || allowed(continuityFaulty) || dialer.unexpected.Load() != 0 {
			t.Fatalf("missing explicit CONNECT rejection: %d", status.Load())
		}
	}
	var heldSession *tls.ConnectionState
	check := func(client *http.Client, host string, sequence int) {
		t.Helper()
		response, err := client.Get("https://" + host + "/")
		if err != nil {
			t.Fatalf("request %d failed at %v: %v", sequence, time.Since(start), err)
		}
		defer response.Body.Close()
		body, err := io.ReadAll(io.LimitReader(response.Body, 64))
		if err != nil || response.StatusCode != http.StatusOK || string(body) != fmt.Sprint(sequence) {
			t.Fatalf("request %d lost or duplicated", sequence)
		}
		if client == healthy {
			if heldSession != nil && response.TLS != heldSession {
				t.Fatal("persistent TLS session replaced")
			}
			heldSession = response.TLS
		}
	}
	check(faulty, continuityFaulty, 1)
	faulty.CloseIdleConnections()
	count := 0
	load := func() {
		t.Helper()
		check(healthy, continuityHealthy, count+1)
		check(newConnection, continuityHealthy, count+2)
		count += 2
	}
	load()
	dnsFault.drop.Store(true)
	failure := time.Now()
	for dnsFault.timeouts.Load() == 0 {
		load()
		if time.Since(failure) > 4*time.Second {
			t.Fatal("DNS outage did not trigger a resolver timeout")
		}
		time.Sleep(60 * time.Millisecond)
	}
	assertRejected()
	dnsFault.rebind.Store(true)
	dnsFault.drop.Store(false)
	for dnsFault.rebound.Load() == 0 {
		load()
		if time.Since(failure) > 7*time.Second {
			t.Fatal("missing replacement answer")
		}
		time.Sleep(60 * time.Millisecond)
	}
	assertRejected()
	dnsFault.rebind.Store(false)
	for !allowed(continuityFaulty) {
		load()
		if time.Since(failure) > 11*time.Second {
			t.Fatal("original route did not recover")
		}
		time.Sleep(60 * time.Millisecond)
	}
	check(faulty, continuityFaulty, 2)
	load()
	t.Logf("success=%d new_tls=%d sustained_tls=1 denied=2 DNS_timeout=%d recovered_after=%v", count, count/2, dnsFault.timeouts.Load(), time.Since(failure))
}
