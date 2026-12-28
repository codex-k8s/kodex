package runner

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/services/jobs/backup-controller/internal/configspec"
	"github.com/codex-k8s/kodex/services/jobs/backup-controller/internal/manifest"
	"github.com/codex-k8s/kodex/services/jobs/backup-controller/internal/s3backup"
)

// TestReviewedRetentionBindsCatalog proves prospective backup and under-lock selection agree only for the expected new ID.
// RU: TestReviewedRetentionBindsCatalog доказывает совпадение плана до копирования и под блокировкой лишь для ожидаемого нового ID.
func TestReviewedRetentionBindsCatalog(t *testing.T) {
	t.Parallel()
	point, _, _ := inspectionFixture()
	now := point.CompletedAt.Add(90 * 24 * time.Hour)
	old := manifest.Manifest{BackupID: "old", CompletedAt: now.Add(-40 * 24 * time.Hour)}
	newest := manifest.Manifest{BackupID: "new", CompletedAt: now}
	drilled := map[string]time.Time{point.BackupID: point.CompletedAt}
	scope := RetentionScope{Policy: Policy{Keep: 1, MinimumAge: 30 * 24 * time.Hour}, Environment: "staging", Prefix: "qa", Backup: true}
	controller := &Runner{now: func() time.Time { return now }, credentials: configspec.Credentials{
		Databases: []configspec.Database{{Name: "database", Host: "private-server", Password: "private-password"}}}}
	review, err := controller.makeReview([]manifest.Manifest{old, point}, drilled, scope, "")
	if err != nil || !slices.Equal(review.Delete, []string{"old"}) || review.Remaining != 2 || review.Protected {
		t.Fatalf("unexpected retention selection: %v", err)
	}
	raw, err := json.Marshal(review)
	if err != nil || strings.Contains(string(raw), "private-") || strings.Contains(string(raw), "PRIVATE_OBJECT_KEY") {
		t.Fatal("private catalog detail in review")
	}
	approval := retentionApproval{scope: scope, expected: review.Digest, created: "new"}
	actual, err := controller.makeReview([]manifest.Manifest{newest, point, old}, drilled, scope, "new")
	if err != nil || approval.match(actual) != nil {
		t.Fatal("exact new backup failed approval")
	}
	if _, err := controller.makeReview([]manifest.Manifest{point, old}, drilled, scope, "new"); err == nil {
		t.Fatal("missing new backup accepted")
	}
	if err := verifyRemainder([]manifest.Manifest{newest, point, old}, []manifest.Manifest{newest, point}, review.Delete); err != nil {
		t.Fatal(err)
	}
	for _, after := range [][]manifest.Manifest{{newest}, {newest, point, old}, {newest, old}} {
		if err := verifyRemainder([]manifest.Manifest{newest, point, old}, after, review.Delete); err == nil {
			t.Fatal("changed survivors accepted")
		}
	}
	for _, change := range []string{"prefix", "source", "policy", "catalog", "protection", "operation"} {
		next := scope
		changed := old
		catalog := drilled
		controller.credentials.Databases[0].Host = "private-server"
		switch change {
		case "prefix":
			next.Prefix = "other"
		case "source":
			controller.credentials.Databases[0].Host = "other"
		case "policy":
			next.Policy.Keep++
		case "catalog":
			changed.ReleaseRevision = "other"
		case "protection":
			catalog = nil
		case "operation":
			next.Backup = false
		}
		verdict, err := controller.makeReview([]manifest.Manifest{point, changed}, catalog, next, "")
		if err != nil || approval.match(verdict) == nil {
			t.Fatalf("unexpected review for drift %s: %v", change, err)
		}
		if change == "protection" && (!verdict.Protected || len(verdict.Delete) != 0) {
			t.Fatal("missing drill allowed deletion")
		}
	}
}

// TestReviewedRetentionMismatchIsReadOnly uses the repository transport to reject an outdated plan before any mutation.
// RU: TestReviewedRetentionMismatchIsReadOnly проверяет через транспорт репозитория отказ до записи при устаревшем плане.
func TestReviewedRetentionMismatchIsReadOnly(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || !r.URL.Query().Has("versions") {
			t.Error("unexpected repository mutation or lock acquisition")
			w.WriteHeader(http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Type", "application/xml")
		_, _ = io.WriteString(w, "<ListVersionsResult><IsTruncated>false</IsTruncated></ListVersionsResult>")
	}))
	defer server.Close()
	client, err := s3backup.NewClient(t.Context(), configspec.S3{Endpoint: server.URL, Region: "us-east-1", Bucket: "test-backups",
		UsePathStyle: true, AccessKeyID: "fixture-access", SecretAccessKey: "fixture-secret"})
	if err != nil {
		t.Fatal(err)
	}
	repository, err := s3backup.NewRepository(client, "backup-fixture")
	if err != nil {
		t.Fatal(err)
	}
	controller := &Runner{repository: repository, now: time.Now}
	for _, backup := range []bool{false, true} {
		scope := RetentionScope{Policy: Policy{MinimumAge: 24 * time.Hour, Keep: 10}, Backup: backup}
		review, err := controller.InspectRetention(t.Context(), scope)
		if err != nil || !review.Protected || len(review.Delete) != 0 {
			t.Fatalf("empty repository review failed: %v", err)
		}
		for _, digest := range []string{"", "sha256:" + strings.Repeat("a", 64)} {
			if _, err := controller.ApplyReviewed(t.Context(), scope, digest); err == nil {
				t.Fatal("stale review accepted")
			}
		}
	}
}
