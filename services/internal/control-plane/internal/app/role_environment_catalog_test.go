package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestRoleEnvironmentCatalogPublicOrigin checks the local policy tuple even without Git metadata.
// TestRoleEnvironmentCatalogPublicOrigin сверяет локальную пару политики даже без метаданных Git.
func TestRoleEnvironmentCatalogPublicOrigin(t *testing.T) {
	hash := strings.Repeat("a", 64)
	config := Config{RoleEnvironmentCatalogFile: filepath.Join(t.TempDir(), "catalog.json"),
		RoleImageInputRepository: "input.invalid/kodex/role-image-inputs", TrustedRoleBaseRepository: "mirror.invalid/kodex/agent-runner",
		TrustedRoleBaseDigest: "sha256:" + hash, RoleImageBuilderSHA256: hash, RoleImageFrontendSHA256: hash, RoleImageToolchainSHA256: hash}
	public := "ghcr.io/codex-k8s/kodex/agent-runner@" + config.TrustedRoleBaseDigest
	doc := roleEnvironmentCatalogDocument{SchemaVersion: 1, Context: roleEnvironmentContextDocument{
		SourceRef: "urn:kodex:release-source", SourceRevision: strings.Repeat("b", 40), SourceSHA256: hash,
		ContextRef: "oci://" + config.RoleImageInputRepository + "@sha256:" + hash, ContextSHA256: hash},
		Environments: []roleEnvironmentDocument{{
			Key: "standard", NameMessageKey: "role-environments.standard.name", DescriptionMessageKey: "role-environments.standard.description",
			Available: true, Recommended: true, BaseImageReference: config.TrustedRoleBaseRepository,
			BaseImageDigest: config.TrustedRoleBaseDigest, PublicBaseImage: public,
			Platforms: []roleEnvironmentPlatformDocument{{OS: "linux", Architecture: "amd64"}},
		}}}
	source, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config.RoleEnvironmentCatalogFile, source, 0600); err != nil {
		t.Fatal(err)
	}
	catalog, err := loadRoleEnvironmentCatalog(config)
	if err != nil || catalog.List()[0].DockerfileTemplate != "FROM "+public+"\n" {
		t.Fatalf("invalid public template: %v", err)
	}
	foreign := config
	foreign.TrustedRoleBaseRepository = "another.invalid/kodex/agent-runner"
	if _, err := loadRoleEnvironmentCatalog(foreign); err == nil {
		t.Fatal("repository mismatch accepted")
	}
	foreign = config
	foreign.TrustedRoleBaseDigest = "sha256:" + strings.Repeat("b", 64)
	if _, err := loadRoleEnvironmentCatalog(foreign); err == nil {
		t.Fatal("digest mismatch accepted")
	}
}
