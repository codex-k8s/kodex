package platform

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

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
	owner, claimer value.Principal, project entity.Project, run entity.Run, healthySession string,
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
	configureComponentArtifactScanner(t, repository)
	const content = "Preserve the exact attached revision."
	file, err := service.UploadArtifact(ctx, owner, value.Mutation{IdempotencyKey: "snapshot-file"}, platformrepo.ArtifactUpload{
		ProjectRef: project.Ref, FileName: "snapshot-note.md", MediaType: "text/markdown", SizeBytes: int64(len(content)), Reader: strings.NewReader(content),
	})
	if err != nil {
		t.Fatal("upload disposable message attachment", err)
	}
	attachmentSet := finalizedAttachmentSetRef(t, ctx, service, owner, project.Ref, "SESSION_TURN", "snapshot-file-set", file.Ref)
	originalSet, _, err := service.GetAttachmentSet(ctx, owner, attachmentSet, query.Page{})
	if err != nil || len(originalSet.Items) != 1 || originalSet.Items[0].ArtifactRef != file.Ref || originalSet.ManifestDigest == "" {
		t.Fatal("missing finalized attachment pins", err)
	}
	queueMutation := value.Mutation{IdempotencyKey: "snapshot-durable-queue"}
	queueInput := platformrepo.WorkMessageInput{RunRef: run.Ref, SessionRefs: sessionRefs, Mode: "QUEUE", Text: "Keep this accepted message.", AttachmentSetRef: attachmentSet}
	queued := sendWithSessionContention(t, ctx, repository, run.Ref, func(attempt context.Context) (entity.WorkMessage, error) {
		return service.SendWorkMessage(attempt, owner, queueMutation, queueInput)
	})
	confirmed, err := service.SendWorkMessage(ctx, owner, queueMutation, queueInput)
	if err != nil || confirmed.Ref != queued.Ref || queued.AttachmentSetRef != attachmentSet || len(queued.Recipients) != 1 || queued.Recipients[0].State != "ACCEPTED" {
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
	replay, err := service.SendWorkMessage(ctx, owner, queueMutation, queueInput)
	if err != nil || replay.Ref != queued.Ref || replay.Version != queued.Version || replay.AttachmentSetRef != attachmentSet ||
		len(replay.Recipients) != 1 || replay.Recipients[0].State != "ACCEPTED" {
		t.Fatalf("workspace failure changed the accepted receipt: %+v, %v", replay.Recipients, err)
	}
	preservedSet, _, err := service.GetAttachmentSet(ctx, owner, replay.AttachmentSetRef, query.Page{})
	if err != nil || preservedSet.ManifestDigest != originalSet.ManifestDigest || !slices.Equal(preservedSet.Items, originalSet.Items) {
		t.Fatalf("workspace failure changed attachment pins: %v", err)
	}
	download, err := service.DownloadArtifactRevision(ctx, owner, file.Ref, file.CurrentRevisionRef, "DOWNLOAD")
	if err != nil || download.Reader == nil {
		t.Fatal("accepted attachment revision became unreadable", err)
	}
	body, readErr := io.ReadAll(io.LimitReader(download.Reader, int64(len(content))+1))
	closeErr := download.Reader.Close()
	if readErr != nil || closeErr != nil || string(body) != content {
		t.Fatalf("accepted attachment bytes changed: read=%v close=%v", readErr, closeErr)
	}
	verifyWorkspaceSnapshotMixedAdmission(t, ctx, service, pool, owner, project.Ref, run, healthySession)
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

// prepareWorkspaceSnapshotPeer runs a second employee under the same logical work. It retains
// that employee's valid native checkpoint, while the parent follows the separate archive failure path.
// prepareWorkspaceSnapshotPeer проводит второго сотрудника в той же работе. Его контрольная точка
// остаётся пригодной, пока родительский запуск проходит отдельный путь отказа архиватора.
func prepareWorkspaceSnapshotPeer(t *testing.T, ctx context.Context, repository *Repository, service *platformservice.Service,
	owner, worker, observer value.Principal, projectRef string, parent command.WorkspaceObservationInput,
	execute func(command.Kind, value.Principal, string, any) command.Result,
) string {
	t.Helper()
	agent := createLifecycleAgent(t, ctx, service, owner, projectRef, "snapshot-healthy-peer", "Завершившийся сотрудник")
	peer := execute(command.DelegateExecution, worker, "snapshot-delegate", command.DelegateInput{
		LeaseRef: parent.LeaseRef, Fence: parent.Fence, Generation: parent.Generation,
		TargetAgentRef: agent.Ref, Task: "Prepare an independent result.",
	}).Run
	if peer == nil || peer.SessionRef == "" {
		t.Fatal("delegation did not materialize an exact concurrent session")
	}
	peerExecute := func(kind command.Kind, actor value.Principal, key string, payload any) command.Result {
		if kind == command.CompleteWorkspaceVolumeTask {
			report := payload.(command.WorkspaceVolumeTaskInput)
			report.ObservedPVCUID = "00000000-0000-4000-8000-000000000020"
			if report.Ready != nil {
				report.JobUID, report.PodUID = "00000000-0000-4000-8000-000000000021", "00000000-0000-4000-8000-000000000022"
			}
			payload = report
		}
		return execute(kind, actor, "snapshot-peer-"+key, payload)
	}
	prepareWorkspaceComponentVolume(t, ctx, repository, service, worker, "snapshot-peer-controller", peer.Ref, peerExecute)
	item := claimComponentExecution(t, ctx, service, worker, peer.Ref, "snapshot-peer")
	if stringMap(item, "sessionRef") != peer.SessionRef {
		t.Fatal("unexpected delegated peer session")
	}
	binding, err := runtimeWorkspaceSnapshotBinding(item)
	if err != nil || binding == nil || binding.VolumeReady == nil {
		t.Fatal("peer workspace unavailable", err)
	}
	observation := command.WorkspaceObservationInput{
		LeaseRef: stringMap(item, "leaseRef"), Fence: stringMap(item, "fence"), Generation: runtimeRevisionMapInt64(item, "generation"),
		RuntimeRevisionDigest: stringMap(item, "revisionDigest"), ExecutionBindingDigest: strings.Repeat("c", 64),
		WorkspaceRef: binding.WorkspaceRef, WorkspaceGeneration: binding.Generation, Phase: runtimecontract.WorkspaceObserveBind,
		PodUID: "00000000-0000-4000-8000-000000000019", PVCUID: binding.VolumeReady.Preparation.PVCUID,
	}
	if bound := peerExecute(command.ObserveWorkspace, observer, "bind", observation); stringMap(bound.Runtime, "workspaceWriterAck") == "" {
		t.Fatal("peer workspace writer was not bound")
	}
	peerExecute(command.ReportExecutionProgress, worker, "progress", command.LeaseInput{
		LeaseRef: observation.LeaseRef, Fence: observation.Fence, Generation: observation.Generation, Progress: "Preparing an independent result",
	})
	checkpoint := nativeCheckpointForClaimFixture(item)
	checkpoint.WorkspaceRef, checkpoint.WorkspaceGeneration = binding.WorkspaceRef, binding.Generation
	completed := peerExecute(command.CompleteExecution, worker, "complete", command.CompleteExecutionInput{
		LeaseRef: observation.LeaseRef, Fence: observation.Fence, Generation: observation.Generation,
		Success: true, ResultSummary: "Independent fixture result", Usage: turnUsageFixture(), NativeSession: checkpoint,
	})
	if completed.Run == nil || completed.Run.State != "SUCCEEDED" {
		t.Fatal("peer did not complete successfully")
	}
	return peer.SessionRef
}

// verifyWorkspaceSnapshotMixedAdmission checks exact partial persistence and idempotent replay,
// including a single owner-generated continuation for the available employee.
// verifyWorkspaceSnapshotMixedAdmission проверяет сохранённый частичный результат и повтор,
// включая единственное серверное продолжение для доступного сотрудника.
func verifyWorkspaceSnapshotMixedAdmission(t *testing.T, ctx context.Context, service *platformservice.Service, pool *pgxpool.Pool,
	owner value.Principal, projectRef string, run entity.Run, healthySession string,
) {
	t.Helper()
	available, _, _, err := service.ListRuns(ctx, owner, query.Filter{ProjectRef: projectRef, ResumableSessionsOnly: true})
	if err != nil || !slices.ContainsFunc(available, func(candidate entity.Run) bool { return candidate.SessionRef == healthySession }) ||
		slices.ContainsFunc(available, func(candidate entity.Run) bool { return candidate.SessionRef == run.SessionRef }) {
		t.Fatalf("resumable projection lost the completed peer or showed the blocked session: %v", err)
	}

	input := platformrepo.WorkMessageInput{
		RunRef: run.Ref, SessionRefs: []string{run.SessionRef, healthySession}, Mode: "STEER", Text: "An independent continuation for the available employee.",
	}
	mutation := value.Mutation{IdempotencyKey: "snapshot-mixed-admission"}
	first, err := service.SendWorkMessage(ctx, owner, mutation, input)
	if err != nil || len(first.Recipients) != 2 {
		t.Fatalf("mixed admission did not preserve both recipient outcomes: %v", err)
	}
	assertRecipient := func(session, state, reason string) {
		t.Helper()
		index := slices.IndexFunc(first.Recipients, func(recipient entity.WorkMessageRecipient) bool { return recipient.SessionRef == session })
		if index < 0 || first.Recipients[index].State != state || first.Recipients[index].Reason != reason {
			t.Fatalf("mixed admission lost exact recipient state %s/%s: %+v", state, reason, first.Recipients)
		}
	}
	assertRecipient(run.SessionRef, "FAILED", errs.WorkspaceSnapshotFailedReason)
	assertRecipient(healthySession, "ACCEPTED", "")
	replayed, err := service.SendWorkMessage(ctx, owner, mutation, input)
	if err != nil || replayed.Ref != first.Ref || replayed.Version != first.Version || !slices.Equal(replayed.Recipients, first.Recipients) {
		t.Fatalf("mixed replay changed its durable receipt: %v", err)
	}
	history, err := service.ListWorkMessages(ctx, owner, query.Filter{ResourceRef: run.Ref, Limit: 20})
	historicalIndex := slices.IndexFunc(history, func(message entity.WorkMessage) bool { return message.Ref == first.Ref })
	if err != nil || historicalIndex < 0 || !slices.Equal(history[historicalIndex].Recipients, first.Recipients) {
		t.Fatalf("mixed outcomes were absent from the durable history: %v", err)
	}
	var deliveries, scheduled, pumps int
	if err := pool.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE delivery.recovery_run_ref <> ''),
		(SELECT count(*) FROM control_plane.runs run JOIN control_plane.sessions session ON session.id=run.session_id
		 WHERE session.ref IN ($2,$3) AND run.work_message_pump)
		FROM control_plane.work_message_deliveries delivery
		JOIN control_plane.work_messages message ON message.id=delivery.message_id
		WHERE message.ref=$1`, first.Ref, run.SessionRef, healthySession).Scan(&deliveries, &scheduled, &pumps); err != nil ||
		deliveries != 2 || scheduled != 1 || pumps != 1 {
		t.Fatalf("mixed replay duplicated delivery or continuation: deliveries=%d, scheduled=%d, pumps=%d, %v", deliveries, scheduled, pumps, err)
	}
}

// sendWithSessionContention releases a separate session lock only after PostgreSQL rejects NOWAIT.
// sendWithSessionContention снимает отдельную блокировку сессии лишь после отказа PostgreSQL в NOWAIT.
func sendWithSessionContention(t *testing.T, parent context.Context, repository *Repository, runRef string, send func(context.Context) (entity.WorkMessage, error)) entity.WorkMessage {
	t.Helper()
	ctx, cancel := context.WithTimeout(parent, 10*time.Second)
	defer cancel()
	original := repository.pool
	trace := &workspaceClaimContentionTrace{observed: make(chan struct{}, 1)}
	config := original.Config()
	config.ConnConfig.Tracer = trace
	traced, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	defer traced.Close()
	repository.pool = traced
	defer func() { repository.pool = original }()
	locker, err := original.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer rollbackWorkMessageTx(parent, locker)
	var ref string
	if err := locker.QueryRow(ctx, queryWorkspaceClaimContentionLock, runRef).Scan(&ref); err != nil || ref == "" {
		t.Fatal("lock message session", err)
	}
	done := make(chan error, 1)
	go func() {
		select {
		case <-trace.observed:
			done <- locker.Rollback(ctx)
		case <-ctx.Done():
			done <- ctx.Err()
		}
	}()
	message, sendErr := send(ctx)
	if sendErr != nil {
		cancel()
	}
	if releaseErr := <-done; releaseErr != nil || sendErr != nil || message.Ref == "" {
		t.Fatalf("single submission after session contention: send %v release %v", sendErr, releaseErr)
	}
	return message
}
