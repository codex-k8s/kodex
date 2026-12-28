package platform

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	platformrepo "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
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
	permissions := []string{"project.view", "agent.view", "agent.launch", "run.view", "workflow.view", "artifact.upload", "artifact.view", "artifact.download", "artifact.bind"}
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
	if _, err := service.Execute(ctx, command.Command{Kind: command.RestoreArtifact, Principal: admin, Mutation: value.Mutation{IdempotencyKey: "forbidden-restore", ExpectedVersion: &deleted.Version}, Payload: command.ArtifactLifecycleInput{ArtifactRef: deleted.Ref}}); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("foreign restore: %v", err)
	}
	execute(command.RestoreArtifact, owner, "restore", &deleted.Version, command.ArtifactLifecycleInput{ArtifactRef: deleted.Ref})
	agent := createLifecycleAgent(t, ctx, service, owner, project, "private-files-agent", "File analyst")
	enabled := execute(command.ChangeAgentCapability, owner, "delegate", &agent.Version, command.AgentBindingInput{AgentRef: agent.Ref, BindingRef: "platform.run.delegate", Enabled: true})
	execute(command.ChangeAgentCapability, owner, "files", &enabled.Agent.Version, command.AgentBindingInput{AgentRef: agent.Ref, BindingRef: "platform.artifact.manage", Enabled: true})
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
	draft := entity.WorkflowVersion{Name: "Shared files", CoordinatorAgentRef: agent.Ref, Concurrency: 1, TimeoutSeconds: 3600, ResultSchema: map[string]any{}, Steps: []entity.WorkflowStep{{Key: "review", Position: 1, Name: "Review", AgentRef: agent.Ref, Instructions: "Review files.", ExpectedResult: "Summary", TimeoutSeconds: 600}}}
	workflow := execute(command.CreateWorkflow, owner, "workflow", nil, command.WorkflowInput{ProjectRef: project, Name: draft.Name, CoordinatorAgentRef: agent.Ref, Draft: &draft}).Workflow
	workflow = execute(command.ValidateWorkflow, owner, "validate", &workflow.Version, command.WorkflowInput{Ref: workflow.Ref}).Workflow
	workflow = execute(command.PublishWorkflow, owner, "publish", &workflow.Version, command.WorkflowInput{Ref: workflow.Ref}).Workflow
	set := finalizedAttachmentSetRef(t, ctx, service, owner, project, "WORKFLOW_INPUT", "workflow-files", files[3].Ref)
	if _, err := service.GetArtifact(ctx, bob, files[3].Ref); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("unused finalized attachment: %v", err)
	}
	execute(command.LaunchRun, owner, "shared", nil, command.LaunchRunInput{ProjectRef: project, Target: entity.RunTarget{Type: "WORKFLOW", Ref: workflow.Ref}, Task: "Shared analysis", AttachmentSetRef: set})
	if _, err := service.GetArtifact(ctx, bob, files[3].Ref); err != nil {
		t.Fatalf("shared workflow attachment: %v", err)
	}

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
		execute(command.RevokeAccessBinding, owner, "room-revoke-download", &grant.Version, command.AccessBindingInput{BindingRef: grant.Ref})
		check(false)
	})
}
