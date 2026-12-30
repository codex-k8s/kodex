package platform

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	platformservice "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/query"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// workspaceModelSwitch runs the pre-main scenario with a new account after the first checkpoint.
// workspaceModelSwitch выбирает другой аккаунт после первого снимка до проверки остановки.
const workspaceModelSwitch = "restored-model-switch"

// workspaceAlternativeModel belongs exclusively to the second synthetic provider.
// workspaceAlternativeModel доступна только через второго тестового провайдера.
const workspaceAlternativeModel = "vendor/alternative"

// workspaceAlternativeAccount is the separate shared account in newTwoRouteProviderFixture.
// workspaceAlternativeAccount указывает на отдельный общий аккаунт в newTwoRouteProviderFixture.
const workspaceAlternativeAccount = "pacc_secondcatalog"

// workspaceAlternativeChoice publishes a manual route and requests a fresh choice as the original initiator.
// workspaceAlternativeChoice публикует ручной маршрут и получает актуальный вариант от имени исходного инициатора.
func workspaceAlternativeChoice(t *testing.T, ctx context.Context, repository *Repository, service *platformservice.Service, owner value.Principal, projectRef string, target entity.RunTarget) string {
	t.Helper()
	view, err := service.GetAgentRuntimeConfiguration(ctx, owner, target.Ref)
	if err != nil || len(view.Configuration.ProviderPolicy.AccountCandidates) != 1 {
		t.Fatal("expected a single initial route", err)
	}
	first, second := repository.modelProviderCatalog.Providers[0], repository.modelProviderCatalog.Providers[1]
	accounts := []entity.ProviderAccountCandidate{
		{AccountRef: view.Configuration.ProviderPolicy.AccountCandidates[0].AccountRef, Weight: 1, ProviderDefinitionKey: first.DefinitionKey()},
		{AccountRef: workspaceAlternativeAccount, Weight: 1, SelectionMode: manualModelChoice, ProviderDefinitionKey: second.DefinitionKey(),
			RuntimeProfileRef: modelProviderProfileKey(second, workspaceAlternativeModel), Model: workspaceAlternativeModel},
	}
	for i, account := range accounts {
		catalog, err := service.ListModelCatalog(ctx, owner, account.ProviderDefinitionKey, account.AccountRef, query.Filter{})
		if err != nil {
			t.Fatal("load current workspace model catalog", err)
		}
		accounts[i].CatalogRevision, accounts[i].CatalogDigest = catalog.Revision, catalog.Digest
	}
	_, err = service.Execute(ctx, command.Command{Kind: command.PublishAgentRuntimeConfig, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "restore-dual-route", ExpectedVersion: &view.AgentVersion},
		Payload: command.AgentRuntimeConfigurationInput{AgentRef: target.Ref, RuntimeProfileRef: view.Configuration.RuntimeProfileRef,
			Model: view.Configuration.Model, ProviderPolicyMode: "FIXED", ProviderAccounts: accounts}})
	if err != nil {
		t.Fatal("publish workspace alternative", err)
	}
	available, err := service.GetRunAttachmentEligibility(ctx, owner, projectRef, target, "")
	if err != nil || len(available.ModelChoices) != 1 || available.ModelChoices[0].Model != workspaceAlternativeModel || available.ModelChoices[0].Ref == "" {
		t.Fatal("missing explicit workspace choice", err)
	}
	return available.ModelChoices[0].Ref
}

// launchWorkspaceContinuation reuses the owner's exact key across the shutdown and restore boundary.
// launchWorkspaceContinuation сохраняет ключ владельца на границе остановки и восстановления.
func launchWorkspaceContinuation(execute func(command.Kind, value.Principal, string, any) command.Result,
	owner value.Principal, previous *runtimecontract.WorkspaceStorageBinding, target entity.RunTarget, choice string,
) *entity.Run {
	return execute(command.LaunchRun, owner, "restore-launch", command.LaunchRunInput{
		ProjectRef: previous.Scope.ProjectRef, SessionRef: previous.Scope.SessionRef, Title: "Продолжить работу с файлами",
		Task: "Проверить сохранённый сервис", Target: target, ModelChoiceRef: choice}).Run
}

// testWorkspaceRestoreOwner runs a new same-session model request through the exact accepted source checkpoint.
// Worker observations are explicit disposable fixtures; this proves owner transitions, not physical PVC/S3 effects.
// testWorkspaceRestoreOwner проводит новый model request той же сессии через exact accepted source checkpoint.
// Worker observations — disposable fixtures; проверяются owner transitions, не physical PVC/S3 effects.
func testWorkspaceRestoreOwner(t *testing.T, ctx context.Context, repository *Repository, service *platformservice.Service, pool *pgxpool.Pool,
	owner, worker, observer value.Principal, previous *runtimecontract.WorkspaceStorageBinding, oldBind command.WorkspaceObservationInput, target entity.RunTarget,
	execute func(command.Kind, value.Principal, string, any) command.Result, scenario string,
) {
	t.Helper()
	choice := ""
	if scenario == workspaceModelSwitch {
		choice = workspaceAlternativeChoice(t, ctx, repository, service, owner, previous.Scope.ProjectRef, target)
	}
	run := launchWorkspaceContinuation(execute, owner, previous, target, choice)
	if run == nil || run.SessionRef != previous.Scope.SessionRef {
		t.Fatal("restore request did not retain exact session")
	}
	checkHint := func(want string) {
		t.Helper()
		view, err := service.GetRun(ctx, owner, run.Ref)
		if err != nil || view.QueueReason != want {
			t.Fatalf("restore queue hint: want %q, got %q in %s, error %v", want, view.QueueReason, view.State, err)
		}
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
	checkHint("RESTORING_WORKSPACE")
	items, err := service.ClaimSessionArchiveTasks(ctx, claimer, "workspace-restore-fixture", 1)
	if err != nil || len(items) != 1 {
		t.Fatal("restore owner did not issue exactly one storage claim", err)
	}
	checkHint("RESTORING_WORKSPACE")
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
	checkHint("")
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
	if scenario == workspaceModelSwitch && (stringMap(claimed.RuntimeItems[0], "providerAccountRef") != workspaceAlternativeAccount ||
		stringMap(claimed.RuntimeItems[0], "runtimeModel") != workspaceAlternativeModel) {
		t.Fatal("restored writer did not use the explicitly selected account and model")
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
				testWorkspaceResumeAfterTimeout(t, ctx, repository, service, pool, owner, worker, observer, binding, run, execute, scenario)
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

// testWorkspaceResumeAfterTimeout verifies the same native export survives one or two
// complete pre-main failures. Each attempt obtains a fresh lease, archive and restore.
// testWorkspaceResumeAfterTimeout проверяет сохранение одной истории после одного или двух
// сбоев до старта модели. У каждой попытки отдельные аренда, снимок и восстановление.
func testWorkspaceResumeAfterTimeout(t *testing.T, ctx context.Context, repository *Repository, service *platformservice.Service, pool *pgxpool.Pool,
	owner, worker, observer value.Principal, binding *runtimecontract.WorkspaceStorageBinding, run *entity.Run,
	execute func(command.Kind, value.Principal, string, any) command.Result, scenario string,
) {
	t.Helper()
	changedTree := scenario == "restored-changed"
	item, tree, next := claimWorkspaceAfterTimeout(t, ctx, repository, service, owner, worker, binding, run, execute, changedTree)
	if changedTree {
		return
	}
	if scenario == "restored-documents" || scenario == workspaceModelSwitch {
		if !t.Run("two_consecutive_stops", func(t *testing.T) {
			first := item
			prior := tree
			interrupted := next
			if prior.VolumeReady == nil {
				t.Fatal("missing prepared volume for the second stop")
			}
			bind := command.WorkspaceObservationInput{
				LeaseRef: stringMap(first, "leaseRef"), Fence: stringMap(first, "fence"), Generation: runtimeRevisionMapInt64(first, "generation"),
				RuntimeRevisionDigest: stringMap(first, "revisionDigest"), ExecutionBindingDigest: strings.Repeat("d", 64),
				WorkspaceRef: prior.WorkspaceRef, WorkspaceGeneration: prior.Generation, Phase: runtimecontract.WorkspaceObserveBind,
				PodUID: "00000000-0000-4000-8000-000000000039", PVCUID: prior.VolumeReady.Preparation.PVCUID,
			}
			bound := execute(command.ObserveWorkspace, observer, "second-timeout-bind", bind)
			ack, err := runtimecontract.DecodeWorkspaceWriterAcknowledgement([]byte(stringMap(bound.Runtime, "workspaceWriterAck")))
			if err != nil || ack.Scope != prior.Scope || ack.Generation != prior.Generation || ack.Writer.LeaseRef != bind.LeaseRef ||
				ack.Writer.PodUID != bind.PodUID || ack.Writer.PVCUID != bind.PVCUID || bound.Runtime["workspaceStorageState"] != "WRITING" {
				t.Fatal("second startup did not bind the exact restored writer", err)
			}
			testBoundWorkspacePreMainRelease(t, ctx, pool, service, worker, observer, bind, ack, true, nil)
			second := func(kind command.Kind, actor value.Principal, key string, payload any) command.Result {
				return execute(kind, actor, "second-"+key, payload)
			}
			item, tree, next = claimWorkspaceAfterTimeout(t, ctx, repository, service, owner, worker, prior, interrupted, second, false)
			failed, err := service.GetRun(ctx, owner, interrupted.Ref)
			if err != nil || failed.State != "FAILED" || interrupted.Ref == next.Ref || tree.Generation != binding.Generation+2 ||
				stringMap(item, "leaseRef") == bind.LeaseRef || stringMap(item, "revisionDigest") == bind.RuntimeRevisionDigest {
				t.Fatal("second stop lost its terminal result or reused execution authority", err)
			}
			testWorkspaceResumeLineage(t, ctx, repository, owner, prior, tree, item, scenario == workspaceModelSwitch)
		}) {
			return
		}
	}
	native := nativeCheckpointForClaimFixture(item)
	if native.Generation != 2 || stringMap(item, "runRef") != next.Ref || stringMap(item, "sessionRef") != run.SessionRef {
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

// claimWorkspaceAfterTimeout requests a new turn only after a snapshot receipt and proves
// restoration precedes the lease. A changed tree must stop the turn before writer admission.
// claimWorkspaceAfterTimeout отправляет новый ход после квитанции снимка и проверяет порядок
// восстановления и выдачи аренды. Изменённое дерево блокирует ход до допуска писателя.
func claimWorkspaceAfterTimeout(t *testing.T, ctx context.Context, repository *Repository, service *platformservice.Service,
	owner, worker value.Principal, binding *runtimecontract.WorkspaceStorageBinding, run *entity.Run,
	execute func(command.Kind, value.Principal, string, any) command.Result, changedTree bool,
) (map[string]any, *runtimecontract.WorkspaceStorageBinding, *entity.Run) {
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
		return nil, nil, nil
	}
	if len(items) != 1 || items[0]["nativeSession"] == nil {
		t.Fatal("missing fresh native continuation after restored workspace timed out")
	}
	item := items[0]
	tree, err := runtimeWorkspaceSnapshotBinding(item)
	if err != nil || tree == nil || tree.Generation != binding.Generation+1 || tree.Source == nil || *tree.Source != *source {
		t.Fatal("wrong workspace generation after startup timeout", err)
	}

	if stringMap(item, "runRef") != next.Run.Ref || stringMap(item, "sessionRef") != run.SessionRef {
		t.Fatal("resumed a different run or session")
	}
	return item, tree, next.Run
}

// testWorkspaceResumeLineage locks the untouched export and checks the owner's real archive
// query against the issued claim and rejected candidates without mutating persisted receipts.
// testWorkspaceResumeLineage блокирует исходный экспорт и сверяет выдачу и отказ на настоящих
// записях архива владельца. Сохранённые квитанции при отрицательных проверках не меняются.
func testWorkspaceResumeLineage(t *testing.T, ctx context.Context, repository *Repository, owner value.Principal,
	prior, tree *runtimecontract.WorkspaceStorageBinding, item map[string]any, switched bool,
) {
	t.Helper()
	principal, err := repository.ResolvePrincipal(ctx, owner)
	if err != nil {
		t.Fatal("resolve lineage owner", err)
	}
	current, tx, err := repository.beginScopedTransaction(ctx, principal, pgx.TxOptions{})
	if err != nil {
		t.Fatal("open lineage read", err)
	}
	defer tx.Rollback(ctx)
	var state, account, origin string
	var raw, previous []byte
	var held, changed bool
	if err := tx.QueryRow(ctx, queryNativeSessionSource, pgx.StrictNamedArgs{
		"organization_id": current.organizationID, "session_ref": tree.Scope.SessionRef,
		"profile": stringMap(item, "runtimeKey"), "model": stringMap(item, "runtimeModel"), "agent_ref": stringMap(item, "agentRef"),
	}).Scan(&state, &raw, &held, &account, &previous, &changed, &origin); err != nil || state != "LIVE" || !held || origin == "" || account != stringMap(item, "providerAccountRef") {
		t.Fatal("missing locked native predecessor", err)
	}
	if changed != switched || (origin != account) != switched {
		t.Fatal("native source and active route do not match the authorized switch")
	}
	if switched && (account != workspaceAlternativeAccount || stringMap(item, "runtimeModel") != workspaceAlternativeModel) {
		t.Fatal("pre-main stop changed the selected provider route")
	}
	original, err := runtimecontract.DecodeNativeSessionCheckpoint(raw)
	if err != nil || original.WorkspaceGeneration != tree.Generation-3 || original.Generation != 1 {
		t.Fatal("pre-main stops rewrote the native source", err)
	}
	expected := original
	expected.WorkspaceGeneration = tree.Source.Generation
	delivered, err := json.Marshal(item["nativeSession"])
	if err != nil {
		t.Fatal("encode issued native source", err)
	}
	issued, err := runtimecontract.DecodeNativeSessionCheckpoint(delivered)
	if err != nil || issued != expected {
		t.Fatal("claim changed more than the verified workspace generation", err)
	}
	denied := func(t *testing.T, principal scope, input runtimecontract.WorkspaceStorageBinding) {
		t.Helper()
		if input.Source.Validate() != nil {
			t.Fatal("negative control contains a malformed source")
		}
		got, err := nativeCheckpointForWorkspace(ctx, tx, principal, original, &input)
		if !errors.Is(err, errs.ErrConflict) || got != original {
			t.Fatal("unproven lineage admitted", err)
		}
	}
	t.Run("skipped_generation", func(t *testing.T) {
		input := *tree
		input.Source = prior.Source
		if input.Source.Generation != input.Generation-2 || input.Source.TreeSHA256 != tree.Source.TreeSHA256 {
			t.Fatal("missing genuine earlier receipt for the same tree")
		}
		denied(t, current, input)
	})
	t.Run("foreign_organization", func(t *testing.T) {
		other := current
		other.organizationID = "90000000-0000-4000-8000-000000000098"
		denied(t, other, *tree)
	})
	t.Run("foreign_agent", func(t *testing.T) {
		input, source := *tree, *tree.Source
		input.Scope.AgentRef = "agt_foreign00000001"
		source.Scope = input.Scope
		input.Source = &source
		denied(t, current, input)
	})
	if verified, err := nativeCheckpointForWorkspace(ctx, tx, current, original, tree); err != nil || verified != expected {
		t.Fatal("valid owner could not re-read both pre-main receipts", err)
	}
}
