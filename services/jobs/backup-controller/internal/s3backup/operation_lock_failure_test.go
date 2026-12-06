package s3backup

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/s3"
)

// lockReplacementFault injects one failed write after reclaim or prevents reclaim while preserving exact-version readback.
// RU: lockReplacementFault вводит ошибку записи после удаления либо запрещает удаление, сохраняя чтение точной версии.
type lockReplacementFault struct {
	*fakeS3
	denyDelete bool
	puts       int
	deletes    int
}

// PutObject delegates the original conditional conflict and rejects only the replacement attempt.
// RU: PutObject передаёт исходный условный конфликт в оснастку и отклоняет только попытку замены.
func (store *lockReplacementFault) PutObject(ctx context.Context, input *s3.PutObjectInput, options ...func(*s3.Options)) (*s3.PutObjectOutput, error) {
	store.puts++
	if store.puts > 1 {
		return nil, responseError(http.StatusForbidden)
	}
	return store.fakeS3.PutObject(ctx, input, options...)
}

// DeleteObject optionally denies reclaim of the expired lock without changing the existing object.
// RU: DeleteObject при необходимости отклоняет удаление просроченной блокировки, сохраняя существующий объект.
func (store *lockReplacementFault) DeleteObject(ctx context.Context, input *s3.DeleteObjectInput, options ...func(*s3.Options)) (*s3.DeleteObjectOutput, error) {
	store.deletes++
	if store.denyDelete {
		return nil, responseError(http.StatusForbidden)
	}
	return store.fakeS3.DeleteObject(ctx, input, options...)
}

// TestExpiredLockFailuresKeepDistinctReasons proves that expired-lock diagnostics preserve the existing mutation order and stop on failure.
// RU: TestExpiredLockFailuresKeepDistinctReasons проверяет разные причины сбоя просроченной блокировки, порядок мутаций и остановку при ошибке.
func TestExpiredLockFailuresKeepDistinctReasons(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		reason     string
		denyDelete bool
		writes     int
		remaining  int
	}{
		{"lock_reclaim", true, 1, 1},
		{"lock_replace", false, 2, 0},
	} {
		t.Run(test.reason, func(t *testing.T) {
			repository, fake := testRepository(t)
			now := time.Date(2026, 8, 28, 12, 0, 0, 0, time.UTC)
			if _, err := repository.AcquireOperationLock(t.Context(), "backup", "synthetic-expired", now, time.Hour); err != nil {
				t.Fatal(err)
			}
			fault := &lockReplacementFault{fakeS3: fake, denyDelete: test.denyDelete}
			repository.destination.api = fault
			lock, err := repository.AcquireOperationLock(t.Context(), "backup", "synthetic-new", now.Add(time.Hour), time.Hour)
			if lock != nil || OperationLockFailureReason(err) != test.reason {
				t.Fatalf("expected reason %s, got %q", test.reason, OperationLockFailureReason(err))
			}
			if fault.puts != test.writes || fault.deletes != 1 || len(fake.objects) != test.remaining {
				t.Fatal("diagnosis changed the lock replacement effects")
			}
		})
	}
}
