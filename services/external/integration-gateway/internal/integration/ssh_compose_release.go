package integration

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/url"
	"strings"

	"github.com/codex-k8s/kodex/libs/go/integrationpackage"
	"github.com/codex-k8s/kodex/libs/go/sshcompose"
)

// ReadSSHComposeRelease reads the entire exact merged Git tree under an owner-selected connection.
// ReadSSHComposeRelease читает полное exact merged Git tree через выбранную owner connection.
func (adapter *Adapter) ReadSSHComposeRelease(ctx context.Context, snapshot sshcompose.Snapshot, admission sshcompose.Admission) (sshcompose.Bundle, error) {
	if admission.ValidateTarget(snapshot.Target) != nil || snapshot.Source == nil || !sourceCommitPattern.MatchString(snapshot.MergedSHA) {
		return sshcompose.Bundle{}, sshcompose.ErrorInvalid
	}
	source := snapshot.Source
	revision := &CredentialRevision{Ref: source.CredentialRef, Revision: source.CredentialRevision,
		SecretRef: source.SecretRef, SecretUID: source.SecretUID, SecretResourceVersion: source.SecretResourceVersion, ContentSHA256: source.CredentialSHA256}
	if err := adapter.requireSSHComposeSource(ctx, source, revision, snapshot.Target.Repository); err != nil {
		return sshcompose.Bundle{}, err
	}
	credential, err := adapter.readCredential(ctx, revision)
	if err != nil {
		return sshcompose.Bundle{}, err
	}
	defer clear(credential)
	reader := configurationSourceReader{adapter: adapter, credential: credential, maximumContent: sshcompose.MaximumFileBytes}
	parts := strings.Split(snapshot.Target.Repository, "/")
	root := "/repos/" + url.PathEscape(parts[0]) + "/" + url.PathEscape(parts[1])
	var commit struct {
		SHA  string `json:"sha"`
		Tree struct {
			SHA string `json:"sha"`
		} `json:"tree"`
	}
	if reader.githubJSON(ctx, adapter.githubBaseURL, root+"/git/commits/"+snapshot.MergedSHA, nil, &commit) != nil ||
		commit.SHA != snapshot.MergedSHA || !sourceCommitPattern.MatchString(commit.Tree.SHA) || snapshot.TreeSHA != "" && snapshot.TreeSHA != commit.Tree.SHA {
		return sshcompose.Bundle{}, sshcompose.ErrorInvalid
	}
	var tree struct {
		SHA       string `json:"sha"`
		Truncated bool   `json:"truncated"`
		Entries   *[]struct {
			Path string `json:"path"`
			Mode string `json:"mode"`
			Type string `json:"type"`
			SHA  string `json:"sha"`
			Size int    `json:"size"`
		} `json:"tree"`
	}
	if reader.githubJSON(ctx, adapter.githubBaseURL, root+"/git/trees/"+commit.Tree.SHA, url.Values{"recursive": {"1"}}, &tree) != nil ||
		tree.SHA != commit.Tree.SHA || tree.Truncated || tree.Entries == nil || len(*tree.Entries) > sshcompose.MaximumFiles*2 {
		return sshcompose.Bundle{}, sshcompose.ErrorInvalid
	}
	bundle := sshcompose.Bundle{Version: snapshot.Target.Protocol(), Repository: snapshot.Target.Repository, MergedSHA: snapshot.MergedSHA, TreeSHA: commit.Tree.SHA}
	seen := map[string]bool{}
	total := 0
	for _, entry := range *tree.Entries {
		if !sshcompose.ValidPath(entry.Path) || seen[entry.Path] || !sourceCommitPattern.MatchString(entry.SHA) {
			return sshcompose.Bundle{}, sshcompose.ErrorInvalid
		}
		seen[entry.Path] = true
		if entry.Type == "tree" && entry.Mode == "040000" {
			continue
		}
		if entry.Type != "blob" || entry.Mode != "100644" && entry.Mode != "100755" || entry.Size < 0 || entry.Size > sshcompose.MaximumFileBytes || len(bundle.Files) >= sshcompose.MaximumFiles {
			return sshcompose.Bundle{}, sshcompose.ErrorInvalid
		}
		total += entry.Size
		if total > sshcompose.MaximumBundleBytes {
			return sshcompose.Bundle{}, sshcompose.ErrorInvalid
		}
		var blob struct {
			SHA      string `json:"sha"`
			Size     int    `json:"size"`
			Encoding string `json:"encoding"`
			Content  string `json:"content"`
		}
		if reader.githubJSON(ctx, adapter.githubBaseURL, root+"/git/blobs/"+entry.SHA, nil, &blob) != nil || blob.SHA != entry.SHA || blob.Size != entry.Size || blob.Encoding != "base64" {
			return sshcompose.Bundle{}, sshcompose.ErrorInvalid
		}
		raw, err := base64.StdEncoding.Strict().DecodeString(blob.Content)
		if err != nil || len(raw) != entry.Size || sshcompose.GitObjectID("blob", raw) != entry.SHA {
			clear(raw)
			return sshcompose.Bundle{}, sshcompose.ErrorInvalid
		}
		bundle.Files = append(bundle.Files, sshcompose.File{Path: entry.Path, Mode: entry.Mode, BlobSHA: entry.SHA, Content: base64.StdEncoding.EncodeToString(raw)})
		clear(raw)
	}
	bundle.Files = sshcompose.SortedFiles(bundle.Files)
	if bundle.Version == sshcompose.ApplicationProtocol {
		raw, _, err := bundle.ApplicationSource()
		defer clear(raw)
		if snapshot.Version != bundle.Version || err != nil || snapshot.BundleSHA256 != "" && sshcompose.Digest(raw) != snapshot.BundleSHA256 {
			return sshcompose.Bundle{}, sshcompose.ErrorInvalid
		}
		return bundle, nil
	}
	raw, manifest, err := bundle.Canonical()
	if err != nil || manifest.Image != snapshot.Target.RuntimeImage || snapshot.BundleSHA256 != "" && sshcompose.Digest(raw) != snapshot.BundleSHA256 {
		return sshcompose.Bundle{}, sshcompose.ErrorInvalid
	}
	return bundle, nil
}

// requireSSHComposeSource checks the selected service identity and both repository coordinates before reading any Git object.
// requireSSHComposeSource сверяет выбранную служебную учётную запись и обе координаты репозитория до чтения любого объекта Git.
func (adapter *Adapter) requireSSHComposeSource(ctx context.Context, source *sshcompose.SourceBinding, revision *CredentialRevision, repository string) error {
	definition, ok := integrationpackage.ResolveShippedRevision(adapter.definitions["github"], source.DefinitionVersion, source.DefinitionDigest)
	if !ok {
		return sshcompose.ErrorInvalid
	}
	const operation = "github.repository.content.read"
	read, ok := definition.Capability(operation)
	if !ok || read.Risk != "READ" || read.ApprovalPolicy != "NONE" {
		return sshcompose.ErrorInvalid
	}
	selected := source.GitHub
	if read.ResourceScope.Kind == "GITHUB_REPOSITORY" && selected == nil {
		return nil
	}
	if read.ResourceScope.Kind != "GITHUB_SCOPE" || selected == nil || selected.ConnectionVersion < 1 || selected.ServiceIdentity == "" {
		return sshcompose.ErrorInvalid
	}
	repositories, err := json.Marshal([]integrationpackage.GitHubRepositorySelection{{ID: selected.RepositoryID, FullName: repository}})
	if err != nil {
		return sshcompose.ErrorInvalid
	}
	config := map[string]string{"scope_kind": "SELECTED", "service_identity": selected.ServiceIdentity, "repositories": string(repositories)}
	if definition.ValidateConfiguration(config) != nil {
		return sshcompose.ErrorInvalid
	}
	return adapter.requireNativeGitHubPermission(ctx, Request{Credential: revision}, definition, config, repository, operation)
}

// ValidateLocalComposeClaim independently binds a private SSH snapshot to the exact shipped package and public configuration.
// ValidateLocalComposeClaim независимо сверяет локальный снимок SSH с точным поставляемым пакетом и открытой конфигурацией.
func (adapter *Adapter) ValidateLocalComposeClaim(request Request, admission sshcompose.Admission, target sshcompose.Target) error {
	if adapter == nil || !admission.IsLocal(target) || request.DefinitionKey != "ssh-compose" {
		return sshcompose.ErrorInvalid
	}
	definition, err := adapter.validateExecutableDefinition(request)
	if err != nil || definition.Digest != adapter.definitions["ssh-compose"].Digest {
		return sshcompose.ErrorInvalid
	}
	configuration, err := normalizeStringMap(request.Configuration)
	if err != nil || definition.ValidateRecordedLocalCompose(configuration) != nil {
		return sshcompose.ErrorInvalid
	}
	observed, err := admission.TargetFromConfiguration(configuration)
	if err != nil || observed != target {
		return sshcompose.ErrorInvalid
	}
	if request.Operation != "" {
		scoped, scopeErr := admission.TargetFromResourceScope(request.ResourceScope)
		capability, ok := definition.Capability(request.CapabilityKey)
		if !ok || request.ResourceKind != "SSH_TARGET" || capability.Operation != request.Operation || scopeErr != nil || scoped != target {
			return sshcompose.ErrorInvalid
		}
	}
	return nil
}
