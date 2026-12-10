package app

import (
	"testing"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/libs/go/controlplaneclient"
	"github.com/codex-k8s/kodex/libs/go/internalrpcauth/serviceidentity"
	"github.com/codex-k8s/kodex/libs/go/internalrpcauth/transportprofile"
	"google.golang.org/grpc/metadata"
)

// TestTrustedRuntimeWebReadAuthority uses the same embedded policy and builder as Control Plane
// startup to admit only the runtime-controller service identity for the exact method.
// TestTrustedRuntimeWebReadAuthority использует те же встроенную политику и конструктор, что
// запуск Control Plane, и разрешает точный метод только служебному субъекту runtime-controller.
func TestTrustedRuntimeWebReadAuthority(t *testing.T) {
	authorizer, err := trustedClusterAuthorizer(transportprofile.TrustedCluster)
	if err != nil {
		t.Fatal(err)
	}
	for _, caller := range []string{"runtime-controller", "agent-runner", "control-api-gateway", "secret-broker"} {
		t.Run(caller, func(t *testing.T) {
			ctx := metadata.NewIncomingContext(t.Context(), metadata.Pairs(
				serviceidentity.ProfileMetadataKey, transportprofile.TrustedCluster,
				serviceidentity.CallerMetadataKey, "spiffe://kodex.local/ns/kodex-system/sa/"+caller,
			))
			admission, err := authorizer.Admit(ctx, cp.RuntimeWorkService_AuthorizeRuntimeWebRead_FullMethodName)
			if caller != "runtime-controller" {
				if err == nil {
					t.Fatal("foreign caller admitted")
				}
				return
			}
			if err != nil || admission.ActorMode != serviceidentity.ServiceActor || admission.ProjectRequired ||
				admission.Permission != controlplaneclient.AuthorizeRuntimeWebReadOperation {
				t.Fatalf("bound service admission missing: %v", err)
			}
		})
	}
}
