package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	sharedobservability "github.com/codex-k8s/kodex/libs/go/observability"
	"github.com/codex-k8s/kodex/services/jobs/backup-controller/internal/configspec"
	serviceobservability "github.com/codex-k8s/kodex/services/jobs/backup-controller/internal/observability"
	"github.com/codex-k8s/kodex/services/jobs/backup-controller/internal/postgresbackup"
	"github.com/codex-k8s/kodex/services/jobs/backup-controller/internal/runner"
	"github.com/codex-k8s/kodex/services/jobs/backup-controller/internal/s3backup"
)

// cycleFixture controls the effects of each due check while the real scheduler owns its ticker, logs and status.
// RU: cycleFixture управляет исходами проверок расписания, сохраняя реальные таймер, журнал и статус планировщика.
type cycleFixture struct {
	schedule     func() (runner.BackupSchedule, error)
	failingLock  func(context.Context) (runner.BackupResult, error)
	retentionErr error
	backups      int
	retentions   int
}

// Schedule delegates to the scenario, which verifies the preceding poll before starting the next one.
// RU: Schedule передаёт управление сценарию, который проверяет предыдущий обход перед началом нового.
func (fixture *cycleFixture) Schedule(context.Context, time.Duration) (runner.BackupSchedule, error) {
	return fixture.schedule()
}

// Backup runs the first lock failures through the real repository and allocates synthetic verified IDs after them.
// RU: Backup проводит первые сбои блокировки через настоящий репозиторий, затем выдаёт синтетические ID проверенных копий.
func (fixture *cycleFixture) Backup(ctx context.Context) (runner.BackupResult, error) {
	fixture.backups++
	if fixture.backups <= 2 {
		return fixture.failingLock(ctx)
	}
	return runner.BackupResult{
		BackupID:    fmt.Sprintf("verified-%d", fixture.backups),
		CompletedAt: time.Unix(int64(100+fixture.backups), 0).UTC(),
	}, nil
}

// Retain injects the configured failure after the first verified copy and succeeds on the next attempt.
// RU: Retain возвращает заданный сбой после первой проверенной копии и выполняется успешно в следующей попытке.
func (fixture *cycleFixture) Retain(context.Context, runner.Policy) error {
	fixture.retentions++
	if fixture.retentions == 1 {
		return fixture.retentionErr
	}
	return nil
}

// TestBackupCyclePublishesClosedFailureStage checks scheduler transitions through the technical HTTP status and JSON logs.
// RU: TestBackupCyclePublishesClosedFailureStage проверяет переходы планировщика через технический HTTP-статус и JSON-журнал.
func TestBackupCyclePublishesClosedFailureStage(t *testing.T) {
	t.Parallel()
	const privateMarker = "PRIVATE_BACKUP_BACKEND_FIXTURE"
	backendErr := errors.New(privateMarker)
	status := newStatusStore()
	status.initialize("verified-startup", time.Unix(100, 0).UTC())
	metrics, err := serviceobservability.New(sharedobservability.NewMetrics("backup_cycle_fixture", "test", nil))
	if err != nil {
		t.Fatal(err)
	}
	source := newCycleLockFailureRunner(t, metrics)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	steps := []struct {
		state, stage, reason, backup string
		due                          bool
		err                          error
	}{
		{"idle", "", "", "verified-startup", false, backendErr},
		{"degraded", "schedule_read", "", "verified-startup", true, nil},
		{"degraded", "lock_acquire", "lock_write", "verified-startup", true, nil},
		{"degraded", "lock_acquire", "lock_readback", "verified-startup", false, nil},
		{"degraded", "lock_acquire", "lock_readback", "verified-startup", true, nil},
		{"degraded", "retention", "", "verified-3", true, nil},
		{"idle", "", "", "verified-4", false, nil},
	}
	stepIndex := 0
	fixture := &cycleFixture{retentionErr: backendErr, failingLock: source.Backup}
	fixture.schedule = func() (runner.BackupSchedule, error) {
		if stepIndex == len(steps) {
			return runner.BackupSchedule{}, nil
		}
		step := steps[stepIndex]
		response := httptest.NewRecorder()
		status.ServeHTTP(response, httptest.NewRequest("GET", "/status", nil))
		var snapshot statusSnapshot
		if err := json.Unmarshal(response.Body.Bytes(), &snapshot); err != nil {
			t.Fatal(err)
		}
		if snapshot.State != step.state || snapshot.LastFailureStage != step.stage ||
			snapshot.LastFailureReason != step.reason || snapshot.LastVerifiedBackup != step.backup {
			t.Fatalf("poll %d returned unexpected backup status: %+v", stepIndex, snapshot)
		}
		if step.backup == "verified-startup" && !snapshot.LastSuccessAt.Equal(time.Unix(100, 0)) {
			t.Fatalf("poll %d changed the previous successful backup time", stepIndex)
		}
		if strings.Contains(response.Body.String(), privateMarker) {
			t.Fatal("status exposed a backend diagnostic")
		}
		if stepIndex == len(steps)-1 {
			cancel()
		}
		stepIndex++
		return runner.BackupSchedule{Due: step.due}, step.err
	}
	var log bytes.Buffer
	worker := runBackupLoop(fixture, metrics, status, slog.New(slog.NewJSONHandler(&log, nil)), Config{
		BackupInterval: 120 * time.Millisecond,
		BackupTimeout:  time.Second,
	})
	if err := worker(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("backup cycle did not complete: %v", err)
	}
	if stepIndex != len(steps) || fixture.backups != 4 || fixture.retentions != 2 {
		t.Fatalf("unexpected polls, backups and retention evaluations: %d, %d, %d", stepIndex, fixture.backups, fixture.retentions)
	}
	for _, expected := range []string{
		`"failure_stage":"schedule_read"`, `"failure_stage":"retention"`,
		`"failure_stage":"lock_acquire","failure_reason":"lock_write"`,
		`"failure_stage":"lock_acquire","failure_reason":"lock_readback"`, `"msg":"backup controller cycle restored"`,
	} {
		if strings.Count(log.String(), expected) != 1 {
			t.Fatalf("expected one cycle transition for %s", expected)
		}
	}
	if strings.Contains(log.String(), privateMarker) {
		t.Fatal("log exposed a backend diagnostic")
	}
}

// TestBackupCycleAdoptsOnlyVerifiedCatalogueEvidence separates schedule recovery, fresh readback and unresolved operation failures.
// RU: TestBackupCycleAdoptsOnlyVerifiedCatalogueEvidence различает восстановление чтения, свежую копию и незакрытые ошибки операций.
func TestBackupCycleAdoptsOnlyVerifiedCatalogueEvidence(t *testing.T) {
	t.Parallel()
	status := newStatusStore()
	oldest := runner.BackupResult{BackupID: "verified-startup", CompletedAt: time.Unix(100, 0).UTC()}
	peer := runner.BackupResult{BackupID: "verified-peer", CompletedAt: time.Unix(101, 0).UTC()}
	latest := runner.BackupResult{BackupID: "verified-latest", CompletedAt: time.Unix(104, 0).UTC()}
	status.initialize(oldest.BackupID, oldest.CompletedAt)
	registry := sharedobservability.NewMetrics("backup_catalog_fixture", "test", nil)
	metrics, err := serviceobservability.New(registry)
	if err != nil {
		t.Fatal(err)
	}
	metrics.SetLastSuccessfulBackup(oldest.CompletedAt)
	source := newCycleLockFailureRunner(t, metrics)
	fixture := &cycleFixture{retentionErr: errors.New("fixture retention refused"), failingLock: source.Backup}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	steps := []struct {
		state       string
		stage       string
		backupID    string
		observation runner.BackupResult
		due         bool
		readError   bool
	}{
		{state: "idle", backupID: oldest.BackupID, readError: true},
		{state: "degraded", stage: "schedule_read", backupID: oldest.BackupID, observation: oldest},
		{state: "idle", backupID: oldest.BackupID, observation: oldest, due: true},
		{state: "degraded", stage: "lock_acquire", backupID: oldest.BackupID, observation: peer},
		{state: "degraded", stage: "lock_acquire", backupID: peer.BackupID, observation: oldest},
		{state: "degraded", stage: "lock_acquire", backupID: peer.BackupID, observation: oldest, due: true},
		{state: "degraded", stage: "lock_acquire", backupID: peer.BackupID, observation: peer, due: true},
		{state: "degraded", stage: "retention", backupID: "verified-3", readError: true},
		{state: "degraded", stage: "schedule_read", backupID: "verified-3", observation: latest},
		{state: "degraded", stage: "retention", backupID: latest.BackupID, observation: latest},
	}
	stepIndex := 0
	var lastAttempt time.Time
	fixture.schedule = func() (runner.BackupSchedule, error) {
		step := steps[stepIndex]
		response := httptest.NewRecorder()
		status.ServeHTTP(response, httptest.NewRequest("GET", "/status", nil))
		var snapshot statusSnapshot
		if err := json.Unmarshal(response.Body.Bytes(), &snapshot); err != nil {
			t.Fatal(err)
		}
		if snapshot.State != step.state || snapshot.LastFailureStage != step.stage || snapshot.LastVerifiedBackup != step.backupID {
			t.Fatalf("poll %d returned unexpected backup status: %+v", stepIndex, snapshot)
		}
		if stepIndex > 0 && !steps[stepIndex-1].due && !snapshot.LastAttemptAt.Equal(lastAttempt) {
			t.Fatalf("poll %d changed the attempt timestamp while reading the catalogue", stepIndex)
		}
		lastAttempt = snapshot.LastAttemptAt
		stepIndex++
		if stepIndex == len(steps) {
			cancel()
		}
		if step.readError {
			return runner.BackupSchedule{}, errors.New("fixture catalogue unavailable")
		}
		return runner.BackupSchedule{Due: step.due, Latest: step.observation}, nil
	}
	worker := runBackupLoop(fixture, metrics, status, slog.New(slog.DiscardHandler), Config{
		BackupInterval: 120 * time.Millisecond,
		BackupTimeout:  time.Second,
	})
	if err := worker(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("backup cycle did not complete: %v", err)
	}
	if fixture.backups != 3 || fixture.retentions != 1 || stepIndex != len(steps) {
		t.Fatalf("observation triggered unexpected work: %d backups, %d retention calls, %d polls", fixture.backups, fixture.retentions, stepIndex)
	}
	metrics.SetLastSuccessfulBackup(peer.CompletedAt)
	response := httptest.NewRecorder()
	registry.PrometheusHandler().ServeHTTP(response, httptest.NewRequest("GET", "/metrics", nil))
	if !strings.Contains(response.Body.String(), "kodex_backup_controller_last_successful_backup_timestamp_seconds 104\n") {
		t.Fatal("an older concurrent observation regressed the verified backup metric")
	}
}

// newCycleLockFailureRunner exercises the real lock path with one denied write followed by a conflict with unavailable readback.
// RU: newCycleLockFailureRunner проверяет реальный путь блокировки с отказом записи и последующим конфликтом с недоступным чтением.
func newCycleLockFailureRunner(t *testing.T, metrics *serviceobservability.Metrics) *runner.Runner {
	t.Helper()
	var writes atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Method == http.MethodPut && writes.Add(1) == 2 {
			writer.WriteHeader(http.StatusPreconditionFailed)
			return
		}
		writer.WriteHeader(http.StatusForbidden)
	}))
	t.Cleanup(server.Close)
	client, err := s3backup.NewClient(t.Context(), configspec.S3{
		Endpoint: server.URL, Region: "us-east-1", Bucket: "cycle-backups", UsePathStyle: true,
		AccessKeyID: "fixture-access", SecretAccessKey: "fixture-secret",
	})
	if err != nil {
		t.Fatal(err)
	}
	repository, err := s3backup.NewRepository(client, "backup-cycle-fixture")
	if err != nil {
		t.Fatal(err)
	}
	postgres, err := postgresbackup.New(1 << 20)
	if err != nil {
		t.Fatal(err)
	}
	controller, err := runner.New(postgres, repository, configspec.Credentials{}, t.TempDir(), "test", "fixture", metrics)
	if err != nil {
		t.Fatal(err)
	}
	return controller
}
