package platform

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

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
		pinned, err := r.readRunWithIncidents(ctx, tx, current, run.Ref)
		if err != nil {
			t.Fatal(err)
		}
		if err := attachRunSessionReadiness(ctx, tx, current, &pinned); err != nil || pinned.SessionReadiness.StorageState != "ERROR" {
			t.Fatal("initial MVCC state missing", err)
		}
		if _, err := pool.Exec(ctx, "UPDATE control_plane.session_storage SET state='LIVE',version=version+1 WHERE session_id=(SELECT id FROM control_plane.sessions WHERE ref=$1)", run.SessionRef); err != nil {
			t.Fatal(err)
		}
		graph := entity.RunGraph{RunRef: run.Ref}
		if err := r.attachGraphRuns(ctx, tx, current, &graph); err != nil || len(graph.Runs) != 1 || graph.Runs[0].SessionReadiness.StorageState != "ERROR" {
			t.Fatal("storage drift escaped repeatable snapshot", err)
		}
		for _, locator := range []string{"private/foreign", "run_missing_fixture"} {
			invalid := entity.RunGraph{RunRef: run.Ref, Nodes: []entity.RunNode{{RunRef: run.Ref, ChildRunRefs: []string{locator}}}}
			if err := r.attachGraphRuns(ctx, tx, current, &invalid); err == nil || len(invalid.Runs) != 0 {
				t.Fatal("malformed or missing child published partial owner snapshot")
			}
		}
		invalid := entity.RunGraph{RunRef: run.Ref, Nodes: []entity.RunNode{{RunRef: run.Ref}}}
		for i := 0; i < maximumGraphRunSnapshots; i++ {
			invalid.Nodes[0].ChildRunRefs = append(invalid.Nodes[0].ChildRunRefs, fmt.Sprintf("run_bound_%03d", i))
		}
		if err := r.attachGraphRuns(ctx, tx, current, &invalid); !errors.Is(err, errs.ErrUnavailable) || len(invalid.Runs) != 0 {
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

// TestRunSessionReadinessStaleDefaultBoundVersionComponent advances a synthetic environment
// head while preserving a completed session's agent binding, then reads the same blocker through
// both detail projections and confirms a real continuation remains ineligible.
// TestRunSessionReadinessStaleDefaultBoundVersionComponent обновляет опубликованную версию
// тестового окружения, сохраняя привязку сотрудника завершённой сессии, затем проверяет причину
// в обеих проекциях и неизменный запрет команды продолжения.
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
	execute(command.CompleteExecution, worker, "complete", command.CompleteExecutionInput{LeaseRef: stringMap(lease, "leaseRef"), Fence: stringMap(lease, "fence"), Generation: runtimeRevisionMapInt64(lease, "generation"), Success: true, Usage: turnUsageFixture(), NativeSession: nativeCheckpointFixture("00000000-0000-4000-8000-000000000033", 1, strings.Repeat("a", 64), 128)})
	before, err := service.GetRun(ctx, owner, run.Ref)
	if err != nil || before.SessionReadiness == nil || before.SessionReadiness.Reason != "NO_SESSION_BLOCKER" || !containsString(before.NextActions, "ADD_TURN") {
		t.Fatalf("synthetic old default must initially be eligible: %v", err)
	}
	previous := repository.roleImages
	next := previous
	next.DefaultImageReference = "registry.invalid/kodex/agent-runner@sha256:" + strings.Repeat("f", 64)
	if err := repository.ConfigureRoleImages(next); err != nil {
		t.Fatal(err)
	}
	next = repository.roleImages
	// Создание сотрудника материализует артефакт нового default в том же проекте.
	createLifecycleAgent(t, ctx, service, owner, project.Ref, "stale-role-current-artifact", "Current role artifact")
	// Тестовый переход head эквивалентен публикации новой версии без выбора старого сотрудника
	// в плане переноса. Снимок выполнения и binding оставляем прежними.
	tag, err := pool.Exec(ctx, `
		WITH revised AS (
			INSERT INTO control_plane.runtime_environment_versions
				(ref, organization_id, environment_set_id, version_number, parent_version_id,
				 non_secret_values, secret_descriptors, role_image_artifact_id, selected_tools, core_digest,
				 managed_workspace, resource_policy, volume_policy, network_policy, kubernetes_access_profile,
				 resources_digest, volumes_digest, network_digest, rbac_digest, digest, created_by)
			SELECT 'renvv_stale_role_current', v.organization_id, v.environment_set_id, v.version_number + 1, v.id,
				v.non_secret_values, v.secret_descriptors, artifact.id, v.selected_tools, v.core_digest,
				v.managed_workspace, v.resource_policy, v.volume_policy, v.network_policy, v.kubernetes_access_profile,
				v.resources_digest, v.volumes_digest, v.network_digest, v.rbac_digest, repeat('f', 64), v.created_by
			FROM control_plane.agents agent
			JOIN control_plane.agent_runtime_environment_bindings binding ON binding.agent_id = agent.id
			JOIN control_plane.runtime_environment_versions v ON v.id = binding.environment_version_id
			JOIN control_plane.image_artifacts artifact ON artifact.organization_id = agent.organization_id
				AND artifact.project_id = agent.project_id AND artifact.manifest_digest = $2
				AND artifact.signature_identity = 'platform-owned-bootstrap'
			WHERE agent.ref = $1
			RETURNING id, environment_set_id
		)
		UPDATE control_plane.runtime_environment_sets environment
		SET current_version_id = revised.id, version = environment.version + 1
		FROM revised WHERE environment.id = revised.environment_set_id`, agent.Ref, next.DefaultImageDigest)
	if err != nil || tag.RowsAffected() != 1 {
		t.Fatalf("prepare a current exact project head alongside the old binding: %v", err)
	}
	var boundDigest, headDigest string
	if err := pool.QueryRow(ctx, `
		SELECT bound_image.manifest_digest, head_image.manifest_digest
		FROM control_plane.agents agent
		JOIN control_plane.agent_runtime_environment_bindings binding ON binding.agent_id = agent.id
		JOIN control_plane.runtime_environment_versions bound_version ON bound_version.id = binding.environment_version_id
		JOIN control_plane.image_artifacts bound_image ON bound_image.id = bound_version.role_image_artifact_id
		JOIN control_plane.runtime_environment_sets environment ON environment.id = binding.environment_set_id
		JOIN control_plane.runtime_environment_versions head ON head.id = environment.current_version_id
		JOIN control_plane.image_artifacts head_image ON head_image.id = head.role_image_artifact_id
		WHERE agent.ref = $1`, agent.Ref).Scan(&boundDigest, &headDigest); err != nil || boundDigest != previous.DefaultImageDigest || headDigest != next.DefaultImageDigest || boundDigest == headDigest {
		t.Fatalf("fixture did not preserve the old binding independently of the current head: %v", err)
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
}
