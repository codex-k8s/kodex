package platform

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"testing"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	platformservice "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// testRunFileReadPreview records real tool activity against the fixture's frozen file catalog.
// It verifies an exact ranged read, empty EOF, refused substitutions and current permission
// intersection, plus the absence of committed preview grants or audits on denial.
// testRunFileReadPreview записывает историю инструмента через уже закреплённый тестовый каталог.
// Проверяет точный диапазон, пустой конец файла, отказ при подменах, пересечение текущих прав
// и отсутствие сохранённых разрешений или записей аудита предпросмотра при отказе.
func testRunFileReadPreview(t *testing.T, ctx context.Context, repository *Repository, service *platformservice.Service, owner, worker value.Principal, input command.RunToolCallInput, runRef, catalogDigest string, file entity.ExecutionFileDescriptor, contents string) {
	t.Helper()
	digest := func(text string) string {
		hash := sha256.Sum256([]byte(text))
		return "sha256:" + hex.EncodeToString(hash[:])
	}
	fragment := contents[1:4]
	page := runtimecontract.FileReadPageReceipt{
		Version: 1, Kind: runtimecontract.FileReadPageReceiptKind,
		CatalogRef: input.GrantRef, CatalogDigest: catalogDigest,
		Purpose: file.Purpose, EntryRef: file.EntryRef, ArtifactRef: file.ArtifactRef,
		FileRevision: file.Revision, FileVersion: file.Version, SizeBytes: file.SizeBytes,
		OffsetBytes: 1, NextOffsetBytes: 4, SourceDigest: file.Digest, ChunkDigest: digest(fragment),
	}
	record := func(key string, receipt runtimecontract.FileReadPageReceipt) entity.RunEvent {
		t.Helper()
		raw, err := json.Marshal(receipt)
		if err != nil {
			t.Fatal("marshal fixture receipt")
		}
		input.CallRef, input.SafeResult = "tcl_fileread_"+key, string(raw)
		result, err := service.Execute(ctx, command.Command{
			Kind: command.RecordRunToolCall, Principal: worker,
			Mutation: value.Mutation{IdempotencyKey: "preview-file-read-" + key}, Payload: input,
		})
		if err != nil || result.Event == nil || result.Event.RunRef != runRef {
			t.Fatalf("record exact file tool fixture %s: %v", key, err)
		}
		return *result.Event
	}
	exact := record("exact", page)
	counts := func() [2]int64 {
		t.Helper()
		var result [2]int64
		if err := repository.pool.QueryRow(ctx, queryPreviewEffectCounts, []string{file.ArtifactRef}).Scan(&result[0], &result[1]); err != nil {
			t.Fatal("count committed preview effects")
		}
		return result
	}
	read := func(actor value.Principal, eventRef, expected string) {
		t.Helper()
		preview, err := service.PreviewRunFileRead(ctx, actor, runRef, eventRef)
		if err != nil || preview.Text != expected || preview.Revision != file.Revision || preview.FileName != file.Name {
			t.Fatalf("exact page read failed: %v", err)
		}
	}
	before := counts()
	read(owner, exact.Ref, fragment)

	eof := page
	eof.OffsetBytes, eof.NextOffsetBytes, eof.EOF, eof.ChunkDigest = file.SizeBytes, file.SizeBytes, true, digest("")
	read(owner, record("eof", eof).Ref, "")
	if after := counts(); after[0]-before[0] != 2 || after[1]-before[1] != 2 {
		t.Fatal("one authorized page must commit one consumed grant and one preview audit")
	}

	denied := func(actor value.Principal, run, event string, expected error) {
		t.Helper()
		if result, err := service.PreviewRunFileRead(ctx, actor, run, event); !errors.Is(err, expected) || result != (entity.RunFileReadPreview{}) {
			t.Fatalf("refused preview returned a different outcome: %v", err)
		}
	}
	before = counts()
	denied(owner, "run_another_root", exact.Ref, errs.ErrNotFound)
	denied(owner, runRef, "evt_absent_file_read", errs.ErrNotFound)
	missing := page
	missing.FileRevision += 100
	denied(owner, runRef, record("revision", missing).Ref, errs.ErrNotFound)
	corrupt := page
	corrupt.ChunkDigest = digest("different")
	denied(owner, runRef, record("digest", corrupt).Ref, errs.ErrConflict)
	foreignCatalog := page
	foreignCatalog.CatalogRef = "vfc_unrelated_test"
	denied(owner, runRef, record("catalog", foreignCatalog).Ref, errs.ErrNotFound)

	scope := entity.AccessScope{Kind: "PROJECT", ProjectRef: file.ProjectRef}
	reader := contextProjectReader(t, ctx, repository, service, owner, file.ProjectRef, "File excerpt")
	resolved, err := repository.ResolvePrincipal(ctx, reader)
	if err != nil {
		t.Fatalf("resolve exact excerpt reader: %v", err)
	}
	bind := func(key, permission string) entity.AccessBinding {
		t.Helper()
		role := createRoleImageAccessRole(t, ctx, service, owner, "excerpt-"+key, "Excerpt "+key, []string{permission}, []string{"PROJECT"})
		return createRoleImageAccessBinding(t, ctx, service, owner, "excerpt-binding-"+key, resolved.ActorID, role.CurrentVersion.Ref, scope)
	}
	runView := bind("run", "run.view")
	denied(reader, runRef, exact.Ref, errs.ErrNotFound)
	bind("file", "artifact.view")
	denied(reader, runRef, exact.Ref, errs.ErrNotFound)
	if counts() != before {
		t.Fatal("denied reads committed grants or audit records")
	}
	download := bind("download", "artifact.download")
	denied(reader, runRef, exact.Ref, errs.ErrNotFound)
	if counts() != before {
		t.Fatal("project permissions exposed a private excerpt or produced side effects")
	}
	read(owner, exact.Ref, fragment)
	// Права проекта не открывают чужой чат. Старое событие также не
	// даёт прочитать содержимое после отзыва скачивания.
	_, err = service.Execute(ctx, command.Command{
		Kind: command.RevokeAccessBinding, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "excerpt-revoke-download", ExpectedVersion: &download.Version},
		Payload:  command.AccessBindingInput{BindingRef: download.Ref},
	})
	if err != nil {
		t.Fatalf("revoke exact file download: %v", err)
	}
	before = counts()
	denied(reader, runRef, exact.Ref, errs.ErrNotFound)
	if counts() != before {
		t.Fatal("revoked file read committed a grant or audit record")
	}
	bind("restored", "artifact.download")
	denied(reader, runRef, exact.Ref, errs.ErrNotFound)
	if counts() != before {
		t.Fatal("project permissions exposed a private excerpt or produced side effects")
	}
	read(owner, exact.Ref, fragment)
	_, err = service.Execute(ctx, command.Command{
		Kind: command.RevokeAccessBinding, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "excerpt-revoke-run", ExpectedVersion: &runView.Version},
		Payload:  command.AccessBindingInput{BindingRef: runView.Ref},
	})
	if err != nil {
		t.Fatalf("revoke exact run visibility: %v", err)
	}
	before = counts()
	denied(reader, runRef, exact.Ref, errs.ErrNotFound)
	if counts() != before {
		t.Fatal("replay after revocation committed a grant or audit record")
	}
}
