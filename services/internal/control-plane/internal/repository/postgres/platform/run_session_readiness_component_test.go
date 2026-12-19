package platform

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/jackc/pgx/v5"
)

// TestRunSessionReadinessComponent checks consistent Run and graph session-storage readiness,
// atomic subscriber wakeups and closed failure on malformed or inaccessible snapshots.
// TestRunSessionReadinessComponent проверяет согласованную готовность хранилища сессии в Run и
// графе, однократное уведомление подписчиков и закрытый отказ для повреждённых или недоступных
// снимков.
func TestRunSessionReadinessComponent(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	pool := newIsolatedAssistantComponentPool(t, ctx)
	defer pool.Close()
	r, service, owner, worker, err := newRunComponentFixture(t, ctx, pool, false)
	if err != nil {
		t.Fatal(err)
	}
	execute := func(kind command.Kind, actor value.Principal, key string, payload any) command.Result {
		t.Helper()
		result, err := service.Execute(ctx, command.Command{Kind: kind, Principal: actor, Mutation: value.Mutation{IdempotencyKey: "session-readiness-" + key}, Payload: payload})
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	project := execute(command.CreateProject, owner, "project", command.ProjectInput{Name: "Bounded session diagnostic", Language: "en"}).Project
	agent := createLifecycleAgent(t, ctx, service, owner, project.Ref, "session-readiness-agent", "Session diagnostic")
	run := execute(command.LaunchRun, owner, "launch", command.LaunchRunInput{ProjectRef: project.Ref, Task: "Synthetic archive lifecycle", Target: entity.RunTarget{Type: "AGENT", Ref: agent.Ref}}).Run
	read, err := service.GetRun(ctx, owner, run.Ref)
	if err != nil || read.SessionReadiness == nil || read.SessionReadiness.StorageState != "UNTRACKED" || read.SessionReadiness.Reason != "NO_SESSION_BLOCKER" {
		t.Fatalf("untracked session read: %v", err)
	}
	graphRun, graph, err := service.GetRunGraph(ctx, owner, run.Ref)
	if err != nil || graphRun.Ref != run.Ref || graph.RunRef != run.RootRunRef || !reflect.DeepEqual(graphRun.SessionReadiness, read.SessionReadiness) {
		t.Fatalf("graph lost untracked session readiness: %v", err)
	}
	leases := execute(command.ClaimExecution, worker, "claim", command.LeaseInput{WorkloadInstance: "session-readiness-runtime", Limit: 1}).RuntimeItems
	if len(leases) != 1 {
		t.Fatal("synthetic claim missing")
	}
	lease := leases[0]
	execute(command.CompleteExecution, worker, "complete", command.CompleteExecutionInput{LeaseRef: stringMap(lease, "leaseRef"), Fence: stringMap(lease, "fence"), Generation: runtimeRevisionMapInt64(lease, "generation"), Success: true, Usage: turnUsageFixture(), NativeSession: nativeCheckpointFixture("00000000-0000-4000-8000-000000000003", 1, strings.Repeat("a", 64), 128)})
	if _, err := pool.Exec(ctx, "UPDATE control_plane.session_storage SET idle_since=clock_timestamp()-interval '1 hour' WHERE session_id=(SELECT id FROM control_plane.sessions WHERE ref=$1)", run.SessionRef); err != nil {
		t.Fatal(err)
	}
	claimPrincipal := sessionArchivePrincipal(t, ctx, r, "platform.session-archive.tasks.claim")
	failPrincipal := sessionArchivePrincipal(t, ctx, r, "platform.session-archive.tasks.fail")
	var taskRef string
	for attempt := 1; attempt <= sessionArchiveMaxAttempts; attempt++ {
		cursor := func() int64 {
			t.Helper()
			var sequence int64
			if err := pool.QueryRow(ctx, queryQueriesGetplatformeventcursorSelectInstallationPlatformSequence).Scan(&sequence); err != nil {
				t.Fatal(err)
			}
			return sequence
		}
		beforeClaim := cursor()
		task := claimSingleSessionArchiveTask(t, ctx, service, claimPrincipal, "SNAPSHOT")
		afterClaim := cursor()
		if afterClaim <= beforeClaim {
			t.Fatal("archive materialize/claim did not emit transactional run wake")
		}
		taskRef = stringMap(task, "taskRef")
		payload := claimedSessionArchivePayload(task)
		payload.SafeErrorCode = "SESSION_ARCHIVE_SOURCE_INVALID"
		execute(command.FailSessionArchiveTask, failPrincipal, fmt.Sprintf("fail-%d", attempt), payload)
		afterFailure := cursor()
		if afterFailure <= afterClaim {
			t.Fatal("archive failure did not wake existing run subscribers")
		}
		execute(command.FailSessionArchiveTask, failPrincipal, fmt.Sprintf("fail-%d", attempt), payload)
		if cursor() != afterFailure {
			t.Fatal("idempotent archive failure replay duplicated wake")
		}
		if attempt < sessionArchiveMaxAttempts {
			if _, err := pool.Exec(ctx, "UPDATE control_plane.session_archive_tasks SET available_at=clock_timestamp()-interval '1 second' WHERE ref=$1", taskRef); err != nil {
				t.Fatal(err)
			}
		}
	}
	effects := func() [3]int64 {
		var counts [3]int64
		if err := pool.QueryRow(ctx, "SELECT (SELECT count(*) FROM control_plane.audit_events),(SELECT count(*) FROM control_plane.idempotency_receipts),(SELECT count(*) FROM control_plane.run_events)").Scan(&counts[0], &counts[1], &counts[2]); err != nil {
			t.Fatal(err)
		}
		return counts
	}
	before := effects()
	read, err = service.GetRun(ctx, owner, run.Ref)
	if err != nil || read.SessionReadiness == nil {
		t.Fatalf("protected session diagnostic: %v", err)
	}
	proof := read.SessionReadiness
	_, snapshot, err := service.GetRunGraphSnapshot(ctx, owner, run.Ref)
	if err != nil || len(snapshot.Runs) != 1 || snapshot.Runs[0].SessionReadiness == nil || !reflect.DeepEqual(snapshot.Runs[0].SessionReadiness, proof) {
		t.Fatal("same owner graph snapshot lost terminal storage readiness", err)
	}
	if proof.SessionRef != run.SessionRef || proof.StorageState != "ERROR" || proof.Reason != "STORAGE_NOT_LIVE" || proof.LatestArchiveTask == nil || proof.LatestArchiveTask.Ref != taskRef || proof.LatestArchiveTask.State != "DEAD_LETTER" || proof.LatestArchiveTask.Attempt != 5 || proof.LatestArchiveTask.SafeErrorCode != "SESSION_ARCHIVE_SOURCE_INVALID" {
		t.Fatal("exact exhausted snapshot/session binding missing")
	}
	graphRun, graph, err = service.GetRunGraph(ctx, owner, run.Ref)
	if err != nil || graphRun.Ref != run.Ref || graph.RunRef != run.RootRunRef || !reflect.DeepEqual(graphRun.SessionReadiness, proof) {
		t.Fatalf("graph lost exact exhausted snapshot/session readiness: %v", err)
	}
	if before != effects() {
		t.Fatal("diagnostic read changed durable state")
	}
	t.Run("storage-only-mvcc-drift", func(t *testing.T) {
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
		defer func() { _ = tx.Rollback(ctx) }()
		pinned, err := r.readRunProjection(ctx, tx, current, run.Ref, true)
		if err != nil {
			t.Fatal(err)
		}
		if pinned.SessionReadiness == nil || pinned.SessionReadiness.StorageState != "ERROR" {
			t.Fatal("initial MVCC state missing", err)
		}
		if _, err := pool.Exec(ctx, "UPDATE control_plane.session_storage SET state='LIVE',version=version+1 WHERE session_id=(SELECT id FROM control_plane.sessions WHERE ref=$1)", run.SessionRef); err != nil {
			t.Fatal(err)
		}
		graph := entity.RunGraph{RunRef: run.Ref}
		if err := r.attachGraphRuns(ctx, tx, current, &graph, pinned); err != nil || len(graph.Runs) != 1 || graph.Runs[0].SessionReadiness.StorageState != "ERROR" {
			t.Fatal("storage drift escaped repeatable snapshot", err)
		}
		for _, locator := range []string{"private/foreign", "run_missing_fixture"} {
			invalid := entity.RunGraph{RunRef: run.Ref, Nodes: []entity.RunNode{{RunRef: run.Ref, ChildRunRefs: []string{locator}}}}
			if err := r.attachGraphRuns(ctx, tx, current, &invalid, pinned); err == nil || len(invalid.Runs) != 0 {
				t.Fatal("malformed or missing child published partial owner snapshot")
			}
		}
		invalid := entity.RunGraph{RunRef: run.Ref, Nodes: []entity.RunNode{{RunRef: run.Ref}}}
		for i := 0; i < maximumGraphRunSnapshots; i++ {
			invalid.Nodes[0].ChildRunRefs = append(invalid.Nodes[0].ChildRunRefs, fmt.Sprintf("run_bound_%03d", i))
		}
		if err := r.attachGraphRuns(ctx, tx, current, &invalid, pinned); !errors.Is(err, errs.ErrUnavailable) || len(invalid.Runs) != 0 {
			t.Fatal("snapshot owner read escaped member bound")
		}
		fresh, _, err := service.GetRunGraphSnapshot(ctx, owner, run.Ref)
		if err != nil || fresh.Version != pinned.Version || fresh.EventSequence != pinned.EventSequence || fresh.SessionReadiness.StorageState != "LIVE" {
			t.Fatal("fresh owner read missed storage-only transition", err)
		}
		if _, err := pool.Exec(ctx, "UPDATE control_plane.session_storage SET state='ERROR',version=version+1 WHERE session_id=(SELECT id FROM control_plane.sessions WHERE ref=$1)", run.SessionRef); err != nil {
			t.Fatal(err)
		}
	})
	foreignProject := execute(command.CreateProject, owner, "foreign-project", command.ProjectInput{Name: "Other scope", Language: "en"}).Project
	signed := owner
	signed.ProjectRef = gateTestProjectID(t, ctx, r, owner, foreignProject.Ref)
	if _, err := service.GetRun(ctx, signed, run.Ref); !errors.Is(err, errs.ErrNotFound) && !errors.Is(err, errs.ErrForbidden) {
		t.Fatalf("foreign scope obtained session diagnostic: %v", err)
	}
	if foreignRun, foreignGraph, err := service.GetRunGraph(ctx, signed, run.Ref); (!errors.Is(err, errs.ErrNotFound) && !errors.Is(err, errs.ErrForbidden)) || foreignRun.Ref != "" || foreignRun.SessionReadiness != nil || foreignGraph.RunRef != "" {
		t.Fatal("foreign scope obtained graph session diagnostic")
	}
	// Считаем только protected reads; создание тестового project имеет штатные effects.
	before = effects()
	if _, err := service.GetRun(ctx, owner, run.Ref); err != nil {
		t.Fatal(err)
	}
	if before != effects() {
		t.Fatal("diagnostic read changed durable state")
	}
	// Schema допускает 6, но закрытый readiness predicate разрешает только 5.
	// Ошибочный snapshot не выдаёт частичный graph и освобождает read transaction.
	if _, err := pool.Exec(ctx, "UPDATE control_plane.session_archive_tasks SET maximum_attempts=6 WHERE ref=$1", taskRef); err != nil {
		t.Fatal(err)
	}
	before = effects()
	if invalidRun, invalidGraph, err := service.GetRunGraph(ctx, owner, run.Ref); !errors.Is(err, errs.ErrUnavailable) || invalidRun.Ref != "" || invalidRun.SessionReadiness != nil || invalidGraph.RunRef != "" || len(invalidGraph.Nodes) != 0 {
		t.Fatal("invalid readiness yielded a partial graph")
	}
	if invalidRun, err := service.GetRun(ctx, owner, run.Ref); !errors.Is(err, errs.ErrUnavailable) || invalidRun.Ref != "" || invalidRun.SessionReadiness != nil {
		t.Fatal("single Run and graph readiness predicates diverged")
	}
	if before != effects() || pool.Stat().AcquiredConns() != 0 {
		t.Fatal("failed readiness read changed state or retained a transaction")
	}
	if _, err := pool.Exec(ctx, "UPDATE control_plane.session_archive_tasks SET maximum_attempts=5 WHERE ref=$1", taskRef); err != nil {
		t.Fatal(err)
	}
	graphRun, _, err = service.GetRunGraph(ctx, owner, run.Ref)
	if err != nil || !reflect.DeepEqual(graphRun.SessionReadiness, proof) {
		t.Fatalf("graph readiness did not recover after fixture restoration: %v", err)
	}
}

// TestRunSessionReadinessStaleDefaultBoundVersionComponent verifies trusted release publication,
// closed admission on a trust mismatch, automatic rebinding and continuation of the same session.
// TestRunSessionReadinessStaleDefaultBoundVersionComponent проверяет допущенную публикацию образа,
// отказ при несовпадении доверенной базы, автоматическую привязку и продолжение той же сессии.
func TestRunSessionReadinessStaleDefaultBoundVersionComponent(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	pool := newIsolatedAssistantComponentPool(t, ctx)
	defer pool.Close()
	repository, service, owner, worker, err := newRunComponentFixture(t, ctx, pool, false)
	if err != nil {
		t.Fatal(err)
	}
	execute := func(kind command.Kind, actor value.Principal, key string, payload any) command.Result {
		t.Helper()
		result, err := service.Execute(ctx, command.Command{Kind: kind, Principal: actor, Mutation: value.Mutation{IdempotencyKey: "stale-role-readiness-" + key}, Payload: payload})
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	project := execute(command.CreateProject, owner, "project", command.ProjectInput{Name: "Synthetic stale default role", Language: "en"}).Project
	agent := createLifecycleAgent(t, ctx, service, owner, project.Ref, "stale-role-agent", "Pinned role")
	run := execute(command.LaunchRun, owner, "launch", command.LaunchRunInput{ProjectRef: project.Ref, Task: "Synthetic old default image", Target: entity.RunTarget{Type: "AGENT", Ref: agent.Ref}}).Run
	leases := execute(command.ClaimExecution, worker, "claim", command.LeaseInput{WorkloadInstance: "stale-role-readiness-runtime", Limit: 1}).RuntimeItems
	if len(leases) != 1 {
		t.Fatal("synthetic execution claim missing")
	}
	lease := leases[0]
	checkpoint := nativeCheckpointFixture("00000000-0000-4000-8000-000000000033", 1, strings.Repeat("a", 64), 128)
	execute(command.CompleteExecution, worker, "complete", command.CompleteExecutionInput{LeaseRef: stringMap(lease, "leaseRef"), Fence: stringMap(lease, "fence"), Generation: runtimeRevisionMapInt64(lease, "generation"), Success: true, Usage: turnUsageFixture(), NativeSession: checkpoint})
	before, err := service.GetRun(ctx, owner, run.Ref)
	if err != nil || before.SessionReadiness == nil || before.SessionReadiness.Reason != "NO_SESSION_BLOCKER" || !containsString(before.NextActions, "ADD_TURN") {
		t.Fatalf("synthetic old default must initially be eligible: %v", err)
	}
	customProject := execute(command.CreateProject, owner, "custom-project", command.ProjectInput{Name: "Synthetic customized role", Language: "en"}).Project
	customAgent := createLifecycleAgent(t, ctx, service, owner, customProject.Ref, "custom-role-agent", "Customized role")
	if _, err := pool.Exec(ctx, `
		UPDATE control_plane.runtime_environment_sets environment SET description = 'Owner customization'
		FROM control_plane.agent_runtime_environment_bindings binding JOIN control_plane.agents agent ON agent.id = binding.agent_id
		WHERE environment.id = binding.environment_set_id AND agent.ref = $1`, customAgent.Ref); err != nil {
		t.Fatal(err)
	}
	historical := createLifecycleAgent(t, ctx, service, owner, project.Ref, "historical-role-agent", "Historical role")
	base, err := service.GetAgentRuntimeConfiguration(ctx, owner, historical.Ref)
	if err != nil {
		t.Fatal(err)
	}
	settings := command.RuntimeEnvironmentInput{ProjectRef: project.Ref, Name: "Custom settings", ImageArtifactRef: base.Environment.CurrentVersion.Image.ArtifactRef,
		Policy: runtimecontract.DefaultRuntimeEnvironmentPolicy(), Values: []entity.RuntimeEnvironmentValue{{Name: "MODE", Value: "previous"}}}
	custom := execute(command.CreateRuntimeEnvironment, owner, "custom", settings).RuntimeEnvironment
	if _, err := service.Execute(ctx, command.Command{Kind: command.BindAgentRuntimeEnvironment, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "stale-role-pin-historical", ExpectedVersion: &base.AgentVersion},
		Payload:  command.RuntimeEnvironmentBindingInput{AgentRef: historical.Ref, EnvironmentRef: custom.Ref, VersionRef: custom.CurrentVersion.Ref},
	}); err != nil {
		t.Fatal(err)
	}
	settings.Ref = custom.Ref
	settings.Values[0].Value = "current"
	if _, err := service.Execute(ctx, command.Command{Kind: command.PublishRuntimeEnvironment, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "stale-role-publish-later", ExpectedVersion: &custom.Version}, Payload: settings}); err != nil {
		t.Fatal(err)
	}
	queued := execute(command.LaunchRun, owner, "waiting-before-upgrade", command.LaunchRunInput{ProjectRef: customProject.Ref, Task: "Queued before update", Target: entity.RunTarget{Type: "AGENT", Ref: customAgent.Ref}}).Run
	previous := repository.roleImages
	next := previous
	next.DefaultImageReference = "registry.invalid/kodex/agent-runner@sha256:" + strings.Repeat("f", 64)
	next.TrustedRoleBaseDigest = previous.DefaultImageDigest
	if err := repository.ConfigureRoleImages(next); err != nil {
		t.Fatal(err)
	}
	readback := func(agentRef, wantBound, wantHead string, wantPublications int64) (string, string) {
		t.Helper()
		var environmentRef, headRef, boundDigest, headDigest string
		var auditCount, eventCount int64
		var boundToHead bool
		var bindingAudits, bindingEvents int64
		err := pool.QueryRow(ctx, `
			SELECT environment.ref, head.ref, bound_image.manifest_digest, head_image.manifest_digest,
			       head.id = bound_version.id,
			       (SELECT count(*) FROM control_plane.audit_events audit
			        WHERE audit.resource_ref = agent.ref AND audit.project_id = agent.project_id
			          AND audit.action = 'runtime_environment.project_default_image_bound'),
			       (SELECT count(*) FROM control_plane.outbox_events event
			        WHERE convert_from(event.payload, 'UTF8')::jsonb ->> 'eventName' = 'AGENT_RUNTIME_CHANGED'
			          AND convert_from(event.payload, 'UTF8')::jsonb ->> 'aggregateRef' = agent.ref
			          AND convert_from(event.payload, 'UTF8')::jsonb #>> '{data,safeSummary}' = 'i18n:AGENT_RUNTIME_ENVIRONMENT_BOUND'
			          AND (convert_from(event.payload, 'UTF8')::jsonb ->> 'aggregateVersion')::bigint = agent.version),
			       (SELECT count(*) FROM control_plane.audit_events audit
			        WHERE audit.resource_ref = environment.ref AND audit.project_id = agent.project_id
			          AND audit.action = 'runtime_environment.project_default_image_reconciled'),
			       (SELECT count(*) FROM control_plane.outbox_events event
			        WHERE convert_from(event.payload, 'UTF8')::jsonb ->> 'eventName' = 'RUNTIME_ENVIRONMENT_CHANGED'
			          AND convert_from(event.payload, 'UTF8')::jsonb ->> 'aggregateRef' = environment.ref
			          AND convert_from(event.payload, 'UTF8')::jsonb #>> '{data,safeSummary}' = 'i18n:RUNTIME_ENVIRONMENT_PUBLISHED'
			          AND (convert_from(event.payload, 'UTF8')::jsonb ->> 'aggregateVersion')::bigint = environment.version)
			FROM control_plane.agents agent
			JOIN control_plane.agent_runtime_environment_bindings binding ON binding.agent_id = agent.id
			JOIN control_plane.runtime_environment_versions bound_version ON bound_version.id = binding.environment_version_id
			JOIN control_plane.image_artifacts bound_image ON bound_image.id = bound_version.role_image_artifact_id
			JOIN control_plane.runtime_environment_sets environment ON environment.id = binding.environment_set_id
			JOIN control_plane.runtime_environment_versions head ON head.id = environment.current_version_id
			JOIN control_plane.image_artifacts head_image ON head_image.id = head.role_image_artifact_id
			WHERE agent.ref = $1`, agentRef).Scan(&environmentRef, &headRef, &boundDigest, &headDigest, &boundToHead, &bindingAudits, &bindingEvents, &auditCount, &eventCount)
		if err != nil || boundDigest != wantBound || headDigest != wantHead ||
			!boundToHead || bindingAudits != wantPublications || bindingEvents != wantPublications || auditCount != wantPublications || eventCount != wantPublications {
			t.Fatalf("release readback: bound=%q head=%q boundToHead=%v binding audits=%d binding events=%d audits=%d events=%d err=%v",
				boundDigest, headDigest, boundToHead, bindingAudits, bindingEvents, auditCount, eventCount, err)
		}
		return environmentRef, headRef
	}
	if err := repository.Bootstrap(ctx); err != nil {
		t.Fatal(err)
	}
	readback(agent.Ref, previous.DefaultImageDigest, previous.DefaultImageDigest, 0)
	if got := execute(command.ClaimExecution, worker, "refuse-old", command.LeaseInput{WorkloadInstance: "stale-role-readiness-runtime", Limit: 1}).RuntimeItems; len(got) != 0 {
		t.Fatal("untrusted image received a lease")
	}
	failed, err := service.GetRun(ctx, owner, queued.Ref)
	if err != nil || failed.State != "FAILED" || failed.SafeErrorCode != runtimeDefaultImageStale || containsString(failed.NextActions, "RETRY") {
		t.Fatalf("queued run did not close on a trust mismatch: state=%s code=%s actions=%v error=%v", failed.State, failed.SafeErrorCode, failed.NextActions, err)
	}
	stale, err := service.GetRun(ctx, owner, run.Ref)
	if err != nil || stale.SessionReadiness == nil || stale.SessionReadiness.SessionRef != run.SessionRef ||
		stale.SessionReadiness.StorageState != "LIVE" || stale.SessionReadiness.Reason != "DEFAULT_ROLE_IMAGE_STALE" ||
		containsString(stale.NextActions, "ADD_TURN") {
		t.Fatalf("exact stale bound image was not reported as blocking: %v, %#v", err, stale.SessionReadiness)
	}
	root, graph, err := service.GetRunGraphSnapshot(ctx, owner, run.Ref)
	if err != nil || len(graph.Runs) != 1 || !reflect.DeepEqual(root.SessionReadiness, stale.SessionReadiness) ||
		!reflect.DeepEqual(graph.Runs[0].SessionReadiness, stale.SessionReadiness) {
		t.Fatalf("owner snapshot did not preserve the exact readiness: %v", err)
	}
	result, err := service.Execute(ctx, command.Command{Kind: command.AddSessionTurn, Principal: owner, Mutation: value.Mutation{IdempotencyKey: "stale-role-cannot-continue"}, Payload: command.SessionTurnInput{SessionRef: run.SessionRef, RunRef: run.Ref, Task: "Continue the same work"}})
	if !errors.Is(err, errs.ErrConflict) || result.Run != nil {
		t.Fatalf("the read diagnostic changed the authoritative continuation conflict: %v", err)
	}
	if _, err := pool.Exec(ctx, "UPDATE control_plane.session_storage SET state = 'ERROR', version = version + 1 WHERE session_id = (SELECT id FROM control_plane.sessions WHERE ref = $1)", run.SessionRef); err != nil {
		t.Fatal(err)
	}
	blocked, err := service.GetRun(ctx, owner, run.Ref)
	if err != nil || blocked.SessionReadiness == nil || blocked.SessionReadiness.Reason != "STORAGE_NOT_LIVE" {
		t.Fatalf("image diagnosis replaced an earlier session storage blocker: %v", err)
	}
	if _, err := pool.Exec(ctx, "UPDATE control_plane.session_storage SET state = 'LIVE', version = version + 1 WHERE session_id = (SELECT id FROM control_plane.sessions WHERE ref = $1)", run.SessionRef); err != nil {
		t.Fatal(err)
	}
	next = repository.roleImages
	next.TrustedRoleBaseDigest = next.DefaultImageDigest
	if err := repository.ConfigureRoleImages(next); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := repository.Bootstrap(ctx); err != nil {
			t.Fatal(err)
		}
	}
	readback(agent.Ref, next.DefaultImageDigest, next.DefaultImageDigest, 1)
	readback(customAgent.Ref, next.DefaultImageDigest, next.DefaultImageDigest, 1)
	preserved, err := service.GetAgentRuntimeConfiguration(ctx, owner, historical.Ref)
	if err != nil || len(preserved.Environment.CurrentVersion.Values) != 1 || preserved.Environment.CurrentVersion.Values[0].Value != "previous" ||
		preserved.Environment.CurrentVersion.Image.Digest != next.DefaultImageDigest || preserved.Environment.CurrentVersion.Policy.ResourcesDigest != custom.CurrentVersion.Policy.ResourcesDigest {
		t.Fatalf("historical settings changed after trusted refresh: %v", err)
	}
	head, err := service.GetRuntimeEnvironment(ctx, owner, custom.Ref)
	if err != nil || len(head.CurrentVersion.Values) != 1 || head.CurrentVersion.Values[0].Value != "current" ||
		head.CurrentVersion.Image.Digest != next.DefaultImageDigest || head.CurrentVersion.Ref == preserved.EnvironmentBinding.VersionRef {
		t.Fatalf("historical binding overwrote the current settings: %v", err)
	}
	recovered, err := service.GetRun(ctx, owner, queued.Ref)
	if err != nil || recovered.State != "FAILED" || !containsString(recovered.NextActions, "RETRY") {
		t.Fatalf("failed run retry did not recover after the image update: %v", err)
	}
	ready, err := service.GetRun(ctx, owner, run.Ref)
	if err != nil || ready.SessionReadiness == nil || ready.SessionReadiness.Reason != "NO_SESSION_BLOCKER" || !containsString(ready.NextActions, "ADD_TURN") {
		t.Fatalf("automatic update did not enable the original session: %v, %#v", err, ready.SessionReadiness)
	}
	continued := execute(command.AddSessionTurn, owner, "continue", command.SessionTurnInput{SessionRef: run.SessionRef, RunRef: run.Ref, Task: "Continue the same work"}).Run
	if continued == nil || continued.SessionRef != run.SessionRef || continued.Ref == run.Ref {
		t.Fatal("continuation must add a run to the same native session")
	}
	resumed := execute(command.ClaimExecution, worker, "claim-continued", command.LeaseInput{WorkloadInstance: "updated-role-readiness-runtime", Limit: 1}).RuntimeItems
	if len(resumed) != 1 || stringMap(resumed[0], "sessionRef") != run.SessionRef ||
		stringMap(resumed[0], "runtimeRevisionRef") == stringMap(lease, "runtimeRevisionRef") {
		t.Fatal("continuation must claim a new runtime revision for the original session")
	}
	rawCheckpoint, err := json.Marshal(resumed[0]["nativeSession"])
	if err != nil {
		t.Fatal(err)
	}
	restored, err := runtimecontract.DecodeNativeSessionCheckpoint(rawCheckpoint)
	if err != nil || restored != *checkpoint {
		t.Fatal("continuation did not retain the exact original native checkpoint", err)
	}
}
