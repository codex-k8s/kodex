package runtimecontract

import "testing"

// TestWorkspacePermissionsDigest distinguishes all 64 choices and the historical absent profile.
// TestWorkspacePermissionsDigest различает все 64 комбинации и прежний профиль без объекта.
func TestWorkspacePermissionsDigest(t *testing.T) {
	base := DefaultRuntimeEnvironmentPolicy()
	base.Resources.WorkspacePermissions = &RuntimeWorkspacePermissions{}
	if _, err := NormalizeRuntimeEnvironmentPolicy(base); err == nil {
		t.Fatal("unmanaged permissions accepted")
	}
	base.ManagedWorkspace = true
	seen := map[string]bool{}
	for mask := -1; mask < 64; mask++ {
		base.Resources.WorkspacePermissions = nil
		if mask >= 0 {
			base.Resources.WorkspacePermissions = &RuntimeWorkspacePermissions{Read: mask&1 != 0, Create: mask&2 != 0, Update: mask&4 != 0, Remove: mask&8 != 0, PublishFiles: mask&16 != 0, PublishFolders: mask&32 != 0}
		}
		normalized, err := NormalizeRuntimeEnvironmentPolicy(base)
		if err != nil || seen[normalized.ResourcesDigest] || mask >= 0 && normalized.Resources.WorkspacePermissions == base.Resources.WorkspacePermissions {
			t.Fatalf("digest or alias for %d: %v", mask, err)
		}
		seen[normalized.ResourcesDigest] = true
		for _, file := range []RunnerArtifact{{FileName: "file.txt"}, {FileName: "file.txt", FolderPath: "dir"}, {FileName: "result.md"}, {FileName: "workspace-write-result.json"}} {
			want := file.FileName != "file.txt" || file.FolderPath == "" && mask&16 != 0 || file.FolderPath != "" && mask&32 != 0
			if (normalized.Resources.ValidateWorkspaceResults([]RunnerArtifact{file}) == nil) != want {
				t.Fatalf("unexpected publication for %d", mask)
			}
		}
	}
}
