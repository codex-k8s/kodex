package runner

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	sharedobservability "github.com/codex-k8s/kodex/libs/go/observability"
	"github.com/codex-k8s/kodex/services/jobs/backup-controller/internal/configspec"
	"github.com/codex-k8s/kodex/services/jobs/backup-controller/internal/manifest"
	serviceobservability "github.com/codex-k8s/kodex/services/jobs/backup-controller/internal/observability"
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

// TestReviewedBackupRechecksAfterLock simulates a concurrent publisher completing between the initial review and lock acquisition.
// RU: TestReviewedBackupRechecksAfterLock имитирует чужую публикацию между начальным чтением и захватом блокировки.
func TestReviewedBackupRechecksAfterLock(t *testing.T) {
	t.Parallel()
	const bucket = "test-backups"
	const lock = "fixture/locks/controller.json"
	backup, _, _ := inspectionFixture()
	prefix := "fixture/backups/" + backup.BackupID + "/"
	for name, object := range map[string]*manifest.Receipt{
		"dump": &backup.Databases[0].Dump, "schema": &backup.Databases[0].Schema, "object": &backup.PlatformObjects[0].Backup,
	} {
		object.Bucket, object.Key = bucket, prefix+name
	}
	manifestBytes, digest, err := manifest.Marshal(backup)
	if err != nil {
		t.Fatal(err)
	}
	receipt := manifest.Receipt{Bucket: bucket, Key: prefix + "manifest.json", VersionID: "v1", ETag: "etag", ChecksumSHA256: digest, SizeBytes: int64(len(manifestBytes))}
	verificationBytes, verificationDigest, err := manifest.Marshal(manifest.Verification{SchemaVersion: manifest.SchemaVersion, Kind: "kodex-backup-verification",
		BackupID: backup.BackupID, Manifest: receipt, VerifiedAt: backup.CompletedAt, ObjectCount: 4})
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	objects := map[string][]byte{}
	digests := map[string]string{}
	acquired, released, checks := 0, 0, 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		key := strings.TrimPrefix(r.URL.Path, "/"+bucket+"/")
		if r.Method == http.MethodGet && r.URL.Query().Has("versions") {
			query := r.URL.Query().Get("prefix")
			if strings.TrimSuffix(query, "/") == "fixture/backups" && objects[lock] != nil {
				checks++
			}
			w.Header().Set("Content-Type", "application/xml")
			_, _ = io.WriteString(w, "<ListVersionsResult><IsTruncated>false</IsTruncated>")
			for name, data := range objects {
				if strings.HasPrefix(name, query) {
					_, _ = fmt.Fprintf(w, "<Version><Key>%s</Key><VersionId>v1</VersionId><IsLatest>true</IsLatest><ETag>etag</ETag><Size>%d</Size></Version>", name, len(data))
				}
			}
			_, _ = io.WriteString(w, "</ListVersionsResult>")
			return
		}
		switch {
		case key == lock && r.Method == http.MethodPut:
			acquired++
			objects[lock], _ = io.ReadAll(r.Body)
			digests[lock] = r.Header.Get("X-Amz-Meta-Kodex-Sha256")
			objects[receipt.Key], digests[receipt.Key] = manifestBytes, digest
			objects[prefix+"verification.json"], digests[prefix+"verification.json"] = verificationBytes, verificationDigest
		case key == lock && r.Method == http.MethodDelete:
			released++
			delete(objects, lock)
			w.WriteHeader(http.StatusNoContent)
			return
		case objects[key] != nil && (r.Method == http.MethodHead || r.Method == http.MethodGet):
			hash := sha256.Sum256(objects[key])
			w.Header().Set("X-Amz-Checksum-Sha256", base64.StdEncoding.EncodeToString(hash[:]))
			w.Header().Set("Content-Length", strconv.Itoa(len(objects[key])))
			w.Header().Set("X-Amz-Meta-Kodex-Sha256", digests[key])
		default:
			t.Error("unexpected repository effect")
			w.WriteHeader(http.StatusForbidden)
			return
		}
		w.Header().Set("X-Amz-Version-Id", "v1")
		w.Header().Set("ETag", "etag")
		if r.Method == http.MethodGet {
			_, _ = w.Write(objects[key])
		}
	}))
	defer server.Close()
	client, err := s3backup.NewClient(t.Context(), configspec.S3{Endpoint: server.URL, Region: "us-east-1", Bucket: bucket,
		UsePathStyle: true, AccessKeyID: "fixture-access", SecretAccessKey: "fixture-secret"})
	if err != nil {
		t.Fatal(err)
	}
	repository, err := s3backup.NewRepository(client, "fixture")
	if err != nil {
		t.Fatal(err)
	}
	metrics, err := serviceobservability.New(sharedobservability.NewMetrics("reviewed_lock_fixture", "test", nil))
	if err != nil {
		t.Fatal(err)
	}
	controller := &Runner{repository: repository, observer: metrics, now: time.Now}
	scope := RetentionScope{Policy: Policy{Keep: 10, MinimumAge: 24 * time.Hour}, Backup: true}
	review, err := controller.InspectRetention(t.Context(), scope)
	if err != nil {
		t.Fatal(err)
	}
	approval := retentionApproval{scope: scope, expected: review.Digest}
	_, err = controller.backup(t.Context(), &approval)
	if BackupFailureStage(err) != "review" || !strings.Contains(err.Error(), "reviewed retention plan has changed") || approval.created != "" {
		t.Fatalf("concurrent backup not caught at review: %v", err)
	}
	if id, err := controller.ApplyReviewed(t.Context(), scope, review.Digest); err == nil || id != "" {
		t.Fatal("stale plan allowed a second backup")
	}
	mu.Lock()
	defer mu.Unlock()
	if acquired != 1 || released != 1 || checks != 1 || len(objects) != 2 {
		t.Fatalf("unexpected effects: acquired=%d released=%d checks=%d objects=%d", acquired, released, checks, len(objects))
	}
}
