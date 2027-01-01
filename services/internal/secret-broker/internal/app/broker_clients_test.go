package app

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"math/big"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	sb "github.com/codex-k8s/kodex/libs/go/secretbrokerapi/gen/secretbroker/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/peer"
	"google.golang.org/grpc/status"
)

// brokerClientHandshake uses disposable pinned leaves and the real server verifier.
// A rejected handshake never supplies an RPC context, even when the client has finished first.
// brokerClientHandshake проверяет настоящий сервер TLS с временными сертификатами.
// При отказе сервера контекст RPC не возвращается, даже если клиент завершил обмен раньше.
func brokerClientHandshake(t *testing.T, callers ...string) (context.Context, error) {
	t.Helper()
	t.Setenv("DEPLOYMENT_ENVIRONMENT", "staging")
	t.Setenv("POD_NAMESPACE", "kodex-system")
	t.Setenv("POD_UID", "fixture-broker")
	cfg, err := loadConfig()
	if err != nil {
		t.Fatal(err)
	}
	cert := sshUploadConfigFixture(t)
	cfg.ServerCertificateFile = cert.SSHUploadCertificateFile
	cfg.ServerPrivateKeyFile = cert.SSHUploadPrivateKeyFile
	root, err := os.ReadFile(cfg.ServerCertificateFile)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(root) {
		t.Fatal("invalid fixture certificate")
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(priv)
	leaf := &x509.Certificate{SerialNumber: big.NewInt(2), NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
	for _, caller := range callers {
		u, err := url.Parse("spiffe://kodex.local/ns/kodex-system/sa/" + caller)
		if err != nil {
			t.Fatal(err)
		}
		leaf.URIs = append(leaf.URIs, u)
	}
	der, err := x509.CreateCertificate(rand.Reader, leaf, leaf, pub, priv)
	if err != nil {
		t.Fatal(err)
	}
	cfg.ClientCAFile = filepath.Join(t.TempDir(), "clients.pem")
	if err := os.WriteFile(cfg.ClientCAFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0600); err != nil {
		t.Fatal(err)
	}
	config, err := serverTLS(cfg)
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	client, err := (&net.Dialer{}).DialContext(ctx, "tcp", listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	conn, err := listener.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	server := tls.Server(conn, config)
	remote := tls.Client(client, &tls.Config{ServerName: "ssh-upload.example.invalid", RootCAs: roots, MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: priv}}})
	done := make(chan error, 1)
	go func() { done <- remote.HandshakeContext(ctx) }()
	err = server.HandshakeContext(ctx)
	if err != nil {
		cancel()
	}
	clientErr := <-done
	if err != nil {
		return nil, err
	}
	if clientErr != nil {
		t.Fatal(clientErr)
	}
	return peer.NewContext(t.Context(), &peer.Peer{AuthInfo: credentials.TLSInfo{State: server.ConnectionState()}}), nil
}

// TestBrokerClientRoles checks both the real TLS decision and the separation of native secret operations.
// TestBrokerClientRoles проверяет решение сервера TLS и отдельный допуск к операциям с секретами.
func TestBrokerClientRoles(t *testing.T) {
	for _, caller := range []string{"integration-gateway", "control-api-gateway", "control-plane", "runtime-controller", "stt-tts-service"} {
		t.Run(caller, func(t *testing.T) {
			ctx, err := brokerClientHandshake(t, caller)
			if err != nil {
				t.Fatal(err)
			}
			gate := routeProtectedUnary(func(context.Context, any, *grpc.UnaryServerInfo, grpc.UnaryHandler) (any, error) {
				return "verified", nil
			})
			handle := func(context.Context, any) (any, error) { return "native", nil }
			for _, method := range []string{sb.SecretBrokerService_CreateSecret_FullMethodName, sb.SecretBrokerService_RotateSecret_FullMethodName, sb.SecretBrokerService_RevealSecret_FullMethodName, sb.SecretBrokerService_RevokeSecret_FullMethodName, sb.SecretBrokerService_CheckReadiness_FullMethodName} {
				value, err := gate(ctx, nil, &grpc.UnaryServerInfo{FullMethod: method}, handle)
				if caller == "control-api-gateway" {
					if err != nil || value != "native" {
						t.Errorf("native method %s: %v", method, err)
					}
				} else if status.Code(err) != codes.PermissionDenied || value != nil {
					t.Errorf("unexpected native access to %s", method)
				}
			}
			if caller == "integration-gateway" {
				value, err := gate(ctx, nil, &grpc.UnaryServerInfo{FullMethod: sb.ManagedSSHService_ProbeSSHIdentity_FullMethodName}, handle)
				if err != nil || value != "verified" {
					t.Fatal("probe skipped verifier")
				}
			}
		})
	}
	for _, uris := range [][]string{nil, {"other"}, {"integration-gateway-extra"}, {"integration-gateway", "control-api-gateway"}} {
		if _, err := brokerClientHandshake(t, uris...); err == nil {
			t.Errorf("accepted unexpected identities %v", uris)
		}
	}
}

// TestBrokerRejectsUnboundCalls stops unregistered methods and unverified callers before dispatch.
// TestBrokerRejectsUnboundCalls блокирует неизвестные методы и неподтверждённых клиентов до вызова обработчика.
func TestBrokerRejectsUnboundCalls(t *testing.T) {
	gate := routeProtectedUnary(func(context.Context, any, *grpc.UnaryServerInfo, grpc.UnaryHandler) (any, error) {
		t.Fatal("unexpected protected method")
		return nil, nil
	})
	handle := func(context.Context, any) (any, error) {
		t.Fatal("unexpected native method")
		return nil, nil
	}
	method := sb.SecretBrokerService_RevealSecret_FullMethodName
	for _, tc := range []struct {
		ctx  context.Context
		name string
		want codes.Code
	}{
		{t.Context(), method, codes.Unauthenticated},
		{peer.NewContext(t.Context(), &peer.Peer{}), method, codes.PermissionDenied},
		{peer.NewContext(t.Context(), &peer.Peer{AuthInfo: credentials.TLSInfo{}}), method, codes.PermissionDenied},
		{t.Context(), "/unregistered/Method", codes.PermissionDenied},
	} {
		if _, err := gate(tc.ctx, nil, &grpc.UnaryServerInfo{FullMethod: tc.name}, handle); status.Code(err) != tc.want {
			t.Errorf("wrong status for %s: %v", tc.name, err)
		}
	}
}
