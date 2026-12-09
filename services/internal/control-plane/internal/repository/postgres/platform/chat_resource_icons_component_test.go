package platform

import (
	"context"
	"errors"
	"testing"

	domainerrs "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	platformservice "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// testProjectAndWorkflowIcon proves versioned icon binding, exact readback, cross-project rejection,
// and independent removal through the component's real owner and PostgreSQL paths.
// testProjectAndWorkflowIcon проверяет версионную привязку, точное чтение, отказ чужому файлу
// и независимое удаление через владельца состояния и PostgreSQL компонентного контура.
func testProjectAndWorkflowIcon(t *testing.T, ctx context.Context, service *platformservice.Service, owner value.Principal, project entity.Project, coordinatorRef string, icon, foreign entity.Artifact) {
	t.Helper()
	path := "/api/v1/artifacts/" + icon.Ref + "/revisions/" + icon.CurrentRevisionRef + "/content?purpose=PREVIEW"
	_, err := service.Execute(ctx, command.Command{Kind: command.SetProjectIcon, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "project-icon-foreign", ExpectedVersion: &project.Version},
		Payload:  command.ProjectIconInput{ProjectRef: project.Ref, ArtifactRef: foreign.Ref}})
	if !errors.Is(err, domainerrs.ErrInvalid) {
		t.Fatalf("foreign icon result: %v", err)
	}
	mutation := command.Command{Kind: command.SetProjectIcon, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "project-icon-bind", ExpectedVersion: &project.Version},
		Payload:  command.ProjectIconInput{ProjectRef: project.Ref, ArtifactRef: icon.Ref}}
	bound, err := service.Execute(ctx, mutation)
	if err != nil || bound.Project == nil || bound.Project.IconContentPath != path || bound.Project.Version != project.Version+1 {
		t.Fatalf("bind project icon: project=%+v error=%v", bound.Project, err)
	}
	replay, err := service.Execute(ctx, mutation)
	if err != nil || replay.Project == nil || replay.Project.IconContentPath != path || replay.Project.Version != bound.Project.Version {
		t.Fatalf("replay project icon: project=%+v error=%v", replay.Project, err)
	}
	created, err := service.Execute(ctx, command.Command{Kind: command.CreateWorkflow, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "workflow-icon-create"},
		Payload:  command.WorkflowInput{ProjectRef: project.Ref, Name: "Icon fixture", CoordinatorAgentRef: coordinatorRef}})
	if err != nil || created.Workflow == nil {
		t.Fatalf("create workflow icon fixture: %v", err)
	}
	workflow := created.Workflow
	updated, err := service.Execute(ctx, command.Command{Kind: command.SetWorkflowIcon, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "workflow-icon-bind", ExpectedVersion: &workflow.Version},
		Payload:  command.WorkflowIconInput{ProjectRef: project.Ref, WorkflowRef: workflow.Ref, ArtifactRef: icon.Ref}})
	if err != nil || updated.Workflow == nil || updated.Workflow.IconContentPath != path || updated.Workflow.State != workflow.State {
		t.Fatalf("bind workflow icon: workflow=%+v error=%v", updated.Workflow, err)
	}
	removed, err := service.Execute(ctx, command.Command{Kind: command.SetProjectIcon, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "project-icon-remove", ExpectedVersion: &bound.Project.Version},
		Payload:  command.ProjectIconInput{ProjectRef: project.Ref}})
	if err != nil || removed.Project == nil || removed.Project.IconContentPath != "" {
		t.Fatalf("remove project icon: project=%+v error=%v", removed.Project, err)
	}
	loaded, err := service.GetWorkflow(ctx, owner, workflow.Ref)
	if err != nil || loaded.IconContentPath != path {
		t.Fatalf("load independent workflow icon: workflow=%+v error=%v", loaded, err)
	}
	cleared, err := service.Execute(ctx, command.Command{Kind: command.SetWorkflowIcon, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "workflow-icon-remove", ExpectedVersion: &updated.Workflow.Version},
		Payload:  command.WorkflowIconInput{ProjectRef: project.Ref, WorkflowRef: workflow.Ref}})
	if err != nil || cleared.Workflow == nil || cleared.Workflow.IconContentPath != "" {
		t.Fatalf("remove workflow icon: workflow=%+v error=%v", cleared.Workflow, err)
	}
}
