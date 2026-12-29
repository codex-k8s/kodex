//go:build mattermost_real_peer

package main

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"regexp"
	"testing"
	"time"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/libs/go/internalrpcauth/serviceidentity"
	"github.com/codex-k8s/kodex/libs/go/oidcverifier"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/authorization"
	roleimage "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/roleimage"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/rpcprincipal"
	transport "github.com/codex-k8s/kodex/services/internal/control-plane/internal/transport/grpc"
	"github.com/pressly/goose/v3"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/local"
	"google.golang.org/grpc/status"
)

// peerWorker models only the identity of the isolated gateway. The runtime resolver
// still checks the service account and its current generation in the upgraded database.
// peerWorker подставляет только идентичность изолированного шлюза. Штатный обработчик
// проверяет служебный аккаунт и его действующее поколение в обновлённой базе.
type peerWorker struct{}

// RPCProfile requires the normal service metadata on every method.
// RPCProfile требует обычные метаданные профиля службы для каждого метода.
func (peerWorker) RPCProfile() string { return "service-v1" }

// VerifyToken refuses user delegation in this service-only scenario.
// VerifyToken запрещает делегирование от пользователя в служебном сценарии.
func (peerWorker) VerifyToken(context.Context, string) (oidcverifier.Principal, error) {
	return oidcverifier.Principal{}, errors.New("user credentials are not allowed")
}

// Admit allows only receipt replay, claim and completion by the fixture gateway.
// Admit допускает только повтор сообщения, аренду и завершение доставки тестовым шлюзом.
func (w peerWorker) Admit(_ context.Context, method string) (serviceidentity.Admission, error) {
	var permission string
	switch method {
	case cp.InteractionWorkService_ClaimInteractionDeliveries_FullMethodName:
		permission = "platform.interactions.deliveries.claim"
	case cp.InteractionWorkService_CompleteInteractionDelivery_FullMethodName:
		permission = "platform.interactions.deliveries.complete"
	case cp.InteractionWorkService_AcceptInteractionMessage_FullMethodName:
		permission = "platform.interactions.messages.accept"
	default:
		return serviceidentity.Admission{}, status.Error(codes.PermissionDenied, "unexpected fixture method")
	}
	return serviceidentity.Admission{RPCProfile: w.RPCProfile(), FullMethod: method, OperationID: permission, Permission: permission, ActorMode: serviceidentity.ServiceActor,
		TargetSPIFFEID: "spiffe://kodex.local/ns/kodex-system/sa/control-plane",
		Peer:           serviceidentity.PeerIdentity{SPIFFEID: "spiffe://kodex.local/ns/kodex-system/sa/interaction-gateway", CertificateSHA256: sha256.Sum256([]byte("disposable interaction gateway")), NotAfter: time.Now().Add(time.Minute)}}, nil
}

// TestMattermostUpgradeOwner exposes the upgraded queue to one test process over a private
// Unix socket. Provider credentials never enter the process. A final database read follows replay.
// TestMattermostUpgradeOwner открывает обновлённую очередь одному тестовому процессу по
// приватному Unix-сокету. Реквизиты сервера сюда не попадают. После повтора проверяется база.
func TestMattermostUpgradeOwner(t *testing.T) {
	input := bufio.NewScanner(os.Stdin)
	input.Buffer(make([]byte, 1024), 1024)
	var pins map[string]string
	if !input.Scan() || json.Unmarshal(input.Bytes(), &pins) != nil || len(pins) != 5 {
		t.Fatal("missing peer coordinates")
	}
	id := regexp.MustCompile("^[a-z0-9]{26}$")
	digest := regexp.MustCompile("^[0-9a-f]{64}$")
	if !id.MatchString(pins["root"]) || !id.MatchString(pins["team"]) || !id.MatchString(pins["channel"]) || !digest.MatchString(pins["author"]) || !digest.MatchString(pins["credential"]) {
		t.Fatal("invalid peer coordinates")
	}
	goose.SetLogger(goose.NopLogger())
	ctx, observer := prepareMattermostUpgrade(t, true, input.Bytes())
	snapshot := func(expected string) string {
		t.Helper()
		var state, ack, history string
		var enabled bool
		var version, grants, deliveries int
		if err := observer.QueryRow(ctx, mattermostUpgradeLifecycle).Scan(&state, &enabled, &version, &grants, &deliveries, &ack, &history); err != nil || state != "CONNECTED" || !enabled || version != 7 || grants != 2 || deliveries != 2 || ack != expected {
			t.Fatalf("unexpected queue state %s before or after recovery", ack)
		}
		return history
	}
	before := snapshot("DUE")
	service := mattermostRuntimeService(t, ctx, observer)
	resolver, err := rpcprincipal.New(service, peerWorker{})
	if err != nil {
		t.Fatal(err)
	}
	owner, err := transport.NewServer(service, &roleimage.Service{})
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("unix", "owner.sock")
	if err != nil {
		t.Fatal(err)
	}
	server := grpc.NewServer(grpc.Creds(local.NewCredentials()), grpc.UnaryInterceptor(authorization.ServiceIdentityUnary(peerWorker{}, resolver)))
	cp.RegisterInteractionWorkServiceServer(server, owner)
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	defer func() {
		server.Stop()
		if err := <-done; err != nil && !errors.Is(err, grpc.ErrServerStopped) {
			t.Error("owner RPC shutdown failed")
		}
	}()
	fmt.Println("owner ready")
	if !input.Scan() || input.Text() != "verify" {
		t.Fatal("missing replay confirmation")
	}
	if snapshot("UNKNOWN_OUTCOME") != before {
		t.Fatal("historical integration state changed")
	}
	var verified bool
	if err := observer.QueryRow(ctx, `SELECT attempt=1 AND generation=1 AND safe_error_code='INTERACTION_OUTCOME_UNKNOWN'
  AND lease_ref IS NULL AND fence_digest IS NULL AND lease_expires_at IS NULL AND workload_instance IS NULL
  AND external_post_ref IS NULL AND target_root_post_ref=$1
  AND (SELECT count(*) FROM control_plane.runs)=1
  AND EXISTS (SELECT 1 FROM control_plane.runs r WHERE r.id=d.root_run_id AND r.ref='run_mm_migration' AND r.state='SUCCEEDED')
  FROM control_plane.interaction_deliveries d WHERE d.ref='delivery_mm_queued'`, pins["root"]).Scan(&verified); err != nil || !verified {
		t.Fatal("unknown delivery was retried or retained authority")
	}
	fmt.Println("Database verified: UNKNOWN_OUTCOME, one attempt, no lease, unchanged run and history")
}
