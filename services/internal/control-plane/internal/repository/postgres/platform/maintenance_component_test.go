package platform

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	platformrepo "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	platformservice "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// maintenanceQueueObservation holds the anonymous evidence that the installer can compare before and after rollout.
// maintenanceQueueObservation хранит обезличенное свидетельство, которое установщик сравнивает до и после выкладки.
type maintenanceQueueObservation struct {
	ReadOnly           string `json:"readOnly"`
	QueueSHA256        string `json:"queueSHA256"`
	MaintenanceEnabled bool   `json:"maintenanceEnabled"`
	MaintenanceVersion int64  `json:"maintenanceVersion"`
	ParkedRoots        int    `json:"parkedRoots"`
	UnfinishedRoots    int    `json:"unfinishedRoots"`
	ActiveLeases       int    `json:"activeLeases"`
}

// readMaintenanceQueue runs the genuine operator query in a new transaction and decodes public proof fields.
// readMaintenanceQueue запускает штатный запрос оператора в новой транзакции и разбирает безопасные поля свидетельства.
func readMaintenanceQueue(t *testing.T, operator *pgx.Conn) maintenanceQueueObservation {
	t.Helper()
	query, err := os.ReadFile("../../../../../../../tools/release/installation-parked-queue-readback.sql")
	if err != nil {
		t.Fatal("read parked queue operator query")
	}
	tx, err := operator.BeginTx(t.Context(), pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(t.Context()) }()
	var raw []byte
	if err := tx.QueryRow(t.Context(), string(query)).Scan(&raw); err != nil {
		t.Fatalf("read parked queue observation: %v", err)
	}
	var result maintenanceQueueObservation
	if err := json.Unmarshal(raw, &result); err != nil || result.ReadOnly != "on" || len(result.QueueSHA256) != 64 {
		t.Fatalf("invalid parked queue observation: %v", err)
	}
	return result
}

// maintenanceLockWait reports whether the disposable database has a session waiting on the supplied query.
// maintenanceLockWait показывает, ждёт ли сессия одноразовой базы блокировку указанного запроса.
//
//go:embed testdata/sql/maintenance_lock_wait.sql
var maintenanceLockWait string

// initialLeaseFixture sets the longest supported startup window on a disposable claimed lease.
// initialLeaseFixture задаёт самое длинное окно запуска на тестовой действующей аренде.
//
//go:embed testdata/sql/runtime_initial_lease_fixture.sql
var initialLeaseFixture string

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

// maintenanceEvents reads the versions and structure of the installation wake records from the test outbox.
// maintenanceEvents читает версии и структуру сигналов установки из тестового outbox.
//
//go:embed testdata/sql/maintenance_events.sql
var maintenanceEvents string

// TestInstallationMaintenanceComponent covers exclusion with admission, existing receipts, continued execution and the original queue after reopening.
// TestInstallationMaintenanceComponent проверяет сериализацию с допуском, прежние квитанции, завершение исполнения и сохранение очереди после открытия.
func TestInstallationMaintenanceComponent(t *testing.T) {
	ctx := t.Context()
	pool := newIsolatedAssistantComponentPool(t, ctx)
	defer pool.Close()
	operatorConfig, err := pgx.ParseConfig(os.Getenv("KODEX_CONTROL_PLANE_TEST_ADMIN_DSN"))
	if err != nil {
		t.Fatal("parse disposable fixture administrator")
	}
	operatorConfig.Database = pool.Config().ConnConfig.Database
	operator, err := pgx.ConnectConfig(ctx, operatorConfig)
	if err != nil {
		t.Fatal("connect disposable fixture administrator")
	}
	defer func() { _ = operator.Close(ctx) }()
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

	preview, err := service.GetAdministration(ctx, owner)
	if err != nil || preview.Maintenance == nil || preview.Maintenance.Enabled ||
		preview.Maintenance.Version != 1 || preview.Maintenance.ActiveRuns != 1 || preview.Maintenance.QueuedRuns != 1 {
		t.Fatalf("read workload before pausing admission: %v %v", preview.Maintenance, err)
	}

	initialVersion, closedVersion := int64(1), int64(2)
	change := command.Command{
		Kind: command.SetMaintenanceMode, Principal: gateOwner, Mutation: value.Mutation{IdempotencyKey: "maintenance-close", ExpectedVersion: &initialVersion},
		Payload: command.MaintenanceModeInput{Enabled: true},
	}
	projectScoped := change
	projectScoped.Principal.ProjectRef = gateTestProjectID(t, ctx, repository, owner, project.Project.Ref)
	testInstallationBackupReceipt(t, operator, service, owner, projectScoped.Principal.ProjectRef)
	testInstallationAvailabilityReceipt(t, operator, service, owner, projectScoped.Principal.ProjectRef)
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
	channel := &channelObservation{}
	restarted.ConfigureMaintenanceChannel(channel)
	if err := restarted.ReconcileMaintenanceChannel(ctx); err != nil || !channel.enabled || channel.version != 2 {
		t.Fatalf("project active mode: %v", err)
	}
	viewer := owner
	viewer.CallerWorkload = "control-api-gateway"
	viewer.Permission = "platform.query.administration.get"
	administration, err := restartedService.GetAdministration(ctx, viewer)
	state := administration.Maintenance
	if err != nil || state == nil || !state.Enabled || state.Version != 2 || state.ActiveRuns != 1 || state.QueuedRuns != 1 {
		t.Fatalf("read persisted maintenance and queue: %v %v", state, err)
	}
	if len(state.Services) != 1 || state.ChannelState != "PROBE_REQUIRED" || state.ChannelFingerprint == "" {
		t.Fatalf("missing channel proof: %v", state)
	}
	probeOwner := owner
	probeOwner.Permission = "platform.command.maintenance.backup"
	probeVersion := int64(1)
	probe := command.Command{Kind: command.RequestInstallationBackup, Principal: probeOwner, Mutation: value.Mutation{IdempotencyKey: "maintenance-window-recheck", ExpectedVersion: &probeVersion}}
	probe.Payload = command.InstallationBackupInput{Action: "CREATE", TargetSHA256: strings.Repeat("a", 64), MaintenanceFingerprint: strings.Repeat("b", 64)}
	if _, err := restartedService.Execute(ctx, probe); !errors.Is(err, errs.ErrForbidden) {
		t.Fatalf("stale window: %v", err)
	}
	probe.Payload = command.InstallationBackupInput{Action: "CREATE", TargetSHA256: strings.Repeat("a", 64), MaintenanceFingerprint: state.ChannelFingerprint}
	if _, err := restartedService.Execute(ctx, probe); !errors.Is(err, errs.ErrVersionMismatch) {
		t.Fatalf("stale plan after window verification: %v", err)
	}
	channel.failed = true
	if _, err := restartedService.Execute(ctx, probe); !errors.Is(err, errs.ErrUnavailable) {
		t.Fatalf("channel failure: %v", err)
	}
	unavailable, err := restartedService.GetAdministration(ctx, viewer)
	if err != nil || unavailable.Maintenance == nil || unavailable.Maintenance.ChannelState != "UNAVAILABLE" || unavailable.Maintenance.ChannelFingerprint != "" {
		t.Fatalf("projection failure affected admission: %v", err)
	}
	before := readMaintenanceQueue(t, operator)
	if !before.MaintenanceEnabled || before.MaintenanceVersion != closedVersion ||
		before.ParkedRoots != 1 || before.UnfinishedRoots != 1 || before.ActiveLeases != 1 {
		t.Fatalf("parked graph includes a started run: %+v", before)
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
	after := readMaintenanceQueue(t, operator)
	if !after.MaintenanceEnabled || after.MaintenanceVersion != closedVersion || after.ParkedRoots != 1 ||
		after.UnfinishedRoots != 0 || after.ActiveLeases != 0 || after.QueueSHA256 != before.QueueSHA256 {
		t.Fatalf("completing an active run changed the parked queue: before=%+v after=%+v", before, after)
	}
	reopen := command.Command{
		Kind: command.SetMaintenanceMode, Principal: gateOwner, Mutation: value.Mutation{IdempotencyKey: "maintenance-reopen", ExpectedVersion: &closedVersion},
		Payload: command.MaintenanceModeInput{Enabled: false},
	}
	result, err := service.Execute(ctx, reopen)
	if err != nil || result.MaintenanceVersion != 3 {
		t.Fatalf("reopen admission: version=%d err=%v", result.MaintenanceVersion, err)
	}
	if err := restarted.ReconcileMaintenanceChannel(ctx); err != nil || channel.enabled || channel.version != 3 {
		t.Fatalf("project reopened mode: %v", err)
	}
	idle, err := restartedService.GetAdministration(ctx, viewer)
	if err != nil || idle.Maintenance == nil || idle.Maintenance.ChannelState != "IDLE" || idle.Maintenance.ChannelFingerprint != "" {
		t.Fatalf("stale channel after reopening: %v", err)
	}
	if _, err := restartedService.Execute(ctx, probe); !errors.Is(err, errs.ErrForbidden) {
		t.Fatalf("closed window: %v", err)
	}
	stale := reopen
	stale.Mutation.IdempotencyKey = "maintenance-stale-reopen"
	if _, err := service.Execute(ctx, stale); !errors.Is(err, errs.ErrVersionMismatch) {
		t.Fatalf("stale maintenance setting was accepted: %v", err)
	}
	unchanged := reopen
	unchanged.Mutation = value.Mutation{IdempotencyKey: "maintenance-unchanged", ExpectedVersion: &result.MaintenanceVersion}
	if receipt, err := service.Execute(ctx, unchanged); err != nil || receipt.MaintenanceVersion != 3 {
		t.Fatalf("unchanged maintenance setting: version=%d err=%v", receipt.MaintenanceVersion, err)
	}
	var versions []int64
	var scoped bool
	if err := pool.QueryRow(ctx, maintenanceEvents).Scan(&versions, &scoped); err != nil ||
		!slices.Equal(versions, []int64{2, 3}) || !scoped {
		t.Fatalf("maintenance wakes must match only the committed changes: versions=%v scoped=%t err=%v", versions, scoped, err)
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
	resumed := readMaintenanceQueue(t, operator)
	if resumed.MaintenanceEnabled || resumed.MaintenanceVersion != 3 || resumed.ParkedRoots != 0 ||
		resumed.UnfinishedRoots != 1 || resumed.ActiveLeases != 1 || resumed.QueueSHA256 == after.QueueSHA256 {
		t.Fatalf("first claim did not leave the parked graph: %+v", resumed)
	}
	change.Mutation = value.Mutation{IdempotencyKey: "maintenance-close-for-expiry", ExpectedVersion: &result.MaintenanceVersion}
	if _, err := service.Execute(ctx, change); err != nil {
		t.Fatal(err)
	}
	lease = claimed.RuntimeItems[0]
	leaseRef := stringMap(lease, "leaseRef")
	var activeID string
	var initial, renewed time.Time
	if err := pool.QueryRow(ctx, initialLeaseFixture, leaseRef).Scan(&activeID, &initial); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, queryRuntimeRenewexecutionUpdateRuntimeLeasesExpiresAtUpdatedAt, activeID).Scan(&renewed); err != nil || !renewed.Equal(initial) {
		t.Fatalf("early heartbeat changed the startup window: %v", err)
	}
	if affected, err := pool.Exec(ctx, maintenanceExpireLease, leaseRef); err != nil || affected.RowsAffected() != 1 {
		t.Fatalf("expire existing lease fixture: %v", err)
	}
	if err := pool.QueryRow(ctx, queryRuntimeRenewexecutionUpdateRuntimeLeasesExpiresAtUpdatedAt, activeID).Scan(&renewed); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("heartbeat accepted after expiry: %v", err)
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

// channelObservation records the mode actually read by the restarted worker.
// channelObservation сохраняет режим, прочитанный перезапущенным обработчиком.
type channelObservation struct {
	enabled, failed bool
	version         int64
}

// Reconcile records committed mode changes without contacting an external cluster.
// Reconcile фиксирует подтверждённое изменение режима без внешнего кластера.
func (o *channelObservation) Reconcile(_ context.Context, enabled bool, version int64) error {
	o.enabled = enabled
	o.version = version
	return nil
}

// Fingerprint simulates an observation bound to the latest committed version.
// Fingerprint имитирует проверку последней зафиксированной версии.
func (o *channelObservation) Fingerprint(_ context.Context, version int64) (string, error) {
	if version != o.version || o.failed {
		return "", errs.ErrUnavailable
	}
	return "1234567890abcdef1234567890abcdef1234567890abcdef1234567890abcdef", nil
}

// Services returns a single safe observation for the installation read test.
// Services возвращает одно безопасное наблюдение для проверки чтения состояния установки.
func (o *channelObservation) Services(context.Context) []platformrepo.MaintenanceServiceObservation {
	return []platformrepo.MaintenanceServiceObservation{{Service: "control-plane", Status: "UNAVAILABLE"}}
}

// maintenanceBackupOffer simulates an installer offer in the isolated database.
// maintenanceBackupOffer создаёт предложение установщика в изолированной базе.
//
//go:embed testdata/sql/installation_backup_offer.sql
var maintenanceBackupOffer string

// testInstallationBackupReceipt checks access, exact target, replay and the independence of mode and archive versions.
// testInstallationBackupReceipt проверяет доступ, точность цели, повторы и независимость версий режима и архива.
func testInstallationBackupReceipt(t *testing.T, operator *pgx.Conn, service *platformservice.Service, owner value.Principal, project string) {
	t.Helper()
	ctx := t.Context()
	if result, err := operator.Exec(ctx, maintenanceBackupOffer); err != nil || result.RowsAffected() != 1 {
		t.Fatalf("offer installation backup: %v", err)
	}
	state, err := service.GetAdministration(ctx, owner)
	if err != nil || state.Maintenance == nil || state.Maintenance.Backup == nil || state.Maintenance.Backup.Step != "READY" {
		t.Fatalf("missing backup offer: %v", err)
	}
	offer := state.Maintenance.Backup
	owner.Permission = "platform.command.maintenance.backup"
	request := command.Command{Kind: command.RequestInstallationBackup, Principal: owner, Mutation: value.Mutation{IdempotencyKey: "maintenance-backup-request", ExpectedVersion: &offer.Version}, Payload: command.InstallationBackupInput{Action: "CREATE_AND_TEST", TargetSHA256: offer.TargetSHA256}}
	bad := request
	bad.Payload = command.InstallationBackupInput{Action: "TEST_LATEST", TargetSHA256: offer.TargetSHA256}
	if _, err := service.Execute(ctx, bad); !errors.Is(err, errs.ErrVersionMismatch) {
		t.Fatalf("rehearsal without archive: %v", err)
	}
	bad.Payload = command.InstallationBackupInput{Action: "CREATE", TargetSHA256: strings.Repeat("b", 64)}
	if _, err := service.Execute(ctx, bad); !errors.Is(err, errs.ErrVersionMismatch) {
		t.Fatalf("wrong backup target: %v", err)
	}
	bad.Payload = command.InstallationBackupInput{Action: "RESTORE", TargetSHA256: offer.TargetSHA256}
	if _, err := service.Execute(ctx, bad); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("unsupported backup action: %v", err)
	}
	for range 2 {
		receipt, err := service.Execute(ctx, request)
		if err != nil || receipt.BackupVersion != offer.Version+1 {
			t.Fatalf("request or replay backup: %d %v", receipt.BackupVersion, err)
		}
		bad = request
		bad.Principal.Permission = "platform.command.maintenance.set"
		if _, err := service.Execute(ctx, bad); !errors.Is(err, errs.ErrForbidden) {
			t.Fatalf("unrelated permission replayed receipt: %v", err)
		}
		bad = request
		bad.Principal.ProjectRef = project
		if _, err := service.Execute(ctx, bad); !errors.Is(err, errs.ErrForbidden) {
			t.Fatalf("project authority replayed receipt: %v", err)
		}
	}
	bad = request
	bad.Mutation.IdempotencyKey = "maintenance-backup-duplicate"
	if _, err := service.Execute(ctx, bad); !errors.Is(err, errs.ErrVersionMismatch) {
		t.Fatalf("stale backup request: %v", err)
	}
	state, err = service.GetAdministration(ctx, owner)
	if err != nil || state.Maintenance == nil || state.Maintenance.Version != 1 || state.Maintenance.Backup == nil || state.Maintenance.Backup.Step != "REQUESTED" || state.Maintenance.Backup.Version != offer.Version+1 {
		t.Fatalf("backup receipt or maintenance mode changed: %v", err)
	}
	var version int64
	if err := operator.QueryRow(ctx, maintenanceBackupRehearsal).Scan(&version); err != nil {
		t.Fatalf("complete backup: %v", err)
	}
	request.Mutation = value.Mutation{IdempotencyKey: "maintenance-rehearsal", ExpectedVersion: &version}
	request.Payload = command.InstallationBackupInput{Action: "TEST_LATEST", TargetSHA256: offer.TargetSHA256}
	for range 2 {
		receipt, err := service.Execute(ctx, request)
		if err != nil || receipt.BackupVersion != version+1 {
			t.Fatalf("request or replay rehearsal: %d %v", receipt.BackupVersion, err)
		}
	}
	state, err = service.GetAdministration(ctx, owner)
	if err != nil || state.Maintenance == nil || state.Maintenance.Backup == nil {
		t.Fatalf("missing rehearsal: %v", err)
	}
	trial := state.Maintenance.Backup
	if trial.Step != "REQUESTED" || trial.Action == nil || *trial.Action != "TEST_LATEST" || trial.RehearsalUntil == nil || trial.ArchiveBytes == nil || *trial.ArchiveBytes != 12345 || trial.ArchiveSHA256 == nil || *trial.ArchiveSHA256 != strings.Repeat("d", 64) {
		t.Fatal("archive evidence lost when starting rehearsal")
	}
	request.Mutation.IdempotencyKey = "stale-rehearsal"
	if _, err := service.Execute(ctx, request); !errors.Is(err, errs.ErrVersionMismatch) {
		t.Fatalf("stale rehearsal: %v", err)
	}
}

// maintenanceBackupRehearsal completes the original job and offers a trial on the disposable database.
// maintenanceBackupRehearsal завершает исходное задание и предлагает пробу в изолированной базе.
//
//go:embed testdata/sql/installation_backup_rehearsal.sql
var maintenanceBackupRehearsal string

// maintenanceAvailabilityOffer models the operator with two changes, including a zero starting interval.
// maintenanceAvailabilityOffer моделирует предложение оператора с двумя изменениями, включая нулевой интервал.
//
//go:embed testdata/sql/installation_availability_offer.sql
var maintenanceAvailabilityOffer string

// testInstallationAvailabilityReceipt checks owner scope, the reviewed digest and single execution across retries.
// testInstallationAvailabilityReceipt проверяет область владельца, отпечаток плана и однократное исполнение при повторах.
func testInstallationAvailabilityReceipt(t *testing.T, operator *pgx.Conn, service *platformservice.Service, owner value.Principal, project string) {
	t.Helper()
	ctx := t.Context()
	if result, err := operator.Exec(ctx, maintenanceAvailabilityOffer); err != nil || result.RowsAffected() != 1 {
		t.Fatalf("offer readiness plan: %v", err)
	}
	state, err := service.GetAdministration(ctx, owner)
	if err != nil || state.Maintenance == nil || state.Maintenance.Availability == nil {
		t.Fatalf("missing readiness plan: %v", err)
	}
	offer := state.Maintenance.Availability
	if offer.Step != "READY" || len(offer.Changes) != 2 || offer.Changes[0].Service != "control-api-gateway" || offer.Changes[0].BeforeSeconds != 0 || offer.Changes[1].Service != "egress-gateway" || offer.Changes[1].BeforeSeconds != 9 || offer.Changes[1].AfterSeconds != 10 {
		t.Fatal("readiness changes do not match offer")
	}
	owner.Permission = "platform.command.maintenance.availability"
	request := command.Command{Kind: command.RequestInstallationAvailability, Principal: owner, Mutation: value.Mutation{IdempotencyKey: "maintenance-availability-request", ExpectedVersion: &offer.Version}, Payload: command.InstallationAvailabilityInput{PlanSHA256: offer.PlanSHA256}}
	bad := request
	bad.Payload = command.InstallationAvailabilityInput{PlanSHA256: strings.Repeat("c", 64)}
	if _, err := service.Execute(ctx, bad); !errors.Is(err, errs.ErrVersionMismatch) {
		t.Fatalf("unreviewed readiness plan: %v", err)
	}
	for range 2 {
		bad = request
		bad.Principal.Permission = "platform.command.maintenance.backup"
		if _, err := service.Execute(ctx, bad); !errors.Is(err, errs.ErrForbidden) {
			t.Fatalf("backup authority allowed preparation: %v", err)
		}
		bad = request
		bad.Principal.ProjectRef = project
		if _, err := service.Execute(ctx, bad); !errors.Is(err, errs.ErrForbidden) {
			t.Fatalf("project authority allowed preparation: %v", err)
		}
		receipt, err := service.Execute(ctx, request)
		if err != nil || receipt.AvailabilityVersion != offer.Version+1 {
			t.Fatalf("readiness receipt: %v", err)
		}
	}
	bad = request
	bad.Mutation.IdempotencyKey = "maintenance-availability-duplicate"
	if _, err := service.Execute(ctx, bad); !errors.Is(err, errs.ErrVersionMismatch) {
		t.Fatalf("stale readiness request: %v", err)
	}
	state, err = service.GetAdministration(ctx, owner)
	if err != nil || state.Maintenance == nil || state.Maintenance.Version != 1 || state.Maintenance.Availability == nil || state.Maintenance.Availability.Step != "REQUESTED" || state.Maintenance.Availability.Version != offer.Version+1 {
		t.Fatalf("readiness state after replay: %v", err)
	}
}
