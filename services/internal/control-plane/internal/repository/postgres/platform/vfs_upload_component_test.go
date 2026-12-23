package platform

import (
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	platformrepo "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/query"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// TestVFSFolderKnowledgeComponent reads new file bindings through the normal
// environment resolution and execution claim paths before and after a trusted image update.
// TestVFSFolderKnowledgeComponent проверяет точные назначения файлов в окружении
// через реальные захваты очереди до и после обновления доверенного образа.
func TestVFSFolderKnowledgeComponent(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	pool := newIsolatedAssistantComponentPool(t, ctx)
	defer pool.Close()
	repository, service, owner, worker, err := newRunComponentFixture(t, ctx, pool, true)
	if err != nil {
		t.Fatal(err)
	}
	configureComponentArtifactScanner(t, repository)
	reportReadyUsingWorkerFixture(t, ctx, service, owner, worker)
	execute := func(kind command.Kind, actor value.Principal, key string, version *int64, input any) command.Result {
		t.Helper()
		result, err := service.Execute(ctx, command.Command{Kind: kind, Principal: actor,
			Mutation: value.Mutation{IdempotencyKey: "vfs-knowledge-" + key, ExpectedVersion: version}, Payload: input})
		if err != nil {
			t.Fatalf("%s: %v", key, err)
		}
		return result
	}
	project := execute(command.CreateProject, owner, "project", nil, command.ProjectInput{Name: "VFS scoped files", Language: "en"}).Project.Ref
	foreignProject := execute(command.CreateProject, owner, "foreign-project", nil, command.ProjectInput{Name: "VFS foreign scope", Language: "en"}).Project.Ref
	createAgent := func(project, name string) entity.Agent {
		t.Helper()
		created := createLifecycleAgent(t, ctx, service, owner, project, "vfs-knowledge-"+name, name)
		return *execute(command.ChangeAgentCapability, owner, name+"-files", &created.Version,
			command.AgentBindingInput{AgentRef: created.Ref, BindingRef: runtimecontract.ArtifactCapability, Enabled: true}).Agent
	}
	first := createAgent(project, "First")
	second := createAgent(project, "Second")
	outside := createAgent(project, "Outside")
	foreign := createAgent(foreignProject, "Foreign")
	view, err := service.GetAgentRuntimeConfiguration(ctx, owner, first.Ref)
	if err != nil {
		t.Fatal(err)
	}
	shared := view.Environment
	alternate := execute(command.CreateRuntimeEnvironment, owner, "alternate", nil, command.RuntimeEnvironmentInput{
		ProjectRef: project, Name: "VFS unrelated environment", ImageArtifactRef: shared.CurrentVersion.Image.ArtifactRef,
		Policy: runtimecontract.DefaultRuntimeEnvironmentPolicy(),
	}).RuntimeEnvironment
	execute(command.BindAgentRuntimeEnvironment, owner, "bind-outside", &outside.Version,
		command.RuntimeEnvironmentBindingInput{AgentRef: outside.Ref, EnvironmentRef: alternate.Ref, VersionRef: alternate.CurrentVersion.Ref})
	path := "/projects/" + project + "/environments/" + shared.Ref + "/workspace/inputs"
	agentPath := "/projects/" + project + "/agents/" + first.Ref + "/workspace/inputs"
	readTarget := func(path string) entity.VFSUploadTarget {
		t.Helper()
		value, err := service.GetVFSUploadTarget(ctx, owner, project, path)
		if err != nil || value == nil {
			t.Fatalf("resolve empty VFS folder %s: %v", path, err)
		}
		return *value
	}
	environment := readTarget(path)
	agent := readTarget(agentPath)
	if environment.TargetRef != shared.Ref || environment.TargetVersion != shared.Version || agent.TargetRef != first.Ref {
		t.Fatal("VFS target lost the owner version or reference")
	}
	items, total, _, err := service.ListVFSNodes(ctx, owner, query.Filter{ProjectRef: project, ResourceRef: strings.TrimSuffix(path, "/inputs")})
	if err != nil || total != 1 || len(items) != 1 || items[0].Path != path {
		t.Fatalf("empty VFS directory missing: %d %v", total, err)
	}
	upload := func(name, folderPath string) entity.Artifact {
		t.Helper()
		const body = "Synthetic file contents"
		artifact, err := service.UploadArtifact(ctx, owner, value.Mutation{IdempotencyKey: "vfs-knowledge-" + name}, platformrepo.ArtifactUpload{
			ProjectRef: project, FolderPath: folderPath, FileName: name + ".txt", MediaType: "text/plain", SizeBytes: int64(len(body)), Reader: strings.NewReader(body)})
		if err != nil {
			t.Fatal(err)
		}
		return artifact
	}
	root := "/projects/" + project + "/files"
	createFolder := func(parent, name, key string) (string, error) {
		return service.CreateProjectFolder(ctx, owner, value.Mutation{IdempotencyKey: "vfs-folder-" + key}, project, parent, name)
	}
	folder, err := createFolder(root, "Договоры", "first")
	if err != nil || folder != root+"/dir:Договоры" {
		t.Fatalf("folder creation: %q %v", folder, err)
	}
	if replay, err := createFolder(root, "Договоры", "first"); err != nil || replay != folder {
		t.Fatalf("folder replay: %v", err)
	}
	if _, err := createFolder(root, "Договоры", "another"); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("folder conflict: %v", err)
	}
	for _, name := range []string{"", "..", "  ", "/sub", "name:", "a\b", "файл\u0001"} {
		if _, err := createFolder(root, name, "invalid"); !errors.Is(err, errs.ErrInvalid) {
			t.Fatalf("invalid folder accepted: %v", err)
		}
	}
	if _, err := createFolder("/projects/"+foreignProject+"/files", "Смета", "foreign"); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("foreign folder accepted: %v", err)
	}
	nested, err := createFolder(folder, "2026", "second")
	if err != nil {
		t.Fatal(err)
	}
	children, count, _, err := service.ListVFSNodes(ctx, owner, query.Filter{ProjectRef: project, ResourceRef: folder})
	if err != nil || count != 1 || len(children) != 1 || children[0].Path != nested {
		t.Fatalf("nested folder listing: %v %d", err, count)
	}
	child := upload("contract", nested)
	files, count, _, err := service.ListArtifacts(ctx, owner, query.Filter{ProjectRef: project, ProjectFolder: nested})
	if err != nil || count != 1 || len(files) != 1 || files[0].Ref != child.Ref || files[0].FolderPath != nested {
		t.Fatalf("nested file listing: %v %d", err, count)
	}
	_, count, _, err = service.ListArtifacts(ctx, owner, query.Filter{ProjectRef: project, ProjectFolder: folder})
	if err != nil || count != 0 {
		t.Fatalf("file escaped its folder: %v %d", err, count)
	}
	direct := upload("agent-input", agentPath)
	environmentFile := upload("environment-input", path)
	change := func(file entity.Artifact, target entity.VFSUploadTarget, enabled bool, key string) entity.Artifact {
		t.Helper()
		return *execute(command.ChangeArtifactBinding, owner, key, &file.Version,
			command.ArtifactBindingInput{ArtifactRef: file.Ref, FolderPath: target.Path, TargetVersion: target.TargetVersion, Enabled: enabled}).Artifact
	}
	if _, err := service.Execute(ctx, command.Command{Kind: command.ChangeArtifactBinding, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "vfs-knowledge-stale", ExpectedVersion: &environmentFile.Version},
		Payload:  command.ArtifactBindingInput{ArtifactRef: environmentFile.Ref, FolderPath: path, TargetVersion: shared.Version + 1, Enabled: true},
	}); !errors.Is(err, errs.ErrVersionMismatch) {
		t.Fatalf("stale environment accepted: %v", err)
	}
	foreignView, err := service.GetAgentRuntimeConfiguration(ctx, owner, foreign.Ref)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Execute(ctx, command.Command{Kind: command.ChangeArtifactBinding, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "vfs-knowledge-cross-project", ExpectedVersion: &environmentFile.Version},
		Payload: command.ArtifactBindingInput{ArtifactRef: environmentFile.Ref,
			FolderPath: "/projects/" + foreignProject + "/environments/" + foreignView.Environment.Ref + "/workspace/inputs", TargetVersion: foreignView.Environment.Version, Enabled: true},
	}); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("cross-project mount accepted: %v", err)
	}
	reader := resolvedTestPrincipal(t, ctx, repository, platformrepo.ProofPrincipalInput{
		ExternalActorID: "kodex-system-subject", ExternalTenantID: "kodex-installation", CallerWorkload: "runtime-controller", Operation: "platform.runtime.execution.artifact.stream",
	}, "runtime-controller")
	searcher := runtimeFilesTestPrincipal(t, ctx, repository, "search")
	assertClaim := func(agent entity.Agent, project, key string, expected ...string) {
		t.Helper()
		run := execute(command.LaunchRun, owner, key+"-launch", nil, command.LaunchRunInput{ProjectRef: project, Task: "Read the synthetic file if assigned", Target: entity.RunTarget{Type: "AGENT", Ref: agent.Ref}}).Run
		items := execute(command.ClaimExecution, worker, key+"-claim", nil, command.LeaseInput{WorkloadInstance: "vfs-knowledge-worker", Limit: 1}).RuntimeItems
		if len(items) != 1 || stringMap(items[0], "runRef") != run.Ref {
			t.Fatal("missing exact fixture claim")
		}
		claim := items[0]
		var got []string
		for _, artifact := range runtimeRevisionArtifacts(claim["artifacts"]) {
			got = append(got, artifact.Ref)
		}
		slices.Sort(got)
		slices.Sort(expected)
		if !slices.Equal(got, expected) {
			t.Fatalf("%s files: got %v, want %v", key, got, expected)
		}
		execution := runtimeFilesTestContext(t, claim, runtimecontract.FilePurposeProject)
		page, err := service.SearchExecutionFiles(ctx, searcher, execution, "-input.txt", query.Page{Size: 10})
		if err != nil || page.Total != int64(len(expected)) {
			t.Fatalf("%s project catalog: found %d files, want %d: %v", key, page.Total, len(expected), err)
		}
		for _, artifactRef := range []string{direct.Ref, environmentFile.Ref} {
			body, err := service.OpenExecutionArtifactTransfer(ctx, reader,
				stringMap(claim, "leaseRef"), stringMap(claim, "fence"), runtimeRevisionMapInt64(claim, "generation"), artifactRef)
			if !slices.Contains(expected, artifactRef) {
				if !errors.Is(err, errs.ErrNotFound) {
					t.Fatalf("%s read outside folder scope: %v", key, err)
				}
				continue
			}
			if err != nil {
				t.Fatalf("%s read assigned artifact: %v", key, err)
			}
			content, readErr := io.ReadAll(body.Reader)
			closeErr := body.Reader.Close()
			if readErr != nil || closeErr != nil || string(content) != "Synthetic file contents" {
				t.Fatalf("%s exact content read failed", key)
			}
		}
		execute(command.CompleteExecution, worker, key+"-complete", nil, command.CompleteExecutionInput{LeaseRef: stringMap(claim, "leaseRef"), Fence: stringMap(claim, "fence"), Generation: runtimeRevisionMapInt64(claim, "generation"), Success: false, SafeErrorCode: "RUNTIME_UNAVAILABLE", ResultSummary: "Synthetic file proof complete"})
	}
	assertClaim(first, project, "before-assignment")
	direct = change(direct, readTarget(agentPath), true, "direct")
	environmentFile = change(environmentFile, environment, true, "mount")
	items, total, _, err = service.ListVFSNodes(ctx, owner, query.Filter{ProjectRef: project, ResourceRef: path})
	if err != nil || total != 1 || items[0].EntityRef != environmentFile.Ref || items[0].RevisionRef != environmentFile.CurrentRevisionRef ||
		!slices.Contains(items[0].NextActions, "BIND") || items[0].Selectable {
		t.Fatalf("environment did not project immutable mounted revision: %d %v", total, err)
	}
	assertClaim(first, project, "first", direct.Ref, environmentFile.Ref)
	assertClaim(second, project, "second", environmentFile.Ref)
	assertClaim(outside, project, "outside")
	assertClaim(foreign, foreignProject, "foreign")
	next := repository.roleImages
	next.TrustedRoleBaseDigest = "sha256:" + strings.Repeat("f", 64)
	next.DefaultImageReference = "registry.invalid/kodex/agent-runner@" + next.TrustedRoleBaseDigest
	if err := repository.ConfigureRoleImages(next); err != nil {
		t.Fatal(err)
	}
	if err := repository.Bootstrap(ctx); err != nil {
		t.Fatal(err)
	}
	environment = readTarget(path)
	updated, err := service.GetRuntimeEnvironment(ctx, owner, alternate.Ref)
	if err != nil || updated.CurrentVersion.Image.Digest != next.TrustedRoleBaseDigest ||
		updated.CurrentVersion.Policy.ResourcesDigest != alternate.CurrentVersion.Policy.ResourcesDigest ||
		updated.CurrentVersion.Policy.ManagedWorkspace != alternate.CurrentVersion.Policy.ManagedWorkspace {
		t.Fatalf("changed custom environment settings after image refresh: %v", err)
	}
	alternate = &updated
	assertClaim(first, project, "after-image-first", direct.Ref, environmentFile.Ref)
	assertClaim(second, project, "after-image-second", environmentFile.Ref)
	assertClaim(outside, project, "after-image-outside")
	assertClaim(foreign, foreignProject, "after-image-foreign")
	firstView, err := service.GetAgentRuntimeConfiguration(ctx, owner, first.Ref)
	if err != nil {
		t.Fatal(err)
	}
	execute(command.BindAgentRuntimeEnvironment, owner, "move-first", &firstView.AgentVersion,
		command.RuntimeEnvironmentBindingInput{AgentRef: first.Ref, EnvironmentRef: alternate.Ref, VersionRef: alternate.CurrentVersion.Ref})
	assertClaim(first, project, "moved-first", direct.Ref)
	change(environmentFile, environment, false, "unmount")
	assertClaim(second, project, "unmounted-second")
	impact, err := service.GetArtifactImpact(ctx, owner, direct.Ref, "DELETE")
	if err != nil || !impact.Permitted {
		t.Fatalf("delete bound file impact: %v", err)
	}
	execute(command.DeleteArtifact, owner, "delete-direct", &direct.Version,
		command.ArtifactLifecycleInput{ArtifactRef: direct.Ref, ImpactDigest: impact.Digest})
	assertClaim(first, project, "deleted-direct")
}
