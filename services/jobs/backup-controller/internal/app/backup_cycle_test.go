package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	sharedobservability "github.com/codex-k8s/kodex/libs/go/observability"
	serviceobservability "github.com/codex-k8s/kodex/services/jobs/backup-controller/internal/observability"
	"github.com/codex-k8s/kodex/services/jobs/backup-controller/internal/runner"
)

// cycleFixture controls the effects of each due check while the real scheduler owns its ticker, logs and status.
// RU: cycleFixture управляет исходами проверок расписания, сохраняя реальные таймер, журнал и статус планировщика.
type cycleFixture struct {
	due          func() (bool, error)
	retentionErr error
	backups      int
	retentions   int
}

// Due delegates to the scenario, which verifies the preceding poll before starting the next one.
// RU: Due передаёт управление сценарию, который проверяет предыдущий обход перед началом нового.
func (fixture *cycleFixture) Due(context.Context, time.Duration) (bool, error) {
	return fixture.due()
}

// Backup allocates a different synthetic verified ID on each scheduled attempt.
// RU: Backup выделяет отдельный синтетический идентификатор проверенной копии для каждой попытки.
func (fixture *cycleFixture) Backup(context.Context) (string, error) {
	fixture.backups++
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
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	steps := []struct {
		state, stage, backup string
		due                  bool
		err                  error
	}{
		{"idle", "", "verified-startup", false, backendErr},
		{"degraded", "schedule_read", "verified-startup", true, nil},
		{"degraded", "retention", "verified-1", false, nil},
		{"degraded", "retention", "verified-1", true, nil},
		{"idle", "", "verified-2", false, nil},
	}
	stepIndex := 0
	fixture := &cycleFixture{retentionErr: backendErr}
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
		if snapshot.State != step.state || snapshot.LastFailureStage != step.stage || snapshot.LastVerifiedBackup != step.backup {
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
	if stepIndex != len(steps) || fixture.backups != 2 || fixture.retentions != 2 {
		t.Fatalf("unexpected polls, backups and retention evaluations: %d, %d, %d", stepIndex, fixture.backups, fixture.retentions)
	}
	for _, expected := range []string{`"failure_stage":"schedule_read"`, `"failure_stage":"retention"`, `"msg":"backup controller cycle restored"`} {
		if strings.Count(log.String(), expected) != 1 {
			t.Fatalf("expected one cycle transition for %s", expected)
		}
	}
	if strings.Contains(log.String(), privateMarker) {
		t.Fatal("log exposed a backend diagnostic")
	}
}
