package build

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/libs/go/sshcompose"
)

// ApplicationBuild holds only the verified identifiers needed for the owner completion.
// ApplicationBuild хранит только проверенные идентификаторы для завершения у владельца.
type ApplicationBuild struct {
	Manifest, Provenance string
	Unknown              bool
}

// applicationContext writes only complete verified Git blobs to a fresh directory, without links.
// applicationContext записывает только проверенные объекты Git в новый каталог без ссылок.
func applicationContext(root string, w *cp.ApplicationReleaseWork, source []byte) error {
	r := w.GetReceipt()
	if r.GetState() != "BUILDING" || !plainSHA256(r.GetInputSha256()) || r.GetPlatform() != sshcompose.ApplicationPlatform ||
		r.GetReleaseRef() != w.GetAttempt().GetReleaseRef() || r.GetInputSha256() != w.GetAttempt().GetInputSha256() || r.GetSourceSha256() != sshcompose.Digest(source) || !plainSHA256(w.GetPolicySha256()) || w.GetPolicyRevision() < 1 {
		return sshcompose.ErrorInvalid
	}
	bundle, _, err := sshcompose.OpenApplicationSource(source, r.GetRepository(), r.GetMergedSha())
	if err != nil || bundle.TreeSHA != r.GetTreeSha() {
		return sshcompose.ErrorInvalid
	}
	recipe, err := sshcompose.ApplicationRecipe(w.GetBuilderImage())
	if err != nil || sshcompose.Digest(recipe) != r.GetRecipeSha256() {
		return sshcompose.ErrorInvalid
	}
	if err = os.Mkdir(filepath.Join(root, "recipe"), 0700); err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(root, "recipe", "Dockerfile"), recipe, 0600); err != nil {
		return err
	}
	for _, f := range bundle.Files {
		raw, err := base64.StdEncoding.Strict().DecodeString(f.Content)
		if err != nil || !sshcompose.ValidPath(f.Path) {
			return sshcompose.ErrorInvalid
		}
		path := filepath.Join(root, "source", f.Path)
		if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			return err
		}
		mode := os.FileMode(0600)
		if f.Mode == "100755" {
			mode = 0700
		}
		err = os.WriteFile(path, raw, mode)
		clear(raw)
		if err != nil {
			return err
		}
	}
	return nil
}

// BuildApplication uses the same pinned buildctl mTLS transport with a distinct closed scratch recipe.
// Failure after solve starts is uncertain because registry export may already have succeeded.
// BuildApplication использует штатный buildctl с mTLS и отдельный закрытый рецепт scratch.
// Сбой после запуска неопределён, поскольку экспорт в реестр мог успеть завершиться.
func (e *Executor) BuildApplication(ctx context.Context, w *cp.ApplicationReleaseWork, source []byte) (ApplicationBuild, error) {
	host, path, ok := strings.Cut(e.config.StagingRepository, "/")
	r := w.GetReceipt()
	if !ok || path != "staging/role-images" || w.GetStagingReference() != host+"/staging/applications:application-"+r.GetInputSha256() {
		return ApplicationBuild{}, sshcompose.ErrorInvalid
	}
	root, err := os.MkdirTemp(e.config.WorkspaceRoot, "application-")
	if err != nil {
		return ApplicationBuild{}, err
	}
	defer os.RemoveAll(root)
	if err = applicationContext(root, w, source); err != nil {
		return ApplicationBuild{}, err
	}
	if ctx.Err() != nil {
		return ApplicationBuild{}, ctx.Err()
	}
	metadata := filepath.Join(root, "metadata.json")
	command := e.buildctlCommand(ctx, "build", "--frontend", "dockerfile.v0", "--local", "context="+filepath.Join(root, "source"), "--local", "dockerfile="+filepath.Join(root, "recipe"),
		"--opt", "filename=Dockerfile", "--opt", "platform="+sshcompose.ApplicationPlatform,
		"--opt", "label:kodex.dev/application-input="+r.GetInputSha256(), "--opt", "label:kodex.dev/application-source="+r.GetSourceSha256(),
		"--opt", "label:kodex.dev/application-recipe="+r.GetRecipeSha256(), "--opt", "label:kodex.dev/policy-sha256="+w.GetPolicySha256(),
		"--opt", "attest:provenance="+provenanceAttestation, "--progress=rawjson", "--output", "type=image,name="+w.GetStagingReference()+",push=true,oci-mediatypes=true,compression=gzip,force-compression=true", "--metadata-file", metadata)
	command.Env = []string{"DOCKER_CONFIG=" + filepath.Dir(e.config.BuildKitPullDockerConfig), "HOME=" + root, "PATH=/usr/bin:/bin"}
	command.Stderr, command.Stdout = io.Discard, io.Discard
	command.WaitDelay = 2 * time.Second
	if err = command.Start(); err != nil {
		return ApplicationBuild{}, errors.New("application build was not started")
	}
	unknown := ApplicationBuild{Unknown: true}
	if command.Wait() != nil || ctx.Err() != nil {
		return unknown, errors.New("application export outcome unknown")
	}
	raw, err := os.ReadFile(metadata)
	var doc struct {
		Digest string `json:"containerimage.digest"`
	}
	if err != nil || len(raw) > 1<<20 || json.Unmarshal(raw, &doc) != nil || !digestPattern.MatchString(doc.Digest) {
		return unknown, errors.New("application metadata invalid")
	}
	binding := strings.Join([]string{r.GetInputSha256(), r.GetSourceSha256(), r.GetRecipeSha256(), doc.Digest, expectedBuilderID, expectedBuildType}, "\n")
	return ApplicationBuild{Manifest: doc.Digest, Provenance: sshcompose.Digest([]byte(binding))}, nil
}
