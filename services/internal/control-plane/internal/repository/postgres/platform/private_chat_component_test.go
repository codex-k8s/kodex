package platform

import (
	"context"
	"errors"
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

// TestPrivateAgentChatComponent checks that project-wide run visibility preserves shared
// workflows but cannot expose a member's personal chat to the organization owner.
// TestPrivateAgentChatComponent проверяет, что право просмотра запусков проекта сохраняет
// доступ к общим процессам, но не открывает владельцу организации личный чат участника.
func TestPrivateAgentChatComponent(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	pool := newIsolatedAssistantComponentPool(t, ctx)
	defer pool.Close()
	repository := newSyntheticRuntimeComponentRepository(t, ctx, pool)
	configureComponentArtifactScanner(t, repository)
	seedObservedCatalogFixture(t, ctx, repository)
	service, owner := newProjectOwnerComponentService(t, ctx, repository)
	execute := newComponentCommandExecutor(t, ctx, service, "chat-privacy-")
	project := execute(command.CreateProject, owner, "project", nil, command.ProjectInput{Name: "Chat privacy", Language: "en"}).Project
	agent := createLifecycleAgent(t, ctx, service, owner, project.Ref, "chat-privacy-agent", "Project analyst")
	updated := execute(command.ChangeAgentCapability, owner, "delegate", &agent.Version, command.AgentBindingInput{
		AgentRef: agent.Ref, BindingRef: "platform.run.delegate", Enabled: true,
	})
	execute(command.ChangeAgentCapability, owner, "files", &updated.Agent.Version, command.AgentBindingInput{
		AgentRef: agent.Ref, BindingRef: "platform.artifact.manage", Enabled: true,
	})
	member, _ := previewAuthorityActor(t, ctx, repository, service, owner, "chat-privacy-member",
		[]string{"project.view", "agent.view", "agent.launch", "run.view", "workflow.view", "artifact.upload", "artifact.view", "artifact.download", "artifact.bind"},
		entity.AccessScope{Kind: "PROJECT", ProjectRef: project.Ref})
	file, err := service.UploadArtifact(ctx, member, value.Mutation{IdempotencyKey: "private-file"}, platformrepo.ArtifactUpload{
		ProjectRef: project.Ref, FileName: "input.txt", MediaType: "text/plain", SizeBytes: 4, Reader: strings.NewReader("safe"),
	})
	if err != nil {
		t.Fatal(err)
	}
	set := finalizedAttachmentSetRef(t, ctx, service, member, project.Ref, "RUN_INPUT", "private-input", file.Ref)
	private := execute(command.LaunchRun, member, "personal", nil, command.LaunchRunInput{
		ProjectRef: project.Ref, Target: entity.RunTarget{Type: "AGENT", Ref: agent.Ref}, Task: "Personal analysis", AttachmentSetRef: set,
	}).Run
	more, err := service.UploadArtifact(ctx, member, value.Mutation{IdempotencyKey: "private-followup-file"}, platformrepo.ArtifactUpload{
		ProjectRef: project.Ref, FileName: "second.txt", MediaType: "text/plain", SizeBytes: 4, Reader: strings.NewReader("more"),
	})
	if err != nil {
		t.Fatal(err)
	}
	follow := finalizedAttachmentSetRef(t, ctx, service, member, project.Ref, "SESSION_TURN", "private-followup", more.Ref)
	if _, err = service.SendWorkMessage(ctx, member, value.Mutation{IdempotencyKey: "private-followup-message"}, platformrepo.WorkMessageInput{RunRef: private.Ref, Mode: "QUEUE", SessionRefs: []string{private.SessionRef}, AttachmentSetRef: follow}); err != nil {
		t.Fatalf("send private file: %v", err)
	}
	for _, attachment := range []entity.Artifact{file, more} {
		if _, err := service.GetArtifact(ctx, owner, attachment.Ref); !errors.Is(err, errs.ErrNotFound) {
			t.Fatalf("private attachment disclosed to owner: %v", err)
		}
		if _, err := service.GetArtifact(ctx, member, attachment.Ref); err != nil {
			t.Fatalf("author cannot read attachment: %v", err)
		}
	}
	if _, err := service.GetRun(ctx, owner, private.Ref); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("private run disclosed to owner: %v", err)
	}
	if _, _, _, err := service.ListLogicalWorks(ctx, owner, query.Filter{ProjectRef: project.Ref, ResourceRef: private.Ref}); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("private chat disclosed by work reference: %v", err)
	}
	if run, err := service.GetRun(ctx, member, private.Ref); err != nil || run.Ref != private.Ref || run.Source != "CONTROL_CENTER" {
		t.Fatalf("author cannot read personal run: %v", err)
	}
	if _, _, _, err := service.ListRunEvents(ctx, owner, query.Filter{ResourceRef: private.Ref, Page: query.Page{Size: 10}}); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("private events disclosed to owner: %v", err)
	}
	if events, _, err := service.ListAuditEvents(ctx, owner, query.Filter{ResourceRef: private.Ref, Page: query.Page{Size: 10}}); err != nil || len(events) != 0 {
		t.Fatalf("audit exposed another user's chat: count=%d err=%v", len(events), err)
	}
	card, err := service.GetAgent(ctx, owner, agent.Ref)
	if err != nil || card.CurrentRunRef != "" {
		t.Fatalf("agent card disclosed another user's run: %v", err)
	}
	_, err = service.Execute(ctx, command.Command{
		Kind: command.LaunchRun, Principal: owner, Mutation: value.Mutation{IdempotencyKey: "chat-other-user"},
		Payload: command.LaunchRunInput{ProjectRef: project.Ref, Target: private.Target, Task: "New message", SessionRef: private.SessionRef},
	})
	if !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("private session accepted another actor: %v", err)
	}
	draft := entity.WorkflowVersion{
		Name: "Shared review", CoordinatorAgentRef: agent.Ref, Concurrency: 1, TimeoutSeconds: 3600, ResultSchema: map[string]any{},
		Steps: []entity.WorkflowStep{{Key: "review", Position: 1, Name: "Review", AgentRef: agent.Ref, Instructions: "Review project data.", ExpectedResult: "Summary", TimeoutSeconds: 600}},
	}
	workflow := execute(command.CreateWorkflow, owner, "workflow", nil, command.WorkflowInput{
		ProjectRef: project.Ref, Name: draft.Name, CoordinatorAgentRef: agent.Ref, Draft: &draft,
	}).Workflow
	workflow = execute(command.ValidateWorkflow, owner, "validate", &workflow.Version, command.WorkflowInput{Ref: workflow.Ref}).Workflow
	workflow = execute(command.PublishWorkflow, owner, "publish", &workflow.Version, command.WorkflowInput{Ref: workflow.Ref}).Workflow
	shared := execute(command.LaunchRun, owner, "shared", nil, command.LaunchRunInput{
		ProjectRef: project.Ref, Target: entity.RunTarget{Type: "WORKFLOW", Ref: workflow.Ref}, Task: "Shared analysis",
	}).Run
	other := execute(command.CreateProject, owner, "other-project", nil, command.ProjectInput{Name: "Chat privacy second", Language: "en"}).Project
	for _, test := range []struct {
		actor    value.Principal
		want     int64
		projects int
	}{{owner, 1, 2}, {member, 2, 1}} {
		if run, err := service.GetRun(ctx, test.actor, shared.Ref); err != nil || run.Ref != shared.Ref {
			t.Fatalf("shared workflow unavailable: %v", err)
		}
		cards, _, _, err := service.ListProjects(ctx, test.actor, query.Filter{Query: "Chat privacy", Page: query.Page{Size: 10}})
		if err != nil || len(cards) != test.projects {
			t.Fatalf("unexpected project coverage: count=%d err=%v", len(cards), err)
		}
		counts := make(map[string]int32)
		for _, card := range cards {
			counts[card.Ref] = card.ActiveRunCount
		}
		if count, ok := counts[other.Ref]; int64(counts[project.Ref]) != test.want || ok != (test.projects == 2) || count != 0 {
			t.Fatalf("project cards mixed private and shared runs: want=%d got=%d", test.want, counts[project.Ref])
		}
		filter := query.Filter{ProjectRef: project.Ref, Page: query.Page{Size: 10}}
		runs, total, _, err := service.ListRuns(ctx, test.actor, filter)
		if err != nil || total != test.want || int64(len(runs)) != test.want || (test.want == 1 && runs[0].Ref != shared.Ref) {
			t.Fatalf("run catalog: count=%d total=%d want=%d err=%v", len(runs), total, test.want, err)
		}
		works, total, _, err := service.ListLogicalWorks(ctx, test.actor, filter)
		if err != nil || total != test.want || int64(len(works)) != test.want || (test.want == 1 && works[0].RootRunRef != shared.Ref) {
			t.Fatalf("chat catalog: count=%d total=%d want=%d err=%v", len(works), total, test.want, err)
		}
	}
}
