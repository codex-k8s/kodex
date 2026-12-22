package app

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/codex-k8s/kodex/services/internal/internal-rpc-authority/internal/domain/failure"
	"github.com/codex-k8s/kodex/services/internal/internal-rpc-authority/internal/domain/repository"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// TestSnapshotIncidentReportsStageChangeWhileUnavailable models a failed readback followed by
// repeated replacement failures, keeping credentials and arbitrary response text out of logs.
// TestSnapshotIncidentReportsStageChangeWhileUnavailable моделирует отказ сверки и повторные отказы
// замены, проверяя отсутствие реквизитов и произвольного текста ответа в журнале.
func TestSnapshotIncidentReportsStageChangeWhileUnavailable(t *testing.T) {
	t.Parallel()
	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, nil))
	var incident snapshotIncident
	denied := failure.Wrap(failure.SnapshotRejected, "private-marker", status.Error(codes.PermissionDenied, "private-marker"))
	incident.report(logger, "readback", "snapshot", 127, false, denied)
	for range 3 {
		incident.report(logger, "activate", "snapshot", 128, false, denied)
	}
	incident.report(logger, "activate", "snapshot", 128, false, fmt.Errorf("private-marker: %w", repository.ErrSnapshotRollback))
	incident.report(logger, "activate", "snapshot", 129, false, repository.ErrSnapshotRollback)
	incident.report(logger, "activate", "snapshot", 129, true, context.DeadlineExceeded)
	got := logs.String()
	if strings.Contains(got, "private-marker") || strings.Count(got, "\n") != 5 || strings.Count(got, "PermissionDenied") != 2 || strings.Count(got, "watermark_rejected") != 2 || !strings.Contains(got, `"level":"WARN"`) {
		t.Fatal("unexpected failure reporting or unsafe diagnostic")
	}
}
