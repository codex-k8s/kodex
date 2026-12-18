package runtimecontract

import "testing"

// TestWorkspacePackageConfiguration rejects accidental network expansion and checks deterministic
// digest ordering, independent copy semantics and distinct defaults for the two ecosystems.
// TestWorkspacePackageConfiguration исключает случайное расширение сети, сверяет порядок
// дайджеста, независимость копии и разные адреса по умолчанию для двух экосистем.
func TestWorkspacePackageConfiguration(t *testing.T) {
	for _, p := range []RuntimeWorkspacePackages{
		{}, {Mode: WorkspacePackagesNone, PythonIndexURL: "https://pypi.org/simple/"}, {Mode: WorkspacePackagesMirrors},
		{Mode: WorkspacePackagesPublic, NodeRegistryURL: "http://registry.npmjs.org/"},
		{Mode: WorkspacePackagesMirrors, PythonIndexURL: "https://pypi.org/simple/?t=a"},
		{Mode: WorkspacePackagesMirrors, PythonIndexURL: "https://user@pypi.org/simple/"},
		{Mode: WorkspacePackagesMirrors, PythonIndexURL: "https://127.0.0.1/simple/"},
		{Mode: WorkspacePackagesMirrors, PythonIndexURL: "https://svc.cluster.local/simple/"},
		{Mode: WorkspacePackagesPublic, ArtifactDomains: []string{"*.example.org"}},
		{Mode: WorkspacePackagesPublic, ArtifactDomains: []string{"cdn.example.org", "cdn.example.org"}},
	} {
		if p.Valid() {
			t.Fatal("unsafe package settings accepted")
		}
	}
	settings := &RuntimeWorkspacePackages{Mode: WorkspacePackagesPublic}
	if settings.Index(PackagePython) != "https://pypi.org/simple/" || settings.Index(PackageNode) != "https://registry.npmjs.org/" || settings.Index("unknown") != "" {
		t.Fatal("invalid default package index")
	}
	base := DefaultRuntimeEnvironmentPolicy()
	settings.Mode = WorkspacePackagesMirrors
	settings.PythonIndexURL = "https://repo.example.org/python/"
	settings.ArtifactDomains = []string{"z.example.org", "a.example.org"}
	if settings.Index(PackageNode) != "" {
		t.Fatal("implicit mirror granted")
	}
	base.Resources.WorkspacePackages = settings
	if _, err := NormalizeRuntimeEnvironmentPolicy(base); err == nil {
		t.Fatal("unmanaged installer enabled")
	}
	base.ManagedWorkspace = true
	first, err := NormalizeRuntimeEnvironmentPolicy(base)
	if err != nil {
		t.Fatal(err)
	}
	settings.ArtifactDomains[0], settings.ArtifactDomains[1] = settings.ArtifactDomains[1], settings.ArtifactDomains[0]
	second, err := NormalizeRuntimeEnvironmentPolicy(base)
	if err != nil || first.ResourcesDigest != second.ResourcesDigest {
		t.Fatal("unordered package domains")
	}
	settings.ArtifactDomains[0] = "changed.example.org"
	third, err := NormalizeRuntimeEnvironmentPolicy(base)
	if err != nil || third.ResourcesDigest == first.ResourcesDigest || first.Resources.WorkspacePackages.ArtifactDomains[0] != "a.example.org" {
		t.Fatal("mutable package settings")
	}
}
