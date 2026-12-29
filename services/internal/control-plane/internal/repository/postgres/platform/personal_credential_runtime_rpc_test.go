package platform

import (
	"context"
	"testing"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	platformservice "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/platform"
	transport "github.com/codex-k8s/kodex/services/internal/control-plane/internal/transport/grpc"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

// personalRuntimeRPCClient exposes only the requested personal credential Begin method.
// personalRuntimeRPCClient открывает только выбранную операцию начала работы с личными реквизитами.
func personalRuntimeRPCClient(t *testing.T, service *platformservice.Service, probe ...bool) cp.PersonalIntegrationCredentialServiceClient {
	t.Helper()
	method, operation := cp.PersonalIntegrationCredentialService_BeginPersonalIntegrationInvocation_FullMethodName, "platform.personal-integration-calls.begin"
	if len(probe) == 1 && probe[0] {
		method, operation = cp.PersonalIntegrationCredentialService_BeginPersonalIntegrationCredentialProbe_FullMethodName, "platform.personal-integration-tests.begin"
	}
	profile := componentWorkerRPCAdmission{workload: "integration-gateway", operations: map[string]string{method: operation}}
	connection := componentWorkerRPC(t, service, profile, func(server *grpc.Server, owner *transport.Server) {
		cp.RegisterPersonalIntegrationCredentialServiceServer(server, owner)
	})
	return cp.NewPersonalIntegrationCredentialServiceClient(connection)
}

// personalRuntimeRPCContext supplies only the explicit profile metadata required by the real
// interceptor. It intentionally supplies no user bearer token or request-selected identity.
// personalRuntimeRPCContext задаёт лишь explicit profile metadata для настоящего interceptor.
// User bearer token и request-selected identity намеренно отсутствуют.
func personalRuntimeRPCContext(ctx context.Context) context.Context {
	return componentWorkerRPCContext(ctx)
}

// assertPersonalRuntimeRPCRefusals proves rejected profile/user/lease requests do not consume
// the valid Begin slot; the caller immediately follows them with the actual positive RPC.
// assertPersonalRuntimeRPCRefusals проверяет, что неверные profile/user/lease запросы не расходуют
// действительный Begin slot; caller сразу после них выполняет настоящий положительный RPC.
func assertPersonalRuntimeRPCRefusals(t *testing.T, ctx context.Context, client cp.PersonalIntegrationCredentialServiceClient, input *cp.BeginPersonalIntegrationInvocationRequest) {
	t.Helper()
	if _, err := client.BeginPersonalIntegrationInvocation(ctx, input); status.Code(err) != codes.Unauthenticated {
		t.Fatal("missing RPC profile reached personal admission", err)
	}
	userCtx := metadata.AppendToOutgoingContext(personalRuntimeRPCContext(ctx), "authorization", "Bearer synthetic-user-fixture")
	if _, err := client.BeginPersonalIntegrationInvocation(userCtx, input); status.Code(err) != codes.PermissionDenied {
		t.Fatal("user bearer became worker admission authority", err)
	}
	for _, change := range []func(*cp.BeginPersonalIntegrationInvocationRequest){
		func(r *cp.BeginPersonalIntegrationInvocationRequest) { r.Generation++ },
		func(r *cp.BeginPersonalIntegrationInvocationRequest) { r.Fence = "fnc_foreign_fixture" },
		func(r *cp.BeginPersonalIntegrationInvocationRequest) { r.WorkloadInstance = "foreign-fixture-worker" },
	} {
		forged := proto.Clone(input).(*cp.BeginPersonalIntegrationInvocationRequest)
		change(forged)
		response, err := client.BeginPersonalIntegrationInvocation(personalRuntimeRPCContext(ctx), forged)
		if err != nil || response.GetAdmitted() || response.GetCredentialRevision() != nil {
			t.Fatal("foreign lease coordinates obtained a personal descriptor", err)
		}
	}
}
