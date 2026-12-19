package platform

import (
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"unicode/utf8"

	"github.com/codex-k8s/kodex/libs/go/objectstorage"
	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	platformrepo "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/jackc/pgx/v5"
)

// queryRunFileReadPreviewEvent locates one tool event within an already authorized run family.
// queryRunFileReadPreviewEvent находит одно событие инструмента в уже разрешённом семействе запусков.
//
//go:embed sql/run_file_read_preview_event.sql
var queryRunFileReadPreviewEvent string

// queryRunFileReadPreviewCatalog checks immutable catalog provenance of the page against the
// event's execution and exact captured artifact. It does not grant current artifact access.
// queryRunFileReadPreviewCatalog проверяет неизменяемое происхождение записи каталога по
// исполнению события и точному артефакту. Текущие права на артефакт проверяются отдельно.
//
//go:embed sql/run_file_read_preview_catalog.sql
var queryRunFileReadPreviewCatalog string

// runFileReadPreviewKey identifies the exact run and event selected in the browser. The coordinate
// and artifact authority must come from the owner transaction.
// runFileReadPreviewKey указывает запуск и событие, выбранные в браузере. Координаты и полномочия
// на артефакт проверяются в транзакции владельца.
type runFileReadPreviewKey struct {
	runRef, eventRef string
}

// PreviewRunFileRead returns one verified page through the same authority, grant and audited
// transaction as artifact preview. It never uses the current revision as a fallback.
// PreviewRunFileRead возвращает проверенный фрагмент через общие полномочия, grant и транзакцию
// аудита предпросмотра. Переход на текущую ревизию отсутствует.
func (repository *Repository) PreviewRunFileRead(ctx context.Context, principal value.Principal, runRef, eventRef string) (entity.RunFileReadPreview, error) {
	key := runFileReadPreviewKey{runRef: runRef, eventRef: eventRef}
	download, err := retryArtifactContentRead(ctx, func() (platformrepo.ArtifactDownload, error) {
		return repository.downloadArtifactRevisionOnce(ctx, principal, "", "", "PREVIEW", &key)
	})
	if err != nil {
		return entity.RunFileReadPreview{}, err
	}
	defer func() { _ = download.Reader.Close() }()
	data, err := io.ReadAll(io.LimitReader(download.Reader, runtimecontract.MaximumFileReadPageBytes+1))
	if err != nil || len(data) > runtimecontract.MaximumFileReadPageBytes || ctx.Err() != nil {
		return entity.RunFileReadPreview{}, errs.ErrUnavailable
	}
	return entity.RunFileReadPreview{FileName: download.Artifact.FileName, Revision: download.Artifact.Revision, Text: string(data)}, nil
}

// resolveRunFileReadPage selects owner-authorized run metadata, then validates the stored v1
// receipt of a successful tool event. It does not choose an artifact revision by itself.
// resolveRunFileReadPage читает запуск с проверкой доступа владельцем и проверяет сохранённую
// квитанцию успешного вызова версии 1. Сам метод не выбирает ревизию артефакта.
func (repository *Repository) resolveRunFileReadPage(ctx context.Context, runner queryRunner, current scope, key runFileReadPreviewKey) (entity.Run, runtimecontract.FileReadPageReceipt, error) {
	run, err := repository.readRunWithIncidents(ctx, runner, current, key.runRef)
	if err != nil {
		return entity.Run{}, runtimecontract.FileReadPageReceipt{}, err
	}
	if run.Ref != run.RootRunRef {
		return entity.Run{}, runtimecontract.FileReadPageReceipt{}, errs.ErrNotFound
	}
	var raw []byte
	var nodeRef string
	err = runner.QueryRow(ctx, queryRunFileReadPreviewEvent, pgx.StrictNamedArgs{
		"organization_id": current.organizationID,
		"root_run_ref":    run.RootRunRef,
		"event_ref":       key.eventRef,
	}).Scan(&raw, &nodeRef)
	if errors.Is(err, pgx.ErrNoRows) {
		return entity.Run{}, runtimecontract.FileReadPageReceipt{}, errs.ErrNotFound
	}
	if err != nil {
		return entity.Run{}, runtimecontract.FileReadPageReceipt{}, errs.ErrUnavailable
	}
	var call entity.RunToolCall
	if json.Unmarshal(raw, &call) != nil || call.Tool != runtimecontract.FileToolRead ||
		call.State != "SUCCEEDED" || call.Revision < 2 {
		return entity.Run{}, runtimecontract.FileReadPageReceipt{}, errs.ErrNotFound
	}
	page, err := runtimecontract.ParseFileReadPageReceipt(call.SafeResult)
	purpose, _ := call.SafeParameters["purpose"].(string)
	if err != nil || nodeRef == "" || page.CatalogRef != call.GrantRef || page.Purpose != purpose || len(commonToolParameters(call.SafeParameters)) != 1 {
		return entity.Run{}, runtimecontract.FileReadPageReceipt{}, errs.ErrNotFound
	}
	var exactCatalog bool
	err = runner.QueryRow(ctx, queryRunFileReadPreviewCatalog, pgx.StrictNamedArgs{
		"organization_id": current.organizationID, "root_run_ref": run.Ref, "node_ref": nodeRef,
		"catalog_ref": page.CatalogRef, "catalog_digest": page.CatalogDigest,
		"entry_ref": page.EntryRef, "purpose": page.Purpose, "artifact_ref": page.ArtifactRef,
		"file_revision": page.FileRevision, "file_version": page.FileVersion,
		"source_digest": page.SourceDigest, "size_bytes": page.SizeBytes,
	}).Scan(&exactCatalog)
	if err != nil {
		return entity.Run{}, runtimecontract.FileReadPageReceipt{}, errs.ErrUnavailable
	}
	if !exactCatalog {
		return entity.Run{}, runtimecontract.FileReadPageReceipt{}, errs.ErrNotFound
	}
	return run, page, nil
}

// readVerifiedRunFilePage reads only an exact versioned slice and checks its length, digest and
// text representation before returning even one byte. Empty EOF uses the canonical empty hash.
// readVerifiedRunFilePage читает точный фрагмент версии и проверяет длину, дайджест и текстовое
// представление до выдачи байтов. Пустой конец файла проверяется по дайджесту пустого текста.
func (repository *Repository) readVerifiedRunFilePage(ctx context.Context, object objectstorage.Receipt, page runtimecontract.FileReadPageReceipt) (io.ReadCloser, error) {
	length := page.NextOffsetBytes - page.OffsetBytes
	var data []byte
	if length > 0 {
		reader, ok := repository.objects.(objectstorage.RangeReader)
		if !ok {
			return nil, objectstorage.ErrUnavailable
		}
		request := objectstorage.RangeRead{Object: object, Offset: page.OffsetBytes, Length: length, Digest: page.ChunkDigest}
		if err := request.Validate(); err != nil {
			return nil, objectstorage.ErrNotFound
		}
		var err error
		data, err = reader.ReadRange(ctx, request)
		if err != nil {
			return nil, err
		}
	} else {
		if object.VersionID == "" || object.VersionID == "null" {
			return nil, objectstorage.ErrNotFound
		}
		current, err := repository.objects.Head(ctx, object.Key, object.VersionID)
		if err != nil {
			return nil, err
		}
		if current != object {
			return nil, objectstorage.ErrConflict
		}
	}
	digest := sha256.Sum256(data)
	if int64(len(data)) != length || "sha256:"+hex.EncodeToString(digest[:]) != page.ChunkDigest ||
		!utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return nil, objectstorage.ErrConflict
	}
	return io.NopCloser(bytes.NewReader(data)), nil
}
