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

// TestWorkspaceWriterRecoveryComponent interrupts the first bound turn using a disposable lease clock.
// TestWorkspaceWriterRecoveryComponent прерывает первый ход после BIND с помощью часов одноразовой аренды.
func TestWorkspaceWriterRecoveryComponent(t *testing.T) {
	t.Run("startup_timeout", func(t *testing.T) {
		runWorkspaceWriterOwnerComponent(t, false, "startup-timeout")
	})
	t.Run("expired_before_checkpoint", func(t *testing.T) {
		runWorkspaceWriterOwnerComponent(t, false, "expired-before-checkpoint")
	})
}

// assertWorkspaceRetryBlocked checks both public snapshots and commands including direct session reuse.
// assertWorkspaceRetryBlocked проверяет публичные снимки и команды, включая прямое использование сессии.
func assertWorkspaceRetryBlocked(t *testing.T, ctx context.Context, service *platformservice.Service, owner value.Principal, run entity.Run) {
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
		if current.Ref == run.Ref && (current.SessionReadiness == nil || current.SessionReadiness.Reason != "STORAGE_NOT_LIVE" ||
			slices.Contains(current.NextActions, "RETRY") || slices.Contains(current.NextActions, "ADD_TURN")) {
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
) {
	t.Helper()
	var expiry time.Time
	if err := pool.QueryRow(ctx, queryAssistantCurrentConfigurationExpire, input.LeaseRef).Scan(&expiry); err != nil {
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
	if err != nil || read.State != "RUNNING" || !hasWriterState(graph, "QUEUED") {
		t.Fatalf("expiry lost queued turn: %s, nodes=%d, %v", read.State, len(graph.Nodes), err)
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
	testWorkspaceCheckpointOwner(t, ctx, repository, service, pool, owner, claimer, binding, run.Ref, "RUNNING")
	for _, key := range []string{"missing-checkpoint", "missing-checkpoint", "after-failure"} {
		if len(execute(command.ClaimExecution, worker, key, claim).RuntimeItems) != 0 {
			t.Fatal("missing initial checkpoint restarted execution")
		}
	}
	read, graph, err = service.GetRunGraphSnapshot(ctx, owner, run.Ref)
	if err != nil || read.State != "FAILED" || read.SafeErrorCode != runtimeCheckpointMissing || !hasWriterState(graph, "FAILED") {
		t.Fatalf("released writer did not close the interrupted graph: %s, code=%s, %v", read.State, read.SafeErrorCode, err)
	}
	assertWorkspaceRetryBlocked(t, ctx, service, owner, run)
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
	testWorkspaceRestoreOwner(t, ctx, repository, service, pool, owner, worker, observer, binding, input, run.Target, retry, false)
}
