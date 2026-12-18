package platform

import (
	"errors"
	"testing"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
)

// TestSystemFileLimitsWithoutSettings covers the unconfigured profile and its inclusive admission boundary without allocating a large upload.
// TestSystemFileLimitsWithoutSettings проверяет лимиты без профиля и допустимость точной границы без выделения памяти под большой файл.
func TestSystemFileLimitsWithoutSettings(t *testing.T) {
	repository := &Repository{}
	file, delivery, err := repository.systemFileLimits(t.Context())
	if err != nil || file != 512 || delivery != 8 {
		t.Fatalf("unexpected installation budgets: %d %d %v", file, delivery, err)
	}
	if err := repository.enforceUploadSize(t.Context(), 512<<20); err != nil {
		t.Fatal(err)
	}
	if err := repository.enforceUploadSize(t.Context(), 512<<20+1); !errors.Is(err, errs.ErrFileSizeLimitExceeded) {
		t.Fatalf("unexpected oversized upload result: %v", err)
	}
}
