package platform

import (
	"errors"
	"testing"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// TestInstallationFileLimitsComponent verifies the scanner-independent limits, human authority,
// exact byte admission, replay after another update and optimistic concurrency in PostgreSQL.
// TestInstallationFileLimitsComponent проверяет пределы без сканера, полномочия пользователя,
// точную границу в байтах, повтор после другого изменения и проверку версии в PostgreSQL.
func TestInstallationFileLimitsComponent(t *testing.T) {
	ctx := t.Context()
	pool := newIsolatedAssistantComponentPool(t, ctx)
	defer pool.Close()
	repository, service, owner, worker, _ := newReadyAssistantComponentService(t, ctx, pool)
	if repository.clamavSettings != nil {
		t.Fatal("unexpected scanner fixture")
	}
	initial, err := readFileLimits(ctx, pool)
	if err != nil || initial != (entity.FileLimits{FileSizeLimitMib: 512, Version: 1}) {
		t.Fatalf("unexpected installation defaults: %+v %v", initial, err)
	}
	mutation := value.Mutation{IdempotencyKey: "installation-file-limits", ExpectedVersion: &initial.Version}
	input := entity.FileLimits{FileSizeLimitMib: 3}
	if _, err := service.SetFileLimits(ctx, owner, mutation, input); !errors.Is(err, errs.ErrForbidden) {
		t.Fatalf("unrelated method granted file administration: %v", err)
	}
	owner.Permission = "platform.command.artifact-scanning.set"
	worker.CallerWorkload, worker.Permission = owner.CallerWorkload, owner.Permission
	if _, err := service.SetFileLimits(ctx, worker, mutation, input); !errors.Is(err, errs.ErrForbidden) {
		t.Fatalf("service actor granted file administration: %v", err)
	}
	for _, bad := range []entity.FileLimits{
		{FileSizeLimitMib: 0},
		{FileSizeLimitMib: 513},
	} {
		if _, err := service.SetFileLimits(ctx, owner, mutation, bad); !errors.Is(err, errs.ErrInvalid) {
			t.Fatalf("invalid input reached storage: %+v %v", bad, err)
		}
	}
	first, err := service.SetFileLimits(ctx, owner, mutation, input)
	if err != nil || first != (entity.FileLimits{FileSizeLimitMib: 3, Version: 2}) {
		t.Fatalf("file limits not applied: %+v %v", first, err)
	}
	readOwner := owner
	readOwner.Permission = "platform.query.administration.get"
	for _, mode := range []string{"required", "disabled"} {
		if err := repository.ConfigureArtifactAntivirusMode(mode); err != nil {
			t.Fatal(err)
		}
		state, err := service.GetAdministration(ctx, readOwner)
		if err != nil || state.FileLimits == nil || *state.FileLimits != first {
			t.Fatalf("file limits with mode %s: got %+v, want %+v, error %v", mode, state.FileLimits, first, err)
		}
		scanning := state.ArtifactScanning
		if scanning == nil || scanning.ArtifactMode != mode || scanning.Version != 0 ||
			scanning.Scanner.ScannerStatus != "UNAVAILABLE" || scanning.Scanner.UpdaterStatus != "UNKNOWN" {
			t.Fatalf("unexpected scanner diagnostics without settings store for mode %s", mode)
		}
	}
	if err := repository.ConfigureArtifactAntivirusMode("required"); err != nil {
		t.Fatal(err)
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal("begin admission")
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := enforceUploadSize(ctx, tx, 3<<20); err != nil {
		t.Fatalf("rejected exact upload limit: %v", err)
	}
	if err := enforceUploadSize(ctx, tx, (3<<20)+1); !errors.Is(err, errs.ErrFileSizeLimitExceeded) {
		t.Fatalf("unexpected oversized upload result: %v", err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal("commit admission")
	}
	if _, err := service.SetFileLimits(ctx, owner, mutation, initial); !errors.Is(err, errs.ErrIdempotencyReuse) {
		t.Fatalf("different intent replayed: %v", err)
	}
	next := value.Mutation{IdempotencyKey: "installation-file-limits-new", ExpectedVersion: &initial.Version}
	if _, err := service.SetFileLimits(ctx, owner, next, initial); !errors.Is(err, errs.ErrVersionMismatch) {
		t.Fatalf("stale version accepted: %v", err)
	}
	next.ExpectedVersion = &first.Version
	unchanged, err := service.SetFileLimits(ctx, owner, next, input)
	if err != nil || unchanged != first {
		t.Fatalf("same limits changed the version: %+v %v", unchanged, err)
	}
	next.IdempotencyKey = "installation-file-limits-reset"
	last, err := service.SetFileLimits(ctx, owner, next, initial)
	if err != nil || last.Version != 3 {
		t.Fatalf("restore defaults: %+v %v", last, err)
	}
	replay, err := service.SetFileLimits(ctx, owner, mutation, input)
	if err != nil || replay != first {
		t.Fatalf("wrong replay: %+v %v", replay, err)
	}
	if current, err := readFileLimits(ctx, pool); err != nil || current != last {
		t.Fatalf("replay overwrote newer limits: %+v %v", current, err)
	}
}
