package runner

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	sharedobservability "github.com/codex-k8s/kodex/libs/go/observability"
	"github.com/codex-k8s/kodex/services/jobs/backup-controller/internal/configspec"
	serviceobservability "github.com/codex-k8s/kodex/services/jobs/backup-controller/internal/observability"
	"github.com/codex-k8s/kodex/services/jobs/backup-controller/internal/s3backup"
)

// TestBackupReportsLockFailure sends one denied lock request through the real repository and projects a closed diagnostic.
// RU: TestBackupReportsLockFailure проводит один отвергнутый запрос блокировки через настоящий репозиторий и выводит закрытый код.
func TestBackupReportsLockFailure(t *testing.T) {
	t.Parallel()
	const privateMarker = "PRIVATE_S3_RESPONSE_FIXTURE"
	requests := make(chan string, 4)
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		select {
		case requests <- request.Method + " " + request.URL.Path:
		default:
			t.Error("backup issued additional repository requests after denied lock")
		}
		writer.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(writer, "<Error><Code>AccessDenied</Code><Message>"+privateMarker+"</Message></Error>")
	}))
	defer server.Close()
	client, err := s3backup.NewClient(t.Context(), configspec.S3{
		Endpoint: server.URL, Region: "us-east-1", Bucket: "test-backups", UsePathStyle: true,
		AccessKeyID: "fixture-access", SecretAccessKey: "fixture-secret",
	})
	if err != nil {
		t.Fatal(err)
	}
	repository, err := s3backup.NewRepository(client, "backup-fixture")
	if err != nil {
		t.Fatal(err)
	}
	metrics, err := serviceobservability.New(sharedobservability.NewMetrics("backup_lock_fixture", "test", nil))
	if err != nil {
		t.Fatal(err)
	}
	controller := &Runner{repository: repository, observer: metrics, now: time.Now}
	backup, err := controller.Backup(t.Context())
	if backup.BackupID == "" || !backup.CompletedAt.IsZero() || BackupFailureStage(err) != "lock_acquire" {
		t.Fatalf("denied repository lock yielded backup %q and stage %q", backup.BackupID, BackupFailureStage(err))
	}
	if s3backup.OperationLockFailureReason(err) != "lock_write" {
		t.Fatal("backup error wrapping lost the repository lock diagnostic")
	}
	if strings.Contains(err.Error(), privateMarker) {
		t.Fatal("backup returned native S3 details")
	}
	if len(requests) != 1 || <-requests != "PUT /test-backups/backup-fixture/locks/controller.json" {
		t.Fatal("unexpected repository requests for a denied lock")
	}
}

// TestBackupFailureStagePreservesCause keeps existing operator diagnostics and sentinels while bounding the status code.
// RU: TestBackupFailureStagePreservesCause сохраняет прежнюю диагностику оператора и sentinel-ошибки, ограничивая код статуса.
func TestBackupFailureStagePreservesCause(t *testing.T) {
	t.Parallel()
	cause := errors.Join(s3backup.ErrNotFound, s3backup.ErrConflict)
	failure := &backupOperationFailure{stage: "payload_verify", cause: cause}
	if !errors.Is(failure, s3backup.ErrNotFound) || !errors.Is(failure, s3backup.ErrConflict) || failure.Error() != cause.Error() {
		t.Fatal("backup stage changed the operator error")
	}
	if BackupFailureStage(failure) != "payload_verify" || BackupFailureStage(nil) != "" || BackupFailureStage(cause) != "unknown" {
		t.Fatal("unexpected failure stage projection")
	}
	failure.stage = "PRIVATE_STAGE_FIXTURE"
	if BackupFailureStage(failure) != "unknown" {
		t.Fatal("unregistered stage escaped into backup status")
	}
}
