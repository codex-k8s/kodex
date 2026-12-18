package grpc

import (
	"testing"

	controlplanev1 "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
)

// TestWorkspacePermissionsProto rejects conflicting override bits and incomplete operation sets.
// TestWorkspacePermissionsProto отклоняет несовпадающие значения и неполные наборы разрешений.
func TestWorkspacePermissionsProto(t *testing.T) {
	base := runtimecontract.DefaultRuntimeEnvironmentPolicy()
	base.ManagedWorkspace = true
	p := runtimecontract.RuntimeWorkspacePermissions{Read: true, Remove: true}
	base.Resources.WorkspacePermissions = &p
	read := castRuntimeEnvironmentPolicy(base)
	input := &controlplanev1.RuntimeEnvironmentPolicyInput{ManagedWorkspace: true, Resources: read.Resources, WebAccess: read.Network.WebAccess, KubernetesAccess: read.KubernetesAccess.Kind}
	input.NetworkDestinations = []controlplanev1.RuntimeNetworkDestination{
		controlplanev1.RuntimeNetworkDestination_RUNTIME_NETWORK_DESTINATION_DNS,
		controlplanev1.RuntimeNetworkDestination_RUNTIME_NETWORK_DESTINATION_PROVIDER_PROXY,
		controlplanev1.RuntimeNetworkDestination_RUNTIME_NETWORK_DESTINATION_RUNTIME_CALLBACK,
	}
	out, err := domainRuntimeEnvironmentPolicy(input)
	if err != nil || out.Resources.WorkspacePermissions == nil || *out.Resources.WorkspacePermissions != p {
		t.Fatalf("rights lost: %v", err)
	}
	input.ResourceOverrides = &controlplanev1.RuntimeResourcePolicyInput{}
	if _, err := domainRuntimeEnvironmentPolicy(input); err == nil {
		t.Fatal("conflicting rights accepted")
	}
	input.ResourceOverrides = nil
	input.Resources.WorkspacePermissions.Remove = nil
	if _, err := domainRuntimeEnvironmentPolicy(input); err == nil {
		t.Fatal("incomplete rights accepted")
	}
}
