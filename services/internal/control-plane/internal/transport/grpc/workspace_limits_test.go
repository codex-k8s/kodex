package grpc

import (
	"reflect"
	"testing"

	controlplanev1 "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
)

// TestWorkspaceLimitsProtoPolicyRoundTripAndBounds checks normalized workspace byte/file quotas
// and resource digest survive typed policy roundtrip and a caller cannot exceed the platform
// writable-byte maximum.
// TestWorkspaceLimitsProtoPolicyRoundTripAndBounds проверяет сохранение нормализованных workspace
// byte/file quotas и resource digest в typed policy roundtrip и запрет превышения platform
// writable-byte maximum.
func TestWorkspaceLimitsProtoPolicyRoundTripAndBounds(t *testing.T) {
	base := runtimecontract.DefaultRuntimeEnvironmentPolicy()
	base.ManagedWorkspace = true
	base.Resources.WorkspaceCommands = &runtimecontract.RuntimeWorkspaceCommands{Mode: runtimecontract.WorkspaceCommandsDenylist, DeniedCommands: []string{"wget", "curl"}}
	base.Resources.WorkspaceLimits = &runtimecontract.RuntimeWorkspaceLimits{MaxBytes: 4096, MaxFiles: 10}
	policy, err := runtimecontract.NormalizeRuntimeEnvironmentPolicy(base)
	if err != nil {
		t.Fatal(err)
	}
	read := castRuntimeEnvironmentPolicy(policy)
	input := &controlplanev1.RuntimeEnvironmentPolicyInput{ManagedWorkspace: read.ManagedWorkspace, Resources: read.Resources, WebAccess: read.Network.WebAccess,
		KubernetesAccess: read.KubernetesAccess.Kind, NetworkDestinations: []controlplanev1.RuntimeNetworkDestination{
			controlplanev1.RuntimeNetworkDestination_RUNTIME_NETWORK_DESTINATION_DNS,
			controlplanev1.RuntimeNetworkDestination_RUNTIME_NETWORK_DESTINATION_PROVIDER_PROXY,
			controlplanev1.RuntimeNetworkDestination_RUNTIME_NETWORK_DESTINATION_RUNTIME_CALLBACK,
		}}
	actual, err := domainRuntimeEnvironmentPolicy(input)
	if err != nil || !actual.ManagedWorkspace || !reflect.DeepEqual(actual.Resources, policy.Resources) || actual.ResourcesDigest != policy.ResourcesDigest {
		t.Fatal("typed policy transport lost signed quota")
	}
	input.ResourceOverrides = &controlplanev1.RuntimeResourcePolicyInput{WorkspaceCommands: &controlplanev1.RuntimeWorkspaceCommands{Mode: runtimecontract.WorkspaceCommandsYOLO}}
	if _, err := domainRuntimeEnvironmentPolicy(input); err == nil {
		t.Fatal("conflicting policy silently expanded command access")
	}
	input.ResourceOverrides = nil
	read.Resources.WorkspaceLimits.MaxBytes = runtimecontract.RuntimeWorkspaceWritableBytes + 1
	if _, err := domainRuntimeEnvironmentPolicy(input); err == nil {
		t.Fatal("Proto caller exceeded platform maximum")
	}
}
