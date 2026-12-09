package platform

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"testing"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	platformservice "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/jackc/pgx/v5"
)

// queryAssistantWorkflowFrontierPins reads the exact root workflow publication spec and original
// input under the fixture organization/Run pins.
// queryAssistantWorkflowFrontierPins читает точную спецификацию публикации корневого workflow и
// исходный вход с привязками тестовой организации и Run.
//
//go:embed testdata/sql/assistant_workflow_frontier_pins.sql
var queryAssistantWorkflowFrontierPins string

// testAssistantWorkflowFrontier checks hydrated normalized workflow updates preserve the original
// frontier, reject forged/stale After and OCC, and leave already launched root
// graph/publication/input immutable after a new publication.
// testAssistantWorkflowFrontier проверяет сохранение исходной границы графа нормализованным
// обновлением workflow после hydration, отклонение поддельного и устаревшего After и OCC и
// неизменность уже запущенных корневого графа, публикации и входа после новой публикации.
func testAssistantWorkflowFrontier(t *testing.T, ctx context.Context, repository *Repository, service *platformservice.Service, owner value.Principal, projectRef, agentRef string) {
	t.Helper()
	draft, _, updated := assistantWorkflowFrontierFixture(t)
	draft.CoordinatorAgentRef = agentRef
	for index := range draft.Steps {
		draft.Steps[index].AgentRef = agentRef
	}
	for _, raw := range updated {
		raw.(map[string]any)["agentRef"] = agentRef
	}
	execute := func(kind command.Kind, key string, payload any, version *int64) command.Result {
		t.Helper()
		result, err := service.Execute(ctx, command.Command{Kind: kind, Principal: owner, Mutation: value.Mutation{IdempotencyKey: "frontier-" + key, ExpectedVersion: version}, Payload: payload})
		if err != nil {
			t.Fatalf("%s: %v", kind, err)
		}
		return result
	}
	workflow := execute(command.CreateWorkflow, "create", command.WorkflowInput{ProjectRef: projectRef, Name: draft.Name, Purpose: draft.Purpose, CoordinatorAgentRef: agentRef, Draft: &draft}, nil).Workflow
	workflow = execute(command.ValidateWorkflow, "validate-original", command.WorkflowInput{Ref: workflow.Ref}, &workflow.Version).Workflow
	workflow = execute(command.PublishWorkflow, "publish-original", command.WorkflowInput{Ref: workflow.Ref}, &workflow.Version).Workflow
	root := execute(command.LaunchRun, "original-root", command.LaunchRunInput{ProjectRef: projectRef, Target: entity.RunTarget{Type: "WORKFLOW", Ref: workflow.Ref}, Task: "Preserve original published graph", Input: map[string]any{"field-001": "Issue", "field-002": "Purpose", "field-003": "Repository", "field-004": "Constraints"}}, nil).Run
	defer func() {
		current, err := service.GetRun(ctx, owner, root.Ref)
		if err != nil {
			t.Error("read synthetic root for cleanup")
			return
		}
		if _, err := service.Execute(ctx, command.Command{Kind: command.CancelRun, Principal: owner, Mutation: value.Mutation{IdempotencyKey: "frontier-cleanup", ExpectedVersion: &current.Version}, Payload: command.RunCommandInput{RunRef: root.Ref}}); err != nil {
			t.Error("cancel synthetic root")
		}
	}()
	oldRun, oldGraph, err := service.GetRunGraph(ctx, owner, root.Ref)
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := repository.ResolvePrincipal(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	actorScope, err := repository.resolveScope(ctx, resolved)
	if err != nil {
		t.Fatal(err)
	}
	readPins := func() (string, []byte, []byte) {
		t.Helper()
		var versionRef string
		var spec, input []byte
		if err := repository.pool.QueryRow(ctx, queryAssistantWorkflowFrontierPins, pgx.StrictNamedArgs{"organization_id": actorScope.organizationID, "run_ref": root.Ref}).Scan(&versionRef, &spec, &input); err != nil {
			t.Fatal("read exact historical workflow pins")
		}
		return versionRef, spec, input
	}
	oldVersionRef, oldSpec, oldInput := readPins()
	if oldVersionRef != workflow.Published.Ref {
		t.Fatal("root did not pin the original published workflow")
	}
	recipeOperation := entity.AssistantPlanOperation{
		Key: "launch-frontier", Type: "LAUNCH_RUN", Action: "EXECUTE", Selected: true,
		Title: "Synthetic published recipe", Summary: "Confirm the displayed publication",
		Target: entity.AssistantPlanTarget{Kind: "WORKFLOW", Ref: workflow.Ref, Name: workflow.Name},
		Parameters: map[string]any{
			"projectRef": projectRef, "targetType": "WORKFLOW", "targetRef": workflow.Ref,
			"title": "Synthetic workflow recipe", "task": "Check the pinned publication",
			"input":                              map[string]any{"field-001": "Issue", "field-002": "Purpose", "field-003": "Repository", "field-004": "Constraints"},
			assistantWorkflowLaunchRevisionField: "wfv_forged01", assistantWorkflowLaunchCoordinatorField: "agt_forged01",
		},
		Before: map[string]any{}, After: map[string]any{},
	}
	readRecipe := func(wantRevision string) command.Command {
		t.Helper()
		normalized, err := normalizeAssistantOperation(recipeOperation)
		if err != nil {
			t.Fatal(err)
		}
		launch, err := assistantRun(normalized.Input)
		if err != nil {
			t.Fatal(err)
		}
		// Подготовка рецепта выполняется в транзакции записи и блокирует выбранный проект.
		tx, err := repository.pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback(ctx) }()
		recipe, err := pinAssistantWorkflowLaunch(ctx, tx, actorScope, normalized, launch)
		if err != nil {
			t.Fatalf("pin published workflow for the recipe: %v", err)
		}
		for _, values := range []map[string]any{recipe.Parameters, recipe.After, recipe.Input} {
			if assistantString(values, assistantWorkflowLaunchRevisionField) != wantRevision ||
				assistantString(values, assistantWorkflowLaunchCoordinatorField) != agentRef {
				t.Fatal("recipe did not replace untrusted locators with the published workflow and coordinator")
			}
		}
		planned, err := assistantOperationCommand(recipe)
		if err != nil {
			t.Fatal(err)
		}
		return planned
	}
	pinnedRecipe := readRecipe(oldVersionRef)
	read := func(operation entity.AssistantPlanOperation, hydrate bool) (entity.AssistantPlanOperation, bool) {
		t.Helper()
		tx, err := repository.pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback(ctx) }()
		if hydrate {
			operation, err = repository.hydrateAssistantWorkflowOperation(ctx, tx, actorScope, projectRef, operation)
			if err != nil {
				t.Fatal(err)
			}
		}
		matches, err := repository.assistantWorkflowUpdateSnapshotMatches(ctx, tx, actorScope, projectRef, operation)
		if err != nil {
			t.Fatal(err)
		}
		return operation, matches
	}
	operation, matches := read(entity.AssistantPlanOperation{Type: "UPDATE_WORKFLOW", Key: "frontier-update", Title: "Add architectural peers", Summary: "Preserve every original edge", Parameters: map[string]any{"workflowRef": workflow.Ref, "steps": updated}}, true)
	if !matches {
		t.Fatal("fresh normalized After rejected")
	}
	forged := operation
	forged.After = nil
	raw, _ := json.Marshal(operation.After)
	if json.Unmarshal(raw, &forged.After) != nil {
		t.Fatal("copy normalized After")
	}
	forged.After["draft"].(map[string]any)["Steps"].([]any)[0].(map[string]any)["DependsOn"] = []any{"step-039"}
	if _, matches := read(forged, false); matches {
		t.Fatal("forged After accepted")
	}
	operation, err = normalizeAssistantOperation(operation)
	if err != nil {
		t.Fatal(err)
	}
	mapped, err := assistantOperationCommand(operation)
	if err != nil {
		t.Fatal(err)
	}
	mapped.Principal, mapped.Mutation.IdempotencyKey = owner, "frontier-apply"
	invalid := mapped
	invalid.Mutation.IdempotencyKey = "frontier-duplicate-capability"
	invalidPayload := mapped.Payload.(command.WorkflowInput)
	invalidDraft := *invalidPayload.Draft
	invalidDraft.Steps = append([]entity.WorkflowStep{}, invalidDraft.Steps...)
	invalidDraft.Steps[0].RequiredCapabilityKeys = []string{"platform.artifact.manage", "platform.artifact.manage"}
	invalidPayload.Draft = &invalidDraft
	invalid.Payload = invalidPayload
	for range 2 {
		if _, err := service.Execute(ctx, invalid); !errors.Is(err, errs.ErrInvalid) {
			t.Fatalf("duplicate capability mutation was not rejected before persistence: %v", err)
		}
	}
	unchanged, err := service.GetWorkflow(ctx, owner, workflow.Ref)
	if err != nil || unchanged.Draft == nil || unchanged.Version != workflow.Version || !assistantJSONEqual(*unchanged.Draft, *workflow.Draft) {
		t.Fatal("rejected duplicate capability changed workflow state", err)
	}
	applied, err := service.Execute(ctx, mapped)
	if err != nil || applied.Workflow == nil || applied.Workflow.Draft == nil {
		t.Fatalf("apply normalized workflow: %v", err)
	}
	assertAssistantWorkflowFrontier(t, draft, *applied.Workflow.Draft)
	if !assistantJSONEqual(operation.After["draft"], *applied.Workflow.Draft) {
		persisted := map[string]any{}
		raw, _ := json.Marshal(applied.Workflow.Draft)
		_ = json.Unmarshal(raw, &persisted)
		for key, expected := range operation.After["draft"].(map[string]any) {
			if !assistantJSONEqual(expected, persisted[key]) {
				t.Errorf("persisted draft field differs from normalized After: %s", key)
			}
		}
		t.Fatal("persisted draft differs from normalized After")
	}
	if _, matches := read(operation, false); matches {
		t.Fatal("stale snapshot remained eligible")
	}
	mapped.Mutation.IdempotencyKey = "frontier-stale-apply"
	if _, err := service.Execute(ctx, mapped); !errors.Is(err, errs.ErrVersionMismatch) {
		t.Fatal("stale OCC did not reject")
	}
	workflow = execute(command.ValidateWorkflow, "validate-updated", command.WorkflowInput{Ref: workflow.Ref}, &applied.Workflow.Version).Workflow
	workflow = execute(command.PublishWorkflow, "publish-updated", command.WorkflowInput{Ref: workflow.Ref}, &workflow.Version).Workflow
	assertAssistantWorkflowFrontier(t, draft, *workflow.Published)
	pinnedRecipe.Principal = owner
	pinnedRecipe.Mutation.IdempotencyKey = "frontier-recipe-confirm-old"
	if result, err := service.Execute(ctx, pinnedRecipe); !errors.Is(err, errs.ErrVersionMismatch) || result.Run != nil {
		t.Fatalf("superseded recipe unexpectedly launched the republished workflow: %v", err)
	}
	readRecipe(workflow.Published.Ref)
	currentRun, currentGraph, err := service.GetRunGraph(ctx, owner, root.Ref)
	if err != nil {
		t.Fatalf("read historical graph: %v", err)
	}
	if !assistantJSONEqual(oldGraph, currentGraph) {
		t.Fatal("new publication mutated historical run graph")
	}
	if oldRun.Target.Type != currentRun.Target.Type || oldRun.Target.Ref != currentRun.Target.Ref {
		t.Fatal("new publication changed historical target locator")
	}
	currentVersionRef, currentSpec, currentInput := readPins()
	if currentVersionRef != oldVersionRef || string(currentSpec) != string(oldSpec) || string(currentInput) != string(oldInput) || workflow.Published.Ref == oldVersionRef {
		t.Fatal("new publication mutated historical workflow revision, DAG or original inputs")
	}
}
