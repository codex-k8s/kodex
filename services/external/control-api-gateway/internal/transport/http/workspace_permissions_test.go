package httptransport

import (
	"reflect"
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

// TestWorkspacePublicPolicyReadback checks optional false values and both absent and configured
// package settings through the same public protobuf projection as the published environment read.
// TestWorkspacePublicPolicyReadback проверяет явные запреты, отсутствие и настройку реестров
// через штатное публичное представление опубликованной политики окружения.
func TestWorkspacePublicPolicyReadback(t *testing.T) {
	managed := true
	python := "https://packages.example.org/simple/"
	hosts := []string{"files.example.org"}
	for _, packages := range []*generated.RuntimeWorkspacePackages{nil, {Mode: "NONE"}, {Mode: "PUBLIC"}, {Mode: "MIRRORS", PythonIndexUrl: &python, ArtifactDomains: &hosts}} {
		policy := generated.RuntimeEnvironmentPolicyInput{ManagedWorkspace: &managed, Resources: generated.RuntimeResourcePolicyInput{WorkspacePermissions: &generated.RuntimeWorkspacePermissions{}, WorkspacePackages: packages}, NetworkDestinations: []generated.RuntimeNetworkDestination{"DNS", "RUNTIME_CALLBACK", "PROVIDER_PROXY"}, KubernetesAccess: generated.RuntimeKubernetesAccessKindNONE, WebAccess: generated.RuntimeWebAccess{Mode: generated.RuntimeWebAccessModeNONE}}
		input, ok := runtimeEnvironmentPolicyInput(policy)
		if !ok {
			t.Fatal("valid policy rejected")
		}
		view, ok := environmentDraftPolicyView(input)
		if !ok || !reflect.DeepEqual(view.Resources.WorkspacePackages, packages) {
			t.Fatal("draft lost package settings")
		}
		fields, err := messageMap(input.Resources)
		if err != nil {
			t.Fatal(err)
		}
		permissions, ok := fields["workspacePermissions"].(map[string]any)
		if !ok || len(permissions) != 6 || permissions["publishFolders"] != false || permissions["read"] != false {
			t.Fatal("public readback lost denials")
		}
		published, ok := fields["workspacePackages"].(map[string]any)
		if ok != (packages != nil) || ok && published["mode"] != string(packages.Mode) {
			t.Fatal("published package mode mismatch")
		}
		if packages != nil && packages.Mode == "MIRRORS" && (published["pythonIndexUrl"] != python || !reflect.DeepEqual(published["artifactDomains"], []any{hosts[0]})) {
			t.Fatal("published package mirror mismatch")
		}
	}
}
