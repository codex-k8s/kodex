package platform

import (
	"context"
	"crypto/sha256"
	"errors"
	"net"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/libs/go/internalrpcauth/serviceidentity"
	"github.com/codex-k8s/kodex/libs/go/oidcverifier"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/authorization"
	platformservice "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/platform"
	roleimageservice "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/roleimage"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/rpcprincipal"
	transport "github.com/codex-k8s/kodex/services/internal/control-plane/internal/transport/grpc"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
)

// componentWorkerRPCAdmission limits a synthetic peer to explicit methods of a single worker.
// The fixture exercises real RPC authorization without claiming to verify certificates.
// componentWorkerRPCAdmission допускает синтетического клиента только к заданным методам
// одного сервиса. Проверка охватывает штатную авторизацию RPC без проверки сертификатов.
type componentWorkerRPCAdmission struct {
	workload   string
	operations map[string]string
}

// RPCProfile selects the service profile independently of incoming metadata.
// RPCProfile выбирает служебный профиль независимо от входящих метаданных.
func (componentWorkerRPCAdmission) RPCProfile() string { return "service-v1" }

// Admit binds each allowed method to its configured permission and worker identity.
// Admit связывает каждый допущенный метод с заданным разрешением и служебным субъектом.
func (profile componentWorkerRPCAdmission) Admit(_ context.Context, method string) (serviceidentity.Admission, error) {
	operation := profile.operations[method]
	if operation == "" {
		return serviceidentity.Admission{}, status.Error(codes.PermissionDenied, "synthetic peer method denied")
	}
	return serviceidentity.Admission{RPCProfile: profile.RPCProfile(), FullMethod: method,
		TargetSPIFFEID: "spiffe://kodex.local/ns/kodex-system/sa/control-plane",
		Peer:           serviceidentity.PeerIdentity{SPIFFEID: "spiffe://kodex.local/ns/kodex-system/sa/" + profile.workload, CertificateSHA256: sha256.Sum256([]byte("synthetic peer " + profile.workload)), NotAfter: time.Now().Add(time.Minute)},
		OperationID:    operation, Permission: operation, ActorMode: serviceidentity.ServiceActor}, nil
}

// componentWorkerRPCNoUserCredential refuses every user-token path in this worker-only fixture.
// componentWorkerRPCNoUserCredential отвергает любой user-token path в worker-only fixture.
type componentWorkerRPCNoUserCredential struct{}

// VerifyToken must never grant a worker RPC a user identity or fallback credential.
// VerifyToken не выдаёт worker RPC пользовательскую identity либо fallback credential.
func (componentWorkerRPCNoUserCredential) VerifyToken(context.Context, string) (oidcverifier.Principal, error) {
	return oidcverifier.Principal{}, errors.New("synthetic worker RPC rejects user credentials")
}

// componentWorkerRPC runs the registered handlers and owner authorization over in-memory gRPC.
// Only the peer is synthetic. No network listener, user credentials or external service is used.
// componentWorkerRPC запускает выбранные обработчики и авторизацию владельца через gRPC в памяти.
// Тест подставляет служебного клиента без сетевого порта, реквизитов пользователя и внешних служб.
func componentWorkerRPC(t *testing.T, service *platformservice.Service, profile componentWorkerRPCAdmission, register func(*grpc.Server, *transport.Server)) *grpc.ClientConn {
	t.Helper()
	resolver, err := rpcprincipal.New(service, componentWorkerRPCNoUserCredential{})
	if err != nil {
		t.Fatal(err)
	}
	owner, err := transport.NewServer(service, &roleimageservice.Service{})
	if err != nil {
		t.Fatal(err)
	}
	listener := bufconn.Listen(1 << 20)
	server := grpc.NewServer(grpc.UnaryInterceptor(authorization.ServiceIdentityUnary(profile, resolver)))
	register(server, owner)
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	connection, err := grpc.NewClient("passthrough:///worker-fixture", grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return listener.DialContext(ctx) }))
	if err != nil {
		server.Stop()
		listener.Close()
		<-done
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = connection.Close()
		server.Stop()
		_ = listener.Close()
		if err := <-done; err != nil && !errors.Is(err, grpc.ErrServerStopped) {
			t.Error("stop synthetic worker RPC server", err)
		}
	})
	return connection
}

// componentWorkerRPCContext adds only the service profile, without supplying a user identity.
// componentWorkerRPCContext передаёт только служебный профиль без идентичности пользователя.
func componentWorkerRPCContext(ctx context.Context) context.Context {
	return metadata.AppendToOutgoingContext(ctx, "x-kodex-rpc-profile", "service-v1")
}
