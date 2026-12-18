package httptransport

import (
	"testing"

	generated "github.com/codex-k8s/kodex/services/external/control-api-gateway/internal/transport/http/generated"
)

// TestWorkspacePermissionsHTTP verifies false bits survive resource override and draft round trips.
// TestWorkspacePermissionsHTTP проверяет сохранение запретов при записи ресурсов и чтении черновика.
func TestWorkspacePermissionsHTTP(t *testing.T) {
	managed := false
	p := generated.RuntimeWorkspacePermissions{Create: true, PublishFolders: true}
	policy := generated.RuntimeEnvironmentPolicyInput{ManagedWorkspace: &managed, Resources: generated.RuntimeResourcePolicyInput{WorkspacePermissions: &p}, NetworkDestinations: []generated.RuntimeNetworkDestination{"DNS", "RUNTIME_CALLBACK", "PROVIDER_PROXY"}, KubernetesAccess: generated.RuntimeKubernetesAccessKindNONE, WebAccess: generated.RuntimeWebAccess{Mode: generated.RuntimeWebAccessModeNONE}}
	if _, ok := runtimeEnvironmentPolicyInput(policy); ok {
		t.Fatal("unmanaged operation rights accepted")
	}
	managed = true
	input, ok := runtimeEnvironmentPolicyInput(policy)
	if !ok || input.GetResourceOverrides().GetWorkspacePermissions() == nil {
		t.Fatal("lost overrides")
	}
	actual, ok := environmentDraftPolicyView(input)
	if !ok || actual.Resources.WorkspacePermissions == nil || *actual.Resources.WorkspacePermissions != p {
		t.Fatal("draft lost operation rights")
	}
	input.ResourceOverrides.WorkspacePermissions = nil
	if _, ok := environmentDraftPolicyView(input); ok {
		t.Fatal("conflicting policy accepted")
	}
	input.ResourceOverrides = nil
	input.Resources.WorkspacePermissions.Read = nil
	if _, ok := environmentDraftPolicyView(input); ok {
		t.Fatal("missing denial accepted")
	}
}
