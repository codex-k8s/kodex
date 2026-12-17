package platform

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	platformservice "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/jackc/pgx/v5/pgxpool"
)

// testWorkspaceRestoreOwner runs a new same-session model request through the exact accepted source checkpoint.
// Worker observations are explicit disposable fixtures; this proves owner transitions, not physical PVC/S3 effects.
// testWorkspaceRestoreOwner проводит новый model request той же сессии через exact accepted source checkpoint.
// Worker observations — disposable fixtures; проверяются owner transitions, не physical PVC/S3 effects.
func testWorkspaceRestoreOwner(t *testing.T, ctx context.Context, repository *Repository, service *platformservice.Service, pool *pgxpool.Pool,
	owner, worker, observer value.Principal, previous *runtimecontract.WorkspaceStorageBinding, oldBind command.WorkspaceObservationInput, target entity.RunTarget,
	execute func(command.Kind, value.Principal, string, any) command.Result, changedTree bool,
) {
	t.Helper()
	run := execute(command.LaunchRun, owner, "restore-launch", command.LaunchRunInput{
		ProjectRef: previous.Scope.ProjectRef, SessionRef: previous.Scope.SessionRef, Title: "Продолжить работу с файлами",
		Task: "Проверить сохранённый сервис", Target: target}).Run
	if run == nil || run.SessionRef != previous.Scope.SessionRef {
		t.Fatal("restore request did not retain exact session")
	}
	for attempt := 0; attempt < 2; attempt++ {
		pending := execute(command.ClaimExecution, worker, fmt.Sprintf("restore-pending-%d", attempt),
			command.LeaseInput{WorkloadInstance: "workspace-restore-controller", Limit: 1})
		if len(pending.RuntimeItems) != 0 {
			t.Fatal("model was admitted before exact restore completion")
		}
	}
	var state string
	var generation int64
	var count int
	if err := pool.QueryRow(ctx, `SELECT w.state,w.generation,(SELECT count(*) FROM control_plane.session_archive_tasks task
		WHERE task.workspace_id=w.id AND task.kind='RESTORE') FROM control_plane.session_workspace_storage w WHERE w.ref=$1`,
		previous.WorkspaceRef).Scan(&state, &generation, &count); err != nil || state != "RESTORE_READY" || generation != previous.Generation+1 || count != 1 {
		t.Fatalf("restore intent mismatch: state=%s generation=%d count=%d error=%v", state, generation, count, err)
	}
	claimer := sessionArchivePrincipal(t, ctx, repository, "platform.session-archive.tasks.claim")
	items, err := service.ClaimSessionArchiveTasks(ctx, claimer, "workspace-restore-fixture", 1)
	if err != nil || len(items) != 1 {
		t.Fatal("restore owner did not issue exactly one storage claim", err)
	}
	work, ok := items[0]["workspaceWork"].(runtimecontract.WorkspaceArchiveWork)
	if !ok || work.Validate() != nil || work.Kind != "RESTORE" || work.Attempt != 1 || work.Workspace.ReconcileOnly ||
		work.Workspace.Target.Generation != generation || work.Workspace.Target.VolumeReady == nil ||
		work.Workspace.Checkpoint == nil || work.Workspace.Checkpoint.Generation != previous.Generation ||
		work.Workspace.Checkpoint.WorkspaceRef != previous.WorkspaceRef || work.Workspace.Checkpoint.Scope != previous.Scope {
		t.Fatal("restore input did not pin exact source, target and prepared volume")
	}
	lease := command.SessionArchiveTaskInput{TaskRef: work.TaskRef, LeaseRef: stringMap(items[0], "leaseRef"),
		Fence: stringMap(items[0], "fence"), Generation: runtimeRevisionMapInt64(items[0], "generation")}
	renewer := sessionArchivePrincipal(t, ctx, repository, "platform.session-archive.tasks.renew")
	if _, err := service.RenewSessionArchiveTask(ctx, renewer, lease); err != nil {
		t.Fatal("renew exact restore grant", err)
	}
	source := work.Workspace.Checkpoint
	payload := lease
	payload.FormatVersion, payload.ObjectKey, payload.ObjectVersion = 2, source.Manifest.Key, source.Manifest.Version
	payload.ObjectETag, payload.ObjectDigest, payload.ObjectSizeBytes = source.Manifest.ETag, source.Manifest.Digest, source.Manifest.SizeBytes
	payload.RestoredSourceSHA256, payload.SourceSizeBytes = source.TreeSHA256, source.Bytes
	completer := sessionArchivePrincipal(t, ctx, repository, "platform.session-archive.restore.complete")
	for index, change := range []func(*command.SessionArchiveTaskInput){
		func(v *command.SessionArchiveTaskInput) { v.FormatVersion = 1 },
		func(v *command.SessionArchiveTaskInput) { v.ObjectVersion += "-other" },
		func(v *command.SessionArchiveTaskInput) { v.ObjectDigest = "sha256:invalid" },
		func(v *command.SessionArchiveTaskInput) { v.RestoredSourceSHA256 = "" },
		func(v *command.SessionArchiveTaskInput) { v.SourceSizeBytes++ },
		func(v *command.SessionArchiveTaskInput) { v.SourceEntryCount = 1 },
	} {
		changed := payload
		change(&changed)
		if _, err := service.Execute(ctx, command.Command{Kind: command.CompleteSessionRestore, Principal: completer,
			Mutation: value.Mutation{IdempotencyKey: fmt.Sprintf("restore-invalid-%d", index)}, Payload: changed}); !errors.Is(err, errs.ErrInvalid) {
			t.Fatal("restore accepted mismatched immutable metadata", index, err)
		}
	}
	completed := execute(command.CompleteSessionRestore, completer, "restore-complete", payload)
	replayed := execute(command.CompleteSessionRestore, completer, "restore-complete", payload)
	if stringMap(completed.Runtime, "state") != "SUCCEEDED" || stringMap(completed.Runtime, "archiveRef") == "" ||
		stringMap(completed.Runtime, "archiveRef") != stringMap(replayed.Runtime, "archiveRef") {
		t.Fatal("restore completion replay changed its accepted source")
	}
	if _, err := service.RenewSessionArchiveTask(ctx, renewer, lease); err == nil {
		t.Fatal("completed restore lease retained authority")
	}
	claimed := execute(command.ClaimExecution, worker, "restore-model-claim", command.LeaseInput{WorkloadInstance: "workspace-restore-controller", Limit: 1})
	if len(claimed.RuntimeItems) != 1 || stringMap(claimed.RuntimeItems[0], "leaseRef") == oldBind.LeaseRef ||
		stringMap(claimed.RuntimeItems[0], "revisionDigest") == oldBind.RuntimeRevisionDigest {
		t.Fatal("restored tree did not issue a fresh revision for the current model request")
	}
	binding, err := runtimeWorkspaceSnapshotBinding(claimed.RuntimeItems[0])
	if err != nil || binding == nil || binding.Generation != generation || binding.Source == nil || *binding.Source != *source ||
		binding.WorkspaceRef != previous.WorkspaceRef || binding.VolumeReady == nil {
		t.Fatal("fresh runtime revision lost accepted restore provenance", err)
	}
	if _, err := service.Execute(ctx, command.Command{Kind: command.ObserveWorkspace, Principal: observer,
		Mutation: value.Mutation{IdempotencyKey: "restore-old-bind"}, Payload: oldBind}); err == nil {
		t.Fatal("previous generation writer rebound the restored tree")
	}
	var unboundProfile bool
	if err := pool.QueryRow(ctx, "SELECT to_regclass('control_plane.workspace_unbound_stops') IS NOT NULL").Scan(&unboundProfile); err != nil {
		t.Fatal("read stopped-before-BIND profile", err)
	}
	if unboundProfile {
		claimed, run = testWorkspaceUnboundResumeOwner(t, ctx, service, pool, owner, worker, observer, claimed, run, binding, execute)
	}
	newBind := oldBind
	newBind.LeaseRef, newBind.Fence = stringMap(claimed.RuntimeItems[0], "leaseRef"), stringMap(claimed.RuntimeItems[0], "fence")
	newBind.Generation, newBind.RuntimeRevisionDigest = runtimeRevisionMapInt64(claimed.RuntimeItems[0], "generation"), stringMap(claimed.RuntimeItems[0], "revisionDigest")
	newBind.WorkspaceGeneration = generation
	newBind.PodUID = "00000000-0000-4000-8000-000000000029"
	bound := execute(command.ObserveWorkspace, observer, "restore-fresh-bind", newBind)
	if stringMap(bound.Runtime, "workspaceStorageState") != "WRITING" {
		t.Fatal("current generation could not bind its restored workspace")
	}
	var preMainProfile bool
	if err := pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_proc f JOIN pg_namespace n ON n.oid=f.pronamespace
		WHERE n.nspname='control_plane' AND f.proname='guard_session_workspace_storage' AND f.prosrc LIKE '%stopped_before_main%')`).Scan(&preMainProfile); err != nil {
		t.Fatal("read pre-main workspace profile", err)
	}
	if preMainProfile {
		ack, err := runtimecontract.DecodeWorkspaceWriterAcknowledgement([]byte(stringMap(bound.Runtime, "workspaceWriterAck")))
		if err != nil {
			t.Fatal("read the new writer acknowledgement", err)
		}
		t.Run("pre_main_release_preserves_live_checkpoint", func(t *testing.T) {
			testBoundWorkspacePreMainRelease(t, ctx, pool, service, worker, observer, newBind, ack, true, nil)
			if target.Type == "AGENT" {
				testWorkspaceResumeAfterTimeout(t, ctx, repository, service, owner, worker, binding, run, execute, changedTree)
			}
		})
		return
	}
	current, err := service.GetRun(ctx, owner, run.Ref)
	if err != nil {
		t.Fatal("read restored run before fixture cancellation", err)
	}
	if _, err := service.Execute(ctx, command.Command{Kind: command.CancelRun, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "restore-finish-fixture", ExpectedVersion: &current.Version},
		Payload:  command.RunCommandInput{RunRef: current.Ref}}); err != nil {
		t.Fatal("cancel restored fixture run", err)
	}
}

// testWorkspaceResumeAfterTimeout archives a restored tree after a proven pre-main stop,
// then requests a new turn and checks that its lease retains the same native history.
// testWorkspaceResumeAfterTimeout сохраняет восстановленное дерево после доказанной остановки
// до старта основных контейнеров и проверяет продолжение той же истории новой арендой.
func testWorkspaceResumeAfterTimeout(t *testing.T, ctx context.Context, repository *Repository, service *platformservice.Service, owner, worker value.Principal, binding *runtimecontract.WorkspaceStorageBinding, run *entity.Run, execute func(command.Kind, value.Principal, string, any) command.Result, changedTree bool) {
	t.Helper()
	claim := func(kind string) (runtimecontract.WorkspaceArchiveWork, command.SessionArchiveTaskInput) {
		t.Helper()
		claimer := sessionArchivePrincipal(t, ctx, repository, "platform.session-archive.tasks.claim")
		items, err := service.ClaimSessionArchiveTasks(ctx, claimer, "workspace-restore-fixture", 1)
		if err != nil || len(items) != 1 {
			t.Fatal("missing archive task", kind, err)
		}
		work, ok := items[0]["workspaceWork"].(runtimecontract.WorkspaceArchiveWork)
		if !ok || work.Validate() != nil || work.Kind != kind {
			t.Fatal("unexpected archive task", kind)
		}
		return work, command.SessionArchiveTaskInput{TaskRef: work.TaskRef, LeaseRef: stringMap(items[0], "leaseRef"), Fence: stringMap(items[0], "fence"), Generation: runtimeRevisionMapInt64(items[0], "generation")}
	}
	snapshot, payload := claim("SNAPSHOT")
	source := binding.Source
	payload.FormatVersion, payload.ObjectKey, payload.ObjectVersion, payload.ObjectETag = 2, snapshot.TargetObjectKey, "version-next", "etag-next"
	payload.ObjectDigest, payload.ObjectSizeBytes = source.Manifest.Digest, source.Manifest.SizeBytes
	payload.SnapshotSourceSHA256, payload.SourceSizeBytes, payload.SourceEntryCount = source.TreeSHA256, source.Bytes, source.Entries
	if changedTree {
		payload.SnapshotSourceSHA256 = "c" + source.TreeSHA256[1:]
	}
	execute(command.CompleteSessionSnapshot, sessionArchivePrincipal(t, ctx, repository, "platform.session-archive.snapshot.complete"), "after-timeout-snapshot", payload)
	next := execute(command.AddSessionTurn, owner, "after-timeout-turn", command.SessionTurnInput{SessionRef: run.SessionRef, RunRef: run.Ref, Task: "Continue after timeout without replaying the failed turn."})
	if next.Run == nil || next.Run.SessionRef != run.SessionRef {
		t.Fatal("missing explicit turn")
	}
	request := command.LeaseInput{WorkloadInstance: "workspace-restore-controller", Limit: 1}
	if len(execute(command.ClaimExecution, worker, "after-timeout-pending", request).RuntimeItems) != 0 {
		t.Fatal("claimed before restore")
	}
	restore, payload := claim("RESTORE")
	source = restore.Workspace.Checkpoint
	payload.FormatVersion, payload.ObjectKey, payload.ObjectVersion, payload.ObjectETag = 2, source.Manifest.Key, source.Manifest.Version, source.Manifest.ETag
	payload.ObjectDigest, payload.ObjectSizeBytes = source.Manifest.Digest, source.Manifest.SizeBytes
	payload.RestoredSourceSHA256, payload.SourceSizeBytes = source.TreeSHA256, source.Bytes
	execute(command.CompleteSessionRestore, sessionArchivePrincipal(t, ctx, repository, "platform.session-archive.restore.complete"), "after-timeout-restore", payload)
	items := execute(command.ClaimExecution, worker, "after-timeout-claim", request).RuntimeItems
	if changedTree {
		failed, err := service.GetRun(ctx, owner, next.Run.Ref)
		if err != nil || len(items) != 0 || failed.State != "FAILED" || failed.SafeErrorCode != runtimeInputInvalidCode {
			t.Fatal("altered tree was not rejected by the owner", err)
		}
		return
	}
	if len(items) != 1 || items[0]["nativeSession"] == nil {
		t.Fatal("missing fresh native continuation after restored workspace timed out")
	}
	item := items[0]
	tree, err := runtimeWorkspaceSnapshotBinding(item)
	if err != nil || tree == nil || tree.Generation != binding.Generation+1 || tree.Source == nil || *tree.Source != *source {
		t.Fatal("wrong workspace generation after startup timeout", err)
	}
	native := nativeCheckpointForClaimFixture(item)
	if native.Generation != 2 || stringMap(item, "runRef") != next.Run.Ref || stringMap(item, "sessionRef") != run.SessionRef {
		t.Fatal("native history restarted or attached to the wrong turn")
	}
	native.WorkspaceRef, native.WorkspaceGeneration = tree.WorkspaceRef, tree.Generation
	result := execute(command.CompleteExecution, worker, "after-timeout-complete", command.CompleteExecutionInput{
		LeaseRef: stringMap(item, "leaseRef"), Fence: stringMap(item, "fence"), Generation: runtimeRevisionMapInt64(item, "generation"),
		Success: true, ResultSummary: "Resumed earlier export.", Usage: turnUsageFixture(), NativeSession: native})
	failed, err := service.GetRun(ctx, owner, run.Ref)
	if result.Run == nil || result.Run.State != "SUCCEEDED" || err != nil || failed.State != "FAILED" {
		t.Fatal("completion did not preserve the original failed turn", err)
	}
}
