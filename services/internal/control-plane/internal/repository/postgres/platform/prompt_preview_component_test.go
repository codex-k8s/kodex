package platform

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	platformservice "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/platform"
	promptservice "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/prompt"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/query"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// testPromptContextPreview checks authoritative agent/stage preview pins, safe redaction, stable
// repeat digests and stale agent/context rejection, then exercises declared scope and
// variable-catalog consistency.
// testPromptContextPreview проверяет авторитетные привязки предпросмотра агента и этапа,
// безопасное скрытие значений, устойчивый дайджест повтора и отклонение устаревшего агента и
// контекста, затем согласованность объявленной области и каталога переменных.
func testPromptContextPreview(t *testing.T, ctx context.Context, repository *Repository) {
	t.Helper()
	service, owner := newProjectOwnerComponentService(t, ctx, repository)
	project, err := service.Execute(ctx, command.Command{Kind: command.CreateProject, Principal: owner, Mutation: value.Mutation{IdempotencyKey: "prompt-preview-project"}, Payload: command.ProjectInput{Name: "Preview project", Purpose: "Verify owner prompt context", Language: "en"}})
	if err != nil {
		t.Fatal(err)
	}
	agent := createLifecycleAgent(t, ctx, service, owner, project.Project.Ref, "prompt-preview-agent", "Preview agent")
	context := query.PromptPreviewContext{ExpectedAgentVersion: agent.Version}
	readOwner, err := repository.ResolvePrincipal(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	current, err := repository.resolveScope(ctx, readOwner)
	if err != nil {
		t.Fatal(err)
	}
	var organizationName string
	if err := repository.pool.QueryRow(ctx, `SELECT name FROM control_plane.organizations WHERE id=$1::uuid`, current.organizationID).Scan(&organizationName); err != nil || organizationName == "" {
		t.Fatal("fixture organization name is unavailable")
	}
	t.Run("agent organization name", func(t *testing.T) {
		testProspectiveOrganizationName(t, ctx, repository, service, owner, "AGENT", agent.Ref, context, current.organizationRef, organizationName)
	})
	previewContext := context
	previewContext.Task = "literal-first-line\n{{.agent.name}} {{task_message}}"
	employee, err := service.PreviewPromptTemplateWithContext(ctx, owner, promptservice.EmployeeTemplate("en"), "AGENT", agent.Ref, false, previewContext, "")
	if err != nil || !employee.Complete || strings.Count(employee.Prompt, "literal-first-line") != 1 || !strings.Contains(employee.Prompt, "Preview agent") || strings.Contains(employee.Prompt, "runtime-result-guidance") {
		t.Fatalf("employee preview mismatch: %v", err)
	}
	first, err := service.PreviewPromptTemplateWithContext(ctx, owner, `Agent {{.agent.name}} {{slot "PURPOSE"}}`, "AGENT", agent.Ref, false, context, "")
	if err != nil || first.ServiceTemplateRevision != promptservice.ServiceTemplateRevision || first.ContextPin.AgentRef != agent.Ref || first.ContextPin.RuntimeConfigurationRef == "" {
		t.Fatalf("agent preview: %#v err=%v", first.ContextPin, err)
	}
	second, err := service.PreviewPromptTemplateWithContext(ctx, owner, `Agent {{.agent.name}} {{slot "PURPOSE"}}`, "AGENT", agent.Ref, false, context, first.ContextPin.Digest)
	if err != nil || first.Digest != second.Digest {
		t.Fatalf("repeat preview: %v", err)
	}
	if strings.Contains(first.SafePrompt, "Preview agent") {
		t.Fatal("safe preview leaked agent value")
	}
	if _, err := service.PreviewPromptTemplateWithContext(ctx, owner, "Agent", "AGENT", agent.Ref, false, context, strings.Repeat("f", 64)); !errors.Is(err, errs.ErrVersionMismatch) {
		t.Fatalf("stale context accepted: %v", err)
	}
	agentVersion := agent.Version
	updated, err := service.Execute(ctx, command.Command{Kind: command.UpdateAgent, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "prompt-preview-agent-update", ExpectedVersion: &agentVersion},
		Payload: command.AgentInput{Ref: agent.Ref, Name: agent.Name, Purpose: agent.Purpose + " after revision", RoleDescription: agent.RoleDescription,
			RoleDefinitionRef: agent.RoleDefinitionRef, RuntimeRef: agent.RuntimeKey, Enabled: agent.Enabled}})
	if err != nil || updated.Agent == nil || updated.Agent.Version <= agent.Version {
		t.Fatalf("update preview agent revision: result=%#v err=%v", updated.Agent, err)
	}
	if _, err := service.PreviewPromptTemplateWithContext(ctx, owner, "Agent", "AGENT", agent.Ref, false, context, ""); !errors.Is(err, errs.ErrVersionMismatch) {
		t.Fatalf("preview accepted the prior agent revision: %v", err)
	}
	context.ExpectedAgentVersion = updated.Agent.Version
	afterRevision, err := service.PreviewPromptTemplateWithContext(ctx, owner, `Agent {{.agent.name}} {{slot "PURPOSE"}}`, "AGENT", agent.Ref, false, context, "")
	if err != nil || afterRevision.ContextPin.AgentVersion != updated.Agent.Version || afterRevision.ContextPin.Digest == first.ContextPin.Digest {
		t.Fatalf("preview did not re-pin updated agent revision: pin=%#v err=%v", afterRevision.ContextPin, err)
	}
	draft := entity.WorkflowVersion{Name: "Preview workflow", Purpose: "Verify rendered stage", CoordinatorAgentRef: agent.Ref, VersionNumber: 1, Concurrency: 1, TimeoutSeconds: 3600, CompletionCriteria: "A bounded result", ResultSchema: map[string]any{},
		Steps: []entity.WorkflowStep{{Key: "analyze", Position: 1, Name: "Analyze", AgentRef: agent.Ref, Instructions: "Analyze {{.project.name}}.", ExpectedResult: "Result by {{.agent.name}}.", TimeoutSeconds: 900}}}
	created, err := service.Execute(ctx, command.Command{Kind: command.CreateWorkflow, Principal: owner, Mutation: value.Mutation{IdempotencyKey: "prompt-preview-workflow"}, Payload: command.WorkflowInput{ProjectRef: project.Project.Ref, Name: draft.Name, Purpose: draft.Purpose, CoordinatorAgentRef: agent.Ref, Draft: &draft}})
	if err != nil {
		t.Fatal(err)
	}
	stageContext := query.PromptPreviewContext{WorkflowRevisionRef: created.Workflow.Draft.Ref, WorkflowStageKey: "analyze", ExpectedWorkflowVersion: created.Workflow.Version}
	t.Run("workflow stage organization name", func(t *testing.T) {
		testProspectiveOrganizationName(t, ctx, repository, service, owner, "WORKFLOW_STAGE", created.Workflow.Ref, stageContext, current.organizationRef, organizationName)
	})
	stage, err := service.PreviewPromptTemplateWithContext(ctx, owner, `{{slot "PURPOSE"}} {{slot "EXPECTED_RESULT"}}`, "WORKFLOW_STAGE", created.Workflow.Ref, false, stageContext, "")
	if err != nil || !strings.Contains(stage.Prompt, "Analyze Preview project.") || !strings.Contains(stage.Prompt, "Result by Preview agent.") || stage.ContextPin.WorkflowStageKey != "analyze" {
		t.Fatalf("stage preview: prompt=%q err=%v", stage.Prompt, err)
	}
	if strings.Contains(stage.SafePrompt, "Preview project") {
		t.Fatal("stage safe preview leaked contextual value")
	}
	stageContext.AgentRef = "agt_missingpreview"
	if _, err := service.PreviewPromptTemplateWithContext(ctx, owner, "Agent", "WORKFLOW_STAGE", created.Workflow.Ref, false, stageContext, ""); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("foreign stage agent accepted: %v", err)
	}
	staleScope := testPromptDeclaredScope(t, ctx, service, owner, agent)
	testPromptVariableContextPin(t, ctx, repository, service, owner, agent.Ref)
	version := staleScope.ManagedConfiguration.Version
	_, err = service.Execute(ctx, command.Command{Kind: command.ValidatePromptTemplateDraft, Principal: owner, Mutation: value.Mutation{IdempotencyKey: "prompt-scoped-stale", ExpectedVersion: &version},
		Payload: command.ManagedConfigurationInput{ConfigurationRef: staleScope.ManagedConfiguration.Ref, RevisionRef: staleScope.ManagedRevision.Ref}})
	if !errors.Is(err, errs.ErrVersionMismatch) {
		t.Fatalf("stale declared scope was accepted: %v", err)
	}
}

// testProspectiveOrganizationName checks organization identity agrees across owner snapshot,
// variable availability, canonical rendered sections and context digest, rejecting foreign project
// and stale preview pins.
// testProspectiveOrganizationName проверяет совпадение идентичности организации в снимке
// владельца, доступности переменной, канонических разделах результата и дайджесте контекста,
// отклоняя чужой проект и устаревшие привязки предпросмотра.
func testProspectiveOrganizationName(t *testing.T, ctx context.Context, repository *Repository, service *platformservice.Service, owner value.Principal, kind, ref string, selection query.PromptPreviewContext, organizationRef, organizationName string) {
	t.Helper()
	readOwner, err := repository.ResolvePrincipal(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := repository.GetPromptPreviewContextSnapshot(ctx, readOwner, kind, ref, selection)
	if err != nil || snapshot.Variables["organization.name"] != organizationName || snapshot.Variables["organization.ref"] != organizationRef {
		t.Fatal("prospective snapshot does not contain the authoritative organization identity")
	}
	filter := query.Filter{Query: "organization.name", Page: query.Page{Size: 100}, TemplateContext: &query.TemplateVariableContext{TargetKind: kind, TargetRef: ref, Preview: selection}}
	catalog, err := service.ListPromptContextVariables(ctx, owner, filter)
	if err != nil || len(catalog.Variables) != 1 || catalog.Variables[0].Name != "organization.name" || !catalog.Variables[0].Available || catalog.Variables[0].Reason != variableAvailable {
		t.Fatal("prospective catalog does not advertise the authoritative organization name")
	}
	preview, err := service.PreviewPromptTemplateWithContext(ctx, owner, `Organization {{.organization.name}}`, kind, ref, false, selection, catalog.ContextPin.Digest)
	if err != nil || !preview.Complete || len(preview.Diagnostics) != 0 || preview.ContextPin.Digest != catalog.ContextPin.Digest {
		t.Fatal("organization name preview does not match the catalog pin")
	}
	var rendered struct {
		Sections []struct{ Content string } `json:"sections"`
	}
	if json.Unmarshal([]byte(preview.Prompt), &rendered) != nil {
		t.Fatal("organization name preview is not a canonical JSON envelope")
	}
	found := false
	for _, section := range rendered.Sections {
		if section.Content == "Organization "+organizationName {
			found = true
		}
	}
	if !found {
		t.Fatal("organization name was not rendered from the authoritative snapshot")
	}
	filter.ProjectRef = "prj_foreignpreview"
	if _, err := service.ListPromptContextVariables(ctx, owner, filter); !errors.Is(err, errs.ErrNotFound) {
		t.Fatal("organization name catalog accepted a foreign project")
	}
	if _, err := service.PreviewPromptTemplateWithContext(ctx, owner, `Organization {{.organization.name}}`, kind, ref, false, selection, strings.Repeat("f", 64)); !errors.Is(err, errs.ErrVersionMismatch) {
		t.Fatal("organization name preview accepted a stale context pin")
	}
}

// testPromptDeclaredScope publishes a template with an unchanged declared target pin, creates a
// fresh draft and checks unavailable file scope is rejected while permitted deferred
// run/continuation variables remain publishable.
// testPromptDeclaredScope публикует шаблон с неизменной объявленной привязкой цели, создаёт свежий
// черновик и проверяет запрет недоступной файловой области при допустимости публикации разрешённых
// отложенных переменных Run и продолжения.
func testPromptDeclaredScope(t *testing.T, ctx context.Context, service *platformservice.Service, owner value.Principal, agent entity.Agent) command.Result {
	t.Helper()
	draft, err := service.Execute(ctx, command.Command{Kind: command.CreatePromptTemplateDraft, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "prompt-scoped-draft"}, Payload: command.ManagedConfigurationInput{ProjectRef: agent.ProjectRef, Name: "Contextual instructions", ContentFormat: "TEXT", Content: promptservice.EmployeeTemplate("en"),
			PromptScope: &command.PromptTemplateScopeInput{TargetKind: "AGENT", TargetRef: agent.Ref, TemplateKind: "INSTRUCTIONS"}}})
	if err != nil || draft.ManagedRevision == nil || draft.ManagedRevision.PromptScope == nil {
		t.Fatalf("create declared prompt scope: %v", err)
	}
	version := draft.ManagedConfiguration.Version
	validated, err := service.Execute(ctx, command.Command{Kind: command.ValidatePromptTemplateDraft, Principal: owner, Mutation: value.Mutation{IdempotencyKey: "prompt-scoped-validate", ExpectedVersion: &version},
		Payload: command.ManagedConfigurationInput{ConfigurationRef: draft.ManagedConfiguration.Ref, RevisionRef: draft.ManagedRevision.Ref}})
	if err != nil || validated.ManagedRevision == nil || validated.ManagedRevision.State != "VALID" || validated.ManagedRevision.PromptScope == nil {
		t.Fatalf("validate declared prompt scope: %v", err)
	}
	version = validated.ManagedConfiguration.Version
	published, err := executePromptPublicationFixture(t, ctx, service, command.Command{Kind: command.PublishPromptTemplateDraft, Principal: owner, Mutation: value.Mutation{IdempotencyKey: "prompt-scoped-publish", ExpectedVersion: &version},
		Payload: command.ManagedConfigurationInput{ConfigurationRef: draft.ManagedConfiguration.Ref, RevisionRef: draft.ManagedRevision.Ref}})
	if err != nil || published.ManagedRevision == nil || published.ManagedRevision.PromptScope == nil || published.ManagedRevision.PromptScope.ContextPin.Digest != draft.ManagedRevision.PromptScope.ContextPin.Digest {
		t.Fatalf("publish changed declared scope: %v", err)
	}
	version = published.ManagedConfiguration.Version
	saved, err := service.Execute(ctx, command.Command{Kind: command.CreatePromptTemplateDraft, Principal: owner, Mutation: value.Mutation{IdempotencyKey: "prompt-scoped-new-draft", ExpectedVersion: &version},
		Payload: command.ManagedConfigurationInput{ConfigurationRef: published.ManagedConfiguration.Ref, ProjectRef: agent.ProjectRef, Name: "Contextual instructions", ContentFormat: "TEXT", Content: "Updated instructions with declared context.",
			PromptScope: &command.PromptTemplateScopeInput{TargetKind: "AGENT", TargetRef: agent.Ref, TemplateKind: "INSTRUCTIONS"}}})
	if err != nil || saved.ManagedRevision == nil {
		t.Fatalf("save fresh declared scope: %v", err)
	}
	for _, test := range []struct{ key, content, state, kind string }{
		{"missing-task", `Missing`, "INVALID", "INSTRUCTIONS"},
		{"files", `{{.project.files_count}} {{task_message}}`, "INVALID", "INSTRUCTIONS"},
		{"late", `Run {{.run.ref}} {{task_message}}`, "VALID", "INSTRUCTIONS"},
		{"continuation", `Continue {{.turn.ref}}`, "VALID", "CONTINUATION"},
	} {
		created, err := service.Execute(ctx, command.Command{Kind: command.CreatePromptTemplateDraft, Principal: owner, Mutation: value.Mutation{IdempotencyKey: "prompt-scope-availability-" + test.key}, Payload: command.ManagedConfigurationInput{ProjectRef: agent.ProjectRef, Name: "Scope " + test.key, ContentFormat: "TEXT", Content: test.content, PromptScope: &command.PromptTemplateScopeInput{TargetKind: "AGENT", TargetRef: agent.Ref, TemplateKind: test.kind}}})
		if err != nil {
			t.Fatal(err)
		}
		payload := command.ManagedConfigurationInput{ConfigurationRef: created.ManagedConfiguration.Ref, RevisionRef: created.ManagedRevision.Ref}
		checked, err := service.Execute(ctx, command.Command{Kind: command.ValidatePromptTemplateDraft, Principal: owner, Mutation: value.Mutation{IdempotencyKey: "prompt-scope-check-" + test.key, ExpectedVersion: &created.ManagedConfiguration.Version}, Payload: payload})
		if err != nil || checked.ManagedRevision == nil || checked.ManagedRevision.State != test.state || len(checked.ManagedRevision.ValidationDiagnostics) == 0 {
			t.Fatalf("scope availability %s: state=%v err=%v", test.key, checked.ManagedRevision, err)
		}
		published, err := executePromptPublicationFixture(t, ctx, service, command.Command{Kind: command.PublishPromptTemplateDraft, Principal: owner, Mutation: value.Mutation{IdempotencyKey: "prompt-scope-publish-" + test.key, ExpectedVersion: &checked.ManagedConfiguration.Version}, Payload: payload})
		if test.state == "INVALID" {
			if !errors.Is(err, errs.ErrConflict) {
				t.Fatalf("unavailable scope published: %v", err)
			}
		} else if err != nil || published.ManagedRevision == nil || published.ManagedRevision.State != "PUBLISHED" {
			t.Fatalf("valid late runtime scope did not publish: %v", err)
		}
	}
	return saved
}

// testPromptVariableContextPin checks variable pages share one target digest, reject changed
// query/agent cursors or explicit stale pins and keep unselected file families unavailable.
// testPromptVariableContextPin проверяет общий дайджест цели у страниц переменных, отклонение
// курсора после смены запроса и агента либо явной устаревшей привязки и недоступность невыбранных
// семейств файлов.
func testPromptVariableContextPin(t *testing.T, ctx context.Context, repository *Repository, service *platformservice.Service, owner value.Principal, agentRef string) {
	t.Helper()
	filter := query.Filter{Page: query.Page{Size: 1}, TemplateContext: &query.TemplateVariableContext{TargetKind: "AGENT", TargetRef: agentRef}}
	first, err := service.ListPromptContextVariables(ctx, owner, filter)
	if err != nil || len(first.Variables) != 1 || first.Total < 30 || first.ContextPin.Digest == "" || first.NextPageToken == "" {
		t.Fatalf("context catalog: %v", err)
	}
	filter.Page.Token = first.NextPageToken
	second, err := service.ListPromptContextVariables(ctx, owner, filter)
	if err != nil || len(second.Variables) != 1 || second.Variables[0].Name == first.Variables[0].Name || second.Total != first.Total || second.ContextPin.Digest != first.ContextPin.Digest {
		t.Fatalf("context catalog next page: %v", err)
	}
	filter.Query = "files"
	if _, err := service.ListPromptContextVariables(ctx, owner, filter); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("changed query reused cursor: %v", err)
	}
	filter.Page = query.Page{Size: 100}
	files, err := service.ListPromptContextVariables(ctx, owner, filter)
	if err != nil || len(files.Variables) == 0 {
		t.Fatalf("file catalog: %v", err)
	}
	for _, item := range files.Variables {
		if item.Available {
			t.Fatalf("unselected file family available: %s", item.Name)
		}
	}
	filter.Query = ""
	filter.Page = query.Page{Size: 1, Token: first.NextPageToken}
	if _, err := repository.pool.Exec(ctx, `UPDATE control_plane.agents SET version=version+1 WHERE ref=$1`, agentRef); err != nil {
		t.Fatal(err)
	}
	if _, err := service.ListPromptContextVariables(ctx, owner, filter); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("changed agent reused catalog cursor: %v", err)
	}
	filter.Page.Token = ""
	filter.TemplateContext.ExpectedContextDigest = first.ContextPin.Digest
	if _, err := service.ListPromptContextVariables(ctx, owner, filter); !errors.Is(err, errs.ErrVersionMismatch) {
		t.Fatalf("changed agent reused explicit pin: %v", err)
	}
}
