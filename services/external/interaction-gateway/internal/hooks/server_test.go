package hooks

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/libs/go/serviceruntime"
)

// projectedPair writes a disposable server projection and returns an ingress identity sharing only the synthetic CA.
// projectedPair создаёт временную серверную проекцию и возвращает идентичность прокси с общей синтетической CA.
func projectedPair(t *testing.T, c Config, proxyName string) *tls.Config {
	t.Helper()
	generate := func() *ecdsa.PrivateKey {
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		return key
	}
	signer := generate()
	create := func(serial int64) *x509.Certificate {
		return &x509.Certificate{SerialNumber: big.NewInt(serial), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature}
	}
	root := create(1)
	root.IsCA = true
	root.BasicConstraintsValid = true
	root.KeyUsage = x509.KeyUsageCertSign
	root.Subject = pkix.Name{CommonName: "Disposable authority"}
	issue := func(cert *x509.Certificate, key *ecdsa.PrivateKey) []byte {
		der, err := x509.CreateCertificate(rand.Reader, cert, root, &key.PublicKey, signer)
		if err != nil {
			t.Fatal(err)
		}
		return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	}
	encode := func(key *ecdsa.PrivateKey) []byte {
		der, err := x509.MarshalECPrivateKey(key)
		if err != nil {
			t.Fatal(err)
		}
		return pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: der})
	}
	ca := issue(root, signer)
	server, key := create(2), generate()
	server.DNSNames = []string{serverName}
	server.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}
	for path, data := range map[string][]byte{c.CA: ca, c.Certificate: issue(server, key), c.Key: encode(key)} {
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal("write disposable projection")
		}
	}
	client, peer := create(3), generate()
	client.Subject = pkix.Name{CommonName: proxyName}
	client.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}
	pair, err := tls.X509KeyPair(issue(client, peer), encode(peer))
	roots := x509.NewCertPool()
	if err != nil || !roots.AppendCertsFromPEM(ca) {
		t.Fatal("prepare ingress trust")
	}
	return &tls.Config{ServerName: serverName, RootCAs: roots, Certificates: []tls.Certificate{pair}, MinVersion: tls.VersionTLS13}
}

// TestIngressTLS proves exact peer, CA and origin checks, readiness, certificate replacement and worker shutdown on loopback.
// TestIngressTLS проверяет клиента, CA и адрес, готовность, замену сертификата и остановку обработчика на локальном порту.
func TestIngressTLS(t *testing.T) {
	dir := t.TempDir()
	c := Config{Origin: originFixture, Certificate: dir + "/tls.crt", Key: dir + "/tls.key", CA: dir + "/ca.crt", OperationTimeout: time.Second, ShutdownTimeout: 3 * time.Second}
	ready := serviceruntime.NewReadiness()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	owner := new(ownerProbe)
	if _, err := Worker(listener, c, owner, ready); err == nil {
		t.Fatal("accepted missing credentials")
	}
	peer := projectedPair(t, c, ingressName)
	worker, err := Worker(listener, c, owner, ready)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- worker(ctx) }()
	request := func(identity *tls.Config, host string, want int) {
		t.Helper()
		client := http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{TLSClientConfig: identity, DisableKeepAlives: true}}
		r, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "https://"+listener.Addr().String()+eventFixture, strings.NewReader("{}"))
		if err != nil {
			t.Fatal("construct synthetic ingress request")
		}
		r.Host = host
		r.Header = framedRequest(eventFixture, "{}").Header
		response, err := client.Do(r)
		if err != nil {
			if want != 0 {
				t.Fatal("valid ingress request failed")
			}
			return
		}
		defer response.Body.Close()
		if response.StatusCode != want {
			t.Fatalf("expected %d, got %d", want, response.StatusCode)
		}
	}
	host := strings.TrimPrefix(originFixture, "https://")
	request(peer, host, 503)
	ready.Set(true, "ready")
	request(peer, host, 202)
	request(peer, "foreign.example.test", 404)
	wrong := peer.Clone()
	wrong.ServerName = "other.example.test"
	request(wrong, host, 0)
	missing := peer.Clone()
	missing.Certificates = nil
	request(missing, host, 0)
	foreign := projectedPair(t, c, "another-ingress")
	request(foreign, host, 0)
	current := projectedPair(t, c, ingressName)
	request(peer, host, 0)
	request(current, host, 202)
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("listener did not join")
	}
}
