package runner

import (
	"context"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/services/jobs/backup-controller/internal/configspec"
	"github.com/codex-k8s/kodex/services/jobs/backup-controller/internal/s3backup"
)

// TestExpiredHistoricalApprovalCannotMutate denies expired typed approvals before repository, client, lock or observer access, while their exact immutable pins remain valid read identity.
// TestExpiredHistoricalApprovalCannotMutate отклоняет истёкшую типизированную запись до repository/client/lock/observer, сохраняя её точные immutable pins как идентичность чтения.
func TestExpiredHistoricalApprovalCannotMutate(t *testing.T) {
	value, receipt, drill := inspectionFixture()
	now := drill.CompletedAt.Add(48 * time.Hour)
	approval := configspec.RestoreApproval{SchemaVersion: 1, BackupID: drill.BackupID, RestoreID: drill.RestoreID,
		ApprovalID: drill.ApprovalID, TargetSetSHA256: drill.TargetSetSHA256, ExpiresAt: now.Add(-time.Hour)}
	root := &Runner{now: func() time.Time { return now }}
	if _, err := root.InspectRestoreTarget(context.Background(), approval, configspec.RestoreTargets{}, s3backup.TargetCleanup); err == nil {
		t.Fatal("expired typed cleanup authority reached storage")
	}
	if err := root.RestoreDrill(context.Background(), approval, configspec.RestoreTargets{}); err == nil {
		t.Fatal("expired typed restore authority reached storage")
	}
	if _, err := projectRestoreMetadata(value, receipt, drill, approval.RestoreID, approval.ApprovalID, approval.TargetSetSHA256); err != nil {
		t.Fatal("historical identity could not inspect the immutable receipt", err)
	}
	approval.ApprovalID = "foreign-approval"
	if _, err := projectRestoreMetadata(value, receipt, drill, approval.RestoreID, approval.ApprovalID, approval.TargetSetSHA256); err == nil {
		t.Fatal("expiry relaxation accepted foreign immutable pins")
	}
}

// TestReviewedIntentChecksAfterPreflight requires fresh authority after checking target emptiness under lock.
// RU: TestReviewedIntentChecksAfterPreflight требует действующий допуск после проверки пустоты целей под блокировкой.
func TestReviewedIntentChecksAfterPreflight(t *testing.T) {
	t.Parallel()
	_, _, drill := inspectionFixture()
	now := drill.CompletedAt
	approval := configspec.RestoreApproval{SchemaVersion: 1, BackupID: drill.BackupID, RestoreID: drill.RestoreID,
		ApprovalID: drill.ApprovalID, TargetSetSHA256: drill.TargetSetSHA256, ExpiresAt: now.Add(time.Minute)}
	root := &Runner{now: func() time.Time { return now }}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	targets := configspec.RestoreTargets{SchemaVersion: 1}
	calls := 0
	check := func(ctx context.Context, input configspec.RestoreTargets) error {
		calls++
		if input.SchemaVersion != 1 {
			t.Fatal("foreign targets")
		}
		now = approval.ExpiresAt
		return nil
	}
	if root.admitRestoreIntent(ctx, approval, targets, true, check) == nil || calls != 1 {
		t.Fatal("slow preflight authorized a late restore")
	}
	if root.admitRestoreIntent(ctx, approval, targets, true, check) == nil || calls != 1 {
		t.Fatal("expired grant reached preflight")
	}
	now = drill.CompletedAt
	check = func(context.Context, configspec.RestoreTargets) error { return context.DeadlineExceeded }
	if root.admitRestoreIntent(ctx, approval, targets, true, check) == nil {
		t.Fatal("failed preflight authorized a restore")
	}
	if err := root.admitRestoreIntent(ctx, approval, targets, false, check); err != nil {
		t.Fatal("legacy operation unexpectedly requires fixture targets")
	}
	cancel()
	if root.admitRestoreIntent(ctx, approval, targets, false, check) == nil {
		t.Fatal("cancelled restore authorized")
	}
}
