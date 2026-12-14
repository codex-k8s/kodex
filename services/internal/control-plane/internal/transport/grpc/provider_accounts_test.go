package grpc

import (
	"context"
	"strings"
	"testing"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/libs/go/internalrpcauth/serviceidentity"
	"github.com/codex-k8s/kodex/libs/go/internalrpcauth/transportprofile"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/authorization"
	platformrepo "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	platformservice "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/rpcprincipal"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	grpcgo "google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
)

// providerAccountCreateRecorder records the authenticated command without touching durable state.
// providerAccountCreateRecorder записывает аутентифицированную команду без изменения хранилища.
type providerAccountCreateRecorder struct {
	platformrepo.Repository
	request command.Command
}

// ResolvePrincipal returns the identity already resolved by the synthetic transport fixture.
// ResolvePrincipal возвращает субъект, разрешённый синтетической оснасткой транспорта.
func (*providerAccountCreateRecorder) ResolvePrincipal(_ context.Context, principal value.Principal) (value.Principal, error) {
	return principal, nil
}

// Execute captures the exact typed request and supplies a fixed synthetic account receipt.
// Execute сохраняет точную типизированную команду и возвращает фиксированную тестовую квитанцию.
func (repository *providerAccountCreateRecorder) Execute(_ context.Context, request command.Command) (command.Result, error) {
	repository.request = request
	return command.Result{ProviderAccount: &entity.ProviderAccount{Ref: "pacc_fixture", State: "PENDING_AUTHORIZATION"}}, nil
}

// TestCreateProviderAccountRegistrationFingerprint proves the authenticated handler does not drop
// the optional fingerprint. Changing only that field must change the idempotency commitment.
// TestCreateProviderAccountRegistrationFingerprint проверяет, что аутентифицированный RPC
// передаёт необязательный отпечаток и что его изменение меняет намерение для идемпотентности.
func TestCreateProviderAccountRegistrationFingerprint(t *testing.T) {
	const (
		caller = "spiffe://kodex.local/ns/kodex-system/sa/control-api-gateway"
		method = cp.PlatformCommandService_CreateProviderAccount_FullMethodName
		op     = "platform.command.provider-accounts.create"
	)
	authorizer, err := serviceidentity.NewTrustedCluster(transportprofile.TrustedCluster,
		"spiffe://kodex.local/ns/kodex-system/sa/control-plane", []serviceidentity.Binding{{
			CallerSPIFFEID: caller, FullMethod: method, OperationID: op, Permission: op, ActorMode: serviceidentity.UserActor,
		}})
	if err != nil {
		t.Fatal(err)
	}
	owner := &transcriptionAuthorityOwner{actor: "11111111-1111-4111-8111-111111111111", tenant: "22222222-2222-4222-8222-222222222222"}
	resolver, err := rpcprincipal.New(owner, owner)
	if err != nil {
		t.Fatal(err)
	}
	repository := &providerAccountCreateRecorder{}
	service, err := platformservice.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	server := &Server{service: service}
	ctx := metadata.NewIncomingContext(t.Context(), metadata.Pairs(
		serviceidentity.ProfileMetadataKey, transportprofile.TrustedCluster, serviceidentity.CallerMetadataKey, caller,
		"authorization", "Bearer synthetic-session",
	))
	handler := authorization.ServiceIdentityUnary(authorizer, resolver)
	digests := make(map[string]bool)
	for _, pin := range []string{"", strings.Repeat("a", 64), strings.Repeat("b", 64)} {
		request := &cp.CreateProviderAccountRequest{
			Mutation: &cp.MutationContext{IdempotencyKey: "registration-fingerprint"}, DefinitionKey: "opencode-fixture",
			Name: "Fixture", ExpectedRegistrationSha256: pin,
		}
		result, err := handler(ctx, request, &grpcgo.UnaryServerInfo{FullMethod: method}, func(verified context.Context, input any) (any, error) {
			return server.CreateProviderAccount(verified, input.(*cp.CreateProviderAccountRequest))
		})
		response, ok := result.(*cp.CreateProviderAccountResponse)
		if err != nil || !ok || response.GetAccount().GetRef() != "pacc_fixture" {
			t.Fatalf("authenticated provider account creation failed: %v", err)
		}
		commandInput, ok := repository.request.Payload.(command.ProviderAccountInput)
		intent := repository.request.Mutation.IntentDigest
		if !ok || commandInput.ExpectedRegistrationSHA256 != pin || repository.request.Kind != command.CreateProviderAccount ||
			repository.request.Principal.ActorID != owner.actor || intent == "" || digests[intent] {
			t.Fatal("provider account command lost the authenticated actor, registration pin or intent digest")
		}
		digests[intent] = true
	}
}
