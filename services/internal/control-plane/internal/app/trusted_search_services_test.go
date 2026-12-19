package app

import (
	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/libs/go/controlplaneclient"
	"github.com/codex-k8s/kodex/libs/go/internalrpcauth/serviceidentity"
	"github.com/codex-k8s/kodex/libs/go/internalrpcauth/transportprofile"
	"google.golang.org/grpc/metadata"
	"testing"
)

// TestSearchServiceAuthority checks both startup bindings and excludes other authenticated workloads.
// TestSearchServiceAuthority проверяет обе привязки при запуске и исключает другие проверенные службы.
func TestSearchServiceAuthority(t *testing.T) {
	authorizer, err := trustedClusterAuthorizer(transportprofile.TrustedCluster)
	if err != nil {
		t.Fatal(err)
	}
	for method, permission := range map[string]string{
		cp.PlatformQueryService_ListSearchServices_FullMethodName: controlplaneclient.ListSearchServicesOperation,
		cp.PlatformCommandService_SetSearchService_FullMethodName: controlplaneclient.SetSearchServiceOperation,
	} {
		for _, caller := range []string{"control-api-gateway", "integration-gateway", "runtime-controller"} {
			ctx := metadata.NewIncomingContext(t.Context(), metadata.Pairs(serviceidentity.ProfileMetadataKey, transportprofile.TrustedCluster, serviceidentity.CallerMetadataKey, "spiffe://kodex.local/ns/kodex-system/sa/"+caller))
			a, err := authorizer.Admit(ctx, method)
			if caller != "control-api-gateway" {
				if err == nil {
					t.Fatal("foreign caller admitted")
				}
				continue
			}
			if err != nil || a.Permission != permission || a.ActorMode != serviceidentity.UserActor || a.ProjectRequired {
				t.Fatal("unexpected search authority", err)
			}
		}
	}
}
