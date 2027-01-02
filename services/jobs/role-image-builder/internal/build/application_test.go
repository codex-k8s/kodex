package build

import (
	"context"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	sc "github.com/codex-k8s/kodex/libs/go/sshcompose"
)

// applicationFixture binds an offline module to a single owner-selected staging tag.
// applicationFixture закрепляет автономный модуль за одной меткой, назначенной владельцем.
func applicationFixture(t *testing.T) (*cp.ApplicationReleaseWork, []byte) {
	t.Helper()
	var files []sc.File
	for name, payload := range map[string]string{
		"go.mod": "module example.local/server\n", "main.go": "package main\nfunc main(){}\n",
		"kodex-deploy.json": `{"containerPort":8080,"healthPath":"/health"}`,
	} {
		raw := []byte(payload)
		files = append(files, sc.File{Path: name, Mode: "100644", BlobSHA: sc.GitObjectID("blob", raw), Content: base64.StdEncoding.EncodeToString(raw)})
	}
	b := sc.Bundle{Version: sc.ApplicationProtocol, Repository: "example/server", MergedSHA: strings.Repeat("b", 40), TreeSHA: sc.TreeID(files), Files: sc.SortedFiles(files)}
	source, _, err := b.ApplicationSource()
	if err != nil {
		t.Fatal(err)
	}
	builder := "registry.test/kodex/application-builder@sha256:" + strings.Repeat("9", 64)
	recipe, err := sc.ApplicationRecipe(builder)
	if err != nil {
		t.Fatal(err)
	}
	r := &cp.ApplicationReleaseReceipt{ReleaseRef: "inv_application", State: "BUILDING", InputSha256: strings.Repeat("8", 64), SourceSha256: sc.Digest(source), RecipeSha256: sc.Digest(recipe), Platform: sc.ApplicationPlatform, Repository: b.Repository, MergedSha: b.MergedSHA, TreeSha: b.TreeSHA}
	return &cp.ApplicationReleaseWork{Receipt: r, Attempt: &cp.ApplicationReleaseAttempt{ReleaseRef: r.ReleaseRef, InputSha256: r.InputSha256}, StagingReference: "push.test/staging/applications:application-" + r.InputSha256, BuilderImage: builder, PolicyRevision: 1, PolicySha256: strings.Repeat("1", 64)}, source
}

// TestApplicationBuildPinsAndUncertainExport distinguishes failures before and after exec and checks cleanup.
// TestApplicationBuildPinsAndUncertainExport разделяет отказы до и после запуска и проверяет очистку.
func TestApplicationBuildPinsAndUncertainExport(t *testing.T) {
	workspace := t.TempDir()
	binary := filepath.Join(t.TempDir(), "buildctl")
	e := &Executor{config: Config{WorkspaceRoot: workspace, Binary: binary, StagingRepository: "push.test/staging/role-images"}}
	checkEmpty := func() {
		t.Helper()
		entries, err := os.ReadDir(workspace)
		if err != nil || len(entries) != 0 {
			t.Fatal("application workspace retained")
		}
	}
	run := func(ctx context.Context, w *cp.ApplicationReleaseWork, source []byte, unknown bool) {
		t.Helper()
		got, err := e.BuildApplication(ctx, w, source)
		if err == nil || got.Unknown != unknown || got.Manifest != "" {
			t.Fatal("invalid application failure classification")
		}
		checkEmpty()
	}
	w, source := applicationFixture(t)
	run(t.Context(), w, source, false)
	if err := os.WriteFile(binary, []byte("#!/bin/sh\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	run(t.Context(), w, source, true)
	run(t.Context(), w, append(source, ' '), false)
	for _, tamper := range []func(*cp.ApplicationReleaseWork){
		func(work *cp.ApplicationReleaseWork) { work.StagingReference += "a" },
		func(work *cp.ApplicationReleaseWork) { work.Attempt.ReleaseRef += "a" },
		func(work *cp.ApplicationReleaseWork) { work.BuilderImage = "registry.test/builder:latest" },
		func(work *cp.ApplicationReleaseWork) { work.Receipt.TreeSha = strings.Repeat("7", 40) },
		func(work *cp.ApplicationReleaseWork) { work.Receipt.Platform = "linux/arm64" },
		func(work *cp.ApplicationReleaseWork) { work.Receipt.RecipeSha256 = strings.Repeat("a", 64) },
	} {
		other, _ := applicationFixture(t)
		tamper(other)
		run(t.Context(), other, source, false)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	run(ctx, w, source, false)
	digest := "sha256:" + strings.Repeat("3", 64)
	script := `#!/bin/sh
set -eu
test "$1" = "--addr" && test "$3" = "--tlscacert" && test "$9" = "--tlsservername" || exit 1
grep -q 'RUN --network=none ' "$HOME/recipe/Dockerfile"
test -e "$HOME/source/main.go" && test ! -e "$HOME/source/Dockerfile" || exit 1
case "$*" in *name=push.test/staging/applications:application-*,push=true,oci-mediatypes=true,compression=gzip,force-compression=true*) ;; *) exit 1;; esac
printf '%s' '{"containerimage.digest":"` + digest + `"}' > "$HOME/metadata.json"
`
	if err := os.WriteFile(binary, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	got, err := e.BuildApplication(t.Context(), w, source)
	if err != nil || got.Manifest != digest || !plainSHA256(got.Provenance) || got.Unknown {
		t.Fatal("verified application export rejected")
	}
	checkEmpty()
}
