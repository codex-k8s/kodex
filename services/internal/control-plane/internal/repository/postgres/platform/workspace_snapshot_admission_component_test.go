package platform

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	platformrepo "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	platformservice "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/query"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/jackc/pgx/v5/pgxpool"
)

// TestWorkspaceSnapshotAdmissionComponent exhausts the real archive queue for a stopped writer
// and verifies authoritative continuation, protected history and accepted delivery custody.
// TestWorkspaceSnapshotAdmissionComponent исчерпывает попытки архивации остановленного писателя
// и проверяет допуск продолжения, историю и сохранность принятой доставки.
func TestWorkspaceSnapshotAdmissionComponent(t *testing.T) {
	runWorkspaceWriterOwnerComponent(t, false, "snapshot-exhausted")
}

// exerciseWorkspaceSnapshotAdmission verifies the precise effect of exhausting the current task.
// Only retry timestamps are adjusted directly, to avoid waiting through the production backoff.
// exerciseWorkspaceSnapshotAdmission проверяет результат отказа текущей задачи. Напрямую меняются
// только сроки повторов, чтобы не ждать производственные интервалы.
func exerciseWorkspaceSnapshotAdmission(t *testing.T, ctx context.Context, repository *Repository, service *platformservice.Service, pool *pgxpool.Pool,
	owner, claimer value.Principal, project entity.Project, run entity.Run,
) {
	t.Helper()
	sessionRefs := []string{run.SessionRef}
	send := func(key, mode, body string) (entity.WorkMessage, error) {
		return service.SendWorkMessage(ctx, owner, value.Mutation{IdempotencyKey: key}, platformrepo.WorkMessageInput{
			RunRef: run.Ref, SessionRefs: sessionRefs, Mode: mode, Text: body,
		})
	}
	preflight := func(want string) {
		t.Helper()
		result, err := service.PreflightWorkMessageAttachments(ctx, owner, value.Mutation{IdempotencyKey: "snapshot-preflight"}, platformrepo.WorkMessageInput{
			RunRef: run.Ref, SessionRefs: sessionRefs, Mode: "STEER",
		})
		if err != nil || len(result.Recipients) != 1 || result.Recipients[0].Reason != want {
			t.Fatalf("preflight expected exact reason %q: %+v, %v", want, result.Recipients, err)
		}
	}
	preflight("")
	stopped, err := send("snapshot-stop-before", "STOP", "")
	if err != nil || len(stopped.Recipients) != 1 || stopped.Recipients[0].State != "STOPPED" {
		t.Fatalf("stop while archive is ready: %+v, %v", stopped.Recipients, err)
	}
	queued, err := send("snapshot-durable-queue", "QUEUE", "Keep this accepted message.")
	if err != nil || len(queued.Recipients) != 1 || queued.Recipients[0].State != "ACCEPTED" {
		t.Fatalf("queue before final snapshot failure: %+v, %v", queued.Recipients, err)
	}
	lock, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// The conflicting lock is on only the selected session in this disposable database.
	// Конкурирующая блокировка относится только к выбранной сессии из одноразовой базы.
	if _, err := lock.Exec(ctx, "SELECT id FROM control_plane.sessions WHERE ref=$1 FOR UPDATE", run.SessionRef); err != nil {
		_ = lock.Rollback(ctx)
		t.Fatal(err)
	}
	contention, contentionErr := send("snapshot-lock-contention", "QUEUE", "Queue only after the owner lock clears.")
	if err := lock.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(contentionErr, errs.ErrUnavailable) || contention.Ref != "" {
		t.Fatalf("session contention produced a receipt or a terminal failure: ref=%q, %v", contention.Ref, contentionErr)
	}
	if retry, err := send("snapshot-lock-contention", "QUEUE", "Queue only after the owner lock clears."); err != nil || retry.Ref == "" {
		t.Fatalf("fresh admission after releasing the session lock: %v", err)
	}
	failer := sessionArchivePrincipal(t, ctx, repository, "platform.session-archive.tasks.fail")
	var taskRef string
	for attempt := 1; attempt <= sessionArchiveMaxAttempts; attempt++ {
		items, err := service.ClaimSessionArchiveTasks(ctx, claimer, "snapshot-admission-fixture", 1)
		if err != nil || len(items) != 1 {
			t.Fatalf("claim archive attempt %d: %v", attempt, err)
		}
		work, ok := items[0]["workspaceWork"].(runtimecontract.WorkspaceArchiveWork)
		if !ok || int(work.Attempt) != attempt || (taskRef != "" && taskRef != work.TaskRef) || work.Workspace.Target.Scope.SessionRef != run.SessionRef {
			t.Fatalf("archive attempt %d changed the pinned task/session", attempt)
		}
		taskRef = work.TaskRef
		preflight("")
		expected := "READY"
		if attempt == sessionArchiveMaxAttempts {
			expected = "DEAD_LETTER"
		}
		result, err := service.Execute(ctx, command.Command{Kind: command.FailSessionArchiveTask, Principal: failer,
			Mutation: value.Mutation{IdempotencyKey: fmt.Sprintf("snapshot-exhaustion-%d", attempt)},
			Payload: command.SessionArchiveTaskInput{TaskRef: taskRef, LeaseRef: stringMap(items[0], "leaseRef"),
				Fence: stringMap(items[0], "fence"), Generation: runtimeRevisionMapInt64(items[0], "generation"),
				SafeErrorCode: "SESSION_ARCHIVE_OBJECT_WRITE_FAILED"},
		})
		if err != nil || stringMap(result.Runtime, "state") != expected {
			t.Fatalf("archive attempt %d must be %s: %v", attempt, expected, err)
		}
		if expected == "READY" {
			if _, err := pool.Exec(ctx, "UPDATE control_plane.session_archive_tasks SET available_at=clock_timestamp()-interval '1 second' WHERE ref=$1 AND state='READY'", taskRef); err != nil {
				t.Fatal(err)
			}
		}
	}
	read, graphErr := service.GetRun(ctx, owner, run.Ref)
	graphRun, _, snapshotErr := service.GetRunGraphSnapshot(ctx, owner, run.Ref)
	for _, current := range []entity.Run{read, graphRun} {
		readiness := current.SessionReadiness
		if readiness == nil || readiness.StorageState != "LIVE" || readiness.Reason != errs.WorkspaceSnapshotFailedReason ||
			current.State != "CANCELLED" || slices.Contains(current.NextActions, "ADD_TURN") {
			t.Fatalf("exact workspace failure lost live native history or exposed continuation: %+v, %v, %v", readiness, graphErr, snapshotErr)
		}
	}
	if graphErr != nil || snapshotErr != nil {
		t.Fatalf("run read failed: %v, %v", graphErr, snapshotErr)
	}
	preflight(errs.WorkspaceSnapshotFailedReason)
	for _, mode := range []string{"STEER", "QUEUE", "INTERRUPT", "RESUME"} {
		body := "New input must not be accepted."
		if mode == "RESUME" {
			body = ""
		}
		message, err := send("snapshot-after-"+mode, mode, body)
		if !errors.Is(err, errs.ErrWorkspaceSnapshotFailed) || message.Ref != "" {
			t.Fatalf("%s created a receipt or lost exact failure: ref=%q, %v", mode, message.Ref, err)
		}
	}
	for _, request := range []command.Command{
		{Kind: command.LaunchRun, Mutation: value.Mutation{IdempotencyKey: "snapshot-direct-launch"},
			Payload: command.LaunchRunInput{ProjectRef: project.Ref, Target: run.Target, SessionRef: run.SessionRef, Task: "Use the existing session."}},
		{Kind: command.AddSessionTurn, Mutation: value.Mutation{IdempotencyKey: "snapshot-add-turn", ExpectedVersion: &read.Version},
			Payload: command.SessionTurnInput{RunRef: run.Ref, SessionRef: run.SessionRef, Task: "Continue the existing session."}},
	} {
		request.Principal = owner
		if _, err := service.Execute(ctx, request); !errors.Is(err, errs.ErrWorkspaceSnapshotFailed) {
			t.Fatalf("%s lost exact workspace refusal: %v", request.Kind, err)
		}
	}
	replay, err := send("snapshot-durable-queue", "QUEUE", "Keep this accepted message.")
	if err != nil || replay.Ref != queued.Ref || replay.Version != queued.Version || len(replay.Recipients) != 1 || replay.Recipients[0].State != "ACCEPTED" {
		t.Fatalf("workspace failure changed the accepted receipt: %+v, %v", replay.Recipients, err)
	}
	if _, err := send("snapshot-stop-after", "STOP", ""); err != nil {
		t.Fatal("snapshot failure must permit STOP", err)
	}
	if _, err := service.CancelWorkMessage(ctx, owner, value.Mutation{IdempotencyKey: "snapshot-cancel-accepted", ExpectedVersion: &queued.Version}, run.Ref, queued.Ref); err != nil {
		t.Fatal("snapshot failure must permit cancellation", err)
	}
	if events, _, _, err := service.ListRunEvents(ctx, owner, query.Filter{ResourceRef: run.Ref}); err != nil || len(events) == 0 {
		t.Fatalf("existing run history unavailable: %v", err)
	}
}
