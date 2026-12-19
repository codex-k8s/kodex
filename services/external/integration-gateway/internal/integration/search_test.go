package integration

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/libs/go/integrationpackage"
)

// TestSearchServiceTLS verifies exact private trust and SNI, redirect rejection and failure without the volume.
// TestSearchServiceTLS проверяет точное доверие, SNI, запрет перенаправлений и отказ без тома CA.
func TestSearchServiceTLS(t *testing.T) {
	file := filepath.Join(t.TempDir(), "ca.crt")
	if _, err := searchClient(integrationpackage.SearXNGOrigin, file, time.Second); err == nil {
		t.Fatal("missing CA accepted")
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	cert := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, DNSNames: []string{"searxng.kodex-integrations.svc"}}
	der, err := x509.CreateCertificate(rand.Reader, cert, cert, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(file, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0440); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS == nil || r.TLS.ServerName != cert.DNSNames[0] {
			t.Error("wrong SNI")
		}
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, "https://other.invalid", http.StatusTemporaryRedirect)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	server.Config.ErrorLog = log.New(io.Discard, "", 0)
	server.TLS = &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}
	server.StartTLS()
	t.Cleanup(server.Close)
	for _, origin := range []string{"https://other.invalid", integrationpackage.Crawl4AIOrigin, integrationpackage.SearXNGOrigin} {
		client, err := searchClient(origin, file, time.Second)
		if origin == "https://other.invalid" {
			if err == nil {
				t.Fatal("foreign target accepted")
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		tr := client.Transport.(*http.Transport)
		if tr.Proxy != nil {
			t.Fatal("proxy fallback")
		}
		tr.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, server.Listener.Addr().String())
		}
		for _, path := range []string{"/config", "/redirect"} {
			req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, origin+path, nil)
			if err != nil {
				t.Fatal(err)
			}
			resp, err := client.Do(req)
			if resp != nil {
				resp.Body.Close()
			}
			if (err == nil) != (origin == integrationpackage.SearXNGOrigin && path == "/config") {
				t.Fatal("TLS boundary violated", err)
			}
		}
	}
}
