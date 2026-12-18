package platform

import (
	"reflect"
	"testing"
)

// TestAssistantWorkspacePermissions preserves all six permissions across editing and rejects
// extra, absent and non-boolean fields before preparing an environment.
// TestAssistantWorkspacePermissions сохраняет все шесть прав при изменении и отклоняет
// лишние, отсутствующие и нелогические поля до подготовки окружения.
func TestAssistantWorkspacePermissions(t *testing.T) {
	input := assistantTestEnvironmentPolicy()
	input["managedWorkspace"] = true
	rights := map[string]any{"read": true, "create": true, "update": false, "remove": false, "publishFiles": false, "publishFolders": true}
	input["resources"].(map[string]any)["workspacePermissions"] = rights
	request := map[string]any{"policy": input}
	policy, ok := assistantEnvironmentPolicy(request)
	if !ok || !reflect.DeepEqual(assistantEnvironmentPolicyInput(policy)["resources"].(map[string]any)["workspacePermissions"], rights) {
		t.Fatal("operation rights lost")
	}
	rights["extra"] = true
	if _, ok := assistantEnvironmentPolicy(request); ok {
		t.Fatal("unknown operation accepted")
	}
	delete(rights, "extra")
	delete(rights, "remove")
	if _, ok := assistantEnvironmentPolicy(request); ok {
		t.Fatal("missing denial accepted")
	}
	rights["remove"] = "false"
	if _, ok := assistantEnvironmentPolicy(request); ok {
		t.Fatal("untyped denial accepted")
	}
}
