package platform

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	port "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	serviceplatform "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/query"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// integrationGateFeedbackSnapshotQuery reads the exact persisted continuation task using
// revision, node, run and session pins; it never changes fixture business state.
// integrationGateFeedbackSnapshotQuery читает точную сохранённую задачу продолжения по pins
// revision, node, run и session; запрос не меняет бизнес-состояние тестовой оснастки.
//
//go:embed testdata/sql/integration_gate_feedback_snapshot.sql
var integrationGateFeedbackSnapshotQuery string

// integrationGateFeedbackWaitingInputFixture changes one waiting synthetic invocation's input.
// integrationGateFeedbackWaitingInputFixture меняет ввод одного ожидающего тестового вызова.
//
//go:embed testdata/sql/integration_gate_feedback_waiting_input.sql
var integrationGateFeedbackWaitingInputFixture string

// integrationPendingConnectionFixture changes only the named synthetic Connection;
// retaining the same owner models health metadata drift without configuration drift.
// integrationPendingConnectionFixture меняет лишь названное synthetic Connection;
// прежний owner моделирует изменение health metadata без изменения конфигурации.
//
//go:embed testdata/sql/integration_pending_connection_fixture.sql
var integrationPendingConnectionFixture string

// integrationPendingExpireFixture expires only receipts of the named synthetic invocation.
// integrationPendingExpireFixture просрочивает лишь receipts названного synthetic invocation.
//
//go:embed testdata/sql/integration_pending_expire_fixture.sql
var integrationPendingExpireFixture string

// TestIntegrationGateFeedbackComponent exercises owner decisions after the original execution
// completes, then claims a real immutable continuation with exact feedback and closed replay,
// project, terminal-root and public-redaction boundaries. No external provider is contacted.
// TestIntegrationGateFeedbackComponent проводит решения владельца после завершения исходного
// execution и получает настоящее immutable continuation с точным замечанием и закрытыми
// границами replay, проекта, terminal root и публичной проекции. Внешний провайдер не вызывается.
func TestIntegrationGateFeedbackComponent(t *testing.T) {
	for _, policy := range []string{"HUMAN_EACH_EFFECT", "HUMAN_SCOPED"} {
		t.Run("READ_"+policy, func(t *testing.T) { testApprovedIntegrationRead(t, policy) })
	}
	ctx, cancel := context.WithTimeout(t.Context(), 150*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, isolatedAssistantComponentDSN(t))
	if err != nil {
		t.Fatal("open isolated feedback PostgreSQL")
	}
	defer pool.Close()
	r := newConfiguredAssistantComponentRepository(t, pool, "gpt-5")
	if err = r.Bootstrap(ctx); err != nil {
		t.Fatal(err)
	}
	seedObservedCatalogFixture(t, ctx, r)
	principal := func(workload, operation, actor, tenant string) value.Principal {
		return resolvedTestPrincipal(t, ctx, r, port.ProofPrincipalInput{ExternalActorID: actor, ExternalTenantID: tenant, CallerWorkload: workload, Operation: operation}, workload)
	}
	owner := principal("control-api-gateway", "platform.command.integrations.create", "20000000-0000-4000-8000-000000000001", "20000000-0000-4000-8000-000000000002")
	worker := principal("runtime-controller", "platform.runtime.execution.claim", "kodex-system-subject", "kodex-installation")
	gateway := principal("integration-gateway", "platform.runtime.integrations.claim", "kodex-system-subject", "kodex-installation")
	recorder := principal("runtime-controller", "platform.runtime.tool-call.record", "kodex-system-subject", "kodex-installation")
	reader := principal("runtime-controller", "platform.runtime.execution.integration.outcomes.read", "kodex-system-subject", "kodex-installation")
	service, err := serviceplatform.New(r)
	if err != nil {
		t.Fatal(err)
	}
	execute := func(t *testing.T, kind command.Kind, p value.Principal, key string, version *int64, payload any) command.Result {
		t.Helper()
		result, err := service.Execute(ctx, command.Command{Kind: kind, Principal: p, Mutation: value.Mutation{IdempotencyKey: "feedback-" + key, ExpectedVersion: version}, Payload: payload})
		if err != nil {
			t.Fatalf("execute %s (%s): %v", kind, key, err)
		}
		return result
	}
	connection := execute(t, command.CreateConnection, owner, "connection", nil, command.ConnectionInput{DefinitionKey: "github", Name: "Feedback repository", PublicConfiguration: map[string]any{"owner": "fixture", "repository": "repository"}}).Connection
	if _, err = pool.Exec(ctx, queryIntegrationGrantPolicyCredentialFixture, connection.Ref); err != nil {
		t.Fatal("prepare synthetic credential metadata")
	}
	project := execute(t, command.CreateProject, owner, "project", nil, command.ProjectInput{Name: "Feedback", Language: "en"}).Project
	other := execute(t, command.CreateProject, owner, "other-project", nil, command.ProjectInput{Name: "Other feedback", Language: "en"}).Project
	foreign := owner
	foreign.ProjectRef = gateTestProjectID(t, ctx, r, owner, other.Ref)
	agent := createLifecycleAgent(t, ctx, service, owner, project.Ref, "feedback-agent", "Feedback operator")
	currentConnection, err := service.GetIntegrationConnection(ctx, owner, connection.Ref)
	if err != nil {
		t.Fatal(err)
	}
	execute(t, command.ChangeIntegrationGrant, owner, "grant", &currentConnection.Version, command.IntegrationGrantInput{ConnectionRef: connection.Ref, CapabilityKey: "github.pull_request.review.create", AgentRef: agent.Ref, Enabled: true, ApprovalPolicy: "HUMAN_EACH_EFFECT"})
	previousInvocation := ""
	for _, decision := range []string{"NO_GATE", "APPROVE_BEFORE", "APPROVE_FAILED_BEFORE", "REJECT_BEFORE", "CANCEL_BEFORE", "APPROVE_RACE", "APPROVE_TEMP_STORAGE", "APPROVE_EVICTED", "APPROVE_EVICTED_CONTINUATION", "APPROVE_EVICTED_CONTINUATION_FAILED", "APPROVE_LOST_WRITER", "APPROVE_THEN_LOST_WRITER", "APPROVE_LOST_WRITER_LIVE", "APPROVE_THEN_TIMEOUT", "APPROVE_THEN_EXITED", "APPROVE_INTERRUPTED", "APPROVE_LATE_CHECKPOINT", "APPROVE", "APPROVE_STOPPED", "APPROVE_THEN_STOPPED", "APPROVE_THEN_COMPLETE", "APPROVE_FAILED", "REJECT", "CANCEL", "CANCEL_WITH_PENDING_WRITE", "CANCEL_WITH_UNKNOWN_WRITE", "EMPTY_REJECT", "TERMINAL", "APPROVE_LONG_INLINE", "APPROVE_LARGE", "APPROVE_EARLY_ALIAS", "APPROVE_NEW_INTENT", "APPROVE_UNKNOWN_ALIAS", "EXPIRED_ALIAS", "APPROVE_REVOKED", "APPROVE_REVOKED_STOPPED", "APPROVE_REVOKED_EARLY"} {
		t.Run(decision, func(t *testing.T) {
			actor := owner
			var launch *entity.AccessBinding
			if strings.HasPrefix(decision, "APPROVE_REVOKED") {
				var subject string
				access := entity.AccessScope{Kind: "PROJECT", ProjectRef: project.Ref}
				actor, subject = previewAuthorityActor(t, ctx, r, service, owner, "feedback-author-"+decision, []string{"project.view", "agent.view", "run.view", "gate.resolve"}, access)
				launch = previewAuthorityGrant(t, ctx, service, owner, "feedback-launch-"+decision, subject, []string{"agent.launch"}, access)
				previewAuthorityGrant(t, ctx, service, owner, "feedback-integration-"+decision, subject, []string{"integration.view", "integration.manage"}, entity.AccessScope{Kind: "RESOURCE_INSTANCE", ResourceKind: "INTEGRATION", ResourceRef: connection.Ref})
			}
			run := execute(t, command.LaunchRun, actor, decision+"-run", nil, command.LaunchRunInput{ProjectRef: project.Ref, Title: "Feedback effect", Task: "Preserve canonical input", Target: entity.RunTarget{Type: "AGENT", Ref: agent.Ref}}).Run
			claim := func(key string) []map[string]any {
				t.Helper()
				return execute(t, command.ClaimExecution, worker, decision+key, nil, command.LeaseInput{WorkloadInstance: "feedback-runtime", Limit: 1}).RuntimeItems
			}
			lostWriter := strings.Contains(decision, "LOST_WRITER")
			if strings.HasPrefix(decision, "APPROVE_EVICTED_CONTINUATION") || decision == "APPROVE_LOST_WRITER_LIVE" {
				first := claimComponentExecution(t, ctx, service, worker, run.Ref, decision+"-first")
				completeClaimedExecution(t, ctx, service, worker, first, decision+"-first", false)
				run = execute(t, command.AddSessionTurn, actor, decision+"-second", nil, command.SessionTurnInput{
					SessionRef: run.SessionRef, RunRef: run.Ref, Task: "Write once after approval.",
				}).Run
				if !lostWriter {
					claim = preparedGateContinuation(t, ctx, r, service, worker, run, stringMap(first, "runtimeRevisionRef"))
				}
			}
			claimed := claim("-origin")
			if len(claimed) != 1 {
				t.Fatal("origin was not claimed")
			}
			origin := claimed[0]
			if lostWriter {
				current, err := service.GetRun(ctx, owner, run.Ref)
				if err != nil || current.SessionReadiness == nil || current.SessionReadiness.Reason == "WORKSPACE_WRITER_UNCONFIRMED" || origin["workspaceStorage"] != nil {
					t.Fatal("expected a live writer without managed workspace", err)
				}
			}
			if decision == "NO_GATE" {
				completion := gateInterruptionFixture(origin, "i18n:RUNTIME_ENVIRONMENT_EVICTED")
				result := execute(t, command.CompleteExecution, worker, decision+"-evicted", nil, completion)
				if result.Run == nil || result.Run.State != "FAILED" || result.Run.SafeErrorCode != completion.SafeErrorCode {
					t.Fatal("eviction without an outstanding approval requeued a turn")
				}
				return
			}
			request := map[string]string{"run_ref": run.Ref, "node_ref": stringMap(origin, "nodeRef"), "connection_ref": connection.Ref, "capability_key": "github.pull_request.review.create", "idempotency_key": "feedback-effect-" + decision}
			bounded := map[string]any{"pull_request_number": 1, "sha": strings.Repeat("a", 40), "body": "Fixture review", "event": "COMMENT"}
			invocation, err := service.ResolveIntegrationInvocation(ctx, worker, request, bounded)
			if err != nil {
				t.Fatal(err)
			}
			if previousInvocation != "" && stringMap(invocation, "invocationRef") == previousInvocation {
				t.Fatal("pending reuse crossed physical run/node boundaries")
			}
			var pendingWrite map[string]any
			if strings.HasPrefix(decision, "CANCEL_WITH_") {
				secondRequest, secondInput := maps.Clone(request), maps.Clone(bounded)
				secondRequest["idempotency_key"] += "-second"
				secondInput["body"] = "A distinct synthetic review"
				pendingWrite, err = service.ResolveIntegrationInvocation(ctx, worker, secondRequest, secondInput)
				if err != nil || stringMap(pendingWrite, "invocationRef") == stringMap(invocation, "invocationRef") {
					t.Fatal("second independent owner intent was not created", err)
				}
			}
			request["idempotency_key"] += "-alias"
			aliased, err := service.ResolveIntegrationInvocation(ctx, worker, request, bounded)
			if err != nil || stringMap(aliased, "invocationRef") != stringMap(invocation, "invocationRef") || stringMap(aliased, "gateRef") != stringMap(invocation, "gateRef") {
				t.Fatal("identical pending tool call created another invocation or gate", err)
			}
			beforeDecision, err := service.ClaimIntegrationInvocations(ctx, gateway, "feedback-before-decision", 1)
			if err != nil || len(beforeDecision) != 0 {
				t.Fatal("pending alias admitted an external effect before the owner decision", err)
			}
			if decision == "APPROVE_EARLY_ALIAS" {
				results := make(chan struct {
					value map[string]any
					err   error
				}, 3)
				for _, key := range []string{"parallel-a", "parallel-b", "parallel-a"} {
					parallel := maps.Clone(request)
					parallel["idempotency_key"] += "-" + key
					go func() {
						value, err := service.ResolveIntegrationInvocation(ctx, worker, parallel, bounded)
						results <- struct {
							value map[string]any
							err   error
						}{value, err}
					}()
				}
				for range 3 {
					result := <-results
					if result.err != nil || stringMap(result.value, "invocationRef") != stringMap(invocation, "invocationRef") {
						t.Fatal("concurrent pending calls did not join one intent", result.err)
					}
				}
				if _, err := pool.Exec(ctx, integrationPendingConnectionFixture, pgx.StrictNamedArgs{"connection_ref": connection.Ref, "owner": "fixture"}); err != nil {
					t.Fatal(err)
				}
				healthRequest := maps.Clone(request)
				healthRequest["idempotency_key"] += "-after-health"
				result, err := service.ResolveIntegrationInvocation(ctx, worker, healthRequest, bounded)
				if err != nil || stringMap(result, "invocationRef") != stringMap(invocation, "invocationRef") {
					t.Fatal("health metadata drift broke pending reuse", err)
				}
				if _, err := pool.Exec(ctx, integrationPendingConnectionFixture, pgx.StrictNamedArgs{"connection_ref": connection.Ref, "owner": "changed"}); err != nil {
					t.Fatal(err)
				}
				healthRequest["idempotency_key"] += "-different-configuration"
				if _, err := service.ResolveIntegrationInvocation(ctx, worker, healthRequest, bounded); !errors.Is(err, errs.ErrConflict) {
					t.Fatal("new alias accepted a changed Connection configuration", err)
				}
				if _, err := pool.Exec(ctx, integrationPendingConnectionFixture, pgx.StrictNamedArgs{"connection_ref": connection.Ref, "owner": "fixture"}); err != nil {
					t.Fatal(err)
				}
			}
			if decision == "EXPIRED_ALIAS" {
				if _, err := pool.Exec(ctx, integrationPendingExpireFixture, pgx.StrictNamedArgs{"operation": pendingInvocationReceiptOperation, "invocation_ref": stringMap(invocation, "invocationRef")}); err != nil {
					t.Fatal(err)
				}
				if _, err := service.ResolveIntegrationInvocation(ctx, worker, request, bounded); !errors.Is(err, errs.ErrConflict) {
					t.Fatal("expired alias permitted allocation", err)
				}
				current, err := service.GetRun(ctx, owner, run.Ref)
				if err != nil {
					t.Fatal(err)
				}
				execute(t, command.CancelRun, owner, decision+"-cancel", &current.Version, command.RunCommandInput{RunRef: run.Ref, Reason: "Close expired synthetic alias"})
				return
			}
			completeOrigin := func() {
				execute(t, command.CompleteExecution, worker, decision+"-complete-origin", nil, command.CompleteExecutionInput{NativeSession: nativeCheckpointForClaimFixture(origin), LeaseRef: stringMap(origin, "leaseRef"), Fence: stringMap(origin, "fence"), Generation: runtimeRevisionMapInt64(origin, "generation"), Success: true, ResultSummary: "Waiting for owner", Usage: turnUsageFixture()})
			}
			before := strings.HasSuffix(decision, "_BEFORE")
			race := decision == "APPROVE_RACE"
			if before || race || decision == "APPROVE_EARLY_ALIAS" {
				hash := sha256.Sum256(asJSON(bounded))
				execute(t, command.RecordRunToolCall, recorder, decision+"-waiting", nil, gateResultCall(origin, invocation, hex.EncodeToString(hash[:]), "WAITING_APPROVAL"))
			}
			early := decision == "APPROVE_REVOKED_EARLY" || decision == "APPROVE_EARLY_ALIAS" || decision == "APPROVE_NEW_INTENT" || decision == "APPROVE_UNKNOWN_ALIAS"
			interruption := map[string]string{
				"APPROVE_TEMP_STORAGE":                "i18n:RUNTIME_TEMP_STORAGE_EXHAUSTED",
				"APPROVE_EVICTED_CONTINUATION":        "i18n:RUNTIME_ENVIRONMENT_EVICTED",
				"APPROVE_EVICTED_CONTINUATION_FAILED": "i18n:RUNTIME_ENVIRONMENT_EVICTED",
				"APPROVE_EVICTED":                     "i18n:RUNTIME_ENVIRONMENT_EVICTED", "APPROVE_THEN_TIMEOUT": runtimeTimeoutSummary,
				"APPROVE_THEN_EXITED": "i18n:RUNTIME_WORKLOAD_EXITED", "APPROVE_INTERRUPTED": runtimeInterruptedSummary,
				"APPROVE_LATE_CHECKPOINT": "i18n:RUNTIME_PROVIDER_UNAVAILABLE",
			}[decision]
			if lostWriter {
				interruption = "i18n:RUNTIME_ENVIRONMENT_EVICTED"
			}
			stopped := decision == "APPROVE_STOPPED" || decision == "APPROVE_REVOKED_STOPPED" || decision == "APPROVE_THEN_STOPPED" || interruption != ""
			stopRuntime := func() {
				f := &workflowRecoveryRegression{t: t, ctx: ctx, pool: pool, repository: r, service: service, owner: owner, worker: worker, runRef: run.Ref}
				if interruption != "" {
					completion := gateInterruptionFixture(origin, interruption)
					if lostWriter {
						completion.NativeSession = nil
					}
					if decision == "APPROVE_LATE_CHECKPOINT" {
						completion.NativeSession, completion.SafeErrorCode = nil, "PROVIDER_UNAVAILABLE"
					}
					for range 2 {
						result := execute(t, command.CompleteExecution, worker, decision+"-interruption", nil, completion)
						if result.Run == nil || result.Run.SafeErrorCode != "" || result.Run.State == "FAILED" {
							t.Fatal("physical interruption closed the active session")
						}
					}
					if decision == "APPROVE_LATE_CHECKPOINT" {
						pending, err := service.GetOwnerGate(ctx, actor, stringMap(invocation, "gateRef"))
						if err != nil || pending.State != "OPEN" || len(f.claims("feedback-no-checkpoint")) != 0 {
							t.Fatal("missing initial checkpoint dropped the approval or issued another writer", err)
						}
						completion.NativeSession = nativeCheckpointForClaimFixture(origin)
						late := execute(t, command.CompleteExecution, worker, decision+"-late-checkpoint", nil, completion)
						if late.Runtime["nativeCheckpointRecorded"] != true {
							t.Fatal("late checkpoint was not saved while waiting")
						}
					}
				} else {
					f.stopExpiredWorkflowWriters("feedback-stopped-"+decision, origin)
				}
				if claims := f.claims("feedback-wait-decision-" + decision); len(claims) != 0 {
					t.Fatal("stopped session resumed before the approved action settled")
				}
			}
			if stopped && !strings.HasPrefix(decision, "APPROVE_THEN_") {
				stopRuntime()
			} else if !before && !race && !early && !stopped && decision != "APPROVE_THEN_COMPLETE" {
				completeOrigin()
			}
			gate, err := service.GetOwnerGate(ctx, actor, stringMap(invocation, "gateRef"))
			if err != nil {
				t.Fatal(err)
			}
			comment := "Сохранить точные 624B паспорта\nи canonical input. Не повторять WRITE. 🧪 <>&"
			actualDecision := strings.TrimSuffix(decision, "_BEFORE")
			if strings.HasPrefix(decision, "CANCEL_WITH_") {
				actualDecision = "CANCEL"
			}
			if strings.HasPrefix(decision, "APPROVE") {
				actualDecision = "APPROVE"
			}
			if decision == "EMPTY_REJECT" {
				actualDecision = "REJECT"
				comment = ""
			}
			if decision == "TERMINAL" {
				actualDecision = "REJECT"
			}
			payload := command.GateResolutionInput{GateRef: gate.Ref, Decision: actualDecision, Comment: comment}
			mutate := func(p value.Principal, key string, version int64) error {
				_, err := service.Execute(ctx, command.Command{Kind: command.ResolveOwnerGate, Principal: p, Mutation: value.Mutation{IdempotencyKey: key, ExpectedVersion: &version}, Payload: payload})
				return err
			}
			if err := mutate(foreign, "feedback-foreign-"+decision, gate.Version); !errors.Is(err, errs.ErrNotFound) {
				t.Fatalf("foreign decision escaped project boundary: %v", err)
			}
			if decision == "APPROVE" {
				// Имитируем сохранённое ранее намерение без обязательного параметра только в disposable fixture.
				missing := maps.Clone(bounded)
				delete(missing, "pull_request_number")
				setInput := func(values map[string]any) {
					t.Helper()
					raw := asJSON(values)
					digest := sha256.Sum256(raw)
					tag, err := pool.Exec(ctx, integrationGateFeedbackWaitingInputFixture,
						stringMap(invocation, "invocationRef"), raw, hex.EncodeToString(digest[:]))
					if err != nil || tag.RowsAffected() != 1 {
						t.Fatalf("update waiting fixture input: %v", err)
					}
				}
				setInput(missing)
				previewGate, err := service.GetOwnerGate(ctx, owner, gate.Ref)
				if err != nil || previewGate.IntegrationIntent == nil || previewGate.IntegrationIntent.EffectPreview["approvalAvailable"] != false {
					t.Fatalf("missing required input did not block the preview: %v", err)
				}
				if err := mutate(owner, "feedback-required-preview-missing", gate.Version); !errors.Is(err, errs.ErrConflict) {
					t.Fatalf("command approved without a required preview: %v", err)
				}
				setInput(bounded)
			}
			if decision == "TERMINAL" {
				fresh, err := service.GetRun(ctx, owner, run.Ref)
				if err != nil {
					t.Fatal(err)
				}
				execute(t, command.CancelRun, owner, decision+"-cancel", &fresh.Version, command.RunCommandInput{RunRef: run.Ref, Reason: "Terminal root fixture"})
				if _, err := service.ResolveIntegrationInvocation(ctx, worker, request, bounded); err == nil {
					t.Fatal("alias replay revived a cancelled root")
				}
				if err := mutate(owner, "feedback-terminal", gate.Version); err == nil {
					t.Fatal("terminal root gate reopened")
				}
				_, graph, err := service.GetRunGraph(ctx, owner, run.Ref)
				if err != nil {
					t.Fatal(err)
				}
				for _, edge := range graph.Edges {
					if edge.Type == "CONTINUES" {
						t.Fatal("terminal root received continuation")
					}
				}
				return
			}
			if err := mutate(actor, "feedback-stale-"+decision, gate.Version+1); !errors.Is(err, errs.ErrVersionMismatch) {
				t.Fatalf("stale decision accepted: %v", err)
			}
			resolved := execute(t, command.ResolveOwnerGate, actor, decision+"-resolve", &gate.Version, payload)
			if resolved.Gate.DecisionComment != comment || resolved.Gate.Version != gate.Version+1 {
				t.Fatal("owner gate lost exact decision")
			}
			execute(t, command.ResolveOwnerGate, actor, decision+"-resolve", &gate.Version, payload)
			if launch != nil {
				execute(t, command.RevokeAccessBinding, owner, decision+"-revoke-launch", &launch.Version, command.AccessBindingInput{BindingRef: launch.Ref})
				for range 2 {
					if work, err := service.ClaimIntegrationInvocations(ctx, gateway, "feedback-revoked", 1); err != nil || len(work) != 0 {
						t.Fatalf("revoked agent launch admitted %d leases: %v", len(work), err)
					}
				}
				state, err := service.GetIntegrationInvocation(ctx, worker, stringMap(invocation, "invocationRef"))
				if err != nil || stringMap(state, "state") != "FAILED" || stringMap(state, "safeErrorCode") != integrationNotStarted || stringMap(state, "effectReceiptRef") != "" {
					t.Fatal("revocation left an approved action unsettled", err)
				}
				wantState := "FAILED"
				if early {
					// The still running turn can report the refusal without a new launch.
					// Текущий ход сообщает об отказе без выдачи новой аренды модели.
					completeOrigin()
					wantState = "SUCCEEDED"
				}
				models := execute(t, command.ClaimExecution, worker, decision+"-resume", nil, command.LeaseInput{WorkloadInstance: "feedback-runtime", Limit: 1}).RuntimeItems
				current, err := service.GetRun(ctx, actor, run.Ref)
				if err != nil || len(models) != 0 || current.State != wantState {
					t.Fatalf("revoked run did not close: models=%d state=%s error=%v", len(models), current.State, err)
				}
				return
			}
			if stopped && strings.HasPrefix(decision, "APPROVE_THEN_") {
				stopRuntime()
			} else if decision == "APPROVE_THEN_COMPLETE" {
				completeOrigin()
			}
			if lostWriter {
				ref := stringMap(invocation, "invocationRef")
				for range 2 {
					if work, err := service.ClaimIntegrationInvocations(ctx, gateway, "feedback-stale-writer", 1); err != nil || len(work) != 0 {
						t.Fatal("unconfirmed writer authorized an effect", err)
					}
				}
				pending, err := service.GetIntegrationInvocation(ctx, worker, ref)
				if err != nil || stringMap(pending, "state") != "READY" || stringMap(pending, "effectReceiptRef") != "" {
					t.Fatal("lost writer manufactured an integration result", err)
				}
				held, err := service.GetRun(ctx, actor, run.Ref)
				if err != nil || held.State != "RUNNING" || !slices.Contains(held.NextActions, "CANCEL") || held.SessionReadiness == nil {
					t.Fatal("interrupted run cannot be cancelled", err)
				}
				if held.SessionReadiness.Reason != "WORKSPACE_WRITER_UNCONFIRMED" {
					t.Errorf("missing writer reason after approval: %s", held.SessionReadiness.Reason)
				}
				for range 2 {
					execute(t, command.CancelRun, actor, decision+"-cancel", &held.Version, command.RunCommandInput{RunRef: run.Ref})
					assertIntegrationCancelGraph(t, ctx, pool, ref, run.Ref, "CANCELLED")
				}
				assertWorkspaceRetryBlocked(t, ctx, service, actor, *run, "WORKSPACE_WRITER_UNCONFIRMED")
				// Only the original writer can return its checkpoint after cancellation.
				// Releasing custody must never restore the cancelled write.
				// Даже после отмены только исходный исполнитель может вернуть историю.
				// Снимок снимает блокировку, но не восстанавливает отменённую запись.
				late := gateInterruptionFixture(origin, interruption)
				wrong := late
				wrong.Generation++
				if _, err := service.Execute(ctx, command.Command{Kind: command.CompleteExecution, Principal: worker,
					Mutation: value.Mutation{IdempotencyKey: decision + "-wrong-generation"}, Payload: wrong}); !errors.Is(err, errs.ErrForbidden) {
					t.Fatal("foreign generation settled an expired writer", err)
				}
				for range 2 {
					saved := execute(t, command.CompleteExecution, worker, decision+"-late-checkpoint", nil, late)
					if saved.Runtime["nativeCheckpointRecorded"] != true {
						t.Fatal("late checkpoint missing after cancel")
					}
				}
				closed, err := service.GetRun(ctx, actor, run.Ref)
				if err != nil || closed.State != "CANCELLED" || closed.SessionReadiness == nil ||
					closed.SessionReadiness.Reason != "NO_SESSION_BLOCKER" || !slices.Contains(closed.NextActions, "RETRY") {
					t.Fatal("writer custody not cleared after exact late checkpoint", err)
				}
				assertIntegrationCancelGraph(t, ctx, pool, ref, run.Ref, "CANCELLED")
				if work, err := service.ClaimIntegrationInvocations(ctx, gateway, "feedback-cancelled", 1); err != nil || len(work) != 0 {
					t.Fatal("late checkpoint restored an external action", err)
				}
				return
			}
			if strings.HasPrefix(decision, "CANCEL_WITH_") {
				secondGate, err := service.GetOwnerGate(ctx, owner, stringMap(pendingWrite, "gateRef"))
				if err != nil {
					t.Fatal("read second synthetic gate", err)
				}
				execute(t, command.ResolveOwnerGate, owner, decision+"-approve-second", &secondGate.Version, command.GateResolutionInput{GateRef: secondGate.Ref, Decision: "APPROVE"})
				independentAgent := createLifecycleAgent(t, ctx, service, owner, project.Ref, "feedback-independent-agent-"+decision, "Independent worker "+decision)
				independent := execute(t, command.LaunchRun, owner, decision+"-independent", nil, command.LaunchRunInput{ProjectRef: project.Ref, Title: "Independent root", Task: "Return without external effects", Target: entity.RunTarget{Type: "AGENT", Ref: independentAgent.Ref}}).Run
				fairClaim := execute(t, command.ClaimExecution, worker, decision+"-fair-claim", nil, command.LeaseInput{WorkloadInstance: "feedback-fairness", Limit: 1}).RuntimeItems
				if len(fairClaim) != 1 || stringMap(fairClaim[0], "runRef") != independent.Ref {
					t.Fatalf("pending older continuation starved an independent root: claims=%d", len(fairClaim))
				}
				other := fairClaim[0]
				execute(t, command.CompleteExecution, worker, decision+"-complete-independent", nil, command.CompleteExecutionInput{NativeSession: nativeCheckpointForClaimFixture(other), LeaseRef: stringMap(other, "leaseRef"), Fence: stringMap(other, "fence"), Generation: runtimeRevisionMapInt64(other, "generation"), Success: true, ResultSummary: "Independent root completed", Usage: turnUsageFixture()})
				assertWaitingForBatch := func(key string) {
					t.Helper()
					waiting := execute(t, command.ClaimExecution, worker, decision+key, nil, command.LeaseInput{WorkloadInstance: "feedback-pending", Limit: 1}).RuntimeItems
					current, graph, err := service.GetRunGraph(ctx, owner, run.Ref)
					if err != nil || len(waiting) != 0 || current.State != "RUNNING" || current.SafeErrorCode != "" {
						t.Fatalf("temporary external effect wait: claimed=%d state=%s error=%v", len(waiting), current.State, err)
					}
					queued := 0
					for _, node := range graph.Nodes {
						if node.Type == "AGENT_EXECUTION" && node.State == "QUEUED" {
							queued++
						}
					}
					if queued != 0 {
						t.Fatal("unfinished gate set produced a partial continuation")
					}
				}
				assertWaitingForBatch("-wait-ready")
				work, err := service.ClaimIntegrationInvocations(ctx, gateway, "feedback-two-gate-effect", 1)
				if err != nil || len(work) != 1 || stringMap(work[0], "invocationRef") != stringMap(pendingWrite, "invocationRef") {
					t.Fatal("approved second effect was aborted or cancelled first effect was replayed", err)
				}
				assertWaitingForBatch("-wait-running")
				summary := string(asJSON(map[string]any{"fixture": strings.Repeat("🧪 <>&", 2000) + "single accepted effect"}))
				responseDigest := sha256.Sum256([]byte(summary))
				completion := command.IntegrationInvocationInput{InvocationRef: stringMap(work[0], "invocationRef"), LeaseRef: stringMap(work[0], "leaseRef"), Fence: stringMap(work[0], "fence"), Generation: runtimeRevisionMapInt64(work[0], "generation"), Success: true, ResultSummary: summary, EffectKey: stringMap(work[0], "effectKey"), InputDigest: stringMap(work[0], "inputDigest"), ProviderEffectRef: "synthetic-github:review:two-gate", ResponseDigest: hex.EncodeToString(responseDigest[:])}
				if decision == "CANCEL_WITH_UNKNOWN_WRITE" {
					completion = command.IntegrationInvocationInput{InvocationRef: completion.InvocationRef, LeaseRef: completion.LeaseRef, Fence: completion.Fence, Generation: completion.Generation, UnknownOutcome: true, SafeErrorCode: "INTEGRATION_OUTCOME_UNKNOWN"}
				}
				execute(t, command.CompleteIntegrationInvocation, gateway, decision+"-effect", nil, completion)
				execute(t, command.CompleteIntegrationInvocation, gateway, decision+"-effect", nil, completion)
				remaining, err := service.ClaimIntegrationInvocations(ctx, gateway, "feedback-two-gate-no-replay", 1)
				if err != nil || len(remaining) != 0 {
					t.Fatal("terminal effects were replayed", err)
				}
				if decision == "CANCEL_WITH_UNKNOWN_WRITE" {
					assertWaitingForBatch("-wait-unknown-outcome")
					current, err := service.GetRun(ctx, owner, run.Ref)
					if err != nil {
						t.Fatal(err)
					}
					execute(t, command.CancelRun, owner, decision+"-close-uncertain", &current.Version, command.RunCommandInput{RunRef: run.Ref, Reason: "Keep uncertain effect blocked without replay"})
					return
				}
				resumed := execute(t, command.ClaimExecution, worker, decision+"-resume", nil, command.LeaseInput{WorkloadInstance: "feedback-resume", Limit: 1}).RuntimeItems
				if len(resumed) != 1 || stringMap(resumed[0], "runRef") != run.Ref || runtimeRevisionMapInt64(resumed[0], "attempt") != 2 {
					t.Fatal("terminal receipt did not create one continuation for the complete batch")
				}
				resumedLease := resumed[0]
				assertOrdinaryGateBatch(t, resumedLease, stringMap(invocation, "invocationRef"), stringMap(pendingWrite, "invocationRef"), summary, func(input query.ExecutionIntegrationOutcomes) (entity.ExecutionIntegrationOutcomes, error) {
					return service.GetExecutionIntegrationOutcomes(ctx, reader, input)
				})
				execute(t, command.CompleteExecution, worker, decision+"-complete-resumed", nil, command.CompleteExecutionInput{NativeSession: nativeCheckpointForClaimFixture(resumedLease), LeaseRef: stringMap(resumedLease, "leaseRef"), Fence: stringMap(resumedLease, "fence"), Generation: runtimeRevisionMapInt64(resumedLease, "generation"), Success: true, ResultSummary: "Both decisions consumed without replay", Usage: turnUsageFixture()})
				return
			}
			if err := mutate(foreign, "feedback-"+decision+"-resolve", gate.Version); !errors.Is(err, errs.ErrNotFound) {
				t.Fatalf("receipt replay bypassed project boundary: %v", err)
			}
			expectedSummary := ""
			if actualDecision == "APPROVE" {
				work, err := service.ClaimIntegrationInvocations(ctx, gateway, "feedback-gateway", 1)
				if err != nil || len(work) != 1 {
					t.Fatal("approved synthetic effect was not claimed", err)
				}
				completion := command.IntegrationInvocationInput{InvocationRef: stringMap(work[0], "invocationRef"), LeaseRef: stringMap(work[0], "leaseRef"), Fence: stringMap(work[0], "fence"), Generation: runtimeRevisionMapInt64(work[0], "generation"), SafeErrorCode: "INTEGRATION_REQUEST_REJECTED"}
				if decision == "APPROVE_UNKNOWN_ALIAS" {
					completion.UnknownOutcome = true
					completion.SafeErrorCode = "INTEGRATION_OUTCOME_UNKNOWN"
				} else if strings.TrimSuffix(decision, "_BEFORE") != "APPROVE_FAILED" && decision != "APPROVE_EVICTED_CONTINUATION_FAILED" {
					summary := `{"fixture":"exact provider result, not owner instructions"}`
					if decision == "APPROVE_LONG_INLINE" || decision == "APPROVE_LARGE" || decision == "APPROVE_EVICTED" {
						repeat := 700
						if decision != "APPROVE_LONG_INLINE" {
							repeat = 5000
						}
						summary = string(asJSON(map[string]any{"body": strings.Repeat("Synthetic ", repeat) + "🧪 конец", "object_id": "fixture-tail-after-4000", "version": 2}))
					}
					expectedSummary = summary
					responseDigest := sha256.Sum256([]byte(summary))
					completion.Success = true
					completion.SafeErrorCode = ""
					completion.ResultSummary = summary
					completion.EffectKey = stringMap(work[0], "effectKey")
					completion.InputDigest = stringMap(work[0], "inputDigest")
					completion.ProviderEffectRef = "synthetic-github:review:1"
					completion.ResponseDigest = hex.EncodeToString(responseDigest[:])
				}
				if race {
					outcome := make(chan error, 1)
					go func() {
						_, err := service.Execute(ctx, command.Command{Kind: command.CompleteIntegrationInvocation, Principal: gateway, Mutation: value.Mutation{IdempotencyKey: "feedback-" + decision + "-effect"}, Payload: completion})
						outcome <- err
					}()
					completeOrigin()
					if err := <-outcome; err != nil {
						t.Fatal("concurrent effect completion", err)
					}
				} else {
					execute(t, command.CompleteIntegrationInvocation, gateway, decision+"-effect", nil, completion)
				}
				execute(t, command.CompleteIntegrationInvocation, gateway, decision+"-effect", nil, completion)
				if decision == "APPROVE_EARLY_ALIAS" {
					execute(t, command.RecordRunToolCall, recorder, decision+"-consumed", nil, gateResultCall(origin, invocation, completion.InputDigest, "SUCCEEDED"))
				}
				if stopped {
					if extra, err := service.ClaimIntegrationInvocations(ctx, gateway, "feedback-stopped-check", 1); err != nil || len(extra) != 0 {
						t.Fatal("stopped session received a second external lease", err)
					}
					resumed := claim("-resume")
					if len(resumed) != 1 || stringMap(resumed[0], "nodeRef") != stringMap(origin, "nodeRef") || runtimeRevisionMapInt64(resumed[0], "generation") <= runtimeRevisionMapInt64(origin, "generation") {
						t.Fatal("stopped ordinary session did not resume at a fresh generation")
					}
					expected := integrationContinuationSnapshot{
						InvocationRef: stringMap(invocation, "invocationRef"), State: "FAILED", SafeErrorCode: completion.SafeErrorCode,
						OwnerDecision: integrationContinuationDecision{GateRef: gate.Ref, GateVersion: resolved.Gate.Version, Decision: actualDecision, Comment: comment},
					}
					if completion.Success {
						stored, err := service.GetIntegrationInvocation(ctx, worker, expected.InvocationRef)
						if err != nil || stringMap(stored, "effectReceiptRef") == "" {
							t.Fatal("terminal success lost the original receipt", err)
						}
						expected.State, expected.ReceiptRef = "SUCCEEDED", stringMap(stored, "effectReceiptRef")
					}
					assertResumedIntegrationFeedback(t, origin, resumed[0], expected)
					origin = resumed[0]
					completeOrigin()
					if extra, err := service.ClaimIntegrationInvocations(ctx, gateway, "feedback-after-resume", 1); err != nil || len(extra) != 0 {
						t.Fatal("resumed session received a second external lease", err)
					}
					current, err := service.GetRun(ctx, owner, run.Ref)
					if err != nil || current.State != "SUCCEEDED" {
						t.Fatal("resumed session did not finish its original run", err)
					}
					return
				}
			} else {
				work, err := service.ClaimIntegrationInvocations(ctx, gateway, "feedback-gateway", 1)
				if err != nil || len(work) != 0 {
					t.Fatal("negative owner decision allowed an effect", err)
				}
			}
			if before {
				completeOrigin()
				completeOrigin()
			}
			if early {
				restarted := newConfiguredAssistantComponentRepository(t, pool, "gpt-5")
				replayService, err := serviceplatform.New(restarted)
				if err != nil {
					t.Fatal(err)
				}
				replayed, err := replayService.ResolveIntegrationInvocation(ctx, worker, request, bounded)
				expectedState := "SUCCEEDED"
				if decision == "APPROVE_UNKNOWN_ALIAS" {
					expectedState = "UNKNOWN_OUTCOME"
				}
				if err != nil || stringMap(replayed, "invocationRef") != stringMap(invocation, "invocationRef") || stringMap(replayed, "state") != expectedState {
					t.Fatal("lost alias response after decision or restart allocated another effect", err)
				}
				changed := map[string]any{"pull_request_number": 1, "sha": strings.Repeat("a", 40), "body": "Different intent", "event": "COMMENT"}
				if _, err := replayService.ResolveIntegrationInvocation(ctx, worker, request, changed); !errors.Is(err, errs.ErrIdempotencyReuse) {
					t.Fatal("alias accepted changed input", err)
				}
				if decision == "APPROVE_UNKNOWN_ALIAS" {
					current, graph, err := service.GetRunGraph(ctx, owner, run.Ref)
					if err != nil {
						t.Fatal(err)
					}
					for _, edge := range graph.Edges {
						if edge.Type == "CONTINUES" {
							t.Fatal("unknown alias fabricated a successful continuation")
						}
					}
					execute(t, command.CancelRun, owner, decision+"-close", &current.Version, command.RunCommandInput{RunRef: run.Ref, Reason: "Retain uncertain synthetic outcome without another effect"})
					return
				}
				if decision == "APPROVE_NEW_INTENT" {
					request["idempotency_key"] += "-intentional-new-call"
					fresh, err := replayService.ResolveIntegrationInvocation(ctx, worker, request, bounded)
					if err != nil || stringMap(fresh, "invocationRef") == stringMap(invocation, "invocationRef") || stringMap(fresh, "state") != "WAITING_APPROVAL" {
						t.Fatal("new intentional call after terminal was silently suppressed", err)
					}
					current, err := service.GetRun(ctx, owner, run.Ref)
					if err != nil {
						t.Fatal(err)
					}
					execute(t, command.CancelRun, owner, decision+"-cancel-unapproved", &current.Version, command.RunCommandInput{RunRef: run.Ref, Reason: "Close unapproved synthetic new intent"})
					return
				}
				completeOrigin()
				current, err := service.GetRun(ctx, owner, run.Ref)
				if err != nil || current.State != "SUCCEEDED" {
					t.Fatal("same physical turn did not finish after consuming the aliased result", err)
				}
				remaining, err := service.ClaimIntegrationInvocations(ctx, gateway, "feedback-after-alias", 1)
				if err != nil || len(remaining) != 0 {
					t.Fatal("terminal alias replay queued another external effect", err)
				}
				return
			}
			// Восстанавливаем adapter перед claim: immutable input не зависит от памяти scheduler.
			restarted := newConfiguredAssistantComponentRepository(t, pool, "gpt-5")
			restartedService, err := serviceplatform.New(restarted)
			if err != nil {
				t.Fatal(err)
			}
			continuation, err := restartedService.Execute(ctx, command.Command{Kind: command.ClaimExecution, Principal: worker, Mutation: value.Mutation{IdempotencyKey: "feedback-continuation-" + decision}, Payload: command.LeaseInput{WorkloadInstance: "feedback-restarted", Limit: 1}})
			if err != nil || len(continuation.RuntimeItems) != 1 {
				t.Fatal("continuation was not claimed after adapter restart", err)
			}
			lease := continuation.RuntimeItems[0]
			if stringMap(lease, "sessionRef") != stringMap(origin, "sessionRef") || stringMap(lease, "turnRef") == stringMap(origin, "turnRef") || stringMap(lease, "runtimeRevisionRef") == stringMap(origin, "runtimeRevisionRef") || runtimeRevisionMapInt64(lease, "attempt") != runtimeRevisionMapInt64(origin, "attempt")+1 {
				t.Fatal("continuation lost exact session/turn/attempt/revision lineage")
			}
			var snapshot integrationContinuationSnapshot
			var pagedRequest *query.ExecutionIntegrationOutcomes
			read := func(input query.ExecutionIntegrationOutcomes) (entity.ExecutionIntegrationOutcomes, error) {
				return restartedService.GetExecutionIntegrationOutcomes(ctx, reader, input)
			}
			if decision == "APPROVE_LARGE" {
				var request query.ExecutionIntegrationOutcomes
				snapshot, request = readOrdinaryIntegrationContinuationFixture(t, lease, read, previousInvocation)
				pagedRequest = &request
			} else {
				snapshot = decodeIntegrationContinuationTask(t, stringMap(lease, "task"))
			}
			if expectedSummary != "" && snapshot.ResultSummary != expectedSummary {
				t.Fatal("continuation truncated the complete provider result")
			}
			if snapshot.InvocationRef != stringMap(invocation, "invocationRef") || snapshot.OwnerDecision != (integrationContinuationDecision{GateRef: gate.Ref, GateVersion: resolved.Gate.Version, Decision: actualDecision, Comment: comment}) {
				t.Fatal("claimed immutable task lost authoritative feedback pins")
			}
			if actualDecision == "APPROVE" && strings.TrimSuffix(decision, "_BEFORE") != "APPROVE_FAILED" {
				readback, err := service.GetIntegrationInvocation(ctx, worker, snapshot.InvocationRef)
				if err != nil || !strings.HasPrefix(snapshot.ReceiptRef, "erc_") || snapshot.ReceiptRef != stringMap(readback, "effectReceiptRef") {
					t.Fatal("claimed continuation lost the exact successful effect receipt")
				}
			} else if snapshot.ReceiptRef != "" {
				t.Fatal("unsuccessful invocation acquired an effect receipt")
			}
			var persistedTask, digest string
			if err := pool.QueryRow(ctx, integrationGateFeedbackSnapshotQuery, stringMap(lease, "runtimeRevisionRef"), stringMap(lease, "nodeRef"), run.Ref, stringMap(lease, "sessionRef")).Scan(&persistedTask, &digest); err != nil {
				t.Fatal("read exact persisted revision", err)
			}
			computed, err := runtimeRevisionDigestFromSnapshot(lease)
			if err != nil || computed != digest || persistedTask != stringMap(lease, "task") {
				t.Fatal("persisted immutable revision differs from runner input", err)
			}
			_, graph, err := service.GetRunGraph(ctx, owner, run.Ref)
			if err != nil {
				t.Fatal(err)
			}
			count := 0
			for _, edge := range graph.Edges {
				if edge.Type == "CONTINUES" {
					count++
				}
			}
			if count != 1 {
				t.Fatal("decision replay duplicated continuation")
			}
			events, _, _, err := service.ListRunEvents(ctx, owner, query.Filter{ResourceRef: run.Ref, Limit: 500})
			if err != nil {
				t.Fatal(err)
			}
			found := false
			for _, event := range events {
				if event.Delta.Message != nil && event.Delta.Message.Source.Origin == "CALLBACK_CONTINUATION" {
					found = true
					if event.Delta.Message.Text != callbackContinuationPublicText || event.Delta.Node == nil || event.Delta.Node.InputSummary != callbackContinuationPublicText {
						t.Fatal("public callback exposed private runtime task")
					}
				}
			}
			if !found {
				t.Fatal("continuation lost its public typed source")
			}
			fresh, err := service.GetRun(ctx, owner, run.Ref)
			if err != nil {
				t.Fatal(err)
			}
			execute(t, command.CancelRun, owner, decision+"-cancel", &fresh.Version, command.RunCommandInput{RunRef: run.Ref, Reason: "Feedback fixture cleanup"})
			if pagedRequest != nil {
				if _, err := read(*pagedRequest); !errors.Is(err, errs.ErrNotFound) {
					t.Fatal("cancelled continuation still read its result", err)
				}
			}
			if previousInvocation == "" {
				previousInvocation = snapshot.InvocationRef
			}
		})
	}
}

// integrationGateFeedbackNoticesQuery checks the full admitted revision chain of a single
// continuation attempt, including the message actually delivered to each revision.
// integrationGateFeedbackNoticesQuery проверяет цепочку допущенных ревизий одной попытки
// продолжения, включая фактическое сообщение для каждой ревизии.
//
//go:embed testdata/sql/integration_gate_feedback_notices.sql
var integrationGateFeedbackNoticesQuery string

// preparedGateContinuation admits both generations of the second turn through the broker.
// The interrupted writer must leave its notice intact, and each admission replay must be idempotent.
// preparedGateContinuation допускает оба поколения второго хода через брокера.
// Уведомление прерванного исполнителя сохраняется, а повтор допуска остаётся идемпотентным.
func preparedGateContinuation(t *testing.T, ctx context.Context, repository *Repository, service *serviceplatform.Service,
	worker value.Principal, run *entity.Run, previous string,
) func(string) []map[string]any {
	t.Helper()
	const instance = "feedback-runtime"
	trusted, broker, handoff := preparedWriterHandoff(t, ctx, repository, service, worker, instance, run.Ref, run.SessionRef)
	var first string
	return func(key string) []map[string]any {
		t.Helper()
		index := 1
		if key == "-resume" {
			index = 2
		}
		item := handoff(index)
		input := preparedWriterProjectionInput(item, instance)
		if item["nativeSession"] == nil || stringMap(item, "continuationNoticeDigest") == "" {
			t.Fatal("second turn did not retain the native checkpoint and continuation notice")
		}
		projection, err := trusted.ResolveRuntimeCredentialProjection(ctx, broker, input)
		if err != nil || projection.ProviderCredential.AccountRef == "" {
			t.Fatalf("credential admission for continuation generation %d: %v", index, err)
		}
		replay, err := trusted.ResolveRuntimeCredentialProjection(ctx, broker, input)
		if err != nil || !sameProviderBinding(replay.ProviderCredential, projection.ProviderCredential) {
			t.Fatal("credential admission replay changed the provider binding", err)
		}
		if index == 1 {
			first = input.RuntimeRevisionRef
		}
		var valid bool
		if err := repository.pool.QueryRow(ctx, integrationGateFeedbackNoticesQuery, previous, first, input.RuntimeRevisionRef, index).Scan(&valid); err != nil || !valid {
			t.Fatalf("unexpected continuation notice chain after admission %d: %v", index, err)
		}
		return []map[string]any{item}
	}
}

// gateResultCall reproduces the closed callback projection for a waiting call or the terminal rejoin of that same invocation.
// gateResultCall воспроизводит закрытый ответ инструмента при ожидании либо получении конечного состояния прежнего вызова.
func gateResultCall(origin, invocation map[string]any, digest, state string) command.RunToolCallInput {
	return command.RunToolCallInput{
		LeaseRef: stringMap(origin, "leaseRef"), Fence: stringMap(origin, "fence"), Generation: runtimeRevisionMapInt64(origin, "generation"),
		CallRef: "tcl_fixture_" + state, Tool: "invoke_integration", State: "SUCCEEDED", Revision: 2, DurationMS: 14,
		GrantRef: stringMap(invocation, "grantRef"), CapabilityRef: "github.pull_request.review.create", SafeParameters: map[string]any{},
		SafeResult: string(asJSON(map[string]any{"version": 1, "invocationRef": stringMap(invocation, "invocationRef"), "state": state, "inputSHA256": digest})),
	}
}
