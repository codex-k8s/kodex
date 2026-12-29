package providercredential

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"sync/atomic"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
)

// TestLocalCatalogThroughGateway uses both service transports and redirects only the two socket dials to loopback.
// TestLocalCatalogThroughGateway использует транспорт обоих сервисов и направляет на loopback только два подключения.
func TestLocalCatalogThroughGateway(t *testing.T) {
	binary := os.Getenv("KODEX_TEST_MODEL_GATEWAY")
	if binary == "" {
		t.Skip("requires the local model gateway fixture")
	}
	const fixture = "fixture-local-key"
	const replacement = "replacement-local-key"
	var requests atomic.Int32
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		step := requests.Add(1)
		expected := fixture
		if step == 4 {
			expected = replacement
		}
		if r.TLS != nil || r.Host != "192.168.10.50:8080" || r.Header.Get("Authorization") != "Bearer "+expected || r.Header.Get("Proxy-Authorization") != "" {
			t.Error("unexpected provider boundary")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch step {
		case 1:
			if r.Method != "GET" || r.RequestURI != "/api/v1/models" {
				t.Error("wrong discovery route")
			}
			fmt.Fprint(w, `{"models":[{"type":"llm","key":"office-chat","max_context_length":32768,"capabilities":{"vision":true}}]}`)
		case 2:
			var payload struct{ Model string }
			if r.Method != "POST" || r.RequestURI != "/api/v1/chat/completions" || json.NewDecoder(r.Body).Decode(&payload) != nil || payload.Model != "office-chat" {
				t.Error("wrong model probe")
			}
			fmt.Fprint(w, `{"id":"probe-1","model":"office-chat","choices":[{"finish_reason":"stop","message":{"role":"assistant","content":"OK"}}]}`)
		case 3, 4:
			if r.Method != "GET" || r.RequestURI != "/api/v1/models" {
				t.Error("wrong refresh route")
			}
			if step == 3 {
				http.Error(w, fixture, http.StatusUnauthorized)
				return
			}
			fmt.Fprint(w, `{"data":[{"id":"other-chat","meta":{"n_ctx":8192}}]}`)
		default:
			t.Error("unexpected retry")
		}
	}))
	defer origin.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, "-test.run=^TestLocalModelBridge$")
	cmd.Env = []string{"KODEX_TEST_MODEL_ORIGIN=" + origin.Listener.Addr().String(), "KODEX_TEST_MODEL_CLIENT=broker"}
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = in.Close()
		if err := cmd.Wait(); err != nil {
			t.Error("gateway fixture failed")
		}
	}()
	var info struct {
		Model, Proxy, CA string
		Configuration    runtimecontract.ModelProviderConfiguration
	}
	if json.NewDecoder(out).Decode(&info) != nil {
		t.Fatal("gateway not ready")
	}
	endpoint, err := url.Parse(info.Proxy)
	if err != nil || endpoint.User != nil || endpoint.Hostname() != "127.0.0.1" || endpoint.Port() == "" {
		t.Fatal("unexpected proxy address")
	}
	c := info.Configuration
	external := gatewayCatalogFixture()
	external.SourceRevision = c.SourceRevision
	s := &Service{}
	if err := s.ConfigureModelProviderCatalog(gatewayProviderCatalogFixture(external, c)); err != nil {
		t.Fatal(err)
	}
	client := s.gatewayHTTP[c.DefinitionKey()].(*http.Client)
	transport := client.Transport.(*http.Transport)
	defer transport.CloseIdleConnections()
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM([]byte(info.CA)) || c.ProxyBaseURL() != info.Model {
		t.Fatal("unexpected local provider route")
	}
	transport.TLSClientConfig.RootCAs = roots
	transport.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if addr != "egress-gateway.kodex-system.svc.cluster.local:8089" {
			return nil, fmt.Errorf("unexpected gateway destination")
		}
		return (&net.Dialer{}).DialContext(ctx, network, endpoint.Host)
	}
	key, err := runtimecontract.EncodeGatewayProviderAuthentication(c.DefinitionKey(), []byte(fixture))
	if err != nil {
		t.Fatal(err)
	}
	result, err := s.observeGatewayCatalog(ctx, c.DefinitionKey(), key)
	if err != nil || len(result.Models) != 1 || result.Models[0].ID != "office-chat" || result.Models[0].ContextWindowTokens == nil || *result.Models[0].ContextWindowTokens != 32768 {
		t.Fatalf("discovery failed: %v", result.Failure)
	}
	model, ok := c.Model(result.Models[0].ID)
	if !ok {
		t.Fatal("model lookup failed")
	}
	probe, err := requestGatewayModelProbe(ctx, client, c, model, key)
	if err != nil || probe.Source != CatalogModelProbe || probe.Failure != CatalogFailureNone || requests.Load() != 2 {
		t.Fatalf("probe failed: %v", probe.Failure)
	}

	rejected, err := s.observeGatewayCatalog(ctx, c.DefinitionKey(), key)
	if err != nil || rejected.Failure != CatalogFailureAuthorization || len(rejected.Models) != 0 {
		t.Fatal("rejected key retained a catalog")
	}
	updated, err := runtimecontract.EncodeGatewayProviderAuthentication(c.DefinitionKey(), []byte(replacement))
	if err != nil {
		t.Fatal(err)
	}
	fresh, err := s.observeGatewayCatalog(ctx, c.DefinitionKey(), updated)
	if err != nil || len(fresh.Models) != 1 || fresh.Models[0].ID != "other-chat" || requests.Load() != 4 {
		t.Fatal("failed to read the replacement catalog")
	}
}
