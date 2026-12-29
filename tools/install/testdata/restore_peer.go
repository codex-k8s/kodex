// The isolated peer accepts only the two restore RPCs and the two CNPG reads used by the operator.
// Изолированный сервер принимает только два RPC восстановления и два запроса оператора к CNPG.
package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"time"

	authority "github.com/codex-k8s/kodex/libs/go/internalrpcauth/gen/internalrpcauthority/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

// controller keeps test credentials separate from the API and records only decoded operator commands.
// controller отделяет тестовые реквизиты от API и записывает только декодированные команды оператора.
type controller struct {
	authority.UnimplementedRestoreControllerServiceServer
	bearer string
	log    *json.Encoder
}

// accept checks the synthetic bearer after mTLS and records the actual RPC inputs before replying.
// accept после mTLS проверяет синтетический токен и до ответа сохраняет фактические входы RPC.
func (s *controller) accept(ctx context.Context, method string, command any) error {
	auth := metadata.ValueFromIncomingContext(ctx, "authorization")
	if len(auth) != 1 || auth[0] != s.bearer {
		if err := s.log.Encode(map[string]string{"denied": method}); err != nil {
			return err
		}
		return status.Error(codes.PermissionDenied, "operator rejected")
	}
	return s.log.Encode(map[string]any{"method": method, "command": command})
}

// PrepareRestore returns the immediate QUIESCING reply without simulating acknowledgements or PITR.
// PrepareRestore отвечает QUIESCING сразу, без имитации подтверждений служб и PITR.
func (s *controller) PrepareRestore(ctx context.Context, cmd *authority.PrepareRestoreRequest) (*authority.PrepareRestoreResponse, error) {
	if err := s.accept(ctx, "PrepareRestore", cmd); err != nil {
		return nil, err
	}
	return &authority.PrepareRestoreResponse{Transition: &authority.RestoreTransition{RestoreId: cmd.RestoreId, Phase: authority.RestorePhase_RESTORE_PHASE_QUIESCING}}, nil
}

// CompleteRestore models the final reply only, leaving evidence verification to controller tests.
// CompleteRestore моделирует итоговый ответ, проверку доказательств выполняют тесты контроллера.
func (s *controller) CompleteRestore(ctx context.Context, cmd *authority.CompleteRestoreRequest) (*authority.CompleteRestoreResponse, error) {
	if err := s.accept(ctx, "CompleteRestore", cmd); err != nil {
		return nil, err
	}
	return &authority.CompleteRestoreResponse{Transition: &authority.RestoreTransition{RestoreId: cmd.RestoreId, Phase: authority.RestorePhase_RESTORE_PHASE_COMPLETED}}, nil
}

// read loads one fixed fixture file and fails before serving incomplete data.
// read читает заданный файл теста и отказывает до выдачи неполных данных.
func read(path string) []byte {
	b, err := os.ReadFile(path)
	if err != nil || len(b) == 0 {
		panic("missing fixture data")
	}
	return b
}

// main serves only loopback in an isolated network namespace using disposable certificates.
// main обслуживает только loopback в изолированном сетевом пространстве с одноразовыми сертификатами.
func main() {
	interfaces, err := net.Interfaces()
	if err != nil || len(interfaces) != 1 || interfaces[0].Flags&net.FlagLoopback == 0 {
		panic("isolated loopback required")
	}
	certificate, err := tls.LoadX509KeyPair("server.crt", "server.key")
	clients := x509.NewCertPool()
	if err != nil || !clients.AppendCertsFromPEM(read("client.crt")) {
		panic("invalid fixture certificates")
	}
	server := grpc.NewServer(grpc.Creds(credentials.NewTLS(&tls.Config{
		MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{certificate}, ClientCAs: clients, ClientAuth: tls.RequireAndVerifyClientCert,
	})))
	log := json.NewEncoder(os.Stdout)
	authority.RegisterRestoreControllerServiceServer(server, &controller{bearer: "Bearer " + string(read("operator-token")), log: log})
	rpc, err := net.Listen("tcp", "127.0.0.1:8443")
	if err != nil {
		panic("controller listener unavailable")
	}
	api, err := net.Listen("tcp", "127.0.0.1:10443")
	if err != nil {
		panic("API listener unavailable")
	}
	bearer := "Bearer " + string(read("api-token"))
	resources := map[string]string{
		"/apis/postgresql.cnpg.io/v1/namespaces/kodex-system/backups/internal-rpc-authority-backup":   "backup",
		"/apis/postgresql.cnpg.io/v1/namespaces/kodex-system/clusters/internal-rpc-authority-primary": "cluster",
	}
	cnpg := &http.Server{ReadHeaderTimeout: 2 * time.Second, TLSConfig: &tls.Config{MinVersion: tls.VersionTLS13},
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			file, ok := resources[r.RequestURI]
			if !ok || r.Method != "GET" || r.Host != "kubernetes.default.svc:443" || r.TLS.ServerName != "kubernetes.default.svc" || r.Header.Get("Authorization") != bearer {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			if err := log.Encode(map[string]string{"read": file}); err != nil {
				panic("API observation failed")
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(read(file))
		})}
	go func() { panic(cnpg.ServeTLS(api, "server.crt", "server.key")) }()
	if err := os.WriteFile("ready", []byte("ok"), 0600); err != nil {
		panic("fixture not ready")
	}
	panic(server.Serve(rpc))
}
