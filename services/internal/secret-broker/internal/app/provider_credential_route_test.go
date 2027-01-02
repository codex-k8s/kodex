package app

import (
	"context"
	"errors"
	"testing"

	controlplanev1 "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/libs/go/internalrpcauth/authorityclient"
	internalrpcauthorityv1 "github.com/codex-k8s/kodex/libs/go/internalrpcauth/gen/internalrpcauthority/v1"
	secretbrokerv1 "github.com/codex-k8s/kodex/libs/go/secretbrokerapi/gen/secretbroker/v1"
	sttv1 "github.com/codex-k8s/kodex/libs/go/sttapi/gen/stt/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// TestRouteProtectedUnaryProtectsExactServices records interceptor/handler calls for enumerated protected
// methods and direct native readiness, verifying routing without executing an authorization verifier.
// TestRouteProtectedUnaryProtectsExactServices записывает interceptor/handler calls для перечисленных
// protected methods и прямой native readiness, проверяя routing без исполнения authorization verifier.
func TestRouteProtectedUnaryProtectsExactServices(t *testing.T) {
	protectedCalls := 0
	handlerCalls := 0
	interceptor := routeProtectedUnary(func(
		_ context.Context,
		_ any,
		_ *grpc.UnaryServerInfo,
		_ grpc.UnaryHandler,
	) (any, error) {
		protectedCalls++
		return "protected", nil
	})
	handler := func(context.Context, any) (any, error) {
		handlerCalls++
		return "handler", nil
	}
	protectedMethods := []string{
		secretbrokerv1.SecretBrokerService_SaveSecretDraft_FullMethodName,
		secretbrokerv1.SecretBrokerService_ValidateSecretDraft_FullMethodName,
		secretbrokerv1.SecretBrokerService_PublishSecretDraft_FullMethodName,
		secretbrokerv1.SecretBrokerService_DiscardSecretDraft_FullMethodName,
		secretbrokerv1.SecretBrokerService_CheckSecretDraftReadiness_FullMethodName,
		controlplanev1.ProviderCredentialMaterializerService_CheckProviderCredentialMaterializerReadiness_FullMethodName,
		controlplanev1.ProviderCredentialMaterializerService_StartDeviceAuthorization_FullMethodName,
		controlplanev1.ProviderCredentialMaterializerService_ObserveDeviceAuthorization_FullMethodName,
		controlplanev1.ProviderCredentialMaterializerService_ObserveProviderModelCatalog_FullMethodName,
		controlplanev1.ProviderCredentialMaterializerService_MaterializeAPIKey_FullMethodName,
		controlplanev1.ProviderCredentialMaterializerService_DiscardProviderCredentialMaterialization_FullMethodName,
		controlplanev1.ProviderCredentialMaterializerService_CleanupProviderCredential_FullMethodName,
		controlplanev1.ProviderCredentialMaterializerService_RenewManagedProviderCredential_FullMethodName,
		controlplanev1.ProviderCredentialMaterializerService_ObserveManagedProviderCredentialRenewal_FullMethodName,
		secretbrokerv1.RuntimeCredentialProjectionService_MaterializeRuntimeCredentials_FullMethodName,
		secretbrokerv1.RuntimeCredentialProjectionService_CheckRuntimeCredentialProjectionReadiness_FullMethodName,
		sttv1.TranscriptionCredentialProjectionService_ProjectTranscriptionCredential_FullMethodName,
	}
	// Check every generated managed RPC, including methods added after the initial rollout.
	// Проверяем все сгенерированные управляемые RPC, включая добавленные после первой поставки.
	for _, service := range []*grpc.ServiceDesc{
		&secretbrokerv1.ManagedSSHService_ServiceDesc,
		&secretbrokerv1.ManagedKubernetesService_ServiceDesc,
	} {
		for _, rpc := range service.Methods {
			protectedMethods = append(protectedMethods, "/"+service.ServiceName+"/"+rpc.MethodName)
		}
	}
	for _, method := range protectedMethods {
		result, err := interceptor(context.Background(), nil, &grpc.UnaryServerInfo{FullMethod: method}, handler)
		if err != nil || result != "protected" {
			t.Errorf("protected method %q bypassed authorization verifier", method)
		}
	}
	ctx, err := brokerClientHandshake(t, "control-api-gateway")
	if err != nil {
		t.Fatal(err)
	}
	result, err := interceptor(ctx, nil, &grpc.UnaryServerInfo{
		FullMethod: secretbrokerv1.SecretBrokerService_CheckReadiness_FullMethodName,
	}, handler)
	if err != nil || result != "handler" || protectedCalls != len(protectedMethods) || handlerCalls != 1 {
		t.Fatal("route protection expanded beyond the exact services")
	}
}

// verifierReadinessClient is a programmable readiness-only RPC stub; its authorization method deliberately
// refuses unexpected use.
// verifierReadinessClient — programmable readiness-only RPC подмена; authorization method намеренно
// отклоняет неожиданный вызов.
type verifierReadinessClient struct {
	ready bool
	err   error
}

// VerifyAuthorizationContext returns an unexpected-call error rather than minting or approving any
// authorization context.
// VerifyAuthorizationContext возвращает unexpected-call error вместо создания и одобрения authorization
// context.
func (client verifierReadinessClient) VerifyAuthorizationContext(
	context.Context,
	*internalrpcauthorityv1.VerifyAuthorizationContextRequest,
	...grpc.CallOption,
) (*internalrpcauthorityv1.VerifyAuthorizationContextResponse, error) {
	return nil, errors.New("unexpected authorization verification")
}

// CheckReadiness returns configured Ready/error without contacting a local authority process.
// CheckReadiness возвращает настроенные Ready/error без обращения к local authority process.
func (client verifierReadinessClient) CheckReadiness(
	context.Context,
	*internalrpcauthorityv1.AuthorizationVerifierServiceCheckReadinessRequest,
	...grpc.CallOption,
) (*internalrpcauthorityv1.AuthorizationVerifierServiceCheckReadinessResponse, error) {
	return &internalrpcauthorityv1.AuthorizationVerifierServiceCheckReadinessResponse{Ready: client.ready}, client.err
}

// TestProviderVerifierReadinessFailsClosed accepts a true ready reply and rejects false readiness or a
// transport error even when Ready is true.
// TestProviderVerifierReadinessFailsClosed принимает true ready reply и отклоняет false readiness либо
// transport error даже при Ready=true.
func TestProviderVerifierReadinessFailsClosed(t *testing.T) {
	t.Parallel()
	if err := (providerVerifierReadiness{client: verifierReadinessClient{ready: true}}).Check(context.Background()); err != nil {
		t.Fatalf("ready verifier was rejected: %v", err)
	}
	for _, client := range []verifierReadinessClient{
		{},
		{ready: true, err: errors.New("readiness failed")},
	} {
		if err := (providerVerifierReadiness{client: client}).Check(context.Background()); err == nil {
			t.Fatal("unready verifier was accepted")
		}
	}
}

// TestManagedSSHVerifierRequiresPeer checks that the real interceptor rejects an absent
// transport identity before any managed SSH handler can access the underlying service.
// TestManagedSSHVerifierRequiresPeer проверяет отказ штатного перехватчика без данных
// об удостоверенном клиенте до обращения любого обработчика SSH к службе.
func TestManagedSSHVerifierRequiresPeer(t *testing.T) {
	t.Parallel()
	interceptor := routeProtectedUnary(authorityclient.VerifierUnaryServerInterceptor(verifierReadinessClient{}))
	service := &secretbrokerv1.ManagedSSHService_ServiceDesc
	for _, method := range service.Methods {
		info := &grpc.UnaryServerInfo{FullMethod: "/" + service.ServiceName + "/" + method.MethodName}
		_, err := interceptor(context.Background(), nil, info, func(context.Context, any) (any, error) {
			t.Fatalf("unverified request reached %s", info.FullMethod)
			return nil, nil
		})
		if status.Code(err) != codes.Unauthenticated {
			t.Errorf("expected unauthenticated for %s, got %v", info.FullMethod, err)
		}
	}
}
