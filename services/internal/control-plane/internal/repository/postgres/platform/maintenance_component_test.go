package platform

import (
	"context"
	_ "embed"
	"errors"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	platformrepo "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	platformservice "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/jackc/pgx/v5/pgxpool"
)

// maintenanceLockWait reports whether the disposable database has a session waiting on the supplied query.
// maintenanceLockWait показывает, ждёт ли сессия одноразовой базы блокировку указанного запроса.
//
//go:embed testdata/sql/maintenance_lock_wait.sql
var maintenanceLockWait string

// maintenanceExpireLease moves a synthetic lease past its deadline without changing its state or fence.
// maintenanceExpireLease переносит срок тестовой аренды в прошлое, сохраняя состояние и fence.
//
//go:embed testdata/sql/maintenance_expire_lease.sql
var maintenanceExpireLease string

// maintenanceLeaseState reads the exact synthetic lease after the owner has processed expiration.
// maintenanceLeaseState читает точную тестовую аренду после обработки истечения владельцем.
//
//go:embed testdata/sql/maintenance_lease_state.sql
var maintenanceLeaseState string

// maintenanceMakeScheduleDue assigns a due time only to the fixture schedule.
// maintenanceMakeScheduleDue назначает прошедшее время только тестовому расписанию.
//
//go:embed testdata/sql/maintenance_make_schedule_due.sql
var maintenanceMakeScheduleDue string

// TestInstallationMaintenanceComponent covers exclusion with admission, existing receipts, continued execution and the original queue after reopening.
// TestInstallationMaintenanceComponent проверяет сериализацию с допуском, прежние квитанции, завершение исполнения и сохранение очереди после открытия.
func TestInstallationMaintenanceComponent(t *testing.T) {
	ctx := t.Context()
	pool := newIsolatedAssistantComponentPool(t, ctx)
	defer pool.Close()
	repository, service, owner, worker, _ := newReadyAssistantComponentService(t, ctx, pool)
	gateOwner := owner
	gateOwner.Permission = "platform.command.maintenance.set"
	project, err := service.Execute(ctx, command.Command{
		Kind: command.CreateProject, Principal: owner, Mutation: value.Mutation{IdempotencyKey: "maintenance-project"},
		Payload: command.ProjectInput{Name: "Maintenance fixture", Purpose: "Check admission and queue lifecycle", Language: "en"},
	})
	if err != nil || project.Project == nil {
		t.Fatalf("create fixture project: %v", err)
	}
	agent := createLifecycleAgent(t, ctx, service, owner, project.Project.Ref, "maintenance-agent", "Maintenance fixture agent")
	launch := command.Command{
		Kind: command.LaunchRun, Principal: owner, Mutation: value.Mutation{IdempotencyKey: "maintenance-initial-run"},
		Payload: command.LaunchRunInput{
			ProjectRef: project.Project.Ref, Title: "Maintenance fixture run", Task: "Return the synthetic result.",
			Target: entity.RunTarget{Type: "AGENT", Ref: agent.Ref},
		},
	}
	first, err := service.Execute(ctx, launch)
	if err != nil || first.Run == nil {
		t.Fatalf("create first run: %v", err)
	}
	claim := command.Command{
		Kind: command.ClaimExecution, Principal: worker, Mutation: value.Mutation{IdempotencyKey: "maintenance-first-claim"},
		Payload: command.LeaseInput{WorkloadInstance: "maintenance-runtime-fixture", Limit: 1},
	}
	started, err := service.Execute(ctx, claim)
	if err != nil || len(started.RuntimeItems) != 1 {
		t.Fatalf("claim first run: count=%d err=%v", len(started.RuntimeItems), err)
	}
	launch.Mutation.IdempotencyKey = "maintenance-queued-run"
	waiting, err := service.Execute(ctx, launch)
	if err != nil || waiting.Run == nil || waiting.Run.Ref == first.Run.Ref {
		t.Fatalf("create second run: %v", err)
	}

	initialVersion, closedVersion := int64(1), int64(2)
	change := command.Command{
		Kind: command.SetMaintenanceMode, Principal: gateOwner, Mutation: value.Mutation{IdempotencyKey: "maintenance-close", ExpectedVersion: &initialVersion},
		Payload: command.MaintenanceModeInput{Enabled: true},
	}
	projectScoped := change
	projectScoped.Principal.ProjectRef = gateTestProjectID(t, ctx, repository, owner, project.Project.Ref)
	if _, err := service.Execute(ctx, projectScoped); !errors.Is(err, errs.ErrForbidden) {
		t.Fatalf("project-scoped request changed installation admission: %v", err)
	}
	testMaintenanceAdmissionRace(t, ctx, pool, service, change)
	scheduler := resolvedTestPrincipal(t, ctx, repository, platformrepo.ProofPrincipalInput{
		ExternalActorID: "kodex-system-subject", ExternalTenantID: "kodex-installation",
		CallerWorkload: "automation-scheduler", Operation: "platform.runtime.schedules.claim",
	}, "automation-scheduler")
	schedule, err := service.Execute(ctx, command.Command{
		Kind: command.CreateSchedule, Principal: owner, Mutation: value.Mutation{IdempotencyKey: "maintenance-schedule"},
		Payload: command.ScheduleInput{
			ProjectRef: project.Project.Ref, Name: "Maintenance fixture schedule", Target: entity.RunTarget{Type: "AGENT", Ref: agent.Ref},
			Preset: "CUSTOM", CronExpression: "0 * * * *", Timezone: "UTC", Input: map[string]any{},
			AutomationText: "Return the synthetic result.", SessionPolicy: "NEW_EACH_RUN", NotificationPolicy: "CONTROL_CENTER_ONLY",
		},
	})
	if err != nil || schedule.Schedule == nil {
		t.Fatalf("create fixture schedule: %v", err)
	}
	if affected, err := pool.Exec(ctx, maintenanceMakeScheduleDue, schedule.Schedule.Ref); err != nil || affected.RowsAffected() != 1 {
		t.Fatalf("make the fixture schedule due: %v", err)
	}
	if due, err := service.ClaimDueSchedules(ctx, scheduler, "maintenance-scheduler-fixture", 1); err != nil || len(due) != 0 {
		t.Fatalf("paused schedule yielded an occurrence: count=%d err=%v", len(due), err)
	}

	if result, err := service.Execute(ctx, change); err != nil || result.MaintenanceVersion != 2 {
		t.Fatalf("replay maintenance setting: version=%d err=%v", result.MaintenanceVersion, err)
	}
	conflict := change
	conflict.Payload = command.MaintenanceModeInput{Enabled: false}
	if _, err := service.Execute(ctx, conflict); !errors.Is(err, errs.ErrIdempotencyReuse) {
		t.Fatalf("changed replay must conflict: %v", err)
	}
	if result, err := service.Execute(ctx, launch); err != nil || result.Run == nil || result.Run.Ref != waiting.Run.Ref {
		t.Fatalf("accepted launch replay unavailable: %v", err)
	}
	launch.Mutation.IdempotencyKey = "maintenance-new-blocked"
	if _, err := service.Execute(ctx, launch); !errors.Is(err, errs.ErrInstallationMaintenance) {
		t.Fatalf("new run was admitted while closed: %v", err)
	}
	claim.Mutation.IdempotencyKey = "maintenance-paused-claim"
	if result, err := service.Execute(ctx, claim); err != nil || len(result.RuntimeItems) != 0 {
		t.Fatalf("paused queue yielded a fresh lease: count=%d err=%v", len(result.RuntimeItems), err)
	}
	// Новая инстанция репозитория не получает настройки из состояния старой.
	restarted := newConfiguredAssistantComponentRepository(t, pool, "gpt-5")
	restartedService, err := platformservice.New(restarted)
	if err != nil {
		t.Fatal(err)
	}
	administration, err := restartedService.GetAdministration(ctx, owner)
	state := administration.Maintenance
	if err != nil || state == nil || !state.Enabled || state.Version != 2 || state.ActiveRuns != 1 || state.QueuedRuns != 1 {
		t.Fatalf("read persisted maintenance and queue: %v %v", state, err)
	}
	lease := started.RuntimeItems[0]
	finished, err := service.Execute(ctx, command.Command{
		Kind: command.CompleteExecution, Principal: worker, Mutation: value.Mutation{IdempotencyKey: "maintenance-complete-existing"},
		Payload: command.CompleteExecutionInput{
			LeaseRef: stringMap(lease, "leaseRef"), Fence: stringMap(lease, "fence"), Generation: lease["generation"].(int64),
			Success: true, ResultSummary: "Finished while admission is closed", Usage: turnUsageFixture(), NativeSession: nativeCheckpointForClaimFixture(lease),
		},
	})
	if err != nil || finished.Run == nil || finished.Run.State != "SUCCEEDED" {
		t.Fatalf("accepted run could not complete during maintenance: %v", err)
	}
	reopen := command.Command{
		Kind: command.SetMaintenanceMode, Principal: gateOwner, Mutation: value.Mutation{IdempotencyKey: "maintenance-reopen", ExpectedVersion: &closedVersion},
		Payload: command.MaintenanceModeInput{Enabled: false},
	}
	result, err := service.Execute(ctx, reopen)
	if err != nil || result.MaintenanceVersion != 3 {
		t.Fatalf("reopen admission: version=%d err=%v", result.MaintenanceVersion, err)
	}
	due, err := service.ClaimDueSchedules(ctx, scheduler, "maintenance-scheduler-fixture", 1)
	if err != nil || len(due) != 1 || stringMap(due[0], "scheduleRef") != schedule.Schedule.Ref {
		t.Fatalf("resumed scheduler lost the due occurrence: count=%d err=%v", len(due), err)
	}
	claim.Mutation.IdempotencyKey = "maintenance-resumed-claim"
	claimed, err := service.Execute(ctx, claim)
	if err != nil || len(claimed.RuntimeItems) != 1 || stringMap(claimed.RuntimeItems[0], "runRef") != waiting.Run.Ref {
		t.Fatalf("resume did not claim the original queued run: count=%d err=%v", len(claimed.RuntimeItems), err)
	}
	change.Mutation = value.Mutation{IdempotencyKey: "maintenance-close-for-expiry", ExpectedVersion: &result.MaintenanceVersion}
	if _, err := service.Execute(ctx, change); err != nil {
		t.Fatal(err)
	}
	lease = claimed.RuntimeItems[0]
	leaseRef := stringMap(lease, "leaseRef")
	if affected, err := pool.Exec(ctx, maintenanceExpireLease, leaseRef); err != nil || affected.RowsAffected() != 1 {
		t.Fatalf("expire existing lease fixture: %v", err)
	}
	claim.Mutation.IdempotencyKey = "maintenance-process-expiry"
	recovered, err := service.Execute(ctx, claim)
	if err != nil {
		t.Fatal(err)
	}
	for _, execution := range recovered.RuntimeItems {
		if stringMap(execution, "runRef") != waiting.Run.Ref || execution["generation"].(int64) <= lease["generation"].(int64) {
			t.Fatal("maintenance returned an unrelated execution or reused an expired generation")
		}
	}
	var leaseState string
	if err := pool.QueryRow(ctx, maintenanceLeaseState, leaseRef).Scan(&leaseState); err != nil || leaseState != "EXPIRED" {
		t.Fatalf("maintenance did not process expiration: state=%s err=%v", leaseState, err)
	}
	late := command.Command{
		Kind: command.CompleteExecution, Principal: worker, Mutation: value.Mutation{IdempotencyKey: "maintenance-late-completion"},
		Payload: command.CompleteExecutionInput{
			LeaseRef: leaseRef, Fence: stringMap(lease, "fence"), Generation: lease["generation"].(int64),
			Success: true, ResultSummary: "Expired synthetic completion", Usage: turnUsageFixture(),
		},
	}
	if _, err := service.Execute(ctx, late); !errors.Is(err, errs.ErrForbidden) {
		t.Fatalf("expired lease completed while maintenance was active: %v", err)
	}
	// Закрытый OpenCode-исполнитель сохраняет только контрольную точку сессии.
	payload := late.Payload.(command.CompleteExecutionInput)
	payload.NativeSession = nativeCheckpointForClaimFixture(lease)
	late.Payload = payload
	late.Mutation.IdempotencyKey = "maintenance-late-checkpoint"
	result, err = service.Execute(ctx, late)
	if err != nil || result.Runtime["nativeCheckpointRecorded"] != true ||
		result.Run == nil || result.Run.State == "SUCCEEDED" {
		t.Fatalf("expired lease promoted stopped checkpoint to a new run outcome: %v", err)
	}
}

// testMaintenanceAdmissionRace proves the toggle waits for the holder of a shared admission lock.
// testMaintenanceAdmissionRace доказывает, что переключение ждёт транзакцию с общей блокировкой допуска.
func testMaintenanceAdmissionRace(t *testing.T, ctx context.Context, pool *pgxpool.Pool, service *platformservice.Service, change command.Command) {
	t.Helper()
	held, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = held.Rollback(ctx) }()
	if enabled, err := lockMaintenanceAdmission(ctx, held); err != nil || enabled {
		t.Fatalf("lock initially open admission: %v", err)
	}
	bounded, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	type outcome struct {
		version int64
		err     error
	}
	updated := make(chan outcome, 1)
	go func() {
		result, err := service.Execute(bounded, change)
		updated <- outcome{version: result.MaintenanceVersion, err: err}
	}()
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	poll := time.NewTicker(20 * time.Millisecond)
	defer poll.Stop()
	blocked := false
	for !blocked {
		select {
		case <-poll.C:
			if err := pool.QueryRow(bounded, maintenanceLockWait, queryMaintenanceChangeLock).Scan(&blocked); err != nil {
				t.Fatal(err)
			}
		case premature := <-updated:
			t.Fatalf("maintenance command bypassed the admission lock: %v", premature)
		case <-deadline.C:
			t.Fatal("maintenance command never waited for the admission lock")
		}
	}
	if err := held.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	finished := <-updated
	if finished.err != nil || finished.version != 2 {
		t.Fatalf("close maintenance gate after current transaction: %v", finished)
	}
}
