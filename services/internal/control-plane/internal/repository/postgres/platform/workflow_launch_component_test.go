package platform

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/libs/go/objectstorage/objectstoragetest"
	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	port "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	serviceplatform "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/query"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/jackc/pgx/v5"
)

// queryWorkflowLaunchProof reads required-workflow origin pins and live child lease and turn
// counts for exact launch and terminal-state assertions.
// queryWorkflowLaunchProof читает версии происхождения обязательного workflow и число действующих
// дочерних аренд и шагов для проверок точного запуска и завершения.
//
//go:embed testdata/sql/workflow_launch_proof.sql
var queryWorkflowLaunchProof string

// queryWorkflowLaunchPurgeGraph fingerprints the project-reachable foreign-key graph so the test
// can detect incomplete purge coverage.
// queryWorkflowLaunchPurgeGraph вычисляет отпечаток достижимого от проекта графа внешних ключей
// для обнаружения неполного покрытия очистки.
//
//go:embed testdata/sql/workflow_launch_purge_graph.sql
var queryWorkflowLaunchPurgeGraph string

// queryWorkflowLaunchOriginDiagnostics reads synthetic lease, node, turn and root diagnostics
// together with current and pinned capabilities for launch failure analysis.
// queryWorkflowLaunchOriginDiagnostics читает диагностику синтетических аренды, узла, шага и корня
// вместе с текущими и зафиксированными полномочиями для разбора отказа запуска.
//
//go:embed testdata/sql/workflow_launch_origin_diagnostics.sql
var queryWorkflowLaunchOriginDiagnostics string

// queryRuntimeDeadlineProof reads immutable execution clocks, active graph counts and the
// authoritative before-deadline predicate.
// queryRuntimeDeadlineProof читает неизменяемые часы исполнения, число активных объектов графа и
// авторитетный предикат соблюдения срока.
//
//go:embed testdata/sql/runtime_deadline_proof.sql
var queryRuntimeDeadlineProof string

// assertWorkflowClockUnset checks database state before admission, without rewriting timestamps.
// assertWorkflowClockUnset проверяет состояние БД до допуска, не подменяя отметки времени.
func assertWorkflowClockUnset(t *testing.T, ctx context.Context, database queryRunner, runRef string) {
	t.Helper()
	var started, ends *time.Time
	var seconds *int32
	var step *string
	var leases, nodes int64
	var eligible bool
	if err := database.QueryRow(ctx, queryRuntimeDeadlineProof, pgx.StrictNamedArgs{"run_ref": runRef}).Scan(&started, &ends, &seconds, &step, &leases, &nodes, &eligible); err != nil {
		t.Fatal("read queued workflow clock", err)
	}
	if started != nil || ends != nil || seconds != nil || step != nil || !eligible {
		t.Fatal("queue wait started or consumed a workflow clock")
	}
}

// queryRuntimeDeadlineArchiveProof reads the exact session archive digest and byte size for the
// selected run.
// queryRuntimeDeadlineArchiveProof читает точный дайджест архива сессии и размер в байтах для
// выбранного запуска.
//
//go:embed testdata/sql/runtime_deadline_archive_proof.sql
var queryRuntimeDeadlineArchiveProof string

// queryRuntimeDeadlineResetDenied attempts to shift immutable execution clocks so the test can
// require database rejection of a deadline reset.
// queryRuntimeDeadlineResetDenied пытается сдвинуть неизменяемые часы исполнения, чтобы тест
// потребовал отказа БД при сбросе срока.
//
//go:embed testdata/sql/runtime_deadline_reset_denied.sql
var queryRuntimeDeadlineResetDenied string

// queryRuntimeDelegateInputMissing forces an empty source result with WHERE FALSE to test missing
// delegation input without changing the production query.
// queryRuntimeDelegateInputMissing принудительно возвращает пустой источник через WHERE FALSE для
// проверки отсутствующего ввода делегирования без изменения производственного запроса.
//
//go:embed testdata/sql/runtime_delegate_input_missing.sql
var queryRuntimeDelegateInputMissing string

// queryRuntimeDelegateFrontierProof counts graph, revision, receipt, audit and event state to
// prove rejected delegation leaves no partial effects.
// queryRuntimeDelegateFrontierProof считает состояние графа, ревизий, квитанций, аудита и событий
// для доказательства отсутствия частичных эффектов отклонённого делегирования.
//
//go:embed testdata/sql/runtime_delegate_frontier_proof.sql
var queryRuntimeDelegateFrontierProof string

// terminalGateDeadlineSnapshot reads exact synthetic graph/event state and owner cardinalities without writing.
// terminalGateDeadlineSnapshot читает точное синтетическое состояние графа/событий и owner cardinalities без записи.
//
//go:embed testdata/sql/terminal_gate_deadline_snapshot.sql
var terminalGateDeadlineSnapshot string

// terminalGateDeadlineEvents retains aggregate/ref/state provenance to detect duplicate or missing expiry events.
// terminalGateDeadlineEvents сохраняет aggregate/ref/state provenance для обнаружения дублированных либо пропущенных expiry events.
//
//go:embed testdata/sql/terminal_gate_deadline_events.sql
var terminalGateDeadlineEvents string

// queryWorkflowPauseStart verifies the projected clock against the stored physical start.
// queryWorkflowPauseStart проверяет расчётные часы относительно сохранённого начала работы.
//
//go:embed testdata/sql/workflow_pause_start.sql
var queryWorkflowPauseStart string

// TestWorkflowLaunchComponent checks required and nested workflow launch provenance, dependency
// frontiers, immutable input, deadlines, callback continuation and terminal authority closure in
// isolated PostgreSQL.
// TestWorkflowLaunchComponent проверяет происхождение обязательных и вложенных запусков workflow,
// фронт зависимостей, неизменяемый ввод, сроки, продолжение по обратному вызову и закрытие
// полномочий в изолированном PostgreSQL.
func TestWorkflowLaunchComponent(t *testing.T) {
	// This shared budget covers full deadline, nested workflow and retry scenarios.
	// Общий бюджет покрывает все сценарии сроков, вложенных процессов и повторов.
	ctx, cancel := context.WithTimeout(t.Context(), 120*time.Second)
	defer cancel()
	pool := newIsolatedAssistantComponentPool(t, ctx)
	var err error
	defer pool.Close()
	r, err := New(pool, "openai-codex", "gpt-5", objectstoragetest.New())
	if err != nil {
		t.Fatal(err)
	}
	configureComponentArtifactScanner(t, r)
	configureSyntheticRuntimeComponentRepository(t, r)
	if err = r.Bootstrap(ctx); err != nil {
		t.Fatal(err)
	}
	prepareObservedWarmFixture(t, ctx, r)
	var graphNodes, graphEdges int
	var graphNodeHash, graphEdgeHash string
	if pool.QueryRow(ctx, queryWorkflowLaunchPurgeGraph).Scan(&graphNodes, &graphNodeHash, &graphEdges, &graphEdgeHash) != nil {
		t.Fatal("purge graph unavailable")
	}
	t.Logf("purge graph: %d %s %d %s", graphNodes, graphNodeHash, graphEdges, graphEdgeHash)
	owner := resolvedTestPrincipal(t, ctx, r, port.ProofPrincipalInput{ExternalActorID: "20000000-0000-4000-8000-000000000001", ExternalTenantID: "20000000-0000-4000-8000-000000000002", CallerWorkload: "control-api-gateway", Operation: "platform.runs.launch"}, "control-api-gateway")
	worker := resolvedTestPrincipal(t, ctx, r, port.ProofPrincipalInput{ExternalActorID: "kodex-system-subject", ExternalTenantID: "kodex-installation", CallerWorkload: "runtime-controller", Operation: "platform.runtime.execution.claim"}, "runtime-controller")
	launcher := worker
	launcher.Permission = "platform.runtime.execution.workflow.launch"
	service, err := serviceplatform.New(r)
	if err != nil {
		t.Fatal(err)
	}
	execute := func(kind command.Kind, actor value.Principal, key string, payload any, version *int64) command.Result {
		t.Helper()
		result, err := service.Execute(ctx, command.Command{Kind: kind, Principal: actor, Mutation: value.Mutation{IdempotencyKey: "workflow-launch-" + key, ExpectedVersion: version}, Payload: payload})
		if err != nil {
			t.Fatalf("%s %s: %v", kind, key, err)
		}
		return result
	}
	project := execute(command.CreateProject, owner, "project", command.ProjectInput{Name: "Required workflows", Language: "en"}, nil).Project
	manager := createLifecycleAgent(t, ctx, service, owner, project.Ref, "workflow-launch-manager", "Manager")
	manager = *execute(command.ChangeAgentCapability, owner, "manager-cap", command.AgentBindingInput{AgentRef: manager.Ref, BindingRef: "platform.run.launch", Enabled: true}, &manager.Version).Agent
	coordinator := createLifecycleAgent(t, ctx, service, owner, project.Ref, "workflow-launch-coordinator", "Coordinator")
	coordinator = *execute(command.ChangeAgentCapability, owner, "coord-cap", command.AgentBindingInput{AgentRef: coordinator.Ref, BindingRef: "platform.run.delegate", Enabled: true}, &coordinator.Version).Agent
	coordinator = *execute(command.ChangeAgentCapability, owner, "coord-launch-cap", command.AgentBindingInput{AgentRef: coordinator.Ref, BindingRef: "platform.run.launch", Enabled: true}, &coordinator.Version).Agent
	specialist := createLifecycleAgent(t, ctx, service, owner, project.Ref, "workflow-launch-specialist", "Specialist")
	specialist = *execute(command.ChangeAgentCapability, owner, "specialist-launch-cap", command.AgentBindingInput{AgentRef: specialist.Ref, BindingRef: "platform.run.launch", Enabled: true}, &specialist.Version).Agent
	// Настроенная Agent-пара Context7 не входит в delegate-only scope coordinator.
	// Для такого execution нельзя требовать probe или добавлять managed MCP profile.
	context7 := *execute(command.CreateConnection, owner, "context7-create", command.ConnectionInput{DefinitionKey: "context7", Name: "Coordinator Context7", PublicConfiguration: map[string]any{"base_url": "https://mcp.context7.com"}}, nil).Connection
	if _, err := pool.Exec(ctx, `WITH credential AS (
		INSERT INTO control_plane.integration_credential_revisions
		(ref,organization_id,connection_id,revision,secret_ref,secret_uid,secret_resource_version,content_sha256,created_by)
		SELECT 'icr_workflow_'||ref,organization_id,id,1,'kodex-system/synthetic#api_key',
		'60000000-0000-4000-8000-000000000001'::uuid,'1',repeat('a',64),created_by
		FROM control_plane.integration_connections WHERE ref=$1 RETURNING id,connection_id)
		UPDATE control_plane.integration_connections c SET credential_revision_id=credential.id,
		state='CONNECTED',masked_credentials_state='CONFIGURED',version=version+1
		FROM credential WHERE c.id=credential.connection_id`, context7.Ref); err != nil {
		t.Fatal("configure coordinator synthetic credential metadata")
	}
	context7, err = service.GetIntegrationConnection(ctx, owner, context7.Ref)
	if err != nil {
		t.Fatal("read coordinator Context7 fixture")
	}
	for _, capability := range []string{"context7.library.resolve", "context7.docs.query"} {
		context7 = *execute(command.ChangeIntegrationGrant, owner, "context7-"+capability, command.IntegrationGrantInput{ConnectionRef: context7.Ref, CapabilityKey: capability, AgentRef: coordinator.Ref, ApprovalPolicy: "NONE", Enabled: true}, &context7.Version).Connection
	}
	draft := entity.WorkflowVersion{Name: "Required workflow", Purpose: "Bounded lifecycle", CoordinatorAgentRef: coordinator.Ref, Concurrency: 1, TimeoutSeconds: 3600, CompletionCriteria: "Verified child result", ResultSchema: map[string]any{}, Steps: []entity.WorkflowStep{{Key: "step", Position: 1, Name: "Step", AgentRef: specialist.Ref, Instructions: "Complete bounded step.", ExpectedResult: "Verified result", TimeoutSeconds: 900, RequiredCapabilityKeys: []string{"platform.run.launch"}}}}
	workflow := execute(command.CreateWorkflow, owner, "create", command.WorkflowInput{ProjectRef: project.Ref, Name: draft.Name, Purpose: draft.Purpose, CoordinatorAgentRef: coordinator.Ref, Draft: &draft}, nil).Workflow
	workflow = execute(command.ValidateWorkflow, owner, "validate", command.WorkflowInput{Ref: workflow.Ref}, &workflow.Version).Workflow
	workflow = execute(command.PublishWorkflow, owner, "publish", command.WorkflowInput{Ref: workflow.Ref}, &workflow.Version).Workflow
	gatedDraft := draft
	gatedDraft.Name = "Required gated workflow"
	gatedDraft.Steps = append([]entity.WorkflowStep{}, draft.Steps...)
	gatedDraft.Steps[0].HumanGateAfter = true
	gatedDraft.Steps[0].GateDecisions = []string{"APPROVE", "REJECT", "REQUEST_CHANGES", "CANCEL"}
	gated := execute(command.CreateWorkflow, owner, "gated-create", command.WorkflowInput{ProjectRef: project.Ref, Name: gatedDraft.Name, Purpose: gatedDraft.Purpose, CoordinatorAgentRef: coordinator.Ref, Draft: &gatedDraft}, nil).Workflow
	gated = execute(command.ValidateWorkflow, owner, "gated-validate", command.WorkflowInput{Ref: gated.Ref}, &gated.Version).Workflow
	gated = execute(command.PublishWorkflow, owner, "gated-publish", command.WorkflowInput{Ref: gated.Ref}, &gated.Version).Workflow
	selectedWorkflow := workflow.Ref
	observedClocks := map[string]runtimecontract.RuntimeExecutionClock{}
	claim := func(key, run string) map[string]any {
		t.Helper()
		items := execute(command.ClaimExecution, worker, key, command.LeaseInput{WorkloadInstance: "workflow-launch-fixture", Limit: 1}, nil).RuntimeItems
		if len(items) != 1 || stringMap(items[0], "runRef") != run {
			t.Fatalf("claim %s: expected %s, got %v", key, run, items)
		}
		deadline, decodeErr := runtimecontract.DecodeRuntimeExecutionDeadline(items[0]["executionDeadline"])
		if decodeErr != nil {
			t.Fatal("invalid immutable clock in claim")
		}
		if deadline != nil {
			for _, clock := range deadline.Clocks {
				if previous, found := observedClocks[clock.RunRef]; found && previous != clock {
					// Для закрытых согласований сдвиг обеих границ строго равен паузе.
					var shifted time.Time
					if err := pool.QueryRow(ctx, queryWorkflowPauseStart, clock.RunRef).Scan(&shifted); err != nil ||
						!clock.StartedAt.Equal(shifted) || !clock.StartedAt.After(previous.StartedAt) {
						t.Fatal("continuation, nested delegation or reclaim reset a durable clock")
					}
					previous.StartedAt, previous.DeadlineAt = clock.StartedAt, clock.DeadlineAt
					if previous != clock {
						t.Fatal("resumed workflow changed the original clock identity or budget")
					}
				}
				observedClocks[clock.RunRef] = clock
			}
		}
		if strings.Contains(key, "callback") || strings.Contains(key, "continuation") {
			events, _, _, readErr := service.ListRunEvents(ctx, owner, query.Filter{ResourceRef: run, Limit: 500})
			if readErr != nil {
				t.Fatal("read callback public events", readErr)
			}
			found := false
			for _, event := range events {
				if event.Delta.Execution == nil || event.Delta.Execution.NodeRef != stringMap(items[0], "nodeRef") || event.Delta.Message == nil || event.Delta.Message.Phase != "USER" {
					continue
				}
				if event.Delta.Message.Source.Origin == "CALLBACK_CONTINUATION" {
					found = true
					if event.Delta.Message.Text != callbackContinuationPublicText || event.Delta.Node == nil || event.Delta.Node.InputSummary != callbackContinuationPublicText {
						t.Fatal("callback public projection exposed runtime instruction")
					}
				}
			}
			if !found {
				t.Fatalf("canonical callback source is missing for %s", key)
			}
		}
		return items[0]
	}
	complete := func(key string, lease map[string]any, success bool) command.Result {
		input := command.CompleteExecutionInput{LeaseRef: stringMap(lease, "leaseRef"), Fence: stringMap(lease, "fence"), Generation: runtimeRevisionMapInt64(lease, "generation"), Success: success, ResultSummary: "Bounded fixture result", Usage: turnUsageFixture()}
		if success {
			input.NativeSession = nativeCheckpointForClaimFixture(lease)
		} else {
			input.SafeErrorCode = "RUNTIME_UNAVAILABLE"
		}
		return execute(command.CompleteExecution, worker, key, input, nil)
	}
	launch := func(key string, lease map[string]any) command.Result {
		var diagnostics map[string]any
		if pool.QueryRow(ctx, queryWorkflowLaunchOriginDiagnostics, pgx.StrictNamedArgs{"lease_ref": stringMap(lease, "leaseRef")}).Scan(&diagnostics) == nil {
			t.Logf("launch %s origin states: %v", key, diagnostics)
		}
		result := execute(command.LaunchWorkflowExecution, launcher, key, workflowCatalogLaunchInput(t, service, launcher, lease, selectedWorkflow, "Complete the exact published workflow."), nil)
		parent, err := service.GetRun(ctx, owner, result.Run.ParentRunRef)
		if err != nil {
			t.Fatal("workflow parent owner read denied", err)
		}
		_, graph, err := service.GetRunGraphSnapshot(ctx, owner, parent.RootRunRef)
		if err != nil {
			t.Fatal("manager to workflow snapshot denied", err)
		}
		found := false
		for _, run := range graph.Runs {
			if run.Ref == result.Run.Ref {
				found = run.RootRunRef == result.Run.Ref && run.ParentRunRef == result.Run.ParentRunRef
			}
		}
		if !found {
			t.Fatal("canonical cross-root workflow snapshot absent")
		}
		return result
	}
	cancelRun := func(key, ref string) {
		t.Helper()
		run, err := service.GetRun(ctx, owner, ref)
		if err != nil {
			t.Fatal(err)
		}
		execute(command.CancelRun, owner, key, command.RunCommandInput{RunRef: ref}, &run.Version)
	}
	read := func(ref string) entity.Run {
		t.Helper()
		run, err := service.GetRun(ctx, owner, ref)
		if err != nil {
			t.Fatal(err)
		}
		return run
	}
	proof := func(child string) (string, string, string, bool, int64, int64) {
		t.Helper()
		var state, origin, root string
		var exact bool
		var leases, turns int64
		if err := pool.QueryRow(ctx, queryWorkflowLaunchProof, pgx.StrictNamedArgs{"child_ref": child}).Scan(&state, &origin, &root, &exact, &leases, &turns); err != nil {
			t.Fatal(err)
		}
		return state, origin, root, exact, leases, turns
	}
	t.Run("catalog-pagination-pins-replay", func(t *testing.T) {
		for i := 0; i < 12; i++ {
			key := string(rune('a' + i))
			itemDraft := draft
			itemDraft.Name = "Catalog exact " + key
			item := execute(command.CreateWorkflow, owner, "catalog-create-"+key, command.WorkflowInput{ProjectRef: project.Ref, Name: itemDraft.Name, Purpose: itemDraft.Purpose, CoordinatorAgentRef: coordinator.Ref, Draft: &itemDraft}, nil).Workflow
			item = execute(command.ValidateWorkflow, owner, "catalog-validate-"+key, command.WorkflowInput{Ref: item.Ref}, &item.Version).Workflow
			execute(command.PublishWorkflow, owner, "catalog-publish-"+key, command.WorkflowInput{Ref: item.Ref}, &item.Version)
		}
		parent := execute(command.LaunchRun, owner, "catalog-parent", command.LaunchRunInput{ProjectRef: project.Ref, Target: entity.RunTarget{Type: "AGENT", Ref: manager.Ref}, Task: "Discover exact published workflow."}, nil).Run
		lease := claim("catalog-claim", parent.Ref)
		reader := launcher
		reader.Permission = "platform.runtime.execution.workflow.catalog"
		request := query.ExecutionWorkflowCatalog{LeaseRef: stringMap(lease, "leaseRef"), Fence: stringMap(lease, "fence"), Generation: runtimeRevisionMapInt64(lease, "generation"), Query: "Catalog exact"}
		first, err := service.GetExecutionWorkflowCatalog(ctx, reader, request)
		if err != nil || len(first.Items) != 10 || first.NextPageToken == "" {
			t.Fatalf("first eligible page: count=%d error=%v", len(first.Items), err)
		}
		request.PageToken = first.NextPageToken
		second, err := service.GetExecutionWorkflowCatalog(ctx, reader, request)
		if err != nil || len(second.Items) != 2 || second.NextPageToken != "" {
			t.Fatalf("canonical EOF: count=%d error=%v", len(second.Items), err)
		}
		seen := map[string]bool{}
		for _, item := range append(first.Items, second.Items...) {
			if seen[item.WorkflowRef] {
				t.Fatal("duplicate page item")
			}
			seen[item.WorkflowRef] = true
		}
		changed := request
		changed.Query = "other"
		if _, err := service.GetExecutionWorkflowCatalog(ctx, reader, changed); !errors.Is(err, errs.ErrInvalid) {
			t.Fatalf("foreign cursor query accepted: %v", err)
		}
		changed = request
		changed.Fence = "wrong-fence"
		if _, err := service.GetExecutionWorkflowCatalog(ctx, reader, changed); !errors.Is(err, errs.ErrNotFound) {
			t.Fatalf("stale fence catalog: %v", err)
		}
		if _, err := service.GetExecutionWorkflowCatalog(ctx, owner, request); !errors.Is(err, errs.ErrForbidden) {
			t.Fatalf("owner impersonation accepted: %v", err)
		}
		launchInput := workflowCatalogLaunchInput(t, service, launcher, lease, first.Items[0].WorkflowRef, "Exact schema launch")
		staleVersion := launchInput
		staleVersion.ExpectedWorkflowVersion++
		if _, err := service.Execute(ctx, command.Command{Kind: command.LaunchWorkflowExecution, Principal: launcher, Mutation: value.Mutation{IdempotencyKey: "catalog-stale-version"}, Payload: staleVersion}); !errors.Is(err, errs.ErrConflict) {
			t.Fatalf("changed workflow version launch: %v", err)
		}
		wrong := launchInput
		wrong.ExpectedSpecDigest = strings.Repeat("0", 64)
		if _, err := service.Execute(ctx, command.Command{Kind: command.LaunchWorkflowExecution, Principal: launcher, Mutation: value.Mutation{IdempotencyKey: "catalog-stale-pins"}, Payload: wrong}); !errors.Is(err, errs.ErrConflict) {
			t.Fatalf("changed pins launch: %v", err)
		}
		accepted := execute(command.LaunchWorkflowExecution, launcher, "catalog-launch", launchInput, nil)
		target, err := service.GetWorkflow(ctx, owner, launchInput.WorkflowRef)
		if err != nil {
			t.Fatal(err)
		}
		updated := *target.Published
		updated.Name = "Updated catalog pins"
		target = *execute(command.UpdateWorkflow, owner, "catalog-update", command.WorkflowInput{Ref: target.Ref, Name: updated.Name, Purpose: updated.Purpose, CoordinatorAgentRef: updated.CoordinatorAgentRef, Draft: &updated}, &target.Version).Workflow
		target = *execute(command.ValidateWorkflow, owner, "catalog-revalidate", command.WorkflowInput{Ref: target.Ref}, &target.Version).Workflow
		execute(command.PublishWorkflow, owner, "catalog-republish", command.WorkflowInput{Ref: target.Ref}, &target.Version)
		replay := execute(command.LaunchWorkflowExecution, launcher, "catalog-new-key-replay", launchInput, nil)
		if accepted.Run.Ref != replay.Run.Ref || accepted.Runtime["launchRef"] != replay.Runtime["launchRef"] {
			t.Fatal("accepted intent was relaunch rather than receipt replay")
		}
		cancelRun("catalog-cleanup", parent.Ref)
		if _, err := service.GetExecutionWorkflowCatalog(ctx, reader, query.ExecutionWorkflowCatalog{LeaseRef: request.LeaseRef, Fence: request.Fence, Generation: request.Generation}); !errors.Is(err, errs.ErrNotFound) {
			t.Fatalf("terminal catalog remained available: %v", err)
		}
	})
	t.Run("node-bound-child-attribution", func(t *testing.T) {
		assertChildren := func(root string, expected map[string][]string) {
			t.Helper()
			_, graph, err := service.GetRunGraph(ctx, owner, root)
			if err != nil {
				t.Fatal("read node-bound graph", err)
			}
			_, snapshot, err := service.GetRunGraphSnapshot(ctx, owner, root)
			if err != nil {
				t.Fatal("read complete node-bound snapshot", err)
			}
			actor, err := r.ResolvePrincipal(ctx, owner)
			if err != nil {
				t.Fatal("resolve verified node-bound actor", err)
			}
			currentScope, err := r.resolveScope(ctx, actor)
			if err != nil {
				t.Fatal("resolve node-bound owner", err)
			}
			seen := map[string]bool{}
			for _, node := range graph.Nodes {
				seen[node.Ref] = true
				want := strings.Join(expected[node.Ref], ",")
				if strings.Join(node.ChildRunRefs, ",") != want {
					t.Fatalf("node %s (%s/%s) has unrelated children: got %v, want %v", node.Ref, node.Type, node.MaterializationState, node.ChildRunRefs, expected[node.Ref])
				}
				// Проверяем именно SQL producer event delta, а не копию snapshot.
				delta, err := scanRunNode(pool.QueryRow(ctx, queryCommandsEmitruneventSelectNodeDelta, currentScope.organizationID, node.Ref))
				if err != nil || strings.Join(delta.ChildRunRefs, ",") != want {
					t.Fatal("event node delta differs from owner graph", err)
				}
				matched := false
				for _, fullNode := range snapshot.Nodes {
					if fullNode.Ref == node.Ref {
						matched = strings.Join(fullNode.ChildRunRefs, ",") == want
					}
				}
				if !matched {
					t.Fatal("complete snapshot differs from owner graph")
				}
			}
			for node := range expected {
				if !seen[node] {
					t.Fatal("expected owner-bound node is absent")
				}
				for _, child := range expected[node] {
					found := false
					for _, run := range snapshot.Runs {
						found = found || run.Ref == child
					}
					if !found {
						t.Fatal("complete snapshot omitted an attributed child")
					}
				}
			}
			events, _, _, err := service.ListRunEvents(ctx, owner, query.Filter{ResourceRef: root, Limit: 200})
			if err != nil {
				t.Fatal("read node-bound event projection", err)
			}
			for _, event := range events {
				if node := event.Delta.Node; node != nil && node.State == "CANCELLED" && strings.Join(node.ChildRunRefs, ",") != strings.Join(expected[node.Ref], ",") {
					t.Fatal("terminal event lost exact node-bound history")
				}
			}
		}
		agent := createLifecycleAgent(t, ctx, service, owner, project.Ref, "node-bound-manager", "Node-bound manager")
		agent = *execute(command.ChangeAgentCapability, owner, "node-bound-delegate-cap", command.AgentBindingInput{AgentRef: agent.Ref, BindingRef: "platform.run.delegate", Enabled: true}, &agent.Version).Agent
		ordinary := execute(command.LaunchRun, owner, "node-bound-ordinary", command.LaunchRunInput{ProjectRef: project.Ref, Target: entity.RunTarget{Type: "AGENT", Ref: agent.Ref}, Task: "Delegate once."}, nil).Run
		origin := claim("node-bound-ordinary-claim", ordinary.Ref)
		delegated := execute(command.DelegateExecution, worker, "node-bound-ordinary-delegate", command.DelegateInput{LeaseRef: stringMap(origin, "leaseRef"), Fence: stringMap(origin, "fence"), Generation: runtimeRevisionMapInt64(origin, "generation"), TargetAgentRef: specialist.Ref, Task: "Exact child."}, nil).Run
		ordinaryExpected := map[string][]string{stringMap(origin, "nodeRef"): {delegated.Ref}}
		assertChildren(ordinary.Ref, ordinaryExpected)
		cancelRun("node-bound-ordinary-cancel", ordinary.Ref)
		assertChildren(ordinary.Ref, ordinaryExpected)

		two := draft
		two.Steps = append([]entity.WorkflowStep{}, draft.Steps...)
		second := two.Steps[0]
		second.Key, second.Position, second.Name = "unstarted", 2, "Unstarted"
		two.Steps = append(two.Steps, second)
		wf := execute(command.CreateWorkflow, owner, "node-bound-wf-create", command.WorkflowInput{ProjectRef: project.Ref, Name: "Node-bound workflow", Purpose: two.Purpose, CoordinatorAgentRef: coordinator.Ref, Draft: &two}, nil).Workflow
		wf = execute(command.ValidateWorkflow, owner, "node-bound-wf-validate", command.WorkflowInput{Ref: wf.Ref}, &wf.Version).Workflow
		wf = execute(command.PublishWorkflow, owner, "node-bound-wf-publish", command.WorkflowInput{Ref: wf.Ref}, &wf.Version).Workflow
		root := execute(command.LaunchRun, owner, "node-bound-wf-root", command.LaunchRunInput{ProjectRef: project.Ref, Target: entity.RunTarget{Type: "WORKFLOW", Ref: wf.Ref}, Task: "Keep unstarted step unbound."}, nil).Run
		coord := claim("node-bound-coord", root.Ref)
		first := execute(command.DelegateExecution, worker, "node-bound-first", command.DelegateInput{LeaseRef: stringMap(coord, "leaseRef"), Fence: stringMap(coord, "fence"), Generation: runtimeRevisionMapInt64(coord, "generation"), TargetAgentRef: specialist.Ref, WorkflowStepKey: "step", Task: "Launch nested workflow."}, nil).Run
		expected := map[string][]string{stringMap(coord, "nodeRef"): {first.Ref}}
		assertChildren(root.Ref, expected)
		complete("node-bound-coord-complete", coord, true)
		step := claim("node-bound-step", first.Ref)
		nested := execute(command.LaunchWorkflowExecution, launcher, "node-bound-nested", workflowCatalogLaunchInput(t, service, launcher, step, workflow.Ref, "Exact required workflow."), nil).Run
		expected[stringMap(step, "nodeRef")] = []string{nested.Ref}
		_, graph, err := service.GetRunGraph(ctx, owner, root.Ref)
		if err != nil {
			t.Fatal(err)
		}
		proxyFound, plannedFound := false, false
		for _, node := range graph.Nodes {
			if node.Type == "EXTERNAL_ACTION" && node.ParentNodeRef == stringMap(step, "nodeRef") {
				expected[node.Ref] = []string{nested.Ref}
				proxyFound = true
			}
			plannedFound = plannedFound || node.MaterializationState == "PLANNED"
		}
		if !proxyFound || !plannedFound {
			t.Fatal("required proxy or unstarted sibling fixture absent")
		}
		assertChildren(root.Ref, expected)
		cancelRun("node-bound-wf-cancel", root.Ref)
		assertChildren(root.Ref, expected)
	})
	t.Run("workflow-delegation-frontier", func(t *testing.T) {
		frontier := draft
		frontier.Name, frontier.Concurrency = "Exact delegation frontier", 2
		frontier.Steps = append([]entity.WorkflowStep{}, draft.Steps...)
		for index, key := range []string{"peer", "later", "later-peer"} {
			step := draft.Steps[0]
			step.Key, step.Position, step.Name = key, int32(index+2), key
			if index > 0 {
				step.DependsOn = []string{"step", "peer"}
			}
			frontier.Steps = append(frontier.Steps, step)
		}
		wf := execute(command.CreateWorkflow, owner, "frontier-create", command.WorkflowInput{ProjectRef: project.Ref, Name: frontier.Name, Purpose: frontier.Purpose, CoordinatorAgentRef: coordinator.Ref, Draft: &frontier}, nil).Workflow
		wf = execute(command.ValidateWorkflow, owner, "frontier-validate", command.WorkflowInput{Ref: wf.Ref}, &wf.Version).Workflow
		wf = execute(command.PublishWorkflow, owner, "frontier-publish", command.WorkflowInput{Ref: wf.Ref}, &wf.Version).Workflow
		root := execute(command.LaunchRun, owner, "frontier-root", command.LaunchRunInput{ProjectRef: project.Ref, Target: entity.RunTarget{Type: "WORKFLOW", Ref: wf.Ref}, Task: "Delegate only ready peers."}, nil).Run
		defer cancelRun("frontier-cleanup", root.Ref)
		current := claim("frontier-coordinator", root.Ref)
		targets := runtimeRevisionDelegationTargets(current["delegationTargets"])
		if len(targets) != 2 {
			t.Fatal("catalog did not retain exactly the ready parallel frontier")
		}
		for _, target := range targets {
			if target.WorkflowStepKey != "step" && target.WorkflowStepKey != "peer" {
				t.Fatal("catalog exposed a blocked successor")
			}
		}
		delegate := func(key, step string) (command.Result, error) {
			return service.Execute(ctx, command.Command{Kind: command.DelegateExecution, Principal: worker, Mutation: value.Mutation{IdempotencyKey: "workflow-frontier-" + key}, Payload: command.DelegateInput{LeaseRef: stringMap(current, "leaseRef"), Fence: stringMap(current, "fence"), Generation: runtimeRevisionMapInt64(current, "generation"), TargetAgentRef: specialist.Ref, WorkflowStepKey: step, Task: "Exact published step"}})
		}
		proof := func() string {
			t.Helper()
			var state map[string]any
			if err := pool.QueryRow(ctx, queryRuntimeDelegateFrontierProof, pgx.StrictNamedArgs{"root_ref": root.Ref}).Scan(&state); err != nil {
				t.Fatal("frontier effect proof unavailable", err)
			}
			_, graph, err := service.GetRunGraph(ctx, owner, root.Ref)
			if err != nil {
				t.Fatal(err)
			}
			encoded, err := json.Marshal([]any{state, graph})
			if err != nil {
				t.Fatal(err)
			}
			return string(encoded)
		}
		reject := func(stage string) {
			t.Helper()
			before := proof()
			if _, err := delegate("blocked-"+stage, "later"); !errors.Is(err, errs.ErrConflict) {
				t.Fatalf("%s dependency did not close preflight: %v", stage, err)
			}
			if proof() != before {
				t.Fatalf("%s rejection persisted a graph/session/turn/revision/receipt/audit/event effect", stage)
			}
		}
		reject("planned")
		first, err := delegate("first", "step")
		if err != nil {
			t.Fatal("ready step rejected", err)
		}
		peer, err := delegate("peer", "peer")
		if err != nil {
			t.Fatal("ready parallel peer rejected", err)
		}
		reject("queued")
		firstLease := claim("frontier-first-child", first.Run.Ref)
		reject("running")
		complete("frontier-first-complete", firstLease, true)
		reject("unfinished-parallel-peer")
		peerLease := claim("frontier-peer-child", peer.Run.Ref)
		complete("frontier-peer-complete", peerLease, true)
		// Тот же key не имеет отказного receipt; owner перечитывает текущий
		// граф, а не принимает старый catalog за authority.
		if _, err := delegate("blocked-planned", "later"); err != nil {
			t.Fatal("successful predecessors did not admit successor", err)
		}
		if _, err := delegate("later-peer", "later-peer"); err != nil {
			t.Fatal("ready successor parallel peer rejected", err)
		}
		complete("frontier-coordinator-complete", current, true)
	})
	t.Run("workflow-required-input-session-continuation", func(t *testing.T) {
		v := draft
		v.Name = "Required input continuation"
		v.Inputs = []entity.WorkflowInputField{{Key: "facts", Label: "Facts", Type: "TEXT", Required: true}}
		v.Steps = append([]entity.WorkflowStep{}, draft.Steps...)
		v.Steps[0].HumanGateAfter = true
		v.Steps[0].GateDecisions = []string{"APPROVE", "REJECT", "REQUEST_CHANGES", "CANCEL"}
		wf := execute(command.CreateWorkflow, owner, "required-cont-create", command.WorkflowInput{ProjectRef: project.Ref, Name: v.Name, CoordinatorAgentRef: coordinator.Ref, Draft: &v}, nil).Workflow
		wf = execute(command.ValidateWorkflow, owner, "required-cont-validate", command.WorkflowInput{Ref: wf.Ref}, &wf.Version).Workflow
		wf = execute(command.PublishWorkflow, owner, "required-cont-publish", command.WorkflowInput{Ref: wf.Ref}, &wf.Version).Workflow
		root := execute(command.LaunchRun, owner, "required-cont-root", command.LaunchRunInput{ProjectRef: project.Ref, Target: entity.RunTarget{Type: "WORKFLOW", Ref: wf.Ref}, Task: "Original task", Input: map[string]any{"facts": "Exact original facts"}}, nil).Run
		approveResult := func(key, runRef string) string {
			current := read(runRef)
			if current.State != "WAITING_HUMAN" || len(current.GateRefs) != 1 {
				t.Fatal("exact result gate missing")
			}
			gate, err := service.GetOwnerGate(ctx, owner, current.GateRefs[0])
			if err != nil {
				t.Fatal(err)
			}
			execute(command.ResolveOwnerGate, owner, key+"-approve", command.GateResolutionInput{GateRef: gate.Ref, Decision: "APPROVE", Comment: "Synthetic fixture result verified"}, &gate.Version)
			return gate.Ref
		}
		verifyGate := func(lease map[string]any, ref string) {
			projection := workflowExecutionProjectionFromLease(t, lease)
			if len(projection.Steps) != 1 || projection.Steps[0].ResultGateRef != ref || projection.Steps[0].ResultGateState != "APPROVED" || projection.Steps[0].ResultGateDecision != "APPROVE" {
				t.Fatal("fresh callback missed actual result gate decision")
			}
		}
		finish := func(key string, runRef string) {
			current := claim(key+"-coordinator", runRef)
			child := execute(command.DelegateExecution, worker, key+"-delegate", command.DelegateInput{LeaseRef: stringMap(current, "leaseRef"), Fence: stringMap(current, "fence"), Generation: runtimeRevisionMapInt64(current, "generation"), TargetAgentRef: specialist.Ref, WorkflowStepKey: "step", Task: "Use the inherited original facts"}, nil).Run
			complete(key+"-coordinator-complete", current, true)
			complete(key+"-child-complete", claim(key+"-child", child.Ref), true)
			gate := approveResult(key, runRef)
			callback := claim(key+"-callback", runRef)
			verifyGate(callback, gate)
			complete(key+"-callback-complete", callback, true)
		}
		finish("required-cont-root", root.Ref)
		readback := read(root.Ref)
		if readback.State != "SUCCEEDED" || !contains(readback.NextActions, "ADD_TURN") {
			t.Fatalf("required workflow input incorrectly blocks continuation: state=%s actions=%v", readback.State, readback.NextActions)
		}
		items, _, _, err := service.ListRuns(ctx, owner, query.Filter{ProjectRef: project.Ref, TargetType: "WORKFLOW", TargetRef: wf.Ref, ResumableSessionsOnly: true, Page: query.Page{Size: 20}})
		if err != nil || len(items) != 1 || items[0].Ref != root.Ref {
			t.Fatalf("required-input resumable catalog: %v", err)
		}
		continued := execute(command.AddSessionTurn, owner, "required-cont-next", command.SessionTurnInput{SessionRef: root.SessionRef, RunRef: root.Ref, Task: "Continue original facts"}, nil).Run
		if _, snapshot, err := service.GetRunGraphSnapshot(ctx, owner, continued.Ref); err != nil || len(snapshot.Runs) < 2 {
			t.Fatal("continued root readiness snapshot rejected its exact predecessor", err)
		}
		lease := claim("required-cont-next", continued.Ref)
		values, ok := lease["input"].(map[string]any)
		if !ok || values["facts"] != "Exact original facts" || stringMap(lease, "task") != "Continue original facts" {
			t.Fatal("continuation did not preserve server-owned exact workflow input and current task")
		}
		child := execute(command.DelegateExecution, worker, "required-cont-next-delegate", command.DelegateInput{LeaseRef: stringMap(lease, "leaseRef"), Fence: stringMap(lease, "fence"), Generation: runtimeRevisionMapInt64(lease, "generation"), TargetAgentRef: specialist.Ref, WorkflowStepKey: "step", Task: "Use inherited facts"}, nil).Run
		complete("required-cont-next-coord-complete", lease, true)
		complete("required-cont-next-child-complete", claim("required-cont-next-child", child.Ref), true)
		gate := approveResult("required-cont-next", continued.Ref)
		callback := claim("required-cont-next-callback", continued.Ref)
		verifyGate(callback, gate)
		complete("required-cont-next-callback-complete", callback, true)
		v.Inputs = append(v.Inputs, entity.WorkflowInputField{Key: "new_fact", Label: "New fact", Type: "TEXT", Required: true})
		wf = execute(command.UpdateWorkflow, owner, "required-cont-update", command.WorkflowInput{Ref: wf.Ref, Draft: &v}, &wf.Version).Workflow
		wf = execute(command.ValidateWorkflow, owner, "required-cont-revalidate", command.WorkflowInput{Ref: wf.Ref}, &wf.Version).Workflow
		execute(command.PublishWorkflow, owner, "required-cont-republish", command.WorkflowInput{Ref: wf.Ref}, &wf.Version)
		if contains(read(continued.Ref).NextActions, "ADD_TURN") {
			t.Fatal("changed required schema remained resumable without its input")
		}
		_, err = service.Execute(ctx, command.Command{Kind: command.AddSessionTurn, Principal: owner, Mutation: value.Mutation{IdempotencyKey: "required-cont-missing-new-field"}, Payload: command.SessionTurnInput{SessionRef: root.SessionRef, RunRef: continued.Ref, Task: "Must not launch"}})
		if !errors.Is(err, errs.ErrInvalid) {
			t.Fatalf("missing new required field accepted: %v", err)
		}
	})
	t.Run("workflow-input-inheritance", func(t *testing.T) {
		inputDraft := draft
		inputDraft.Name = "Immutable input workflow"
		inputDraft.Inputs = []entity.WorkflowInputField{
			{Key: "field-001", Label: "Issue", Type: "TEXT", Required: true},
			{Key: "field-002", Label: "Business", Type: "TEXT", Required: true},
			{Key: "field-003", Label: "Repository", Type: "TEXT", Required: true},
			{Key: "field-004", Label: "Constraints", Type: "TEXT", Required: true},
		}
		inputDraft.Steps = append([]entity.WorkflowStep{}, draft.Steps...)
		second := inputDraft.Steps[0]
		second.Key, second.Position, second.Name = "second", 2, "Second"
		second.DependsOn = []string{"step"}
		inputDraft.Steps = append(inputDraft.Steps, second)
		publish := func(key string, specification entity.WorkflowVersion) *entity.Workflow {
			t.Helper()
			wf := execute(command.CreateWorkflow, owner, key+"-create", command.WorkflowInput{ProjectRef: project.Ref, Name: specification.Name, Purpose: specification.Purpose, CoordinatorAgentRef: coordinator.Ref, Draft: &specification}, nil).Workflow
			wf = execute(command.ValidateWorkflow, owner, key+"-validate", command.WorkflowInput{Ref: wf.Ref}, &wf.Version).Workflow
			return execute(command.PublishWorkflow, owner, key+"-publish", command.WorkflowInput{Ref: wf.Ref}, &wf.Version).Workflow
		}
		wf := publish("input", inputDraft)
		original := map[string]any{"field-001": "Issue1796", "field-002": strings.Repeat("business ", 30), "field-003": "Repository", "field-004": "Exact owner constraints"}
		root := execute(command.LaunchRun, owner, "input-root", command.LaunchRunInput{ProjectRef: project.Ref, Target: entity.RunTarget{Type: "WORKFLOW", Ref: wf.Ref}, Task: "Preserve original fields", Input: original}, nil).Run
		defer cancelRun("input-cleanup", root.Ref)
		current := claim("input-coordinator", root.Ref)
		delegate := func(key, step string, additions map[string]any) (command.Result, error) {
			return service.Execute(ctx, command.Command{Kind: command.DelegateExecution, Principal: worker, Mutation: value.Mutation{IdempotencyKey: "workflow-input-" + key}, Payload: command.DelegateInput{LeaseRef: stringMap(current, "leaseRef"), Fence: stringMap(current, "fence"), Generation: runtimeRevisionMapInt64(current, "generation"), TargetAgentRef: specialist.Ref, WorkflowStepKey: step, Task: "Read exact input", Input: additions}})
		}
		_, before, err := service.GetRunGraph(ctx, owner, root.Ref)
		if err != nil {
			t.Fatal(err)
		}
		tooMany := map[string]any{}
		for index := 0; index < 99; index++ {
			tooMany[string(rune('A'+index))] = true
		}
		for key, additions := range map[string]map[string]any{
			"collision": {"field-001": "Another Issue"},
			"type":      {"field-001": false},
			"null":      {"field-001": nil},
			"keys":      tooMany,
			"bytes":     {"handoff": strings.Repeat("x", 65450)},
		} {
			if _, err := delegate(key, "step", additions); !errors.Is(err, errs.ErrInvalid) {
				t.Fatalf("%s did not reject invalid merged input: %v", key, err)
			}
		}
		_, after, err := service.GetRunGraph(ctx, owner, root.Ref)
		if err != nil || len(before.Nodes) != len(after.Nodes) || len(before.Edges) != len(after.Edges) {
			t.Fatal("invalid input changed execution graph")
		}
		originalQuery := queryRuntimeDelegateexecutionSelectRunsId
		queryRuntimeDelegateexecutionSelectRunsId = queryRuntimeClaimAuditUnavailable
		_, unavailableErr := delegate("sql-failure", "step", nil)
		queryRuntimeDelegateexecutionSelectRunsId = originalQuery
		if !errors.Is(unavailableErr, errs.ErrUnavailable) {
			t.Fatalf("SQL failure did not remain unavailable: %v", unavailableErr)
		}
		queryRuntimeDelegateexecutionSelectRunsId = queryRuntimeDelegateInputMissing
		_, missingErr := delegate("missing-root", "step", nil)
		queryRuntimeDelegateexecutionSelectRunsId = originalQuery
		if !errors.Is(missingErr, errs.ErrUnavailable) {
			t.Fatalf("missing root did not remain unavailable: %v", missingErr)
		}
		_, after, err = service.GetRunGraph(ctx, owner, root.Ref)
		beforeJSON, _ := json.Marshal(before)
		afterJSON, _ := json.Marshal(after)
		if err != nil || string(beforeJSON) != string(afterJSON) {
			t.Fatal("rejected merge or unavailable source changed graph")
		}
		child, err := delegate("first", "step", map[string]any{"field-001": original["field-001"], "handoff": "Read predecessor"})
		if err != nil {
			t.Fatal(err)
		}
		complete("input-first-coordinator-complete", current, true)
		childLease := claim("input-first-child", child.Run.Ref)
		assertInput := func(lease map[string]any, expected map[string]any) {
			t.Helper()
			actual, err := json.Marshal(lease["input"])
			want, marshalErr := json.Marshal(expected)
			if err != nil || marshalErr != nil || string(actual) != string(want) {
				t.Fatalf("immutable child input mismatch: got %s, want %s", actual, want)
			}
			digest, digestErr := runtimecontract.RuntimeBoundedInputDigest(expected)
			if digestErr != nil || stringMap(lease, "inputDigest") != digest {
				t.Fatal("claim digest does not bind merged input")
			}
			for _, value := range expected {
				if text, ok := value.(string); ok && !strings.Contains(stringMap(lease, "instructions"), text) {
					t.Fatal("materialized INPUT omitted inherited value")
				}
			}
		}
		merged := map[string]any{}
		for key, val := range original {
			merged[key] = val
		}
		merged["handoff"] = "Read predecessor"
		assertInput(childLease, merged)
		complete("input-first-child-complete", childLease, true)
		current = claim("input-first-callback", root.Ref)
		child, err = delegate("second", "second", nil)
		if err != nil {
			t.Fatal(err)
		}
		complete("input-second-coordinator-complete", current, true)
		childLease = claim("input-second-child", child.Run.Ref)
		assertInput(childLease, original)
		// Вложенный Workflow выбирает собственный root/version, не внешний input.
		innerDraft := inputDraft
		innerDraft.Name = "Nested immutable input"
		innerDraft.Steps = append([]entity.WorkflowStep{}, inputDraft.Steps...)
		inner := publish("input-inner", innerDraft)
		innerInput := map[string]any{"field-001": "Inner Issue", "field-002": "Inner business", "field-003": "Inner repository", "field-004": "Inner constraints"}
		nestedInput := workflowCatalogLaunchInput(t, service, launcher, childLease, inner.Ref, "Nested workflow")
		nestedInput.Input = innerInput
		nested := execute(command.LaunchWorkflowExecution, launcher, "input-inner-launch", nestedInput, nil)
		complete("input-second-child-waits", childLease, true)
		current = claim("input-inner-coordinator", nested.Run.Ref)
		assertInput(current, innerInput)
		if _, err := delegate("inner-blocked", "second", nil); !errors.Is(err, errs.ErrConflict) {
			t.Fatal("nested Workflow admitted a future step before its own predecessor", err)
		}
		child, err = delegate("inner", "step", nil)
		if err != nil {
			t.Fatal(err)
		}
		complete("input-inner-coordinator-complete", current, true)
		assertInput(claim("input-inner-child", child.Run.Ref), innerInput)
	})
	t.Run("terminal-gate-deadline", func(t *testing.T) {
		// Каждый случай использует настоящий delegated child: planned step становится исполненным,
		// а длинные часы coordinator позволяют отличить historical child clock от active root budget.
		short := gatedDraft
		short.Name = "Terminal gate deadline"
		short.TimeoutSeconds = 60
		short.Steps = append([]entity.WorkflowStep{}, gatedDraft.Steps...)
		short.Steps[0].TimeoutSeconds = 6
		wf := execute(command.CreateWorkflow, owner, "terminal-gate-create", command.WorkflowInput{ProjectRef: project.Ref, Name: short.Name, CoordinatorAgentRef: coordinator.Ref, Draft: &short}, nil).Workflow
		wf = execute(command.ValidateWorkflow, owner, "terminal-gate-validate", command.WorkflowInput{Ref: wf.Ref}, &wf.Version).Workflow
		wf = execute(command.PublishWorkflow, owner, "terminal-gate-publish", command.WorkflowInput{Ref: wf.Ref}, &wf.Version).Workflow
		// Время ожидания не расходует бюджет шага. Для регрессии атомарного
		// закрытия даём отдельному параллельному исполнителю исчерпать свой срок.
		sibling := short.Steps[0]
		sibling.Key, sibling.HumanGateAfter, sibling.GateDecisions, sibling.TimeoutSeconds = "early", false, nil, 3
		sibling.Parallel, sibling.ParallelGroup = true, 1
		gatedStep := short.Steps[0]
		ttl := int32(5)
		gatedStep.Position, gatedStep.Parallel, gatedStep.ParallelGroup, gatedStep.ApprovalTimeoutSeconds = 2, true, 1, &ttl
		short.Name, short.Concurrency, short.Steps = "Parallel terminal gate", 2, []entity.WorkflowStep{sibling, gatedStep}
		parallel := execute(command.CreateWorkflow, owner, "terminal-parallel-create", command.WorkflowInput{ProjectRef: project.Ref, Name: short.Name, CoordinatorAgentRef: coordinator.Ref, Draft: &short}, nil).Workflow
		parallel = execute(command.ValidateWorkflow, owner, "terminal-parallel-validate", command.WorkflowInput{Ref: parallel.Ref}, &parallel.Version).Workflow
		parallel = execute(command.PublishWorkflow, owner, "terminal-parallel-publish", command.WorkflowInput{Ref: parallel.Ref}, &parallel.Version).Workflow
		other := execute(command.CreateProject, owner, "terminal-gate-other-project", command.ProjectInput{Name: "Foreign terminal gates", Language: "en"}, nil).Project
		otherID := gateTestProjectID(t, ctx, r, owner, other.Ref)
		snapshot := func(ref string) string {
			t.Helper()
			var raw []byte
			if err := pool.QueryRow(ctx, terminalGateDeadlineSnapshot, ref).Scan(&raw); err != nil {
				t.Fatal("read exact terminal-gate snapshot", err)
			}
			return string(raw)
		}
		waitClock := func(deadline time.Time) {
			t.Helper()
			timer := time.NewTimer(time.Until(deadline.Add(100 * time.Millisecond)))
			defer timer.Stop()
			select {
			case <-ctx.Done():
				t.Fatal("terminal-gate fixture budget exhausted")
			case <-timer.C:
			}
		}
		resolve := func(actor value.Principal, gate entity.OwnerGate, key, decision string, version int64) (command.Result, error) {
			return service.Execute(ctx, command.Command{Kind: command.ResolveOwnerGate, Principal: actor,
				Mutation: value.Mutation{IdempotencyKey: "terminal-gate-" + key, ExpectedVersion: &version},
				Payload:  command.GateResolutionInput{GateRef: gate.Ref, Decision: decision, Comment: "Exact owner decision"}})
		}
		for _, mode := range []string{"active-expiry", "poll-expiry", "approved-terminal", "approved-active-root", "concurrent-expiry"} {
			t.Run(mode, func(t *testing.T) {
				approved := strings.HasPrefix(mode, "approved-")
				workflowRef := wf.Ref
				if !approved {
					workflowRef = parallel.Ref
				}
				root := execute(command.LaunchRun, owner, "terminal-gate-"+mode+"-root", command.LaunchRunInput{ProjectRef: project.Ref, Target: entity.RunTarget{Type: "WORKFLOW", Ref: workflowRef}, Task: "Terminal gate has no retry effect"}, nil).Run
				origin := claim("terminal-gate-"+mode+"-origin", root.Ref)
				expiringNode := ""
				if !approved {
					active := execute(command.DelegateExecution, worker, "terminal-gate-"+mode+"-early", command.DelegateInput{LeaseRef: stringMap(origin, "leaseRef"), Fence: stringMap(origin, "fence"), Generation: runtimeRevisionMapInt64(origin, "generation"), TargetAgentRef: specialist.Ref, WorkflowStepKey: "early", Task: "Start parallel execution"}, nil).Run
					expiringNode = stringMap(claim("terminal-gate-"+mode+"-early-stage", active.Ref), "nodeRef")
				}
				child := execute(command.DelegateExecution, worker, "terminal-gate-"+mode+"-child", command.DelegateInput{LeaseRef: stringMap(origin, "leaseRef"), Fence: stringMap(origin, "fence"), Generation: runtimeRevisionMapInt64(origin, "generation"), TargetAgentRef: specialist.Ref, WorkflowStepKey: "step", Task: "Bounded gated stage"}, nil).Run
				stage := claim("terminal-gate-"+mode+"-stage", child.Ref)
				deadline, err := runtimecontract.DecodeRuntimeExecutionDeadline(stage["executionDeadline"])
				if err != nil || deadline == nil || len(deadline.Clocks) != 2 {
					t.Fatal("missing exact root and child clocks")
				}
				complete("terminal-gate-"+mode+"-stage-complete", stage, true)
				if mode != "approved-active-root" {
					complete("terminal-gate-"+mode+"-origin-complete", origin, true)
				}
				current, graph, err := service.GetRunGraph(ctx, owner, root.Ref)
				if err != nil || len(current.GateRefs) != 1 {
					t.Fatal("read pending child gate")
				}
				gate, err := service.GetOwnerGate(ctx, owner, current.GateRefs[0])
				if err != nil || gate.State != "OPEN" {
					t.Fatal("child gate is not open")
				}
				// OPEN OCC и скрытый foreign/unknown resource не должны доходить до expiry.
				before := snapshot(root.Ref)
				if _, e := resolve(owner, gate, mode+"-stale", "APPROVE", gate.Version+1); !errors.Is(e, errs.ErrVersionMismatch) {
					t.Fatal("open gate OCC changed", e)
				}
				foreign := owner
				foreign.ProjectRef = otherID
				if _, e := resolve(foreign, gate, mode+"-foreign", "APPROVE", gate.Version); !errors.Is(e, errs.ErrNotFound) {
					t.Fatal("foreign gate became visible", e)
				}
				unknown := gate
				unknown.Ref = "gat_unknown_terminal_fixture"
				if _, e := resolve(owner, unknown, mode+"-unknown", "APPROVE", 1); !errors.Is(e, errs.ErrNotFound) {
					t.Fatal("unknown gate became visible", e)
				}
				if snapshot(root.Ref) != before {
					t.Fatal("negative open-gate admission changed owner state")
				}
				if approved {
					result, e := resolve(owner, gate, mode+"-approve", "APPROVE", gate.Version)
					if e != nil || result.Gate == nil || result.Gate.State != "APPROVED" {
						t.Fatal("initial child approval failed", e)
					}
					current = *result.Run
					if mode == "approved-terminal" {
						// Root WAITING_HUMAN блокирует claim queued callback. Сначала approval,
						// затем настоящий callback claim/complete и свежее чтение terminal графа.
						beforeCallback, queued, e := service.GetRunGraph(ctx, owner, root.Ref)
						if e != nil || beforeCallback.State != "RUNNING" {
							t.Fatal("approved root is not ready for its callback", e)
						}
						callbackQueued := false
						for _, node := range queued.Nodes {
							callbackQueued = callbackQueued || node.Type == "AGENT_EXECUTION" && node.RunRef == root.Ref && node.State == "QUEUED"
						}
						if !callbackQueued {
							t.Fatal("approved root lost its actual callback work")
						}
						callback := claim("terminal-gate-approved-terminal-callback", root.Ref)
						complete("terminal-gate-approved-terminal-callback-complete", callback, true)
						current, graph, e = service.GetRunGraph(ctx, owner, root.Ref)
						if e != nil {
							t.Fatal("read fully drained callback graph", e)
						}
						if current.State != "SUCCEEDED" {
							t.Fatal("approved root did not finish normally")
						}
						for _, node := range graph.Nodes {
							if contains([]string{"PLANNED", "QUEUED", "RUNNING", "WAITING"}, node.State) {
								t.Fatal("approved terminal fixture retained planned or callback work")
							}
						}
					} else if current.State != "RUNNING" {
						t.Fatal("closed child fixture lost its still-active coordinator")
					}
				}
				waitClock(deadline.EffectiveDeadlineAt)
				if !approved {
					// Сравниваем exact event set по неизменённому pre-expiry графу, включая все runs.
					expected := []string{}
					runs := map[string]bool{}
					for _, node := range graph.Nodes {
						runs[node.RunRef] = true
						if contains([]string{"PLANNED", "QUEUED", "RUNNING", "WAITING"}, node.State) {
							state := "CANCELLED"
							if node.Type == "ROOT_PROCESS" || node.Ref == expiringNode {
								state = "FAILED"
							}
							expected = append(expected, strings.Join([]string{"NODE_STATE_CHANGED", node.Ref, node.Ref, "", "FAILED", state, runtimeTimeoutSummary}, "|"))
						}
					}
					for ref := range runs {
						value, e := service.GetRun(ctx, owner, ref)
						if e != nil {
							t.Fatal("read pre-expiry run", e)
						}
						if contains([]string{"QUEUED", "RUNNING", "WAITING_HUMAN", "CANCELLING"}, value.State) {
							expected = append(expected, strings.Join([]string{"RUN_STATE_CHANGED", ref, "", "", "FAILED", "", runtimeTimeoutSummary}, "|"))
						}
					}
					expected = append(expected, strings.Join([]string{"OWNER_GATE_RESOLVED", gate.Ref, gate.NodeRef, gate.Ref, "FAILED", "CANCELLED", runtimeTimeoutSummary}, "|"))
					poll := func() error {
						_, e := service.Execute(ctx, command.Command{Kind: command.ClaimExecution, Principal: worker,
							Mutation: value.Mutation{IdempotencyKey: "terminal-gate-" + mode + "-expiry-poll"}, Payload: command.LeaseInput{WorkloadInstance: "terminal-gate-expiry", Limit: 1}})
						return e
					}
					if mode == "poll-expiry" {
						if e := poll(); e != nil {
							t.Fatal("canonical expiry poll failed", e)
						}
					} else {
						var done chan error
						if mode == "concurrent-expiry" {
							done = make(chan error, 1)
							go func() { done <- poll() }()
						}
						_, e := resolve(owner, gate, mode+"-first-late", "APPROVE", gate.Version)
						if done != nil {
							if e := <-done; e != nil {
								t.Fatal("concurrent expiry poll failed", e)
							}
						}
						if !errors.Is(e, errs.ErrForbidden) && !(mode == "concurrent-expiry" && errors.Is(e, errs.ErrAlreadyResolved)) {
							t.Fatal("overdue gate did not close its graph", e)
						}
					}
					var raw []byte
					if e := pool.QueryRow(ctx, terminalGateDeadlineEvents, root.Ref, current.EventSequence).Scan(&raw); e != nil {
						t.Fatal("read exact expiry events", e)
					}
					var tuples [][]string
					if json.Unmarshal(raw, &tuples) != nil {
						t.Fatal("decode exact expiry events")
					}
					actual := []string{}
					for _, tuple := range tuples {
						actual = append(actual, strings.Join(tuple, "|"))
					}
					sort.Strings(expected)
					sort.Strings(actual)
					if !reflect.DeepEqual(actual, expected) {
						t.Fatalf("expiry event set changed: actual=%v expected=%v", actual, expected)
					}
				}
				gate, err = service.GetOwnerGate(ctx, owner, gate.Ref)
				if err != nil || !contains([]string{"APPROVED", "CANCELLED"}, gate.State) {
					t.Fatal("terminal gate readback failed")
				}
				before = snapshot(root.Ref)
				for _, decision := range []string{"APPROVE", "REJECT", "REQUEST_CHANGES", "CANCEL"} {
					if _, e := resolve(owner, gate, mode+"-closed-"+decision, decision, gate.Version); !errors.Is(e, errs.ErrAlreadyResolved) {
						t.Fatal("closed gate became retryable or executable", e)
					}
				}
				if approved {
					if _, e := resolve(owner, gate, mode+"-approve", "APPROVE", gate.Version-1); e != nil {
						t.Fatal("successful receipt replay lost its prior authority path", e)
					}
				}
				if snapshot(root.Ref) != before {
					t.Fatal("closed decision/replay changed graph, receipts, audit, outbox or runtime effects")
				}
				if mode == "approved-active-root" {
					fresh, e := service.GetRun(ctx, owner, root.Ref)
					if e != nil || fresh.State != "RUNNING" {
						t.Fatal("historical child clock expired the active root")
					}
					execute(command.CancelRun, owner, "terminal-gate-active-cleanup", command.RunCommandInput{RunRef: root.Ref, Reason: "Synthetic fixture cleanup"}, &fresh.Version)
				}
			})
		}
	})
	t.Run("durable-workflow-deadline", func(t *testing.T) {
		short := draft
		short.TimeoutSeconds = 1
		wf := execute(command.CreateWorkflow, owner, "timeout-create", command.WorkflowInput{ProjectRef: project.Ref, Name: "Clock", Purpose: draft.Purpose, CoordinatorAgentRef: coordinator.Ref, Draft: &short}, nil).Workflow
		wf = execute(command.ValidateWorkflow, owner, "timeout-validate", command.WorkflowInput{Ref: wf.Ref}, &wf.Version).Workflow
		wf = execute(command.PublishWorkflow, owner, "timeout-publish", command.WorkflowInput{Ref: wf.Ref}, &wf.Version).Workflow
		for _, operation := range []command.Kind{command.RenewExecution, command.CompleteExecution, command.DelegateExecution} {
			key := "timeout-" + string(operation)
			root := execute(command.LaunchRun, owner, key+"-root", command.LaunchRunInput{ProjectRef: project.Ref, Target: entity.RunTarget{Type: "WORKFLOW", Ref: wf.Ref}, Task: "Bounded clock"}, nil).Run
			// Даже очередь дольше configured срока не запускает часы.
			if operation == command.RenewExecution {
				time.Sleep(1100 * time.Millisecond)
			}
			if queued := read(root.Ref); queued.State != "QUEUED" || queued.StartedAt != nil {
				t.Fatal("workflow launch record is shown as started before a claim")
			}
			assertWorkflowClockUnset(t, ctx, pool, root.Ref)
			lease := claim(key+"-claim", root.Ref)
			deadline, err := runtimecontract.DecodeRuntimeExecutionDeadline(lease["executionDeadline"])
			if err != nil || deadline == nil || len(deadline.Clocks) != 1 || deadline.Clocks[0].TimeoutSeconds != 1 {
				t.Fatalf("exact first claim clock missing: %v", err)
			}
			if started := read(root.Ref); started.State != "RUNNING" || started.StartedAt == nil || !started.StartedAt.Equal(deadline.Clocks[0].StartedAt) {
				t.Fatal("workflow first claim did not publish its real start")
			}
			initial := deadline.Clocks[0]
			renewed := execute(command.RenewExecution, worker, key+"-initial-renew", command.LeaseInput{LeaseRef: stringMap(lease, "leaseRef"), Fence: stringMap(lease, "fence"), Generation: runtimeRevisionMapInt64(lease, "generation")}, nil)
			if stringMap(renewed.Runtime, "leaseRef") != stringMap(lease, "leaseRef") {
				t.Fatal("renew changed lease")
			}
			time.Sleep(time.Until(initial.DeadlineAt) + 100*time.Millisecond)
			var payload any = command.LeaseInput{LeaseRef: stringMap(lease, "leaseRef"), Fence: stringMap(lease, "fence"), Generation: runtimeRevisionMapInt64(lease, "generation")}
			if operation == command.CompleteExecution {
				payload = command.CompleteExecutionInput{LeaseRef: stringMap(lease, "leaseRef"), Fence: stringMap(lease, "fence"), Generation: runtimeRevisionMapInt64(lease, "generation"), Success: true, ResultSummary: "Late success must not win", Usage: turnUsageFixture(), NativeSession: nativeCheckpointFixture("00000000-0000-4000-8000-000000000001", 1, strings.Repeat("d", 64), 26276)}
			}
			if operation == command.DelegateExecution {
				payload = command.DelegateInput{LeaseRef: stringMap(lease, "leaseRef"), Fence: stringMap(lease, "fence"), Generation: runtimeRevisionMapInt64(lease, "generation"), TargetAgentRef: specialist.Ref, WorkflowStepKey: "step", Task: "Must not create child"}
			}
			_, err = service.Execute(ctx, command.Command{Kind: operation, Principal: worker, Mutation: value.Mutation{IdempotencyKey: key + "-late"}, Payload: payload})
			if !errors.Is(err, errs.ErrForbidden) {
				t.Fatalf("late %s not denied: %v", operation, err)
			}
			current := read(root.Ref)
			if current.State != "FAILED" || current.SafeErrorCode != "RUNTIME_TIMEOUT" {
				t.Fatalf("timeout not committed: %s/%s", current.State, current.SafeErrorCode)
			}
			if operation == command.CompleteExecution {
				var archiveHash string
				var archiveSize int64
				if current.Usage.TotalTokens != turnUsageFixture().TotalTokens || pool.QueryRow(ctx, queryRuntimeDeadlineArchiveProof, pgx.StrictNamedArgs{"run_ref": root.Ref}).Scan(&archiveHash, &archiveSize) != nil || archiveHash != strings.Repeat("d", 64) || archiveSize != 26276 {
					t.Fatal("late complete lost already measured usage or verified archive pins")
				}
			}
			var started, ends time.Time
			var seconds int32
			var step string
			var leases, nodes int64
			var eligible bool
			if pool.QueryRow(ctx, queryRuntimeDeadlineProof, pgx.StrictNamedArgs{"run_ref": root.Ref}).Scan(&started, &ends, &seconds, &step, &leases, &nodes, &eligible) != nil || leases != 0 || nodes != 0 || eligible || !started.Equal(initial.StartedAt) || !ends.Equal(initial.DeadlineAt) {
				t.Fatal("timeout left active graph or reset clock")
			}
		}
	})
	t.Run("step-clock-includes-human-gate-and-waiting", func(t *testing.T) {
		for _, gatedStep := range []bool{false, true} {
			name := map[bool]string{false: "waiting", true: "gate"}[gatedStep]
			short := draft
			short.TimeoutSeconds = 60
			short.Steps = append([]entity.WorkflowStep{}, draft.Steps...)
			short.Steps[0].TimeoutSeconds = 1
			short.Steps[0].HumanGateAfter = gatedStep
			if gatedStep {
				short.Steps[0].GateDecisions = []string{"APPROVE", "REJECT", "REQUEST_CHANGES", "CANCEL"}
			}
			wf := execute(command.CreateWorkflow, owner, "step-clock-"+name+"-create", command.WorkflowInput{ProjectRef: project.Ref, Name: "Step clock " + name, Purpose: draft.Purpose, CoordinatorAgentRef: coordinator.Ref, Draft: &short}, nil).Workflow
			wf = execute(command.ValidateWorkflow, owner, "step-clock-"+name+"-validate", command.WorkflowInput{Ref: wf.Ref}, &wf.Version).Workflow
			wf = execute(command.PublishWorkflow, owner, "step-clock-"+name+"-publish", command.WorkflowInput{Ref: wf.Ref}, &wf.Version).Workflow
			root := execute(command.LaunchRun, owner, "step-clock-"+name+"-root", command.LaunchRunInput{ProjectRef: project.Ref, Target: entity.RunTarget{Type: "WORKFLOW", Ref: wf.Ref}, Task: "Exact step wall clock"}, nil).Run
			origin := claim("step-clock-"+name+"-coordinator", root.Ref)
			originClock, _ := runtimecontract.DecodeRuntimeExecutionDeadline(origin["executionDeadline"])
			child := execute(command.DelegateExecution, worker, "step-clock-"+name+"-delegate", command.DelegateInput{LeaseRef: stringMap(origin, "leaseRef"), Fence: stringMap(origin, "fence"), Generation: runtimeRevisionMapInt64(origin, "generation"), TargetAgentRef: specialist.Ref, WorkflowStepKey: "step", Task: "Exact stage"}, nil).Run
			complete("step-clock-"+name+"-coordinator-complete", origin, true)
			if !gatedStep {
				time.Sleep(1100 * time.Millisecond)
			}
			if queued := read(child.Ref); queued.State != "QUEUED" || queued.StartedAt != nil {
				t.Fatal("workflow stage is shown as started before its claim")
			}
			assertWorkflowClockUnset(t, ctx, pool, child.Ref)
			stage := claim("step-clock-"+name+"-stage", child.Ref)
			deadline, err := runtimecontract.DecodeRuntimeExecutionDeadline(stage["executionDeadline"])
			if err != nil || deadline == nil || len(deadline.Clocks) != 2 {
				t.Fatal("stage did not inherit root and own immutable clocks")
			}
			var stepClock runtimecontract.RuntimeExecutionClock
			for _, clock := range deadline.Clocks {
				if clock.RunRef == root.Ref && (!clock.StartedAt.Equal(originClock.Clocks[0].StartedAt) || !clock.DeadlineAt.Equal(originClock.Clocks[0].DeadlineAt)) {
					t.Fatal("root clock reset on stage claim")
				}
				if clock.RunRef == child.Ref {
					stepClock = clock
				}
			}
			if stepClock.StepKey != "step" || stepClock.TimeoutSeconds != 1 || !deadline.EffectiveDeadlineAt.Equal(stepClock.DeadlineAt) {
				t.Fatal("step timeout not pinned")
			}
			if started := read(child.Ref); started.State != "RUNNING" || started.StartedAt == nil || !started.StartedAt.Equal(stepClock.StartedAt) {
				t.Fatal("step first claim did not publish its own start")
			}
			var gate entity.OwnerGate
			if gatedStep {
				complete("step-clock-"+name+"-stage-complete", stage, true)
				current := read(root.Ref)
				if len(current.GateRefs) != 1 {
					t.Fatal("step owner gate missing")
				}
				gate, err = service.GetOwnerGate(ctx, owner, current.GateRefs[0])
				if err != nil || gate.State != "OPEN" {
					t.Fatal("step gate not open")
				}
			}
			time.Sleep(time.Until(stepClock.DeadlineAt) + 100*time.Millisecond)
			if gatedStep {
				_, err = service.Execute(ctx, command.Command{Kind: command.ResolveOwnerGate, Principal: owner, Mutation: value.Mutation{IdempotencyKey: "step-clock-" + name + "-late-approve", ExpectedVersion: &gate.Version}, Payload: command.GateResolutionInput{GateRef: gate.Ref, Decision: "APPROVE", Comment: "Resume after human review"}})
				if err != nil {
					t.Fatalf("human wait exhausted execution time: %v", err)
				}
				latest, e := service.GetOwnerGate(ctx, owner, gate.Ref)
				if e != nil || latest.State != "APPROVED" {
					t.Fatal("late decision was not preserved")
				}
				callback := claim("step-clock-resumed-callback", root.Ref)
				complete("step-clock-resumed-complete", callback, true)
				if read(root.Ref).State != "SUCCEEDED" {
					t.Fatal("approved step did not complete after its original deadline")
				}
				continue
			} else {
				items := execute(command.ClaimExecution, worker, "step-clock-waiting-poll", command.LeaseInput{WorkloadInstance: "workflow-launch-fixture", Limit: 1}, nil).RuntimeItems
				if len(items) != 0 {
					t.Fatal("expired waiting graph created a new claim")
				}
			}
			current := read(root.Ref)
			if current.State != "FAILED" || current.SafeErrorCode != "RUNTIME_TIMEOUT" {
				t.Fatal("step expiry did not terminalize complete owner graph")
			}
		}
	})
	t.Run("reclaim-and-owner-retry-clock", func(t *testing.T) {
		root := execute(command.LaunchRun, owner, "reclaim-clock-root", command.LaunchRunInput{ProjectRef: project.Ref, Target: entity.RunTarget{Type: "WORKFLOW", Ref: workflow.Ref}, Task: "Exact reclaim and retry"}, nil).Run
		initial := claim("reclaim-clock-initial", root.Ref)
		if _, err := pool.Exec(ctx, queryRuntimeDeadlineResetDenied, pgx.StrictNamedArgs{"run_ref": root.Ref}); err == nil {
			t.Fatal("DB accepted reset of owner first-start")
		}
		var previousExpiry time.Time
		if pool.QueryRow(ctx, queryAssistantCurrentConfigurationExpire, stringMap(initial, "leaseRef")).Scan(&previousExpiry) != nil {
			t.Fatal("exact synthetic lease expiry fixture failed")
		}
		// Reconcile the expired lease without assigning a second writer while the
		// original writer still owns its native checkpoint.
		reconciled := execute(command.ClaimExecution, worker, "reclaim-clock-expire", command.LeaseInput{
			WorkloadInstance: "workflow-launch-fixture", Limit: 1,
			SchedulingCapacity: &command.RuntimeSchedulingCapacity{ObservedAt: time.Now(), Overhead: command.RuntimeNodeCapacity{Pods: 1}},
		}, nil)
		if len(reconciled.RuntimeItems) != 0 || read(root.Ref).State != "RUNNING" {
			t.Fatal("expired lease reconciliation restarted or stopped an active workflow")
		}
		if stopped := complete("reclaim-clock-stopped-writer", initial, true); stopped.Runtime["nativeCheckpointRecorded"] != true {
			t.Fatal("expired writer did not record its exact stopped checkpoint")
		}
		reclaimed := claim("reclaim-clock-again", root.Ref)
		if runtimeRevisionMapInt64(reclaimed, "generation") <= runtimeRevisionMapInt64(initial, "generation") || stringMap(reclaimed, "leaseRef") == stringMap(initial, "leaseRef") {
			t.Fatal("reclaim did not issue fresh fenced lease")
		}
		_, err := service.Execute(ctx, command.Command{Kind: command.RenewExecution, Principal: worker, Mutation: value.Mutation{IdempotencyKey: "reclaim-clock-old-renew"}, Payload: command.LeaseInput{LeaseRef: stringMap(initial, "leaseRef"), Fence: stringMap(initial, "fence"), Generation: runtimeRevisionMapInt64(initial, "generation")}})
		if !errors.Is(err, errs.ErrForbidden) {
			t.Fatal("old reclaimed fence renewed")
		}
		cancelRun("reclaim-clock-cancel", root.Ref)
		if stopped := complete("reclaim-clock-cancelled-writer", reclaimed, true); stopped.Runtime["nativeCheckpointRecorded"] != true {
			t.Fatal("cancelled writer did not record its exact stopped checkpoint")
		}
		cancelled := read(root.Ref)
		retry := execute(command.RetryRun, owner, "reclaim-clock-retry", command.RunCommandInput{RunRef: root.Ref}, &cancelled.Version).Run
		if retry.Ref == root.Ref {
			t.Fatal("retry reused immutable owner clock")
		}
		retried := claim("reclaim-clock-retry-first", retry.Ref)
		oldDeadline, _ := runtimecontract.DecodeRuntimeExecutionDeadline(initial["executionDeadline"])
		newDeadline, _ := runtimecontract.DecodeRuntimeExecutionDeadline(retried["executionDeadline"])
		if newDeadline == nil || len(newDeadline.Clocks) != 1 || !newDeadline.Clocks[0].StartedAt.After(oldDeadline.Clocks[0].StartedAt) {
			t.Fatal("owner retry did not start a new clock")
		}
		cancelRun("reclaim-clock-retry-cleanup", retry.Ref)
	})
	t.Run("ordinary-sequential-delegation-callback", func(t *testing.T) {
		// Обычный Manager продолжает задачу после callback, сохраняя только
		// текущую capability. Каждая делегация принадлежит свежей attempt.
		agent := createLifecycleAgent(t, ctx, service, owner, project.Ref, "ordinary-manager", "Ordinary manager")
		agent = *execute(command.ChangeAgentCapability, owner, "ordinary-manager-cap", command.AgentBindingInput{AgentRef: agent.Ref, BindingRef: "platform.run.delegate", Enabled: true}, &agent.Version).Agent
		parent := execute(command.LaunchRun, owner, "ordinary-parent", command.LaunchRunInput{ProjectRef: project.Ref, Target: entity.RunTarget{Type: "AGENT", Ref: agent.Ref}, Task: "Delegate review, then delegate response.", Input: map[string]any{"root-only": "Must not inherit"}}, nil).Run
		initial := claim("ordinary-initial-claim", parent.Ref)
		current := initial
		for index, stage := range []string{"review", "response"} {
			targets, ok := current["delegationTargets"].([]map[string]string)
			found := false
			for _, target := range targets {
				found = found || target["ref"] == specialist.Ref
			}
			if !ok || !found || !strings.Contains(strings.Join(runtimecontract.RuntimeMCPToolNames(runtimecontract.RunnerInput{DelegationTargets: runtimeRevisionDelegationTargets(current["delegationTargets"])}), ","), "delegate_agent") {
				t.Fatalf("ordinary %s lost its delegation catalog", stage)
			}
			delegated := execute(command.DelegateExecution, worker, "ordinary-"+stage+"-delegate", command.DelegateInput{LeaseRef: stringMap(current, "leaseRef"), Fence: stringMap(current, "fence"), Generation: runtimeRevisionMapInt64(current, "generation"), TargetAgentRef: specialist.Ref, Task: "Complete bounded " + stage, Input: map[string]any{"child-only": stage}}, nil)
			child := delegated.Run
			bound := false
			for _, node := range delegated.Graph.Nodes {
				bound = bound || (node.RunRef == child.Ref && node.ParentNodeRef == stringMap(current, "nodeRef") && node.Type == "AGENT_EXECUTION")
			}
			if !bound {
				t.Fatal("ordinary child lost its current server-owned parent node")
			}
			complete("ordinary-"+stage+"-parent-complete", current, true)
			childLease := claim("ordinary-"+stage+"-child-claim", child.Ref)
			childInput, ok := childLease["input"].(map[string]any)
			if !ok || len(childInput) != 1 || childInput["child-only"] != stage {
				t.Fatal("ordinary delegation changed its payload-only input")
			}
			complete("ordinary-"+stage+"-child-complete", childLease, true)
			if index == 0 {
				current = claim("ordinary-review-callback", parent.Ref)
				if stringMap(current, "sessionRef") != stringMap(initial, "sessionRef") || stringMap(current, "nodeRef") == stringMap(initial, "nodeRef") || stringMap(current, "runtimeRevisionRef") == stringMap(initial, "runtimeRevisionRef") {
					t.Fatal("ordinary callback did not receive a fresh execution in the same session")
				}
				if _, err := service.Execute(ctx, command.Command{Kind: command.DelegateExecution, Principal: worker, Mutation: value.Mutation{IdempotencyKey: "ordinary-stale-delegate"}, Payload: command.DelegateInput{LeaseRef: stringMap(initial, "leaseRef"), Fence: stringMap(initial, "fence"), Generation: runtimeRevisionMapInt64(initial, "generation"), TargetAgentRef: specialist.Ref, Task: "Reject stale attempt"}}); err == nil {
					t.Fatal("completed initial lease delegated a new child")
				}
			}
		}
		agent = *execute(command.ChangeAgentCapability, owner, "ordinary-manager-revoke", command.AgentBindingInput{AgentRef: agent.Ref, BindingRef: "platform.run.delegate", Enabled: false}, &agent.Version).Agent
		last := claim("ordinary-response-callback", parent.Ref)
		if targets, _ := last["delegationTargets"].([]map[string]string); len(targets) != 0 {
			t.Fatal("revoked ordinary callback retained delegation targets")
		}
		if _, err := service.Execute(ctx, command.Command{Kind: command.DelegateExecution, Principal: worker, Mutation: value.Mutation{IdempotencyKey: "ordinary-revoked-delegate"}, Payload: command.DelegateInput{LeaseRef: stringMap(last, "leaseRef"), Fence: stringMap(last, "fence"), Generation: runtimeRevisionMapInt64(last, "generation"), TargetAgentRef: specialist.Ref, Task: "Reject revoked capability"}}); !errors.Is(err, errs.ErrForbidden) {
			t.Fatalf("revoked callback delegation was not forbidden: %v", err)
		}
		completed := complete("ordinary-last-complete", last, true)
		if completed.Run == nil || completed.Run.State != "SUCCEEDED" {
			t.Fatal("ordinary sequential delegation did not complete")
		}
	})
	t.Run("two-step-authoritative-callback", func(t *testing.T) {
		specialist = *execute(command.ChangeAgentCapability, owner, "two-artifact-cap", command.AgentBindingInput{AgentRef: specialist.Ref, BindingRef: runtimecontract.ArtifactCapability, Enabled: true}, &specialist.Version).Agent
		twoStep := draft
		twoStep.Steps = append([]entity.WorkflowStep{}, draft.Steps...)
		twoStep.Steps[0].Key = "step001"
		twoStep.Steps[0].RequiredCapabilityKeys = []string{"platform.run.launch", runtimecontract.ArtifactCapability}
		second := twoStep.Steps[0]
		second.Key, second.Position, second.Name = "step002", 2, "Documentation"
		twoStep.Steps = append(twoStep.Steps, second)
		wf := execute(command.CreateWorkflow, owner, "two-create", command.WorkflowInput{ProjectRef: project.Ref, Name: "Two steps", Purpose: draft.Purpose, CoordinatorAgentRef: coordinator.Ref, Draft: &twoStep}, nil).Workflow
		wf = execute(command.ValidateWorkflow, owner, "two-validate", command.WorkflowInput{Ref: wf.Ref}, &wf.Version).Workflow
		wf = execute(command.PublishWorkflow, owner, "two-publish", command.WorkflowInput{Ref: wf.Ref}, &wf.Version).Workflow
		selectedWorkflow = wf.Ref
		parent := execute(command.LaunchRun, owner, "two-parent", command.LaunchRunInput{ProjectRef: project.Ref, Target: entity.RunTarget{Type: "AGENT", Ref: manager.Ref}, Task: "Complete both steps once."}, nil).Run
		origin := claim("two-parent-claim", parent.Ref)
		child := launch("two-launch", origin)
		complete("two-parent-complete", origin, true)
		coord := claim("two-coord-claim", child.Run.Ref)
		first := execute(command.DelegateExecution, worker, "two-first", command.DelegateInput{LeaseRef: stringMap(coord, "leaseRef"), Fence: stringMap(coord, "fence"), Generation: runtimeRevisionMapInt64(coord, "generation"), TargetAgentRef: specialist.Ref, WorkflowStepKey: "step001", Task: "Produce authoritative first result."}, nil).Run
		complete("two-coord-complete", coord, true)
		firstLease := claim("two-first-claim", first.Ref)
		body := []byte("Verified architecture result")
		digest := sha256.Sum256(body)
		firstInput := withCompletionFiles(command.CompleteExecutionInput{NativeSession: nativeCheckpointForClaimFixture(firstLease), LeaseRef: stringMap(firstLease, "leaseRef"), Fence: stringMap(firstLease, "fence"), Generation: runtimeRevisionMapInt64(firstLease, "generation"), Success: true, ResultSummary: "Authoritative architecture completed", Usage: turnUsageFixture()}, []completionFileFixture{{FileName: "architecture.txt", MediaType: "text/plain", SHA256: hex.EncodeToString(digest[:]), SizeBytes: int64(len(body)), Content: body}})
		firstResult := execute(command.CompleteExecution, worker, "two-first-complete", firstInput, nil)
		callback := claim("two-first-callback", child.Run.Ref)
		task := stringMap(callback, "task")
		if !strings.Contains(task, first.Ref) || !strings.Contains(task, "Authoritative architecture completed") || !strings.Contains(task, "step002") {
			t.Fatal("current callback task lacks authoritative result and next step")
		}
		if len(firstResult.Run.ArtifactRefs) != 1 || !strings.Contains(task, firstResult.Run.ArtifactRefs[0]) {
			t.Fatal("current callback task lacks authoritative child artifact ref")
		}
		next := execute(command.DelegateExecution, worker, "two-second", command.DelegateInput{LeaseRef: stringMap(callback, "leaseRef"), Fence: stringMap(callback, "fence"), Generation: runtimeRevisionMapInt64(callback, "generation"), TargetAgentRef: specialist.Ref, WorkflowStepKey: "step002", Task: "Use the first result for documentation."}, nil).Run
		complete("two-first-callback-complete", callback, true)
		secondLease := claim("two-second-claim", next.Ref)
		complete("two-second-complete", secondLease, true)
		complete("two-second-complete", secondLease, true)
		complete("two-second-callback-complete", claim("two-second-callback", child.Run.Ref), true)
		complete("two-parent-callback-complete", claim("two-parent-callback", parent.Ref), true)
		if read(child.Run.Ref).State != "SUCCEEDED" || read(parent.Ref).State != "SUCCEEDED" {
			t.Fatal("two-step workflow did not complete")
		}
		if len(execute(command.ClaimExecution, worker, "two-no-repeat", command.LeaseInput{WorkloadInstance: "workflow-launch-fixture", Limit: 1}, nil).RuntimeItems) != 0 {
			t.Fatal("completed callback was repeated")
		}
		// Незавершённый step002 сам по себе не является новым callback.
		idleParent := execute(command.LaunchRun, owner, "idle-parent", command.LaunchRunInput{ProjectRef: project.Ref, Target: entity.RunTarget{Type: "AGENT", Ref: manager.Ref}, Task: "Do not repeat empty continuations."}, nil).Run
		idleOrigin := claim("idle-parent-claim", idleParent.Ref)
		idleWF := launch("idle-launch", idleOrigin)
		complete("idle-parent-complete", idleOrigin, true)
		idleCoord := claim("idle-coord-claim", idleWF.Run.Ref)
		idleChild := execute(command.DelegateExecution, worker, "idle-first", command.DelegateInput{LeaseRef: stringMap(idleCoord, "leaseRef"), Fence: stringMap(idleCoord, "fence"), Generation: runtimeRevisionMapInt64(idleCoord, "generation"), TargetAgentRef: specialist.Ref, WorkflowStepKey: "step001", Task: "Complete one child."}, nil).Run
		complete("idle-coord-complete", idleCoord, true)
		complete("idle-first-complete", claim("idle-first-claim", idleChild.Ref), true)
		complete("idle-callback-complete", claim("idle-callback", idleWF.Run.Ref), true)
		if read(idleWF.Run.Ref).State != "FAILED" || read(idleWF.Run.Ref).SafeErrorCode != "RUNTIME_WORKFLOW_INCOMPLETE" {
			t.Fatal("missing published step did not terminate incomplete workflow")
		}
		complete("idle-parent-callback-complete", claim("idle-parent-callback", idleParent.Ref), true)
		if len(execute(command.ClaimExecution, worker, "idle-no-repeat", command.LeaseInput{WorkloadInstance: "workflow-launch-fixture", Limit: 1}, nil).RuntimeItems) != 0 {
			t.Fatal("missing workflow step generated another callback without new receipt")
		}
	})
	t.Run("coordinator-step-materialization", func(t *testing.T) {
		selfDraft := draft
		selfDraft.Steps = append([]entity.WorkflowStep{}, draft.Steps...)
		selfStep := draft.Steps[0]
		selfStep.Key, selfStep.Position, selfStep.AgentRef = "self-finalize", 2, coordinator.Ref
		selfDraft.Steps = append(selfDraft.Steps, selfStep)
		wf := execute(command.CreateWorkflow, owner, "self-create", command.WorkflowInput{ProjectRef: project.Ref, Name: "Explicit coordinator step", Purpose: draft.Purpose, CoordinatorAgentRef: coordinator.Ref, Draft: &selfDraft}, nil).Workflow
		wf = execute(command.ValidateWorkflow, owner, "self-validate", command.WorkflowInput{Ref: wf.Ref}, &wf.Version).Workflow
		wf = execute(command.PublishWorkflow, owner, "self-publish", command.WorkflowInput{Ref: wf.Ref}, &wf.Version).Workflow
		selectedWorkflow = wf.Ref
		parent := execute(command.LaunchRun, owner, "self-parent", command.LaunchRunInput{ProjectRef: project.Ref, Target: entity.RunTarget{Type: "AGENT", Ref: manager.Ref}, Task: "Complete explicit coordinator step once."}, nil).Run
		origin := claim("self-parent-claim", parent.Ref)
		child := launch("self-launch", origin)
		complete("self-parent-complete", origin, true)
		coord := claim("self-coord-claim", child.Run.Ref)
		first := execute(command.DelegateExecution, worker, "self-first", command.DelegateInput{LeaseRef: stringMap(coord, "leaseRef"), Fence: stringMap(coord, "fence"), Generation: runtimeRevisionMapInt64(coord, "generation"), TargetAgentRef: specialist.Ref, WorkflowStepKey: "step", Task: "Complete first step."}, nil).Run
		complete("self-coord-complete", coord, true)
		complete("self-first-complete", claim("self-first-claim", first.Ref), true)
		callback := claim("self-first-callback", child.Run.Ref)
		if !strings.Contains(stringMap(callback, "task"), "self-finalize") {
			t.Fatal("unmaterialized published coordinator step was hidden")
		}
		self := execute(command.DelegateExecution, worker, "self-final", command.DelegateInput{LeaseRef: stringMap(callback, "leaseRef"), Fence: stringMap(callback, "fence"), Generation: runtimeRevisionMapInt64(callback, "generation"), TargetAgentRef: coordinator.Ref, WorkflowStepKey: "self-finalize", Task: "Complete published final step."}, nil).Run
		complete("self-first-callback-complete", callback, true)
		complete("self-final-complete", claim("self-final-claim", self.Ref), true)
		finalCallback := claim("self-final-callback", child.Run.Ref)
		var snapshot struct {
			RemainingStepKeys []string `json:"remainingStepKeys"`
		}
		parts := strings.SplitN(stringMap(finalCallback, "task"), "\n\n", 2)
		if len(parts) != 2 || json.Unmarshal([]byte(parts[1]), &snapshot) != nil || len(snapshot.RemainingStepKeys) != 0 {
			t.Fatal("materialized coordinator step was proposed again")
		}
		complete("self-final-callback-complete", finalCallback, true)
		complete("self-parent-callback-complete", claim("self-parent-callback", parent.Ref), true)
		if read(child.Run.Ref).State != "SUCCEEDED" || read(parent.Ref).State != "SUCCEEDED" {
			t.Fatal("explicit coordinator step did not complete exactly once")
		}
	})
	for _, scenario := range []string{"parent-cancel", "owner-child-cancel", "parent-failure", "success", "nested-success", "early-nested-success", "owner-child-gate-reject"} {
		t.Run(scenario, func(t *testing.T) {
			selectedWorkflow = workflow.Ref
			if scenario == "owner-child-gate-reject" {
				selectedWorkflow = gated.Ref
			}
			parent := execute(command.LaunchRun, owner, scenario+"-parent", command.LaunchRunInput{ProjectRef: project.Ref, Target: entity.RunTarget{Type: "AGENT", Ref: manager.Ref}, Task: "Launch one required workflow."}, nil).Run
			origin := claim(scenario+"-parent-claim", parent.Ref)
			child := launch(scenario+"-launch", origin)
			replay := launch(scenario+"-launch", origin)
			if replay.Run.Ref != child.Run.Ref {
				t.Fatal("replay duplicated child root")
			}
			duplicate := launch(scenario+"-dedup", origin)
			if duplicate.Run.Ref != child.Run.Ref {
				t.Fatal("new transport key duplicated same accepted intent")
			}
			state, parentRef, rootRef, exact, _, _ := proof(child.Run.Ref)
			if state != "OPEN" || parentRef != parent.Ref || rootRef != child.Run.Ref || !exact || child.Run.ParentRunRef != parent.Ref || child.Run.Source != "AGENT_DELEGATION" {
				t.Fatal("server-owned origin or own WF root mismatch")
			}
			childLease := claim(scenario+"-child-claim", child.Run.Ref)
			capabilities, ok := childLease["capabilities"].([]string)
			if !ok || len(capabilities) != 1 || capabilities[0] != "platform.run.delegate" || len(runtimeRevisionGrants(childLease["integrationGrants"])) != 0 {
				t.Fatal("coordinator adopted capabilities outside published execution scope")
			}
			profiles, ok := childLease["managedMCPProfiles"].([]runtimecontract.ManagedMCPProfile)
			if !ok || len(profiles) != 0 {
				t.Fatal("coordinator adopted an excluded managed MCP profile")
			}
			var grandchild *entity.Run
			var nestedParentLease, grandchildLease map[string]any
			if scenario == "parent-cancel" || scenario == "owner-child-cancel" || scenario == "nested-success" || scenario == "early-nested-success" || scenario == "owner-child-gate-reject" {
				// Coordinator имеет только materialized delegate capability; nested
				// launch выполняет реальный step с явно опубликованным required key.
				delegated := execute(command.DelegateExecution, worker, scenario+"-nested-step", command.DelegateInput{LeaseRef: stringMap(childLease, "leaseRef"), Fence: stringMap(childLease, "fence"), Generation: runtimeRevisionMapInt64(childLease, "generation"), TargetAgentRef: specialist.Ref, WorkflowStepKey: "step", Task: "Launch one nested required workflow."}, nil)
				complete(scenario+"-nested-coord-complete", childLease, true)
				nestedParentLease = claim(scenario+"-nested-step-claim", delegated.Run.Ref)
				selectedWorkflow = workflow.Ref
				grandchild = launch(scenario+"-nested", nestedParentLease).Run
				grandchildLease = claim(scenario+"-nested-claim", grandchild.Ref)
			}
			if scenario == "parent-cancel" {
				currentParent := read(parent.Ref)
				func() {
					original := queryCommandsExecuteInsertAuditEventsRefProjectIdAction
					queryCommandsExecuteInsertAuditEventsRefProjectIdAction = queryRuntimeClaimAuditUnavailable
					defer func() { queryCommandsExecuteInsertAuditEventsRefProjectIdAction = original }()
					_, err := service.Execute(ctx, command.Command{Kind: command.CancelRun, Principal: owner, Mutation: value.Mutation{IdempotencyKey: "workflow-launch-atomic-cancel", ExpectedVersion: &currentParent.Version}, Payload: command.RunCommandInput{RunRef: parent.Ref}})
					if !errors.Is(err, errs.ErrUnavailable) {
						t.Fatalf("audit failure: %v", err)
					}
				}()
				if state, _, _, _, leases, _ := proof(child.Run.Ref); state != "OPEN" || leases != 1 || read(parent.Ref).State != "RUNNING" {
					t.Fatal("audit failure committed partial required graph")
				}
				cancelRun(scenario+"-cancel", parent.Ref)
				state, _, _, _, leases, turns := proof(child.Run.Ref)
				if state != "CANCELLED" || read(child.Run.Ref).State != "CANCELLED" || leases != 0 || turns != 0 {
					t.Fatal("parent cancel did not atomically close required root")
				}
				if state, _, _, _, leases, turns := proof(grandchild.Ref); state != "CANCELLED" || leases != 0 || turns != 0 {
					t.Fatal("parent cancellation left nested required root")
				}
				// Reject both commands until the cancelled writer returns its checkpoint.
				// До получения снимка от отменённого исполнителя запрещены и повтор, и новый ход.
				assertWorkspaceRetryBlocked(t, ctx, service, owner, *parent, "WORKSPACE_WRITER_UNCONFIRMED")
				parked := execute(command.ClaimExecution, worker, scenario+"-retry-before-stop-proof", command.LeaseInput{WorkloadInstance: "workflow-launch-fixture", Limit: 1}, nil)
				if len(parked.RuntimeItems) != 0 {
					t.Fatal("retry replaced the original native writer before its stop proof")
				}
				stopped := complete(scenario+"-stopped-native-proof", origin, true)
				if stopped.Run == nil || stopped.Run.State != "CANCELLED" || stopped.Runtime["nativeCheckpointRecorded"] != true {
					t.Fatal("stop proof did not settle the original native writer")
				}
				cancelled := read(parent.Ref)
				retried := execute(command.RetryRun, owner, scenario+"-retry", command.RunCommandInput{RunRef: parent.Ref}, &cancelled.Version).Run
				retryChild := launch(scenario+"-retry-launch", claim(scenario+"-retry-claim", retried.Ref)).Run
				if retryChild.Ref == child.Run.Ref || retried.Ref == parent.Ref {
					t.Fatal("retry reused old required origin")
				}
				if oldState, oldParent, _, _, _, _ := proof(child.Run.Ref); oldState != "CANCELLED" || oldParent != parent.Ref {
					t.Fatal("retry rewrote old required origin")
				}
				cancelRun(scenario+"-retry-cleanup", retried.Ref)
				return
			}
			if scenario == "parent-failure" {
				complete(scenario+"-fail", origin, false)
				if state, _, _, _, leases, turns := proof(child.Run.Ref); state != "CANCELLED" || leases != 0 || turns != 0 {
					t.Fatal("parent failure retained required child authority")
				}
				return
			}
			complete(scenario+"-parent-complete", origin, true)
			if read(parent.Ref).State != "RUNNING" {
				t.Fatal("parent finished before required workflow")
			}
			if scenario == "nested-success" || scenario == "early-nested-success" || scenario == "owner-child-gate-reject" {
				if scenario == "nested-success" || scenario == "owner-child-gate-reject" {
					complete(scenario+"-nested-parent-complete", nestedParentLease, true)
				}
				delegated := execute(command.DelegateExecution, worker, scenario+"-grand-step", command.DelegateInput{LeaseRef: stringMap(grandchildLease, "leaseRef"), Fence: stringMap(grandchildLease, "fence"), Generation: runtimeRevisionMapInt64(grandchildLease, "generation"), TargetAgentRef: specialist.Ref, WorkflowStepKey: "step", Task: "Complete nested canonical step."}, nil)
				complete(scenario+"-grand-coord-complete", grandchildLease, true)
				complete(scenario+"-grand-step-complete", claim(scenario+"-grand-step-claim", delegated.Run.Ref), true)
				complete(scenario+"-grand-callback-complete", claim(scenario+"-grand-callback", grandchild.Ref), true)
				if scenario == "early-nested-success" {
					complete(scenario+"-nested-parent-complete", nestedParentLease, true)
				}
				stepContinuation := claim(scenario+"-step-continuation", stringMap(nestedParentLease, "runRef"))
				var diagnostics map[string]any
				if pool.QueryRow(ctx, queryWorkflowLaunchOriginDiagnostics, pgx.StrictNamedArgs{"lease_ref": stringMap(stepContinuation, "leaseRef")}).Scan(&diagnostics) != nil || diagnostics["workflowStepKey"] != "step" || diagnostics["revisionCap"] != true {
					t.Fatal("required continuation widened canonical workflow step scope")
				}
				complete(scenario+"-step-continuation-complete", stepContinuation, true)
				if scenario == "owner-child-gate-reject" {
					gatedRun := read(child.Run.Ref)
					if len(gatedRun.GateRefs) != 1 {
						t.Fatal("required result owner gate missing")
					}
					gate, err := service.GetOwnerGate(ctx, owner, gatedRun.GateRefs[0])
					if err != nil || gate.State != "OPEN" {
						t.Fatal("required result did not preserve final owner gate")
					}
					execute(command.ResolveOwnerGate, owner, scenario+"-reject", command.GateResolutionInput{GateRef: gate.Ref, Decision: "REJECT", Comment: "Bounded owner rejection."}, &gate.Version)
					if state, _, _, _, leases, turns := proof(child.Run.Ref); state != "FAILED" || leases != 0 || turns != 0 {
						t.Fatal("owner reject left required workflow authority")
					}
					complete(scenario+"-parent-reject-callback", claim(scenario+"-parent-reject-claim", parent.Ref), true)
					if read(parent.Ref).State != "FAILED" {
						t.Fatal("owner-rejected required result permitted fake parent success")
					}
					return
				}
				complete(scenario+"-outer-callback-complete", claim(scenario+"-outer-callback", child.Run.Ref), true)
				complete(scenario+"-root-callback-complete", claim(scenario+"-root-callback", parent.Ref), true)
				if read(parent.Ref).State != "SUCCEEDED" || read(child.Run.Ref).State != "SUCCEEDED" || read(grandchild.Ref).State != "SUCCEEDED" {
					t.Fatal("required nested callback graph did not finish")
				}
				return
			}
			if scenario == "owner-child-cancel" {
				cancelRun(scenario+"-child-cancel", child.Run.Ref)
				if state, _, _, _, leases, turns := proof(grandchild.Ref); state != "CANCELLED" || leases != 0 || turns != 0 {
					t.Fatal("owner workflow cancellation retained required subtree")
				}
				callback := claim(scenario+"-callback", parent.Ref)
				complete(scenario+"-callback-complete", callback, true)
				if read(parent.Ref).State != "FAILED" {
					t.Fatal("cancelled required child permitted fake success")
				}
				return
			}
			targets, _ := childLease["delegationTargets"].([]map[string]string)
			if len(targets) != 1 {
				t.Fatalf("canonical workflow step catalog missing: %T", childLease["delegationTargets"])
			}
			delegated := execute(command.DelegateExecution, worker, scenario+"-step", command.DelegateInput{LeaseRef: stringMap(childLease, "leaseRef"), Fence: stringMap(childLease, "fence"), Generation: runtimeRevisionMapInt64(childLease, "generation"), TargetAgentRef: specialist.Ref, WorkflowStepKey: targets[0]["workflowStepKey"], Task: "Complete canonical step."}, nil)
			complete(scenario+"-coord-complete", childLease, true)
			complete(scenario+"-step-complete", claim(scenario+"-step-claim", delegated.Run.Ref), true)
			complete(scenario+"-wf-callback-complete", claim(scenario+"-wf-callback", child.Run.Ref), true)
			if read(child.Run.Ref).State != "SUCCEEDED" {
				t.Fatal("workflow did not own its canonical completion")
			}
			complete(scenario+"-parent-callback-complete", claim(scenario+"-parent-callback", parent.Ref), true)
			if read(parent.Ref).State != "SUCCEEDED" {
				t.Fatal("successful required result did not unblock parent")
			}
		})
	}
	t.Run("current-capability-and-lease", func(t *testing.T) {
		parent := execute(command.LaunchRun, owner, "denied-parent", command.LaunchRunInput{ProjectRef: project.Ref, Target: entity.RunTarget{Type: "AGENT", Ref: manager.Ref}, Task: "Revalidate exact current launch authority."}, nil).Run
		origin := claim("denied-claim", parent.Ref)
		deniedInput := workflowCatalogLaunchInput(t, service, launcher, origin, workflow.Ref, "Denied launch.")
		catalogReader := launcher
		catalogReader.Permission = "platform.runtime.execution.workflow.catalog"
		catalogRequest := query.ExecutionWorkflowCatalog{LeaseRef: stringMap(origin, "leaseRef"), Fence: stringMap(origin, "fence"), Generation: runtimeRevisionMapInt64(origin, "generation")}
		if _, err := service.GetExecutionWorkflowCatalog(ctx, catalogReader, catalogRequest); err != nil {
			t.Fatal("initial launch catalog", err)
		}
		toolInput := command.RunToolCallInput{LeaseRef: stringMap(origin, "leaseRef"), Fence: stringMap(origin, "fence"), Generation: runtimeRevisionMapInt64(origin, "generation"), CallRef: "tcl_launchproof01", Tool: "launch_workflow", CapabilityRef: "platform.run.launch", State: "RUNNING", Revision: 1, SafeParameters: map[string]any{"workflow_ref": workflow.Ref}}
		toolWorker := worker
		toolWorker.Permission = "platform.runtime.tool-call.record"
		activity := execute(command.RecordRunToolCall, toolWorker, "actual-native-tool", toolInput, nil)
		if activity.Event == nil || activity.Event.ToolCall == nil || activity.Event.Actor.Kind != "AGENT" || activity.Event.ToolCall.Tool != "launch_workflow" {
			t.Fatal("actual native activity consumer missing")
		}
		managerView, err := service.GetAgent(ctx, owner, manager.Ref)
		if err != nil {
			t.Fatal(err)
		}
		execute(command.ChangeAgentCapability, owner, "revoke-launch", command.AgentBindingInput{AgentRef: manager.Ref, BindingRef: "platform.run.launch", Enabled: false}, &managerView.Version)
		if _, err := service.GetExecutionWorkflowCatalog(ctx, catalogReader, catalogRequest); !errors.Is(err, errs.ErrNotFound) && !errors.Is(err, errs.ErrForbidden) {
			t.Fatalf("revoked catalog authority: %v", err)
		}
		toolInput.State = "SUCCEEDED"
		toolInput.Revision = 2
		if _, err := service.Execute(ctx, command.Command{Kind: command.RecordRunToolCall, Principal: toolWorker, Mutation: value.Mutation{IdempotencyKey: "workflow-launch-revoked-tool"}, Payload: toolInput}); !errors.Is(err, errs.ErrForbidden) {
			t.Fatalf("current native capability guard: %v", err)
		}
		input := command.Command{Kind: command.LaunchWorkflowExecution, Principal: launcher, Mutation: value.Mutation{IdempotencyKey: "workflow-launch-denied"}, Payload: deniedInput}
		if _, err := service.Execute(ctx, input); !errors.Is(err, errs.ErrNotFound) && !errors.Is(err, errs.ErrForbidden) {
			t.Fatalf("revoked capability accepted: %v", err)
		}
		cancelRun("denied-cleanup", parent.Ref)
	})
}
