package platform

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	platformservice "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/query"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/jackc/pgx/v5/pgxpool"
)

// TestWorkspaceWriterRecoveryComponent interrupts the first bound turn by lease expiry or a controller report.
// TestWorkspaceWriterRecoveryComponent прерывает первый ход после BIND по истечении аренды или по отчёту контроллера.
func TestWorkspaceWriterRecoveryComponent(t *testing.T) {
	t.Run("text_review_before_release", func(t *testing.T) {
		runWorkspaceWriterOwnerComponent(t, false, "text-review-before-release")
	})
	t.Run("startup_timeout", func(t *testing.T) {
		runWorkspaceWriterOwnerComponent(t, false, "startup-timeout")
	})
	t.Run("expired_before_checkpoint", func(t *testing.T) {
		runWorkspaceWriterOwnerComponent(t, false, "expired-before-checkpoint")
	})
	t.Run("gate_before_checkpoint", func(t *testing.T) {
		runWorkspaceWriterOwnerComponent(t, false, "gate-before-checkpoint")
	})
	t.Run("provider_before_checkpoint", func(t *testing.T) {
		runWorkspaceWriterOwnerComponent(t, false, "provider-before-checkpoint")
	})
	t.Run("cancel_missing_without_join", func(t *testing.T) {
		runWorkspaceWriterOwnerComponent(t, false, "lost-writer")
	})
	t.Run("evicted_before_checkpoint", func(t *testing.T) {
		runWorkspaceWriterOwnerComponent(t, false, "evicted-before-checkpoint")
	})
}

// assertWorkspaceRetryBlocked checks the exact blocker in public snapshots and denies reuse through all session commands.
// assertWorkspaceRetryBlocked проверяет точную причину в публичных снимках и запрет повтора через все команды сессии.
func assertWorkspaceRetryBlocked(t *testing.T, ctx context.Context, service *platformservice.Service, owner value.Principal, run entity.Run, reason string) {
	t.Helper()
	read, err := service.GetRun(ctx, owner, run.Ref)
	if err != nil {
		t.Fatal(err)
	}
	graphRun, graph, err := service.GetRunGraphSnapshot(ctx, owner, run.Ref)
	if err != nil {
		t.Fatal(err)
	}
	for _, current := range append([]entity.Run{read, graphRun}, graph.Runs...) {
		if current.Ref != run.Ref {
			continue
		}
		if current.SessionReadiness == nil {
			t.Fatal("blocked session has no readiness status")
		}
		if got := current.SessionReadiness.Reason; got != reason {
			t.Fatalf("blocked session reason = %q, want %q", got, reason)
		}
		if slices.Contains(current.NextActions, "RETRY") || slices.Contains(current.NextActions, "ADD_TURN") {
			t.Fatal("blocked storage advertised a new attempt")
		}
	}
	for _, node := range graph.Nodes {
		if node.RunRef == run.Ref && slices.Contains(node.NextActions, "RETRY") {
			t.Fatal("blocked graph node advertised a retry")
		}
	}
	events, _, _, err := service.ListRunEvents(ctx, owner, query.Filter{ResourceRef: run.Ref, Limit: 500})
	if err != nil || len(events) == 0 {
		t.Fatal("missing blocked run events", err)
	}
	for _, event := range events {
		if delta := event.Delta.Run; delta != nil && delta.Ref == run.Ref && slices.Contains(delta.NextActions, "RETRY") {
			t.Fatal("event restored a blocked retry")
		}
	}
	for _, request := range []command.Command{
		{Kind: command.RetryRun, Mutation: value.Mutation{IdempotencyKey: "recovery-blocked-retry", ExpectedVersion: &read.Version},
			Payload: command.RunCommandInput{RunRef: run.Ref}},
		{Kind: command.AddSessionTurn, Mutation: value.Mutation{IdempotencyKey: "recovery-blocked-turn", ExpectedVersion: &read.Version},
			Payload: command.SessionTurnInput{RunRef: run.Ref, SessionRef: run.SessionRef, Task: "Continue the original turn."}},
		{Kind: command.LaunchRun, Mutation: value.Mutation{IdempotencyKey: "recovery-blocked-launch"},
			Payload: command.LaunchRunInput{ProjectRef: run.ProjectRef, Target: run.Target, SessionRef: run.SessionRef, Task: "Reuse the original session."}},
	} {
		request.Principal = owner
		if result, err := service.Execute(ctx, request); !errors.Is(err, errs.ErrConflict) || result.Run != nil {
			t.Fatalf("blocked %s created a turn or lost the conflict: %v", request.Kind, err)
		}
	}
}

// testExpiredWorkspaceWriter verifies deferred expiry, a released tree without native history,
// terminal graph closure, late checkpoint custody and an explicit retry with a new revision.
// testExpiredWorkspaceWriter проверяет ожидание освобождения после истечения аренды, сохранение
// файлов без истории, закрытие графа, поздний снимок и явный повтор с новой ревизией.
func testExpiredWorkspaceWriter(t *testing.T, ctx context.Context, repository *Repository, service *platformservice.Service, pool *pgxpool.Pool,
	owner, worker, observer value.Principal, input command.WorkspaceObservationInput, ack runtimecontract.WorkspaceWriterAcknowledgement,
	item map[string]any, binding *runtimecontract.WorkspaceStorageBinding, run entity.Run, execute func(command.Kind, value.Principal, string, any) command.Result,
	waitingConnection, scenario string,
) {
	t.Helper()
	expectedState := "RUNNING"
	var invocation map[string]any
	if waitingConnection != "" {
		var err error
		invocation, err = service.ResolveIntegrationInvocation(ctx, worker, map[string]string{
			"run_ref": run.Ref, "node_ref": stringMap(item, "nodeRef"), "connection_ref": waitingConnection,
			"capability_key": "synthetic.journal.write", "idempotency_key": "workspace-waiting-intent",
		}, map[string]any{"value": "workspace-approval"})
		if err != nil || stringMap(invocation, "state") != "WAITING_APPROVAL" {
			t.Fatal("workspace did not open a pending write", err)
		}
		expectedState = "WAITING_HUMAN"
	}
	var expiry time.Time
	interrupted := scenario == "evicted-before-checkpoint" || scenario == "provider-before-checkpoint" || scenario == "lost-writer"
	if interrupted {
		code, summary := "RUNTIME_UNAVAILABLE", "i18n:RUNTIME_ENVIRONMENT_EVICTED"
		if scenario == "provider-before-checkpoint" {
			code, summary = "PROVIDER_UNAVAILABLE", "i18n:RUNTIME_PROVIDER_UNAVAILABLE"
		}
		execute(command.CompleteExecution, worker, scenario, command.CompleteExecutionInput{
			LeaseRef: input.LeaseRef, Fence: input.Fence, Generation: input.Generation,
			SafeErrorCode: code, ResultSummary: summary,
		})
	} else if err := pool.QueryRow(ctx, queryAssistantCurrentConfigurationExpire, input.LeaseRef).Scan(&expiry); err != nil {
		t.Fatal("expire disposable lease", err)
	}
	claim := command.LeaseInput{WorkloadInstance: "workspace-owner-controller", Limit: 1}
	if len(execute(command.ClaimExecution, worker, "expire-open-writer", claim).RuntimeItems) != 0 {
		t.Fatal("lease expiry assigned a second writer")
	}
	if result, err := service.Execute(ctx, command.Command{Kind: command.ObserveWorkspace, Principal: observer,
		Mutation: value.Mutation{IdempotencyKey: "workspace-owner-bind"}, Payload: input}); !errors.Is(err, errs.ErrForbidden) || len(result.Runtime) != 0 {
		t.Fatal("expired writer recovered BIND authority from its receipt", err)
	}
	hasWriterState := func(graph entity.RunGraph, state string) bool {
		return slices.ContainsFunc(graph.Nodes, func(node entity.RunNode) bool {
			return node.RunRef == run.Ref && node.Ref == stringMap(item, "nodeRef") && node.Type == "AGENT_EXECUTION" && node.State == state
		})
	}
	read, graph, err := service.GetRunGraphSnapshot(ctx, owner, run.Ref)
	if err != nil || read.State != expectedState || !hasWriterState(graph, "QUEUED") {
		t.Fatalf("expiry lost queued turn: %s, nodes=%d, %v", read.State, len(graph.Nodes), err)
	}
	approve := func() {
		if len(execute(command.ClaimExecution, worker, "before-decision", claim).RuntimeItems) != 0 {
			t.Fatal("workspace recovery claimed a waiting execution")
		}
		gate, err := service.GetOwnerGate(ctx, owner, stringMap(invocation, "gateRef"))
		if err != nil || gate.State != "OPEN" {
			t.Fatal("workspace recovery changed a pending decision", err)
		}
		if _, err := service.Execute(ctx, command.Command{Kind: command.ResolveOwnerGate, Principal: owner,
			Mutation: value.Mutation{ExpectedVersion: &gate.Version, IdempotencyKey: "workspace-approve"},
			Payload:  command.GateResolutionInput{GateRef: gate.Ref, Decision: "APPROVE"},
		}); err != nil {
			t.Fatal("decision was lost after workspace recovery", err)
		}
		_, _, gateway := resolveIntegrationEffectTestPrincipals(t, ctx, repository)
		if claims, err := service.ClaimIntegrationInvocations(ctx, gateway, "workspace-gateway", 1); err != nil || len(claims) != 0 {
			t.Fatal("missing initial checkpoint authorized a write", err)
		}
	}
	if invocation != nil {
		blocked := input
		blocked.Phase, blocked.BlockReason = runtimecontract.WorkspaceObserveBlocked, "POD_MISSING"
		blocked.PodUID, blocked.PVCUID = "", ""
		for range 2 {
			report := execute(command.ObserveWorkspace, observer, "missing-before-decision", blocked)
			if stringMap(report.Runtime, "workspaceStorageState") != "BLOCKED" {
				t.Fatal("missing pod prematurely released the workspace")
			}
		}
		gate, err := service.GetOwnerGate(ctx, owner, stringMap(invocation, "gateRef"))
		if err != nil || gate.State != "OPEN" {
			t.Fatal("missing pod changed the decision", err)
		}
		if interrupted {
			approve()
			if len(execute(command.ClaimExecution, worker, "after-approval-before-join", claim).RuntimeItems) != 0 {
				t.Fatal("approval replaced an unconfirmed writer")
			}
			held, err := service.GetRun(ctx, owner, run.Ref)
			if err != nil || (held.State != "RUNNING" && held.State != "QUEUED") || held.SessionReadiness == nil ||
				held.SessionReadiness.Reason != "WORKSPACE_WRITER_UNCONFIRMED" {
				t.Fatalf("unconfirmed writer missing after approval: state=%s, err=%v", held.State, err)
			}
			if scenario == "lost-writer" {
				if !slices.Contains(held.NextActions, "CANCEL") {
					t.Fatalf("no way to close run with missing writer: %v", held.NextActions)
				}
				stop := command.Command{Kind: command.CancelRun, Principal: owner,
					Mutation: value.Mutation{ExpectedVersion: &held.Version, IdempotencyKey: "close-missing-writer"},
					Payload:  command.RunCommandInput{RunRef: run.Ref}}
				for range 2 {
					if _, err := service.Execute(ctx, stop); err != nil {
						t.Fatal("cannot cancel interrupted run", err)
					}
					assertIntegrationCancelGraph(t, ctx, pool, stringMap(invocation, "invocationRef"), run.Ref, "CANCELLED")
				}
				after, err := service.GetRun(ctx, owner, run.Ref)
				if err != nil || after.State != "CANCELLED" || after.SessionReadiness == nil || after.SessionReadiness.Reason != "WORKSPACE_WRITER_UNCONFIRMED" || slices.Contains(after.NextActions, "RETRY") || slices.Contains(after.NextActions, "ADD_TURN") {
					t.Fatalf("cancellation reopened unconfirmed storage: %s %v %+v %v", after.State, after.NextActions, after.SessionReadiness, err)
				}
				fresh := execute(command.LaunchRun, owner, "new-after-cancel", command.LaunchRunInput{
					ProjectRef: run.ProjectRef, Target: run.Target, Task: "Start a new session after checking the journal.",
				}).Run
				if fresh == nil || fresh.SessionRef == run.SessionRef {
					t.Fatal("cancelled session was reused without join")
				}
				return
			}
			expectedState = held.State
		}
	}
	joined, err := runtimecontract.EncodeWorkspaceQuiescence(runtimecontract.WorkspaceQuiescence{
		Schema: runtimecontract.WorkspaceQuiescenceSchema, Scope: ack.Scope, WorkspaceRef: ack.WorkspaceRef, Generation: ack.Generation, Writer: ack.Writer, Joined: true})
	if err != nil {
		t.Fatal(err)
	}
	stopped := input
	stopped.Phase, stopped.Quiescence = runtimecontract.WorkspaceObserveQuiescent, joined
	execute(command.ObserveWorkspace, observer, "expired-quiescent", stopped)
	if len(execute(command.ClaimExecution, worker, "expired-before-release", claim).RuntimeItems) != 0 {
		t.Fatal("quiescence replaced the writer before release")
	}
	released := input
	released.Phase, released.PodUID, released.PVCUID = runtimecontract.WorkspaceObserveReleased, "", ""
	execute(command.ObserveWorkspace, observer, "expired-released", released)
	claimer := sessionArchivePrincipal(t, ctx, repository, "platform.session-archive.tasks.claim")
	testWorkspaceCheckpointOwner(t, ctx, repository, service, pool, owner, claimer, binding, run.Ref, expectedState)
	if invocation != nil && !interrupted {
		approve()
	}
	for _, key := range []string{"missing-checkpoint", "missing-checkpoint", "after-failure"} {
		if len(execute(command.ClaimExecution, worker, key, claim).RuntimeItems) != 0 {
			t.Fatal("missing initial checkpoint restarted execution")
		}
	}
	read, graph, err = service.GetRunGraphSnapshot(ctx, owner, run.Ref)
	if err != nil || read.State != "FAILED" || read.SafeErrorCode != runtimeCheckpointMissing || !hasWriterState(graph, "FAILED") {
		t.Fatalf("released writer did not close the interrupted graph: %s, code=%s, %v", read.State, read.SafeErrorCode, err)
	}
	assertWorkspaceRetryBlocked(t, ctx, service, owner, run, "STORAGE_NOT_LIVE")
	if invocation != nil {
		stored, err := service.GetIntegrationInvocation(ctx, worker, stringMap(invocation, "invocationRef"))
		if err != nil || stringMap(stored, "state") != "CANCELLED" || stringMap(stored, "effectReceiptRef") != "" || stringMap(stored, "safeErrorCode") != runtimeCheckpointMissing {
			t.Fatal("interrupted graph left its unstarted write unresolved", err)
		}
		fresh := execute(command.LaunchRun, owner, "restart-new-session", command.LaunchRunInput{
			ProjectRef: run.ProjectRef, Target: run.Target, Task: "Start a new session after checking the journal.",
		}).Run
		if fresh == nil || fresh.SessionRef == run.SessionRef {
			t.Fatal("owner could not start a fresh session")
		}
		return
	}
	checkpoint := nativeCheckpointForClaimFixture(item)
	checkpoint.WorkspaceRef, checkpoint.WorkspaceGeneration = binding.WorkspaceRef, binding.Generation
	fact := execute(command.CompleteExecution, worker, "late-native", command.CompleteExecutionInput{LeaseRef: input.LeaseRef,
		Fence: input.Fence, Generation: input.Generation, NativeSession: checkpoint, Usage: turnUsageFixture(), Success: true, ResultSummary: "Late checkpoint"})
	if fact.Run == nil || fact.Run.State != "FAILED" || fact.Runtime["nativeCheckpointRecorded"] != true {
		t.Fatal("late checkpoint was lost or changed the terminal verdict")
	}
	read, err = service.GetRun(ctx, owner, run.Ref)
	if err != nil || read.SessionReadiness == nil || read.SessionReadiness.StorageState != "LIVE" || !slices.Contains(read.NextActions, "RETRY") {
		t.Fatal("settled checkpoint did not recover retry availability", err)
	}
	retry := func(kind command.Kind, actor value.Principal, key string, payload any) command.Result {
		if kind != command.LaunchRun || key != "restore-launch" {
			return execute(kind, actor, key, payload)
		}
		result, err := service.Execute(ctx, command.Command{Kind: command.RetryRun, Principal: actor,
			Mutation: value.Mutation{IdempotencyKey: "retry-released-writer", ExpectedVersion: &read.Version}, Payload: command.RunCommandInput{RunRef: run.Ref}})
		if err != nil || result.Run == nil || result.Run.RetryOfRunRef != read.Ref || result.Run.Attempt != read.Attempt+1 {
			t.Fatal("retry lost exact predecessor", err)
		}
		return result
	}
	testWorkspaceRestoreOwner(t, ctx, repository, service, pool, owner, worker, observer, binding, input, run.Target, retry, "")
}
