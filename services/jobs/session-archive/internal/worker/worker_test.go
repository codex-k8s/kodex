package worker

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/codex-k8s/kodex/libs/go/objectstorage"
	"github.com/codex-k8s/kodex/libs/go/objectstorage/objectstoragetest"
	"github.com/codex-k8s/kodex/services/jobs/session-archive/internal/archive"
	"github.com/codex-k8s/kodex/services/jobs/session-archive/internal/model"
)

// TestCheckArchiveStorageRetriesOnlyBeforeInitialWorkspaceSnapshot verifies that transient reads
// can recover in the original attempt without changing retry authority or exceeding the job deadline.
// TestCheckArchiveStorageRetriesOnlyBeforeInitialWorkspaceSnapshot проверяет восстановление чтения
// в первой попытке без изменения права повторного исполнения и без превышения срока задачи.
func TestCheckArchiveStorageRetriesOnlyBeforeInitialWorkspaceSnapshot(t *testing.T) {
	initial := model.Task{Kind: "SNAPSHOT", Attempt: 1, Workspace: &model.WorkspaceArchiveTask{}}
	reconcile := model.Task{Kind: "SNAPSHOT", Attempt: 2, Workspace: &model.WorkspaceArchiveTask{ReconcileOnly: true}}
	for _, fixture := range []struct {
		name      string
		task      model.Task
		first     error
		wantError error
		wantCalls int
		stopAfter time.Duration
	}{
		{name: "initial_recovers", task: initial, first: objectstorage.ErrUnavailable, wantCalls: 2},
		{name: "recovery_attempt_probes_once", task: reconcile, first: objectstorage.ErrUnavailable, wantCalls: 1, wantError: objectstorage.ErrUnavailable},
		{name: "legacy_probes_once", task: model.Task{Kind: "SNAPSHOT"}, first: objectstorage.ErrUnavailable, wantCalls: 1, wantError: objectstorage.ErrUnavailable},
		{name: "permanent_failure_probes_once", task: initial, first: objectstorage.ErrInvalid, wantCalls: 1, wantError: objectstorage.ErrInvalid},
		{name: "task_timeout_wins", task: initial, first: objectstorage.ErrUnavailable, wantCalls: 1, wantError: context.DeadlineExceeded, stopAfter: time.Second},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx := t.Context()
				if fixture.stopAfter > 0 {
					var cancel context.CancelFunc
					ctx, cancel = context.WithTimeout(ctx, fixture.stopAfter)
					defer cancel()
				}
				calls := 0
				err := checkArchiveStorage(ctx, func(context.Context) error {
					calls++
					if calls == 1 {
						return fixture.first
					}
					return nil
				}, fixture.task)
				if !errors.Is(err, fixture.wantError) || calls != fixture.wantCalls {
					t.Fatalf("bucket probe results: calls = %d, error = %v; want %d, %v", calls, err, fixture.wantCalls, fixture.wantError)
				}
			})
		})
	}
	t.Run("unavailable_bucket_uses_only_probe_budget", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			start := time.Now()
			err := checkArchiveStorage(t.Context(), func(ctx context.Context) error {
				<-ctx.Done()
				return objectstorage.ErrUnavailable
			}, initial)
			if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) != snapshotStorageWait {
				t.Fatalf("storage wait did not stay inside the probe budget: %v, %v", time.Since(start), err)
			}
		})
	})
}

// TestFailureResultPreservesClosedArchiveStageWithoutPrivateCause checks safe result JSON across real sentinel and forged-text failures.
// RU: TestFailureResultPreservesClosedArchiveStageWithoutPrivateCause проверяет безопасный JSON-результат при настоящих ошибках-маркерах и поддельном тексте.
func TestFailureResultPreservesClosedArchiveStageWithoutPrivateCause(t *testing.T) {
	t.Parallel()
	for _, stage := range []model.FailureStage{model.FailureStageSourceIdentity, model.FailureStageSourceDigest,
		model.FailureStageObjectWrite, model.FailureStageObjectReadback, model.FailureStageUnknown} {
		t.Run(string(stage), func(t *testing.T) {
			workspace := t.TempDir()
			body := []byte("synthetic session\n")
			hash := sha256.Sum256(body)
			task := model.Task{SourceRelativePath: "session.jsonl", SourceSizeBytes: int64(len(body)), SourceSHA256: hex.EncodeToString(hash[:]), TargetObjectKey: "fixture/archive.tar"}
			if err := os.WriteFile(filepath.Join(workspace, task.SourceRelativePath), body, 0o600); err != nil {
				t.Fatal("create synthetic source")
			}
			store := &failureStageStore{Store: objectstoragetest.New(), stage: stage}
			switch stage {
			case model.FailureStageSourceIdentity:
				task.SourceSizeBytes++
			case model.FailureStageSourceDigest:
				task.SourceSHA256 = strings.Repeat("0", 64)
			}
			_, cause := archive.Snapshot(t.Context(), store, workspace, task)
			if stage == model.FailureStageUnknown {
				cause = errors.New("SENTINEL_PRIVATE: session source file digest mismatch")
			}
			if cause == nil {
				t.Fatal("fixture did not fail")
			}
			resultPath := filepath.Join(t.TempDir(), "result.json")
			if err := writeFailure(resultPath, "SESSION_ARCHIVE_WORKER_FAILED", fmt.Errorf("SENTINEL_PRIVATE: %w", cause)); err == nil {
				t.Fatal("failure changed the worker outcome")
			}
			raw, err := os.ReadFile(resultPath)
			var result model.Result
			if err != nil || json.Unmarshal(raw, &result) != nil || result.Success || result.SafeErrorCode != "SESSION_ARCHIVE_WORKER_FAILED" || result.FailureStage != stage || strings.Contains(string(raw), "SENTINEL_PRIVATE") || len(raw) > 4096 {
				t.Fatal("worker failure result lost its stage or exposed a private cause")
			}
		})
	}
}

// failureStageStore injects storage failures at selected archive stages while delegating other operations to memory.
// RU: failureStageStore подставляет отказы хранилища на выбранных этапах архива, делегируя прочие операции памяти.
type failureStageStore struct {
	*objectstoragetest.Store
	stage model.FailureStage
}

// Put injects a private SDK-like error only for the object-write fixture stage.
// RU: Put подставляет закрытую SDK-подобную ошибку лишь на тестовом этапе записи объекта.
func (store *failureStageStore) Put(ctx context.Context, input objectstorage.PutInput) (objectstorage.Receipt, error) {
	if store.stage == model.FailureStageObjectWrite {
		return objectstorage.Receipt{}, errors.New("SENTINEL_PRIVATE_SDK")
	}
	return store.Store.Put(ctx, input)
}

// Get injects a private SDK-like error only for the object-readback fixture stage.
// RU: Get подставляет закрытую SDK-подобную ошибку лишь на тестовом этапе перечитывания объекта.
func (store *failureStageStore) Get(ctx context.Context, key, version string) (objectstorage.Object, error) {
	if store.stage == model.FailureStageObjectReadback {
		return objectstorage.Object{}, errors.New("SENTINEL_PRIVATE_SDK")
	}
	return store.Store.Get(ctx, key, version)
}

// TestValidateConfigAllowsOnlyExplicitExactLocalObjectStorage permits the exact staging exception and rejects other plaintext hosts.
// RU: TestValidateConfigAllowsOnlyExplicitExactLocalObjectStorage допускает точное staging-исключение и отклоняет другие открытые адреса.
func TestValidateConfigAllowsOnlyExplicitExactLocalObjectStorage(t *testing.T) {
	t.Parallel()

	base := config{
		Environment: "staging", TaskFile: "/task.json", Workspace: "/workspace", ResultFile: "/result.json",
		Endpoint: "http://seaweedfs-s3.kodex-system.svc.cluster.local:8333", Region: "us-east-1", Bucket: "archives",
		AccessKeyFile: "/access-key", SecretKeyFile: "/secret-key", UsePathStyle: true, Timeout: time.Minute,
	}
	if err := validateConfig(base); err == nil {
		t.Fatal("worker accepted plaintext object storage without the local exception")
	}
	base.AllowInsecureLocal = true
	if err := validateConfig(base); err != nil {
		t.Fatalf("worker rejected the exact local object storage exception: %v", err)
	}
	base.Endpoint = "http://other.kodex-system.svc.cluster.local:8333"
	if err := validateConfig(base); err == nil {
		t.Fatal("worker accepted the local plaintext exception for another host")
	}
	base.Endpoint = "https://s3.example.test"
	base.AllowInsecureLocal = false
	if err := validateConfig(base); err != nil {
		t.Fatalf("worker rejected TLS object storage: %v", err)
	}
}

// TestValidateConfigRejectsLocalExceptionOutsideStaging rejects plaintext storage in local and production even with the opt-in flag set.
// RU: TestValidateConfigRejectsLocalExceptionOutsideStaging отклоняет открытый транспорт хранилища в local и production даже при включённом флаге.
func TestValidateConfigRejectsLocalExceptionOutsideStaging(t *testing.T) {
	t.Parallel()

	value := config{
		Environment: "production", TaskFile: "/task.json", Workspace: "/workspace", ResultFile: "/result.json",
		Endpoint: "http://seaweedfs-s3.kodex-system.svc.cluster.local:8333", Region: "us-east-1", Bucket: "archives",
		AccessKeyFile: "/access-key", SecretKeyFile: "/secret-key", AllowInsecureLocal: true, Timeout: time.Minute,
	}
	for _, environment := range []string{"local", "production"} {
		value.Environment = environment
		if err := validateConfig(value); err == nil {
			t.Fatalf("worker accepted the plaintext exception in %s", environment)
		}
	}
}
