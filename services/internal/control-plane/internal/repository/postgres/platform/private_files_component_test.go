package platform

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/libs/go/objectstorage/objectstoragetest"
	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	platformrepo "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	platformservice "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/query"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// TestPrivateFilesComponent compares two project members, an administrator and the owner
// before and after a draft becomes a workflow input. It exercises both reference-based
// operations and discovery paths with a one-row page in an isolated synthetic database.
// TestPrivateFilesComponent сравнивает двух участников проекта, администратора и владельца
// до и после передачи черновика процессу. В изолированной тестовой базе проверяет действия
// по известной ссылке и обнаружение файлов на страницах по одной строке.
func TestPrivateFilesComponent(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	pool := newIsolatedAssistantComponentPool(t, ctx)
	defer pool.Close()
	repository := newSyntheticRuntimeComponentRepository(t, ctx, pool)
	configureComponentArtifactScanner(t, repository)
	seedObservedCatalogFixture(t, ctx, repository)
	service, owner := newProjectOwnerComponentService(t, ctx, repository)
	execute := newComponentCommandExecutor(t, ctx, service, "private-files-")
	project := execute(command.CreateProject, owner, "project", nil, command.ProjectInput{Name: "Project visibility", Language: "en"}).Project.Ref
	folder := "/projects/" + project + "/files"
	permissions := []string{"project.view", "agent.view", "agent.launch", "run.view", "workflow.view", "artifact.upload", "artifact.view", "artifact.download", "artifact.bind", "artifact.delete", "artifact.restore", "artifact.purge"}
	target := entity.AccessScope{Kind: "PROJECT", ProjectRef: project}
	alice, _ := previewAuthorityActor(t, ctx, repository, service, owner, "file-alice", permissions, target)
	bob, _ := previewAuthorityActor(t, ctx, repository, service, owner, "file-bob", permissions, target)
	admin, adminRef := previewAuthorityActor(t, ctx, repository, service, owner, "file-admin", permissions, target)
	execute(command.AddPlatformMembership, owner, "admin", nil, command.PlatformMembershipInput{UserRef: adminRef, Role: "ADMINISTRATOR", Active: true})
	actors := []value.Principal{alice, bob, admin, owner}
	upload := func(p value.Principal, key, name, path, run string) entity.Artifact {
		t.Helper()
		file, err := service.UploadArtifact(ctx, p, value.Mutation{IdempotencyKey: "files-" + key}, platformrepo.ArtifactUpload{
			ProjectRef: project, FolderPath: path, RunRef: run, FileName: name + ".txt", MediaType: "text/plain", SizeBytes: 4, Reader: strings.NewReader("safe")})
		if err != nil || file.Revision != 1 {
			t.Fatalf("upload %s revision=%d err=%v", key, file.Revision, err)
		}
		return file
	}
	common := upload(owner, "common", "visibility-common", folder, "")
	t.Run("role snapshot", func(t *testing.T) { checkCatalogRoleSnapshot(t, ctx, repository, service, owner, common) })
	files := make([]entity.Artifact, len(actors))
	for n, key := range []string{"alice", "bob", "admin", "owner"} {
		files[n] = upload(actors[n], key, "visibility-"+key, "", "")
	}
	for n, p := range actors {
		filter := query.Filter{ProjectRef: project, Query: "visibility-", Page: query.Page{Size: 1}}
		page, total, next, err := service.ListArtifacts(ctx, p, filter)
		if err != nil || len(page) != 1 || total != 2 || next == "" || page[0].Ref != files[n].Ref {
			t.Fatalf("first file page actor=%d count=%d total=%d err=%v", n, len(page), total, err)
		}
		filter.Page.Token = next
		page, total, next, err = service.ListArtifacts(ctx, p, filter)
		if err != nil || len(page) != 1 || total != 2 || next != "" || page[0].Ref != common.Ref {
			t.Fatalf("second file page actor=%d count=%d total=%d err=%v", n, len(page), total, err)
		}
		hidden := files[(n+1)%len(files)]
		if _, err := service.GetArtifact(ctx, p, hidden.Ref); !errors.Is(err, errs.ErrNotFound) {
			t.Fatalf("private file actor=%d: %v", n, err)
		}
		if targets, err := service.ListArtifactBindingTargets(ctx, p, hidden.Ref, query.Filter{}); !errors.Is(err, errs.ErrNotFound) || len(targets.Items) != 0 || targets.ProjectRef != "" || targets.ArtifactVersion != 0 {
			t.Fatalf("private binding suggestions actor=%d: %v", n, err)
		}
		if _, err := service.GetArtifactRevision(ctx, p, hidden.Ref, hidden.CurrentRevisionRef); !errors.Is(err, errs.ErrNotFound) {
			t.Fatalf("private revision actor=%d: %v", n, err)
		}
		if _, _, _, err := service.ListArtifactRevisions(ctx, p, hidden.Ref, query.Page{}); !errors.Is(err, errs.ErrNotFound) {
			t.Fatalf("private history actor=%d: %v", n, err)
		}
		for _, purpose := range []string{"PREVIEW", "DOWNLOAD"} {
			if _, err := service.DownloadArtifactRevision(ctx, p, hidden.Ref, hidden.CurrentRevisionRef, purpose); !errors.Is(err, errs.ErrNotFound) {
				t.Fatalf("private %s actor=%d: %v", purpose, n, err)
			}
		}
		missing := query.Filter{ProjectRef: project, Query: hidden.FileName, Page: query.Page{Size: 1}}
		if found, count, next, err := service.Search(ctx, p, missing); err != nil || count != 0 || len(found) != 0 || next != "" {
			t.Fatalf("search actor=%d total=%d err=%v", n, count, err)
		}
		if found, count, next, err := service.SearchVFS(ctx, p, missing); err != nil || count != 0 || len(found) != 0 || next != "" {
			t.Fatalf("VFS search actor=%d total=%d err=%v", n, count, err)
		}
		if found, count, _, err := service.ListVFSNodes(ctx, p, query.Filter{ProjectRef: project, ResourceRef: folder}); err != nil || count != 2 || len(found) != 2 {
			t.Fatalf("VFS folder actor=%d total=%d err=%v", n, count, err)
		}
	}
	if events, _, err := service.ListAuditEvents(ctx, owner, query.Filter{ResourceRef: files[0].Ref, Page: query.Page{Size: 10}}); err != nil || len(events) != 0 {
		t.Fatalf("private audit count=%d err=%v", len(events), err)
	}
	if _, err := service.Execute(ctx, command.Command{Kind: command.CreateAttachmentSetDraft, Principal: owner, Mutation: value.Mutation{IdempotencyKey: "hidden-attachment"}, Payload: command.AttachmentSetDraftInput{ProjectRef: project, Purpose: "RUN_INPUT", ArtifactRefs: []string{files[0].Ref}}}); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("foreign attachment draft: %v", err)
	}
	if _, err := service.GetArtifactImpact(ctx, owner, files[0].Ref, "DELETE"); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("foreign impact: %v", err)
	}
	mixed := finalizedAttachmentSetRef(t, ctx, service, alice, project, "RUN_INPUT", "mixed-files", common.Ref, files[0].Ref)
	// checkSetAudit compares existence and pagination of the exact set on the audit read path.
	// checkSetAudit сравнивает доступность и разбиение записей точного набора в журнале аудита.
	checkSetAudit := func(actor value.Principal, ref string, expected int) {
		t.Helper()
		filter := query.Filter{ProjectRef: project, ResourceRef: ref, Page: query.Page{Size: 1}}
		events, next, err := service.ListAuditEvents(ctx, actor, filter)
		if err != nil || len(events) != expected || next != "" {
			t.Fatalf("attachment audit expected=%d got=%d err=%v", expected, len(events), err)
		}
		if expected != 0 && (events[0].ResourceKind != "ATTACHMENT_SET" || events[0].ResourceRef != ref) {
			t.Fatal("wrong attachment set audit identity")
		}
	}
	checkSetAudit(owner, mixed, 0)
	for _, token := range []string{"", encodeAttachmentSetCursor(2)} {
		if _, _, err := service.GetAttachmentSet(ctx, owner, mixed, query.Page{Size: 1, Token: token}); !errors.Is(err, errs.ErrNotFound) {
			t.Fatalf("mixed attachment set exposed metadata: %v", err)
		}
	}
	upload(bob, "duplicate", "visibility-alice", "", "")
	impact, err := service.GetArtifactImpact(ctx, owner, files[3].Ref, "DELETE")
	if err != nil || !impact.Permitted {
		t.Fatalf("private deletion: %v", err)
	}
	deleted := execute(command.DeleteArtifact, owner, "trash", &files[3].Version, command.ArtifactLifecycleInput{ArtifactRef: files[3].Ref, ImpactDigest: impact.Digest}).Artifact
	if found, total, _, err := service.ListArtifacts(ctx, admin, query.Filter{ProjectRef: project, State: "DELETED"}); err != nil || total != 0 || len(found) != 0 {
		t.Fatalf("private trash total=%d err=%v", total, err)
	}
	purgeImpact, err := service.GetArtifactImpact(ctx, owner, deleted.Ref, "PURGE")
	if err != nil || !purgeImpact.Permitted {
		t.Fatalf("private purge unavailable for owner: %v", err)
	}
	for i, reader := range actors[:3] {
		request := value.Mutation{IdempotencyKey: fmt.Sprintf("foreign-purge-%d", i), ExpectedVersion: &deleted.Version}
		if state, err := service.PurgeArtifact(ctx, reader, request, deleted.Ref, purgeImpact.Digest); !errors.Is(err, errs.ErrNotFound) || state != "" {
			t.Fatalf("private purge actor=%d: %v", i, err)
		}
	}
	if _, err := service.Execute(ctx, command.Command{Kind: command.RestoreArtifact, Principal: admin, Mutation: value.Mutation{IdempotencyKey: "forbidden-restore", ExpectedVersion: &deleted.Version}, Payload: command.ArtifactLifecycleInput{ArtifactRef: deleted.Ref}}); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("foreign restore: %v", err)
	}
	files[3] = *execute(command.RestoreArtifact, owner, "restore", &deleted.Version, command.ArtifactLifecycleInput{ArtifactRef: deleted.Ref}).Artifact
	agent := createLifecycleAgent(t, ctx, service, owner, project, "private-files-agent", "File analyst")
	enabled := execute(command.ChangeAgentCapability, owner, "delegate", &agent.Version, command.AgentBindingInput{AgentRef: agent.Ref, BindingRef: "platform.run.delegate", Enabled: true})
	execute(command.ChangeAgentCapability, owner, "files", &enabled.Agent.Version, command.AgentBindingInput{AgentRef: agent.Ref, BindingRef: "platform.artifact.manage", Enabled: true})
	for i, reader := range actors {
		author := (i + 1) % len(actors)
		hidden := files[author]
		allowed, err := service.GetArtifactImpact(ctx, actors[author], hidden.Ref, "DELETE")
		if err != nil || !allowed.Permitted {
			t.Fatalf("author deletion actor=%d: %v", author, err)
		}
		request := value.Mutation{IdempotencyKey: fmt.Sprintf("foreign-delete-%d", i), ExpectedVersion: &hidden.Version}
		if _, err := service.Execute(ctx, command.Command{Kind: command.DeleteArtifact, Principal: reader, Mutation: request,
			Payload: command.ArtifactLifecycleInput{ArtifactRef: hidden.Ref, ImpactDigest: allowed.Digest}}); !errors.Is(err, errs.ErrNotFound) {
			t.Fatalf("foreign delete actor=%d: %v", i, err)
		}
		for attempt, version := range []int64{hidden.Version, hidden.Version + 1} {
			request := value.Mutation{IdempotencyKey: fmt.Sprintf("foreign-binding-%d-%d", i, attempt), ExpectedVersion: &version}
			if _, err := service.Execute(ctx, command.Command{Kind: command.ChangeArtifactBinding, Principal: reader, Mutation: request,
				Payload: command.ArtifactBindingInput{ArtifactRef: hidden.Ref, AgentRef: agent.Ref, Enabled: true}}); !errors.Is(err, errs.ErrNotFound) {
				t.Fatalf("foreign binding actor=%d: %v", i, err)
			}
		}
	}
	if _, err := service.Execute(ctx, command.Command{Kind: command.LaunchRun, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "forbidden-launch-with-private-input"},
		Payload:  command.LaunchRunInput{ProjectRef: project, Target: entity.RunTarget{Type: "AGENT", Ref: agent.Ref}, Task: "Foreign input", AttachmentSetRef: mixed},
	}); !errors.Is(err, errs.ErrConflict) && !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("foreign attachment reuse: %v", err)
	}
	private := execute(command.LaunchRun, alice, "personal", nil, command.LaunchRunInput{ProjectRef: project, Target: entity.RunTarget{Type: "AGENT", Ref: agent.Ref}, Task: "Personal task", AttachmentSetRef: mixed}).Run
	impact, err = service.GetArtifactImpact(ctx, owner, common.Ref, "DELETE")
	if err != nil || len(impact.ActiveRuns) != 0 || impact.ActiveRuntimeCount != 0 || impact.ActiveRunsTruncated {
		t.Fatalf("shared file impact disclosed a personal run: %v", err)
	}
	impact, err = service.GetArtifactImpact(ctx, owner, common.Ref, "PURGE")
	if err != nil || !contains(impact.Blockers, "ACTIVE_RUN_USES_ARTIFACT") || len(impact.ActiveRuns) != 0 {
		t.Fatalf("hidden usage must block purge without disclosing run details: %v", err)
	}
	workspace := upload(alice, "workspace", "workspace-file", "", private.Ref)
	if _, err := service.GetArtifact(ctx, owner, workspace.Ref); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("private workspace: %v", err)
	}
	if _, err := service.UploadArtifact(ctx, owner, value.Mutation{IdempotencyKey: "foreign-workspace"}, platformrepo.ArtifactUpload{ProjectRef: project, RunRef: private.Ref, FileName: "other.txt", MediaType: "text/plain", SizeBytes: 4, Reader: strings.NewReader("safe")}); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("foreign workspace upload: %v", err)
	}
	worker := resolvedTestPrincipal(t, ctx, repository, platformrepo.ProofPrincipalInput{
		ExternalActorID: "kodex-system-subject", ExternalTenantID: "kodex-installation", CallerWorkload: "runtime-controller", Operation: "platform.runtime.execution.claim",
	}, "runtime-controller")
	lease := claimComponentExecution(t, ctx, service, worker, private.Ref, "private-archive")
	completeClaimedExecution(t, ctx, service, worker, lease, "private-archive", true)
	archivePrivateFileSession(t, ctx, repository, service, private.SessionRef)
	archived, err := service.GetRun(ctx, alice, private.Ref)
	if err != nil || archived.State != "SUCCEEDED" || archived.SessionReadiness == nil || archived.SessionReadiness.StorageState != "ARCHIVED" {
		t.Fatalf("private session did not reach archive storage: %v", err)
	}
	output := checkHistoricalFile(t, ctx, service, alice, []value.Principal{bob, admin, owner}, archived, "customer-response.txt", "results")
	checkHistoricalFile(t, ctx, service, alice, []value.Principal{owner}, archived, workspace.FileName, "")

	// Оставляем черновик второго участника рядом с общим файлом до получения каталога инструментов.
	pending := execute(command.CreateAttachmentSetDraft, bob, "pending", nil, command.AttachmentSetDraftInput{ProjectRef: project, Purpose: "RUN_INPUT", ArtifactRefs: []string{files[1].Ref}}).AttachmentSet
	checkSetAudit(owner, pending.Ref, 0)
	if _, _, err := service.GetAttachmentSet(ctx, owner, pending.Ref, query.Page{}); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("foreign unsubmitted draft exposed: %v", err)
	}
	for _, state := range []string{"CANCELLED", "FAILED"} {
		input := upload(owner, state, "historical-"+strings.ToLower(state), "", "")
		attachments := finalizedAttachmentSetRef(t, ctx, service, owner, project, "RUN_INPUT", "historical-"+state, input.Ref)
		run := execute(command.LaunchRun, owner, "launch-"+state, nil, command.LaunchRunInput{ProjectRef: project, Target: private.Target, Task: "Personal history", AttachmentSetRef: attachments}).Run
		attached := upload(owner, "work-"+state, "work-"+strings.ToLower(state), "", run.Ref)
		if state == "CANCELLED" {
			execute(command.CancelRun, owner, "cancel", &run.Version, command.RunCommandInput{RunRef: run.Ref})
		} else {
			claim := claimComponentExecution(t, ctx, service, worker, run.Ref, "private-error")
			checkPrivateFileTools(t, ctx, repository, service, claim, input, files[1], output, workspace)
			execute(command.CompleteExecution, worker, "failure", nil, command.CompleteExecutionInput{
				LeaseRef: stringMap(claim, "leaseRef"), Fence: stringMap(claim, "fence"), Generation: runtimeRevisionMapInt64(claim, "generation"),
				Success: false, SafeErrorCode: "PROVIDER_RESPONSE_INVALID", ResultSummary: "Synthetic failure", Usage: turnUsageFixture(),
			})
		}
		historical, err := service.GetRun(ctx, owner, run.Ref)
		if err != nil || historical.State != state {
			t.Fatalf("private run did not reach %s: %v", state, err)
		}
		checkHistoricalFile(t, ctx, service, owner, []value.Principal{bob, admin}, historical, input.FileName, "inputs")
		checkHistoricalFile(t, ctx, service, owner, []value.Principal{alice, admin}, historical, attached.FileName, "")
		audit := query.Filter{ProjectRef: project, Query: input.FileName, Page: query.Page{Size: 1}}
		if events, _, err := service.ListAuditEvents(ctx, owner, audit); err != nil || len(events) != 1 || events[0].ResourceRef != input.Ref {
			t.Fatalf("%s audit missing for author: %v", state, err)
		}
		if events, next, err := service.ListAuditEvents(ctx, admin, audit); err != nil || len(events) != 0 || next != "" {
			t.Fatalf("%s private audit leaked through filename: %v", state, err)
		}
	}

	draft := entity.WorkflowVersion{Name: "Shared files", CoordinatorAgentRef: agent.Ref, Concurrency: 1, TimeoutSeconds: 3600, ResultSchema: map[string]any{}, Steps: []entity.WorkflowStep{{Key: "review", Position: 1, Name: "Review", AgentRef: agent.Ref, Instructions: "Review files.", ExpectedResult: "Summary", TimeoutSeconds: 600}}}
	workflow := execute(command.CreateWorkflow, owner, "workflow", nil, command.WorkflowInput{ProjectRef: project, Name: draft.Name, CoordinatorAgentRef: agent.Ref, Draft: &draft}).Workflow
	workflow = execute(command.ValidateWorkflow, owner, "validate", &workflow.Version, command.WorkflowInput{Ref: workflow.Ref}).Workflow
	workflow = execute(command.PublishWorkflow, owner, "publish", &workflow.Version, command.WorkflowInput{Ref: workflow.Ref}).Workflow
	set := finalizedAttachmentSetRef(t, ctx, service, owner, project, "WORKFLOW_INPUT", "workflow-files", files[3].Ref)
	if _, err := service.GetArtifact(ctx, bob, files[3].Ref); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("unused finalized attachment: %v", err)
	}
	checkSetAudit(owner, set, 1)
	checkSetAudit(admin, set, 0)
	knowledge := upload(owner, "workflow-knowledge", "workflow-note", "", "")
	bound := execute(command.ChangeArtifactBinding, owner, "knowledge-on", &knowledge.Version, command.ArtifactBindingInput{ArtifactRef: knowledge.Ref, AgentRef: agent.Ref, Enabled: true}).Artifact
	shared := execute(command.LaunchRun, owner, "shared", nil, command.LaunchRunInput{ProjectRef: project, Target: entity.RunTarget{Type: "WORKFLOW", Ref: workflow.Ref}, Task: "Shared analysis", AttachmentSetRef: set}).Run
	if _, err := service.GetArtifact(ctx, bob, files[3].Ref); err != nil {
		t.Fatalf("shared workflow attachment: %v", err)
	}

	checkSetAudit(admin, set, 1)
	t.Run("workflow and private output with the same name", func(t *testing.T) {
		claim := claimComponentExecution(t, ctx, service, worker, shared.Ref, "shared-coordinator")
		verifyReceipt := recordWorkflowFileReceipt(t, ctx, repository, service, shared.Ref, claim, knowledge)
		completeClaimedExecution(t, ctx, service, worker, claim, "shared-coordinator", true)
		for i, reader := range actors {
			verifyReceipt(reader, i, true)
		}
		metadataReader, _ := previewAuthorityActor(t, ctx, repository, service, owner, "file-metadata-reader", []string{"project.view", "run.view", "workflow.view", "artifact.view"}, target)
		if _, err := service.GetArtifact(ctx, metadataReader, knowledge.Ref); err != nil {
			t.Fatalf("workflow metadata permission: %v", err)
		}
		verifyReceipt(metadataReader, 0, false)
		unbound := execute(command.ChangeArtifactBinding, owner, "knowledge-off", &bound.Version, command.ArtifactBindingInput{ArtifactRef: knowledge.Ref, AgentRef: agent.Ref, Enabled: false}).Artifact
		verifyReceipt(owner, 3, true)
		for i, reader := range actors[:3] {
			if _, err := service.GetArtifact(ctx, reader, knowledge.Ref); !errors.Is(err, errs.ErrNotFound) {
				t.Fatalf("withdrawn workflow knowledge is still visible: %v", err)
			}
			verifyReceipt(reader, i, false)
		}
		impact, err := service.GetArtifactImpact(ctx, owner, knowledge.Ref, "DELETE")
		if err != nil || !impact.Permitted {
			t.Fatalf("workflow knowledge delete impact: %v", err)
		}
		deleted := execute(command.DeleteArtifact, owner, "knowledge-delete", &unbound.Version, command.ArtifactLifecycleInput{ArtifactRef: knowledge.Ref, ImpactDigest: impact.Digest}).Artifact
		verifyReceipt(owner, 3, false)
		execute(command.RestoreArtifact, owner, "knowledge-restore", &deleted.Version, command.ArtifactLifecycleInput{ArtifactRef: knowledge.Ref})
		verifyReceipt(owner, 3, true)
		verifyReceipt(admin, 2, false)
		filter := query.Filter{ProjectRef: project, Query: output.FileName, Page: query.Page{Size: 1}}
		var sharedRef string
		for i, reader := range actors {
			count := int64(1)
			if i == 0 {
				count++
			}
			files, total, next, err := service.ListArtifacts(ctx, reader, filter)
			if err != nil || total != count || len(files) != 1 || files[0].RunRef != shared.Ref || files[0].Ref == output.Ref || (next != "") != (count > 1) {
				t.Fatalf("same-name output actor=%d total=%d err=%v", i, total, err)
			}
			if sharedRef == "" {
				sharedRef = files[0].Ref
			}
			if files[0].Ref != sharedRef {
				t.Fatal("workflow result changed identity")
			}
			if next != "" {
				later := filter
				later.Page.Token = next
				files, total, next, err = service.ListArtifacts(ctx, reader, later)
				if err != nil || total != count || len(files) != 1 || files[0].Ref != output.Ref || next != "" {
					t.Fatalf("private output missing on author's second page: %v", err)
				}
			}
			found, total, next, err := service.Search(ctx, reader, filter)
			if err != nil || total != count || len(found) != 1 || (next != "") != (count > 1) || (i != 0 && found[0].Ref != sharedRef) {
				t.Fatalf("workflow search actor=%d total=%d err=%v", i, total, err)
			}
			body, err := service.DownloadArtifact(ctx, reader, sharedRef, "DOWNLOAD")
			if err != nil || body.Artifact.RunRef != shared.Ref || body.Reader.Close() != nil {
				t.Fatalf("workflow result inaccessible actor=%d err=%v", i, err)
			}
		}
	})

	t.Run("draft receipts after the last knowledge binding is removed", func(t *testing.T) {
		file := upload(owner, "knowledge-revoked", "knowledge-revoked", "", "")
		bind := newComponentCommandExecutor(t, ctx, service, "draft-knowledge-")
		bound := bind(command.ChangeArtifactBinding, owner, "enable", &file.Version, command.ArtifactBindingInput{ArtifactRef: file.Ref, AgentRef: agent.Ref, Enabled: true}).Artifact
		draftRequest := command.Command{Kind: command.CreateAttachmentSetDraft, Principal: bob,
			Mutation: value.Mutation{IdempotencyKey: "draft-visible"},
			Payload:  command.AttachmentSetDraftInput{ProjectRef: project, Purpose: "RUN_INPUT", ArtifactRefs: []string{common.Ref, file.Ref}}}
		draft, err := service.Execute(ctx, draftRequest)
		if err != nil || draft.AttachmentSet == nil || len(draft.AttachmentSet.Items) != 2 {
			t.Fatalf("shared draft creation: %v", err)
		}
		set := draft.AttachmentSet
		if replay, err := service.Execute(ctx, draftRequest); err != nil || replay.AttachmentSet == nil || replay.AttachmentSet.Ref != set.Ref {
			t.Fatalf("shared draft replay: %v", err)
		}
		bind(command.ChangeArtifactBinding, owner, "disable", &bound.Version, command.ArtifactBindingInput{ArtifactRef: file.Ref, AgentRef: agent.Ref, Enabled: false})
		if _, err := service.GetArtifact(ctx, bob, file.Ref); !errors.Is(err, errs.ErrNotFound) {
			t.Fatalf("unbound knowledge still visible: %v", err)
		}
		if _, _, err := service.GetAttachmentSet(ctx, bob, set.Ref, query.Page{Size: 1}); !errors.Is(err, errs.ErrNotFound) {
			t.Fatalf("unbound draft still visible: %v", err)
		}
		if result, err := service.Execute(ctx, draftRequest); !errors.Is(err, errs.ErrNotFound) || result.AttachmentSet != nil {
			t.Errorf("replayed draft exposed withdrawn knowledge: %v", err)
		}
		for _, change := range []struct {
			kind command.Kind
			refs []string
		}{
			{command.FinalizeAttachmentSet, nil},
			{command.RemoveAttachmentSetItems, []string{common.Ref}},
			{command.AddAttachmentSetItems, []string{files[1].Ref}},
		} {
			result, err := service.Execute(ctx, command.Command{Kind: change.kind, Principal: bob,
				Mutation: value.Mutation{IdempotencyKey: "revoked-" + string(change.kind), ExpectedVersion: &set.Version},
				Payload:  command.AttachmentSetDraftInput{AttachmentSetRef: set.Ref, ArtifactRefs: change.refs}})
			if !errors.Is(err, errs.ErrNotFound) || result.AttachmentSet != nil {
				t.Errorf("changed draft after withdrawal: %s %v", change.kind, err)
			}
		}
	})

	t.Run("room loses only download", func(t *testing.T) {
		member, ref := previewAuthorityActor(t, ctx, repository, service, owner, "room-readonly", []string{"project.view", "artifact.view", "artifact.bind", "artifact.delete"}, target)
		grant := previewAuthorityGrant(t, ctx, service, owner, "room-download", ref, []string{"artifact.download"}, target)
		room, err := service.CreateChatRoom(ctx, owner, value.Mutation{IdempotencyKey: "room-download-create"}, project, "Files", []string{ref}, nil)
		if err != nil {
			t.Fatal(err)
		}
		file := upload(owner, "gallery", "gallery-file", "", "")
		input := finalizedAttachmentSetRef(t, ctx, service, owner, project, "RUN_INPUT", "gallery-input", file.Ref)
		version := int64(room.Version)
		if _, err := service.SendChatRoomMessage(ctx, owner, value.Mutation{IdempotencyKey: "room-download-message", ExpectedVersion: &version}, room.Ref, "Photo", "", nil, input); err != nil {
			t.Fatal(err)
		}
		resource := entity.AccessScope{Kind: "RESOURCE_INSTANCE", ProjectRef: project, ResourceKind: "ARTIFACT", ResourceRef: file.Ref}
		simulation := command.AccessSimulationInput{
			SubjectRef: ref, Target: resource, PermissionKey: "artifact.bind",
			Role:    command.AccessRoleInput{PermissionKeys: []string{"artifact.bind"}, AllowedScopes: []string{"PROJECT"}},
			Binding: command.AccessBindingInput{SubjectKind: "USER", SubjectRef: ref, RoleVersionRef: "simulation", Scope: target},
		}
		simulated, err := service.SimulateAccess(ctx, owner, simulation)
		if err != nil || simulated.Current.Allowed || simulated.Simulated.Allowed {
			t.Fatalf("role simulation allowed mutation of a room attachment: %v", err)
		}
		// check compares all projections with and without permission to download.
		// check сверяет представления до и после отзыва права на скачивание.
		check := func(download bool) {
			t.Helper()
			artifact, err := service.GetArtifact(ctx, member, file.Ref)
			var expected []string
			if download {
				expected = []string{"DOWNLOAD"}
			}
			if err != nil || !slices.Equal(artifact.NextActions, expected) {
				t.Fatalf("metadata or download: %v", err)
			}
			effective, err := service.QueryEffectiveAccess(ctx, owner, ref, resource, []string{"artifact.view", "artifact.download", "artifact.bind", "artifact.delete"}, time.Time{})
			if err != nil || len(effective.Decisions) != 4 || !effective.Decisions[0].Allowed || effective.Decisions[1].Allowed != download || effective.Decisions[2].Allowed || effective.Decisions[3].Allowed {
				t.Fatalf("effective permissions differ from room attachment access: %v", err)
			}
			filter := query.Filter{ProjectRef: project, Query: file.FileName}
			page, count, _, err := service.ListArtifacts(ctx, member, filter)
			if err != nil || count != 1 || len(page) != 1 || page[0].Ref != file.Ref || !slices.Equal(page[0].NextActions, expected) {
				t.Errorf("room file catalog actions differ from direct access: %v", err)
			}
			nodes, count, _, err := service.SearchVFS(ctx, member, filter)
			if err != nil || count != 1 || len(nodes) != 1 || nodes[0].EntityRef != file.Ref || !slices.Equal(nodes[0].NextActions, expected) {
				t.Errorf("room file VFS actions differ from direct access: %v", err)
			}
			if _, err := service.GetArtifactImpact(ctx, member, file.Ref, "DELETE"); !errors.Is(err, errs.ErrNotFound) {
				t.Fatalf("room file allowed deletion impact: %v", err)
			}
			history, err := service.ReadChatRoom(ctx, member, room.Ref, "")
			if err != nil || len(history.Items) != 1 || contains(history.Items[0].Artifacts, file.Ref) != download {
				t.Fatalf("room download=%v: %v", download, err)
			}
		}
		check(true)
		// Revoke download alone after the first byte of each authorized stream.
		// Отзываем только скачивание после первого байта каждого разрешённого потока.
		var streams []platformrepo.ArtifactDownload
		for _, purpose := range []string{"DOWNLOAD", "PREVIEW"} {
			for _, pinned := range []bool{false, true} {
				var body platformrepo.ArtifactDownload
				if pinned {
					body, err = service.DownloadArtifactRevision(ctx, member, file.Ref, file.CurrentRevisionRef, purpose)
				} else {
					body, err = service.DownloadArtifact(ctx, member, file.Ref, purpose)
				}
				if err != nil || body.Reader == nil {
					t.Fatalf("open %s (pinned=%t): %v", purpose, pinned, err)
				}
				defer body.Reader.Close()
				if body.CheckAccess == nil || body.CheckAccess(ctx) != nil {
					t.Fatal("download metadata denied before revocation")
				}
				if _, err := io.ReadFull(body.Reader, make([]byte, 1)); err != nil || body.CheckAccess(ctx) != nil {
					t.Fatalf("first download byte denied before revocation: %v", err)
				}
				streams = append(streams, body)
			}
		}
		execute(command.RevokeAccessBinding, owner, "room-revoke-download", &grant.Version, command.AccessBindingInput{BindingRef: grant.Ref})
		check(false)
		for _, body := range streams {
			if _, err := io.ReadFull(body.Reader, make([]byte, 3)); err != nil {
				t.Fatalf("synthetic storage reader failed: %v", err)
			}
			if err := body.CheckAccess(ctx); !errors.Is(err, errs.ErrNotFound) {
				t.Fatalf("in-flight download survived loss of file permission: %v", err)
			}
		}
	})
	t.Run("private versions and trash", func(t *testing.T) {
		checkPrivateFileTrash(t, ctx, repository, service, project, agent.Ref, actors)
	})
}

// checkPrivateFileTrash exercises all ordered pairs of authors and other project actors.
// The fixture advances four independent files to identically named heads before deleting
// them together. Only the matching author may see a trash row or restore its history.
// checkPrivateFileTrash проверяет все упорядоченные пары авторов и других участников.
// В тестовой базе четыре разных файла получают одноимённые вторые версии и одновременно
// попадают в корзину. Строку корзины и восстановленную историю видит только автор.
func checkPrivateFileTrash(t *testing.T, ctx context.Context, r *Repository, service *platformservice.Service, project, agent string, actors []value.Principal) {
	t.Helper()
	store := &fileOwnerCountStore{VersionedStore: objectstoragetest.NewVersioned()}
	original := r.objects
	r.objects = store
	defer func() { r.objects = original }()
	execute := newComponentCommandExecutor(t, ctx, service, "private-trash-")
	deleted := make([]entity.Artifact, len(actors))
	first := make([]entity.Artifact, len(actors))
	cursors := make([]string, len(actors))
	for i, author := range actors {
		key := fmt.Sprintf("private-source-%d", i)
		file, err := service.UploadArtifact(ctx, author, value.Mutation{IdempotencyKey: key}, platformrepo.ArtifactUpload{
			ProjectRef: project, FileName: key + ".txt", MediaType: "text/plain", SizeBytes: int64(len(key)), Reader: strings.NewReader(key),
		})
		if err != nil {
			t.Fatalf("private upload author=%d: %v", i, err)
		}
		first[i] = file
		advanceFileOwnerFixtureHead(t, ctx, r, store, resolvedComponentScope(t, ctx, r, author), file, key+"-updated")
		head, err := service.GetArtifact(ctx, author, file.Ref)
		if err != nil || head.Revision != 2 || head.CurrentRevisionRef == file.CurrentRevisionRef {
			t.Fatalf("second private revision author=%d: %v", i, err)
		}
		page, total, next, err := service.ListArtifactRevisions(ctx, author, file.Ref, query.Page{Size: 1})
		if err != nil || total != 2 || len(page) != 1 || page[0].Ref != head.CurrentRevisionRef || next == "" {
			t.Fatalf("private revision page author=%d: %v", i, err)
		}
		cursors[i] = next
		impact, err := service.GetArtifactImpact(ctx, author, file.Ref, "DELETE")
		if err != nil || !impact.Permitted {
			t.Fatalf("private deletion impact author=%d: %v", i, err)
		}
		for j, reader := range actors {
			if j == i {
				continue
			}
			checkHiddenFileHistory(t, ctx, service, reader, head, file.CurrentRevisionRef, next)
			for _, version := range []int64{head.Version, file.Version} {
				mutation := value.Mutation{ExpectedVersion: &version, IdempotencyKey: fmt.Sprintf("deny-delete-%d-%d-%d", i, j, version)}
				result, err := service.Execute(ctx, command.Command{Kind: command.DeleteArtifact, Principal: reader, Mutation: mutation,
					Payload: command.ArtifactLifecycleInput{ArtifactRef: file.Ref, ImpactDigest: impact.Digest}})
				if !errors.Is(err, errs.ErrNotFound) || result.Artifact != nil {
					t.Fatalf("foreign delete author=%d reader=%d version=%d: %v", i, j, version, err)
				}
				mutation.IdempotencyKey = fmt.Sprintf("deny-bind-%d-%d-%d", i, j, version)
				result, err = service.Execute(ctx, command.Command{Kind: command.ChangeArtifactBinding, Principal: reader, Mutation: mutation,
					Payload: command.ArtifactBindingInput{ArtifactRef: file.Ref, AgentRef: agent, Enabled: true}})
				if !errors.Is(err, errs.ErrNotFound) || result.Artifact != nil {
					t.Fatalf("foreign binding author=%d reader=%d version=%d: %v", i, j, version, err)
				}
			}
		}
		deleted[i] = *execute(command.DeleteArtifact, author, key, &head.Version,
			command.ArtifactLifecycleInput{ArtifactRef: file.Ref, ImpactDigest: impact.Digest}).Artifact
	}
	for i, author := range actors {
		filter := query.Filter{ProjectRef: project, Query: deleted[i].FileName, State: "DELETED", Page: query.Page{Size: 1}}
		page, total, next, err := service.ListArtifacts(ctx, author, filter)
		if err != nil || total != 1 || next != "" || len(page) != 1 || page[0].Ref != deleted[i].Ref || page[0].LifecycleState != "DELETED" {
			t.Fatalf("private trash author=%d total=%d: %v", i, total, err)
		}
	}
	for i, file := range deleted {
		impact, err := service.GetArtifactImpact(ctx, actors[i], file.Ref, "PURGE")
		if err != nil || !impact.Permitted {
			t.Fatalf("private purge impact author=%d: %v", i, err)
		}
		for j, reader := range actors {
			if j == i {
				continue
			}
			checkHiddenFileHistory(t, ctx, service, reader, file, first[i].CurrentRevisionRef, cursors[i])
			for _, version := range []int64{file.Version, file.Version - 1} {
				mutation := value.Mutation{ExpectedVersion: &version, IdempotencyKey: fmt.Sprintf("deny-restore-%d-%d-%d", i, j, version)}
				result, err := service.Execute(ctx, command.Command{Kind: command.RestoreArtifact, Principal: reader, Mutation: mutation,
					Payload: command.ArtifactLifecycleInput{ArtifactRef: file.Ref}})
				if !errors.Is(err, errs.ErrNotFound) || result.Artifact != nil {
					t.Fatalf("foreign restore author=%d reader=%d version=%d: %v", i, j, version, err)
				}
				mutation.IdempotencyKey = fmt.Sprintf("deny-purge-%d-%d-%d", i, j, version)
				if state, err := service.PurgeArtifact(ctx, reader, mutation, file.Ref, impact.Digest); !errors.Is(err, errs.ErrNotFound) || state != "" {
					t.Fatalf("foreign purge author=%d reader=%d version=%d: %v", i, j, version, err)
				}
			}
		}
		restored := execute(command.RestoreArtifact, actors[i], fmt.Sprintf("restore-%d", i), &file.Version, command.ArtifactLifecycleInput{ArtifactRef: file.Ref}).Artifact
		if restored.LifecycleState != "ACTIVE" || restored.Version != file.Version+1 || store.deletes.Load() != 0 {
			t.Fatalf("foreign mutations affected private artifact author=%d", i)
		}
		for _, revision := range []entity.Artifact{first[i], *restored} {
			body, err := service.DownloadArtifactRevision(ctx, actors[i], file.Ref, revision.CurrentRevisionRef, "DOWNLOAD")
			if err != nil || body.Reader == nil {
				t.Fatalf("restored private revision author=%d: %v", i, err)
			}
			data, err := io.ReadAll(body.Reader)
			if body.Reader.Close() != nil || err != nil || fmt.Sprintf("sha256:%x", sha256.Sum256(data)) != revision.Digest {
				t.Fatalf("restored private bytes author=%d revision=%d", i, revision.Revision)
			}
		}
	}
}

// checkHiddenFileHistory requires empty metadata, history and grants for a known private ID,
// including the original revision, the current head and the author's real continuation cursor.
// checkHiddenFileHistory требует пустых метаданных, истории и допусков по известному личному ID,
// включая исходную ревизию, текущую версию и настоящий курсор следующей страницы автора.
func checkHiddenFileHistory(t *testing.T, ctx context.Context, service *platformservice.Service, reader value.Principal, file entity.Artifact, first, cursor string) {
	t.Helper()
	if item, err := service.GetArtifact(ctx, reader, file.Ref); !errors.Is(err, errs.ErrNotFound) || !reflect.ValueOf(item).IsZero() {
		t.Fatalf("foreign file metadata state=%s: %v", file.LifecycleState, err)
	}
	for _, action := range []string{"DELETE", "PURGE"} {
		if impact, err := service.GetArtifactImpact(ctx, reader, file.Ref, action); !errors.Is(err, errs.ErrNotFound) || !reflect.ValueOf(impact).IsZero() {
			t.Fatalf("foreign %s impact state=%s: %v", action, file.LifecycleState, err)
		}
	}
	for _, token := range []string{"", cursor} {
		want := errs.ErrNotFound
		if token != "" {
			want = errs.ErrInvalid
		}
		page, total, next, err := service.ListArtifactRevisions(ctx, reader, file.Ref, query.Page{Size: 1, Token: token})
		if !errors.Is(err, want) || len(page) != 0 || total != 0 || next != "" {
			t.Fatalf("foreign history state=%s cursor=%t: %v", file.LifecycleState, token != "", err)
		}
	}
	for _, ref := range []string{"", first, file.CurrentRevisionRef} {
		if ref != "" {
			if item, err := service.GetArtifactRevision(ctx, reader, file.Ref, ref); !errors.Is(err, errs.ErrNotFound) || item != (entity.ArtifactRevision{}) {
				t.Fatalf("foreign revision metadata state=%s: %v", file.LifecycleState, err)
			}
		}
		for _, purpose := range []string{"DOWNLOAD", "PREVIEW"} {
			var body platformrepo.ArtifactDownload
			var err error
			if ref == "" {
				body, err = service.DownloadArtifact(ctx, reader, file.Ref, purpose)
			} else {
				body, err = service.DownloadArtifactRevision(ctx, reader, file.Ref, ref, purpose)
			}
			if body.Reader != nil {
				body.Reader.Close()
			}
			if !errors.Is(err, errs.ErrNotFound) || !reflect.ValueOf(body).IsZero() {
				t.Fatalf("foreign %s state=%s pinned=%t: %v", purpose, file.LifecycleState, ref != "", err)
			}
		}
	}
}

// archivePrivateFileSession advances only the idle clock, then uses the real snapshot and PVC
// deletion commands with synthetic storage receipts. No cluster or object service is contacted.
// archivePrivateFileSession меняет только время простоя, затем выполняет команды снимка и удаления
// PVC с тестовыми квитанциями хранилища. Обращений к кластеру и внешнему хранилищу нет.
func archivePrivateFileSession(t *testing.T, ctx context.Context, r *Repository, service *platformservice.Service, session string) {
	t.Helper()
	tag, err := r.pool.Exec(ctx, "UPDATE control_plane.session_storage SET idle_since=clock_timestamp()-interval '1 hour' WHERE session_id=(SELECT id FROM control_plane.sessions WHERE ref=$1)", session)
	if err != nil || tag.RowsAffected() != 1 {
		t.Fatalf("make private session idle: %v", err)
	}
	claims := sessionArchivePrincipal(t, ctx, r, "platform.session-archive.tasks.claim")
	execute := newComponentCommandExecutor(t, ctx, service, "private-session-")
	snapshot := claimSingleSessionArchiveTask(t, ctx, service, claims, "SNAPSHOT")
	payload := claimedSessionArchivePayload(snapshot)
	payload.FormatVersion = 3
	payload.ObjectKey = stringMap(snapshot, "objectKey")
	payload.ObjectVersion = "synthetic-version"
	payload.ObjectETag = "synthetic-etag"
	payload.ObjectDigest = "sha256:" + strings.Repeat("b", 64)
	payload.SourceSizeBytes = snapshot["sourceSizeBytes"].(int64)
	payload.ObjectSizeBytes = payload.SourceSizeBytes + 1024
	execute(command.CompleteSessionSnapshot, sessionArchivePrincipal(t, ctx, r, "platform.session-archive.snapshot.complete"), "snapshot", nil, payload)
	deletion := claimSingleSessionArchiveTask(t, ctx, service, claims, "DELETE_PVC")
	payload = claimedSessionArchivePayload(deletion)
	payload.PVCName = stringMap(deletion, "pvcName")
	execute(command.CompleteSessionPVCDeletion, sessionArchivePrincipal(t, ctx, r, "platform.session-archive.pvc-delete.complete"), "delete", nil, payload)
}

// checkHistoricalFile compares the author's original bytes and workspace with other readers'
// catalog, VFS and direct downloads. Loose workspace uploads have no VFS attachment binding.
// checkHistoricalFile сверяет оригинал и папку автора с каталогом, VFS и скачиванием другими
// читателями. Отдельная загрузка в запуск без привязки вложения не образует в VFS входной файл.
func checkHistoricalFile(t *testing.T, ctx context.Context, service *platformservice.Service, author value.Principal, others []value.Principal, run entity.Run, name, directory string) entity.Artifact {
	t.Helper()
	filter := query.Filter{ProjectRef: run.ProjectRef, Query: name, Page: query.Page{Size: 1}}
	files, count, next, err := service.ListArtifacts(ctx, author, filter)
	if err != nil || count != 1 || len(files) != 1 || files[0].FileName != name || next != "" {
		t.Fatalf("%s missing historical %s file: count=%d err=%v", run.State, directory, count, err)
	}
	file := files[0]
	if directory != "inputs" && file.RunRef != run.Ref {
		t.Fatalf("%s file missing original run", run.State)
	}
	body, err := service.DownloadArtifactRevision(ctx, author, file.Ref, file.CurrentRevisionRef, "DOWNLOAD")
	if err != nil {
		t.Fatalf("author download %s: %v", run.State, err)
	}
	digest := sha256.New()
	size, readErr := io.Copy(digest, body.Reader)
	if body.Reader.Close() != nil || readErr != nil || size == 0 || size != file.SizeBytes || body.Artifact.Digest != file.Digest || fmt.Sprintf("sha256:%x", digest.Sum(nil)) != file.Digest {
		t.Fatalf("%s original content changed", run.State)
	}
	tree := query.Filter{ProjectRef: run.ProjectRef, ResourceRef: "/projects/" + run.ProjectRef + "/runs/" + run.Ref + "/workspace/" + directory}
	if directory != "" {
		nodes, _, _, err := service.ListVFSNodes(ctx, author, tree)
		if err != nil || !slices.ContainsFunc(nodes, func(n entity.VFSNode) bool { return n.EntityRef == file.Ref }) {
			t.Fatalf("%s missing %s file in author's workspace: %v", run.State, directory, err)
		}
	}
	for i, reader := range others {
		if page, total, cursor, err := service.ListArtifacts(ctx, reader, filter); err != nil || len(page) != 0 || total != 0 || cursor != "" {
			t.Fatalf("%s reader=%d catalog total=%d err=%v", run.State, i, total, err)
		}
		if page, total, cursor, err := service.Search(ctx, reader, filter); err != nil || len(page) != 0 || total != 0 || cursor != "" {
			t.Fatalf("%s reader=%d global search total=%d err=%v", run.State, i, total, err)
		}
		if page, total, cursor, err := service.SearchVFS(ctx, reader, filter); err != nil || len(page) != 0 || total != 0 || cursor != "" {
			t.Fatalf("%s reader=%d VFS search total=%d err=%v", run.State, i, total, err)
		}
		if directory != "" {
			if nodes, total, cursor, err := service.ListVFSNodes(ctx, reader, tree); err != nil || len(nodes) != 0 || total != 0 || cursor != "" {
				t.Fatalf("%s reader=%d VFS tree total=%d err=%v", run.State, i, total, err)
			}
		}
		if _, err := service.DownloadArtifactRevision(ctx, reader, file.Ref, file.CurrentRevisionRef, "DOWNLOAD"); !errors.Is(err, errs.ErrNotFound) {
			t.Fatalf("%s reader=%d historical download: %v", run.State, i, err)
		}
	}
	return file
}

// checkPrivateFileTools checks a synthetic active lease for an owner with a valid input. A foreign
// draft or historical output must not enter either the catalog or a direct stream by reference.
// checkPrivateFileTools проверяет действующую аренду владельца с доступным входным файлом.
// Чужой черновик и старый результат закрыты и в каталоге, и при чтении потока по ссылке.
func checkPrivateFileTools(t *testing.T, ctx context.Context, r *Repository, service *platformservice.Service, claim map[string]any, input entity.Artifact, hidden ...entity.Artifact) {
	t.Helper()
	searcher := runtimeFilesTestPrincipal(t, ctx, r, "search")
	reader := resolvedTestPrincipal(t, ctx, r, platformrepo.ProofPrincipalInput{
		ExternalActorID: "kodex-system-subject", ExternalTenantID: "kodex-installation", CallerWorkload: "runtime-controller", Operation: "platform.runtime.execution.artifact.stream",
	}, "runtime-controller")
	execution := runtimeFilesTestContext(t, claim, runtimecontract.FilePurposeWorkspaceInput)
	page, err := service.SearchExecutionFiles(ctx, searcher, execution, "", query.Page{Size: 1})
	if err != nil || page.Total != 1 || len(page.Items) != 1 || page.Items[0].ArtifactRef != input.Ref || page.Next != "" {
		t.Fatalf("wrong runtime input catalog: %v", err)
	}
	stream, err := service.OpenExecutionArtifactTransfer(ctx, reader, execution.LeaseRef, execution.Fence, execution.Generation, input.Ref)
	if err != nil || stream.Reader.Close() != nil {
		t.Fatalf("runtime input unavailable: %v", err)
	}
	for _, file := range hidden {
		for _, purpose := range []string{runtimecontract.FilePurposeProject, runtimecontract.FilePurposeRunResult} {
			scope := runtimeFilesTestContext(t, claim, purpose)
			page, err := service.SearchExecutionFiles(ctx, searcher, scope, file.FileName, query.Page{Size: 1})
			if err != nil || page.Total != 0 || len(page.Items) != 0 || page.Next != "" {
				t.Fatalf("foreign file in %s runtime search: %v", purpose, err)
			}
		}
		if _, err := service.OpenExecutionArtifactTransfer(ctx, reader, execution.LeaseRef, execution.Fence, execution.Generation, file.Ref); !errors.Is(err, errs.ErrNotFound) {
			t.Fatalf("foreign file in runtime stream: %v", err)
		}
	}
}
