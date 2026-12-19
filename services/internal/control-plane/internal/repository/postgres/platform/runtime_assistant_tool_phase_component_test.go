package platform

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	port "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	serviceplatform "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// queryAssistantToolPhaseCoordinates embeds organization/node/generation lookup for an exact
// fixture RuntimeRevision ref. It supplies trusted negative-test coordinates in the isolated
// database, not caller-issued execution authority.
// queryAssistantToolPhaseCoordinates встраивает organization/node/generation lookup точного
// fixture RuntimeRevision ref. Даёт trusted negative-test coordinates изолированной БД, а не
// caller-issued execution authority.
//
//go:embed testdata/sql/runtime_assistant_tool_phase_coordinates.sql
var queryAssistantToolPhaseCoordinates string

// queryAssistantToolPhaseSnapshotFixture embeds substitution of one immutable-snapshot JSON field
// only inside the disposable administrator transaction. The test enables its dedicated guard
// override and always rolls back; production snapshot mutation is not enabled.
// queryAssistantToolPhaseSnapshotFixture встраивает подмену одного immutable-snapshot JSON field
// только внутри disposable administrator transaction. Тест включает свой guard override и всегда
// откатывается; production snapshot mutation не разрешается.
//
//go:embed testdata/sql/runtime_assistant_tool_phase_snapshot_fixture.sql
var queryAssistantToolPhaseSnapshotFixture string

// queryAssistantToolPhaseAllowSnapshotFixture embeds transaction-local disabling of the
// runtime-revision protection trigger for deliberately impossible negative fixtures. It is
// restricted to the isolated test administrator and undone by rollback, never used by the runtime
// command path.
// queryAssistantToolPhaseAllowSnapshotFixture встраивает transaction-local отключение
// runtime-revision protection trigger для намеренно невозможных negative fixtures. Ограничено
// isolated test administrator и отменяется rollback; runtime command path его не использует.
//
//go:embed testdata/sql/runtime_assistant_tool_phase_allow_snapshot_fixture.sql
var queryAssistantToolPhaseAllowSnapshotFixture string

// queryAssistantToolPhaseConversationFixture embeds archival and purge metadata for one fixture
// conversation within the rollback-only negative transaction. It checks inactive-conversation
// eligibility without running production deletion or cleanup.
// queryAssistantToolPhaseConversationFixture встраивает archive и purge metadata одной fixture
// conversation внутри rollback-only negative transaction. Проверяет inactive-conversation
// eligibility без production deletion или cleanup.
//
//go:embed testdata/sql/runtime_assistant_tool_phase_conversation_fixture.sql
var queryAssistantToolPhaseConversationFixture string

// queryAssistantToolPhaseActorFixture embeds deactivation of the root initiator resolved from an
// exact fixture RuntimeRevision. The surrounding rollback restores that actor after the
// eligibility assertion; no caller actor ref becomes authority.
// queryAssistantToolPhaseActorFixture встраивает деактивацию root initiator, разрешённого из
// точной fixture RuntimeRevision. Окружающий rollback восстанавливает actor после eligibility
// assertion; caller actor ref не становится authority.
//
//go:embed testdata/sql/runtime_assistant_tool_phase_actor_fixture.sql
var queryAssistantToolPhaseActorFixture string

// queryAssistantToolPhaseProjectFixture embeds archival of one fixture project for an isolated
// rollback-only eligibility check. It neither performs the canonical project lifecycle command nor
// changes production permissions.
// queryAssistantToolPhaseProjectFixture встраивает archival одного fixture project для isolated
// rollback-only eligibility check. Не выполняет canonical project lifecycle command и не меняет
// production permissions.
//
//go:embed testdata/sql/runtime_assistant_tool_phase_project_fixture.sql
var queryAssistantToolPhaseProjectFixture string

// TestRuntimeAssistantRecordToolCallPhaseComponent checks PROJECT/SYSTEM/ordinary tool activity
// authors and execution pins, terminal revision conflicts, exact own-read leases and absence of
// implied integration grants. Rollback-only administrator fixtures reject corrupt
// scope/profile/agent/project and inactive owner dependencies; canonical cancellation then rejects
// all old tool/own-read calls. Runtime/provider activity is synthetic, the component suite
// requires an isolated DSN and administrator and does not prove browser or live execution.
// TestRuntimeAssistantRecordToolCallPhaseComponent проверяет PROJECT/SYSTEM/ordinary tool activity
// authors и execution pins, terminal revision conflicts, точные own-read leases и отсутствие
// подразумеваемых integration grants. Rollback-only administrator fixtures отклоняют повреждённые
// scope/profile/agent/project и inactive owner dependencies; canonical cancellation затем
// отклоняет прежние tool/own-read calls. Runtime/provider activity синтетическая, component suite
// требует isolated DSN и administrator и не доказывает browser или live execution.
func TestRuntimeAssistantRecordToolCallPhaseComponent(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, isolatedAssistantComponentDSN(t))
	if err != nil {
		t.Fatal("open isolated tool phase PostgreSQL")
	}
	defer pool.Close()
	r := newSyntheticRuntimeComponentRepository(t, ctx, pool)
	seedObservedCatalogFixture(t, ctx, r)
	principal := func(workload, operation, actor, tenant string) value.Principal {
		return resolvedTestPrincipal(t, ctx, r, port.ProofPrincipalInput{ExternalActorID: actor, ExternalTenantID: tenant, CallerWorkload: workload, Operation: operation}, workload)
	}
	owner := principal("control-api-gateway", "platform.assistant.turns.add", "20000000-0000-4000-8000-000000000001", "20000000-0000-4000-8000-000000000002")
	worker := principal("runtime-controller", "platform.runtime.execution.claim", "kodex-system-subject", "kodex-installation")
	toolActor := principal("runtime-controller", "platform.runtime.tool-call.record", "kodex-system-subject", "kodex-installation")
	service, err := serviceplatform.New(r)
	if err != nil {
		t.Fatal(err)
	}
	execute := newComponentCommandExecutor(t, ctx, service, "tool-phase-")
	project := execute(command.CreateProject, owner, "project", nil, command.ProjectInput{Name: "Tool phase project", Language: "en"}).Project
	t.Run("search_receipt_current_visibility", func(t *testing.T) {
		resolved, err := r.ResolvePrincipal(ctx, owner)
		if err != nil {
			t.Fatal(err)
		}
		current, err := r.resolveScope(ctx, resolved)
		if err != nil {
			t.Fatal(err)
		}
		tx, err := pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
		if err != nil {
			t.Fatal(err)
		}
		defer func() {
			if err := tx.Rollback(ctx); err != nil {
				t.Error(err)
			}
		}()
		row := fmt.Sprintf(`{"kind":"PROJECT","ref":"%s","project_ref":"%s","title":"Sample"}`, project.Ref, project.Ref)
		receipt := `{"items":[` + row + `]}`
		for _, test := range []struct {
			response           string
			initiator, visible bool
		}{
			{receipt, true, true},
			{receipt, false, false},
			{`{"items":[` + row + `,{"kind":"PROJECT","ref":"prj_missing_search_result","project_ref":"prj_missing_search_result"}]}`, true, false},
			{`{"items":[{"kind":"SECRET","ref":"hidden"}]}`, true, false},
			{`{"results":{"PROJECT":1}}`, true, true},
			{`{"items":[`, true, false},
		} {
			params := map[string]any{}
			runtimecontract.AddUserActivity(params, map[string]any{"request": "{}", "response": test.response}, 4096)
			tool := &entity.RunToolCall{Tool: "find_platform_resources", CapabilityRef: "platform.resources.search", Revision: 2, State: "SUCCEEDED", SafeParameters: params}
			events := []entity.RunEvent{{ToolCall: tool}}
			if err := r.restrictActivityDetails(ctx, tx, current, project.Ref, test.initiator, events); err != nil {
				t.Fatal(err)
			}
			if (tool.SafeParameters[runtimecontract.UserActivityKey] != nil) != test.visible || (tool.SafeParameters["activityRestricted"] == true) == test.visible {
				t.Fatalf("unexpected resource visibility for initiator=%t visible=%t", test.initiator, test.visible)
			}
		}
	})
	profile := execute(command.CreateProjectAssistant, owner, "profile", nil, command.ProjectAssistantInput{ProjectRef: project.Ref, Name: "Own helper", Purpose: "Synthetic tool phase", Instructions: "Use only approved project operations."}).ProjectAssistant
	conversation := execute(command.CreateAssistantConversation, owner, "conversation", nil, command.AssistantConversationInput{AssistantScope: "PROJECT", ProjectRef: project.Ref}).Conversation
	execute(command.AddAssistantTurn, owner, "turn", nil, command.AssistantTurnInput{ConversationRef: conversation.Ref, Content: "Inspect project configuration", DeliveryMode: "QUEUE"})
	claim := func(key string) map[string]any {
		t.Helper()
		items := execute(command.ClaimExecution, worker, key, nil, command.LeaseInput{WorkloadInstance: "tool-phase-fixture", Limit: 1}).RuntimeItems
		if len(items) != 1 {
			t.Fatalf("%s claim count %d", key, len(items))
		}
		return items[0]
	}
	metadataActor := principal("runtime-controller", "platform.runtime.assistant.metadata.propose", "kodex-system-subject", "kodex-installation")
	checkMetadata := func(key, conversationRef, title string, item map[string]any) {
		t.Helper()
		input := command.ProposeAssistantMetadataInput{LeaseRef: stringMap(item, "leaseRef"), Fence: stringMap(item, "fence"), Generation: item["generation"].(int64), Title: title}
		invalid := input
		invalid.Fence = "stale-fixture"
		if _, err := service.Execute(ctx, command.Command{Kind: command.ProposeAssistantMetadata, Principal: metadataActor,
			Mutation: value.Mutation{IdempotencyKey: "tool-phase-metadata-stale-" + key}, Payload: invalid}); !errors.Is(err, errs.ErrForbidden) {
			t.Fatalf("stale metadata lease accepted: %v", err)
		}
		result := execute(command.ProposeAssistantMetadata, metadataActor, "metadata-"+key, nil, input)
		if result.Conversation == nil || result.Conversation.Ref != conversationRef || result.Conversation.Title != title || result.Conversation.TitleSource != "AGENT_PROPOSED" {
			t.Fatal("assistant metadata lost its conversation or title")
		}
	}
	lease := claim("project-claim")
	if stringMap(lease, "assistantScope") != "PROJECT" || stringMap(lease, "assistantProfileRef") != profile.Ref || stringMap(lease, "agentRef") != profile.AgentRef {
		t.Fatal("claim lost exact project assistant pins")
	}
	checkMetadata("project", conversation.Ref, "Synthetic project summary", lease)
	callFor := func(item map[string]any, ref, tool, capability string) command.RunToolCallInput {
		return command.RunToolCallInput{LeaseRef: stringMap(item, "leaseRef"), Fence: stringMap(item, "fence"), Generation: runtimeRevisionMapInt64(item, "generation"), CallRef: ref, Tool: tool, CapabilityRef: capability, SafeParameters: map[string]any{}, State: "RUNNING", Revision: 1}
	}
	tools := []struct{ name, capability string }{
		{"get_configuration_catalog", "platform.configuration.read"},
		{"find_platform_resources", "platform.resources.search"},
		{"propose_configuration_plan", "platform.configuration.plan"},
		{"propose_assistant_metadata", "platform.presentation.propose"},
	}
	for index, item := range tools {
		call := callFor(lease, fmt.Sprintf("tcl_project_phase_%d", index), item.name, item.capability)
		started := execute(command.RecordRunToolCall, toolActor, item.name+"-started", nil, call).Event
		if started == nil || started.ToolCall == nil || started.ToolCall.State != "RUNNING" || started.Actor.Kind != "AGENT" || started.Actor.Ref != profile.AgentRef || started.Delta.Execution == nil {
			t.Fatal("project init phase lost activity or ordinary author identity")
		}
		call.State, call.Revision, call.DurationMS, call.SafeResult = "SUCCEEDED", 2, 1, "Safe completed result"
		if index%2 == 1 {
			call.State, call.SafeResult = "FAILED", "Safe synthetic failure"
		}
		finished := execute(command.RecordRunToolCall, toolActor, item.name+"-finished", nil, call).Event
		if finished.ToolCall == nil || finished.ToolCall.State != call.State || finished.ToolCall.Revision != 2 || finished.Actor.Kind != "AGENT" || *finished.Delta.Execution != *started.Delta.Execution {
			t.Fatal("project terminal tool phase changed execution pins or author")
		}
		if _, err := service.Execute(ctx, command.Command{Kind: command.RecordRunToolCall, Principal: toolActor, Mutation: value.Mutation{IdempotencyKey: "tool-phase-duplicate-" + item.name}, Payload: call}); !errors.Is(err, errs.ErrConflict) {
			t.Fatalf("duplicate terminal phase: %v", err)
		}
	}
	// Нативные grants отсутствуют: профиль не расширяет доступ к MCP capabilities.
	wrongGrant := callFor(lease, "tcl_project_ungranted", "invoke_integration", "context7.library.resolve")
	wrongGrant.GrantRef = "igr_synthetic_missing"
	if _, err := service.Execute(ctx, command.Command{Kind: command.RecordRunToolCall, Principal: toolActor, Mutation: value.Mutation{IdempotencyKey: "tool-phase-no-grant"}, Payload: wrongGrant}); !errors.Is(err, errs.ErrForbidden) {
		t.Fatalf("project profile implied an integration grant: %v", err)
	}
	ordinary := createLifecycleAgent(t, ctx, service, owner, project.Ref, "tool-phase-ordinary", "Ordinary operator")
	execute(command.LaunchRun, owner, "ordinary-run", nil, command.LaunchRunInput{ProjectRef: project.Ref, Task: "Ordinary fixture", Target: entity.RunTarget{Type: "AGENT", Ref: ordinary.Ref}})
	ordinaryLease := claim("ordinary-claim")
	// Собственный read использует прежний fresh lease, не assistant permission.
	own := callFor(ordinaryLease, "tcl_ordinary_own_snapshot", runtimecontract.ExecutionSnapshotTool, "")
	startedOwn := execute(command.RecordRunToolCall, toolActor, "own-read-start", nil, own).Event
	if startedOwn.ToolCall == nil || startedOwn.ToolCall.CapabilityRef != "" || startedOwn.ToolCall.GrantRef != "" || startedOwn.Actor.Ref != ordinary.Ref {
		t.Fatal("own read invented a capability or changed actor")
	}
	own.State, own.Revision, own.SafeResult = "SUCCEEDED", 2, runtimecontract.ExecutionSnapshotTool+":completed"
	runtimecontract.AddUserActivity(own.SafeParameters, map[string]any{"request": "{}", "response": `{"model":"demo"}`}, 4096)
	execute(command.RecordRunToolCall, toolActor, "own-read-finish", nil, own)
	for name, change := range map[string]func(*command.RunToolCallInput){
		"stale-fence":      func(v *command.RunToolCallInput) { v.Fence = "stale-fixture" },
		"stale-generation": func(v *command.RunToolCallInput) { v.Generation++ },
	} {
		t.Run("own-read-"+name, func(t *testing.T) {
			call := callFor(ordinaryLease, "tcl_own_"+name, runtimecontract.ExecutionSnapshotTool, "")
			change(&call)
			if _, err := service.Execute(ctx, command.Command{Kind: command.RecordRunToolCall, Principal: toolActor,
				Mutation: value.Mutation{IdempotencyKey: "own-read-" + name}, Payload: call}); !errors.Is(err, errs.ErrForbidden) {
				t.Fatalf("stale own read lease accepted: %v", err)
			}
		})
	}
	for index, item := range tools {
		call := callFor(ordinaryLease, fmt.Sprintf("tcl_ordinary_phase_%d", index), item.name, item.capability)
		if _, err := service.Execute(ctx, command.Command{Kind: command.RecordRunToolCall, Principal: toolActor, Mutation: value.Mutation{IdempotencyKey: "tool-phase-ordinary-" + item.name}, Payload: call}); !errors.Is(err, errs.ErrInvalid) {
			t.Fatalf("ordinary agent accepted %s: %v", item.name, err)
		}
	}
	prepareObservedWarmFixture(t, ctx, r)
	system, err := service.GetSystemAssistant(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	warmWorker := principal("runtime-controller", "platform.runtime.warm.report", "kodex-system-subject", "kodex-installation")
	if _, err := service.ReportWarmRuntime(ctx, warmWorker, command.WarmRuntimeInput{WorkloadInstance: "catalog-observed-warm-fixture", RuntimeRevision: system.DesiredRuntimeRevision, State: "READY"}); err != nil {
		t.Fatal(err)
	}
	systemConversation := execute(command.CreateAssistantConversation, owner, "system-conversation", nil, command.AssistantConversationInput{AssistantScope: "SYSTEM"}).Conversation
	execute(command.AddAssistantTurn, owner, "system-turn", nil, command.AssistantTurnInput{ConversationRef: systemConversation.Ref, Content: "Inspect system configuration", DeliveryMode: "QUEUE"})
	systemLease := claim("system-claim")
	checkMetadata("system", systemConversation.Ref, "Synthetic system summary", systemLease)
	systemCall := callFor(systemLease, "tcl_system_phase", "get_configuration_catalog", "platform.configuration.read")
	systemEvent := execute(command.RecordRunToolCall, toolActor, "system-tool", nil, systemCall).Event
	if systemEvent.Actor.Kind != "SYSTEM_ASSISTANT" || systemEvent.Actor.Ref != systemConversation.AssistantRef {
		t.Fatal("system author identity changed")
	}
	// Невозможные immutable pins проверяются только внутри откатываемой
	// транзакции disposable fixture. Production guard остаётся неизменным.
	adminConfig, err := pgx.ParseConfig(os.Getenv("KODEX_CONTROL_PLANE_TEST_ADMIN_DSN"))
	if err != nil {
		t.Fatal("parse isolated fixture administrator")
	}
	adminConfig.Database = pool.Config().ConnConfig.Database
	admin, err := pgx.ConnectConfig(ctx, adminConfig)
	if err != nil {
		t.Fatal("connect isolated fixture administrator")
	}
	defer func() { _ = admin.Close(ctx) }()
	var organizationID, nodeID string
	var generation int64
	if err := pool.QueryRow(ctx, queryAssistantToolPhaseCoordinates, stringMap(lease, "runtimeRevisionRef")).Scan(&organizationID, &nodeID, &generation); err != nil {
		t.Fatal("read immutable fixture coordinates")
	}
	checkEligibility := func(t *testing.T, fixture string, arguments []any, organization string, expected bool) {
		t.Helper()
		tx, err := admin.Begin(ctx)
		if err != nil {
			t.Fatal("begin isolated eligibility fixture")
		}
		defer func() {
			if err := tx.Rollback(ctx); err != nil {
				t.Error("rollback isolated eligibility fixture")
			}
		}()
		if fixture != "" {
			if fixture == queryAssistantToolPhaseSnapshotFixture {
				if _, err := tx.Exec(ctx, queryAssistantToolPhaseAllowSnapshotFixture); err != nil {
					t.Fatal("enable transaction-local synthetic snapshot fixture")
				}
			}
			if _, err := tx.Exec(ctx, fixture, arguments...); err != nil {
				t.Fatal("materialize isolated negative eligibility fixture")
			}
		}
		var actorRef, actorName string
		var system, eligible, grant bool
		err = tx.QueryRow(ctx, queryRuntimeRecordtoolcallSelectActorAndGrant, pgx.StrictNamedArgs{
			"organization_id": organization, "node_id": nodeID, "generation": generation,
			"grant_ref": "", "capability_ref": "platform.configuration.read", "tool": "get_configuration_catalog", "purpose": "",
			"activity_grant_version": "", "activity_connection_version": "", "activity_connection_ref": "",
		}).Scan(&actorRef, &actorName, &system, &eligible, &grant)
		if organization != organizationID && errors.Is(err, pgx.ErrNoRows) {
			return
		}
		if err != nil || eligible != expected || system || !grant {
			t.Fatalf("isolated eligibility mismatch: eligible=%t expected=%t system=%t grant=%t error=%v", eligible, expected, system, grant, err)
		}
	}
	t.Run("active-owner-predicate", func(t *testing.T) { checkEligibility(t, "", nil, organizationID, true) })
	t.Run("foreign-organization", func(t *testing.T) { checkEligibility(t, "", nil, "90000000-0000-4000-8000-000000000001", false) })
	for _, fixture := range []struct{ name, key, value string }{
		{"unknown-scope", "assistantScope", "UNKNOWN"},
		{"ordinary-scope", "assistantScope", "NONE"},
		{"missing-profile", "assistantProfileRef", ""},
		{"unknown-profile", "assistantProfileRef", "asstp_synthetic_unknown"},
		{"foreign-agent", "agentRef", ordinary.Ref},
		{"foreign-project", "projectRef", "prj_synthetic_foreign"},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			checkEligibility(t, queryAssistantToolPhaseSnapshotFixture, []any{stringMap(lease, "runtimeRevisionRef"), fixture.key, fixture.value}, organizationID, false)
		})
	}
	for _, fixture := range []struct {
		name, query string
		args        []any
	}{
		{"disabled-agent", queryProjectAssistantArchivedFixture, []any{profile.AgentRef, "DISABLED", false}},
		{"archived-agent", queryProjectAssistantArchivedFixture, []any{profile.AgentRef, "ARCHIVED", true}},
		{"inactive-conversation", queryAssistantToolPhaseConversationFixture, []any{conversation.Ref}},
		{"inactive-root-actor", queryAssistantToolPhaseActorFixture, []any{stringMap(lease, "runtimeRevisionRef")}},
		{"inactive-project", queryAssistantToolPhaseProjectFixture, []any{project.Ref}},
	} {
		t.Run(fixture.name, func(t *testing.T) { checkEligibility(t, fixture.query, fixture.args, organizationID, false) })
	}
	t.Run("rollback-restores-owner-predicate", func(t *testing.T) { checkEligibility(t, "", nil, organizationID, true) })
	run, err := service.GetRun(ctx, owner, stringMap(lease, "runRef"))
	if err != nil {
		t.Fatal(err)
	}
	execute(command.CancelRun, owner, "cancel-project", &run.Version, command.RunCommandInput{RunRef: run.Ref, Reason: "Synthetic phase cleanup"})
	afterTerminal := callFor(lease, "tcl_after_terminal", "get_configuration_catalog", "platform.configuration.read")
	if _, err := service.Execute(ctx, command.Command{Kind: command.RecordRunToolCall, Principal: toolActor, Mutation: value.Mutation{IdempotencyKey: "tool-phase-after-terminal"}, Payload: afterTerminal}); !errors.Is(err, errs.ErrForbidden) {
		t.Fatalf("terminal project lease accepted a tool: %v", err)
	}
	afterTerminal.Tool, afterTerminal.CapabilityRef, afterTerminal.CallRef = runtimecontract.ExecutionSnapshotTool, "", "tcl_own_after_terminal"
	if _, err := service.Execute(ctx, command.Command{Kind: command.RecordRunToolCall, Principal: toolActor,
		Mutation: value.Mutation{IdempotencyKey: "own-read-after-terminal"}, Payload: afterTerminal}); !errors.Is(err, errs.ErrForbidden) {
		t.Fatalf("terminal own read lease accepted: %v", err)
	}
}
