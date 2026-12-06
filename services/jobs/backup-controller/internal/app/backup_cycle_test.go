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
	due          func() (bool, error)
	failingLock  func(context.Context) (string, error)
	retentionErr error
	backups      int
	retentions   int
}

// Due delegates to the scenario, which verifies the preceding poll before starting the next one.
// RU: Due передаёт управление сценарию, который проверяет предыдущий обход перед началом нового.
func (fixture *cycleFixture) Due(context.Context, time.Duration) (bool, error) {
	return fixture.due()
}

// Backup runs the first lock failures through the real repository and allocates synthetic verified IDs after them.
// RU: Backup проводит первые сбои блокировки через настоящий репозиторий, затем выдаёт синтетические ID проверенных копий.
func (fixture *cycleFixture) Backup(ctx context.Context) (string, error) {
	fixture.backups++
	if fixture.backups <= 2 {
		return fixture.failingLock(ctx)
	}
	return fmt.Sprintf("verified-%d", fixture.backups), nil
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
	fixture.due = func() (bool, error) {
		if stepIndex == len(steps) {
			return false, nil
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
		return step.due, step.err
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
