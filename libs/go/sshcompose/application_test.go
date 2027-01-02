package sshcompose

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
)

// fixtureApplication produces exact repository bytes, including a complete ordered tree.
// fixtureApplication формирует точные байты репозитория и полное упорядоченное дерево.
func fixtureApplication(t *testing.T, metadata string) (Snapshot, Bundle) {
	t.Helper()
	target := fixtureTarget()
	target.RuntimeImage = ApplicationTarget
	snapshot := Snapshot{Version: ApplicationProtocol, Target: target, MergeInvocationRef: "merge_fixture",
		OriginRuntimeRevisionID: "revision_fixture", Source: &SourceBinding{}, RootRunRef: "root_fixture", MergedSHA: strings.Repeat("b", 40)}
	files := []File{}
	for name, content := range map[string]string{
		"kodex-deploy.json": metadata,
		"go.mod":            "module example.local/server\n",
		"main.go":           "package main\nfunc main(){}\n",
	} {
		raw := []byte(content)
		files = append(files, File{Path: name, Mode: "100644", BlobSHA: GitObjectID("blob", raw), Content: base64.StdEncoding.EncodeToString(raw)})
	}
	return snapshot, Bundle{Version: ApplicationProtocol, Repository: target.Repository, MergedSHA: snapshot.MergedSHA, TreeSHA: TreeID(files), Files: SortedFiles(files)}
}

// TestApplicationInputPinsSourceAndPolicy distinguishes immutable inputs and rejects stale protocol use.
// TestApplicationInputPinsSourceAndPolicy различает неизменяемые входы и отклоняет старый протокол.
func TestApplicationInputPinsSourceAndPolicy(t *testing.T) {
	snapshot, bundle := fixtureApplication(t, `{"containerPort":8080,"healthPath":"/health"}`)
	raw, service, err := bundle.ApplicationSource()
	if err != nil || service.ContainerPort != 8080 || service.HealthPath != "/health" {
		t.Fatal("application source rejected")
	}
	if _, _, err := bundle.Canonical(); err == nil {
		t.Fatal("application input crossed the v1 boundary")
	}
	builder := fixtureTarget().RuntimeImage
	policy := strings.Repeat("c", 64)
	first, err := NewApplicationInput(snapshot, raw, builder, policy, 1, "test/staging", "test/promoted", policy)
	if err != nil || first.SourceSHA256 != Digest(raw) || first.TreeSHA != bundle.TreeSHA {
		t.Fatal("source binding missing")
	}
	next, err := NewApplicationInput(snapshot, raw, builder, policy, 2, "test/staging", "test/promoted", policy)
	if err != nil || next.InputSHA256 == first.InputSHA256 || next.RecipeSHA256 != first.RecipeSHA256 {
		t.Fatal("policy revision did not fence an identical recipe")
	}
	if _, err := NewApplicationInput(snapshot, raw, "builder:latest", policy, 1, "test/staging", "test/promoted", policy); err == nil {
		t.Fatal("unpinned toolchain accepted")
	}
	for _, invalid := range [][]byte{append(bytes.Clone(raw), ' '), bytes.Replace(raw, []byte(bundle.TreeSHA), []byte(strings.Repeat("1", 40)), 1),
		bytes.Replace(raw, []byte(bundle.Files[0].BlobSHA), []byte(strings.Repeat("f", 40)), 1),
		bytes.Replace(raw, []byte(bundle.Repository), []byte("other/repo"), 1),
		bytes.Replace(raw, []byte(bundle.MergedSHA), []byte(strings.Repeat("a", 40)), 1)} {
		if _, _, err := OpenApplicationSource(invalid, bundle.Repository, bundle.MergedSHA); err == nil {
			t.Fatal("modified source accepted")
		}
	}
}

// TestApplicationManifestRejectsEmbeddedImages ensures the repository cannot override a release or process.
// TestApplicationManifestRejectsEmbeddedImages исключает назначение образа или команды из репозитория.
func TestApplicationManifestRejectsEmbeddedImages(t *testing.T) {
	for _, raw := range []string{
		`{"containerPort":8080,"healthPath":"/","image":"registry.example/app:latest"}`,
		`{"containerPort":8080,"healthPath":"/","command":["server"]}`,
		`{"containerPort":8080,"healthPath":"//other"}`,
		`{"containerPort":8080,"healthPath":"/","healthPath":"/other"}`,
	} {
		_, bundle := fixtureApplication(t, raw)
		if _, _, err := bundle.ApplicationSource(); err == nil {
			t.Fatal("invalid application manifest accepted")
		}
	}
	_, bundle := fixtureApplication(t, `{"containerPort":8080,"healthPath":"/"}`)
	bundle.Files[0].Path = ".dockerignore"
	bundle.TreeSHA = TreeID(bundle.Files)
	encoded, err := json.Marshal(bundle)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := OpenApplicationSource(encoded, bundle.Repository, bundle.MergedSHA); err == nil {
		t.Fatal("context exclusion accepted")
	}
}
