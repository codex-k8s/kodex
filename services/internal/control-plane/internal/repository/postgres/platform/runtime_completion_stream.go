package platform

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"slices"

	"github.com/codex-k8s/kodex/libs/go/objectstorage"
	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/artifactpolicy"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"golang.org/x/sys/unix"
)

// errResultBlocked signals an authoritative content refusal after the entire file was verified.
// errResultBlocked обозначает запрет содержимого после проверки всех байтов одного файла.
var errResultBlocked = errors.New("result publication denied")

// errResultArchiveFiles distinguishes a scanner file count limit from a malware verdict.
// errResultArchiveFiles отличает превышение числа элементов архива от обнаружения угрозы.
var errResultArchiveFiles = errors.New("result archive exceeds scanner file limit")

// completionManifest checks all paths, lengths and digests before accepting file bytes. A caller
// can never attach a prepared object or substitute a reader for the authenticated stream.
// completionManifest проверяет все пути, размеры и хеши до приёма содержимого. Вызывающая сторона
// не может передать подготовленный объект или подменить источник данных проверенного потока.
func completionManifest(payload command.CompleteExecutionInput) ([]runtimecontract.RunnerArtifact, error) {
	if payload.Stream == nil || len(payload.Artifacts) > runtimecontract.MaximumCompletionFiles {
		return nil, errs.ErrInvalid
	}
	files := make([]runtimecontract.RunnerArtifact, len(payload.Artifacts))
	for i, a := range payload.Artifacts {
		if a.Prepared != nil || safeFileName(a.FileName) != a.FileName {
			return nil, errs.ErrInvalid
		}
		files[i] = runtimecontract.RunnerArtifact{FolderPath: a.FolderPath, FileName: a.FileName, MediaType: a.MediaType, SizeBytes: a.SizeBytes, SHA256: a.SHA256}
	}
	if runtimecontract.ValidateCompletionFiles(files) != nil || runtimecontract.ValidateResultTree(files, payload.Success, payload.ResultSummary) != nil {
		return nil, errs.ErrInvalid
	}
	return files, nil
}

// receiveCompletion consumes even a replay through the final EOF. Only a fresh admission can stage
// versions. Content refusals reach the owner transaction only after complete transport validation.
// receiveCompletion дочитывает до конечного EOF даже повтор. Только свежий допуск позволяет
// подготовить версии. Отказ в выдаче передаётся владельцу после полной проверки передачи.
func (repository *Repository) receiveCompletion(ctx context.Context, current scope, lease map[string]any, payload *command.CompleteExecutionInput) ([]objectstorage.Receipt, error) {
	staged := make([]objectstorage.Receipt, 0, len(payload.Artifacts))
	accepted := false
	defer func() {
		if !accepted {
			repository.cleanupPreparedObjects(ctx, staged, false)
		}
	}()
	payload.Artifacts = slices.Clone(payload.Artifacts)
	refusal := ""
	for i, a := range payload.Artifacts {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if lease == nil || refusal != "" {
			if err := consumeCompletionFile(ctx, payload.Stream, i, a, io.Discard); err != nil {
				return nil, err
			}
			continue
		}
		// Admission covers the first file. Never start another one on that earlier observation.
		// Первый файл проверен при допуске. До приёма следующего заново проверяем готовность.
		if i > 0 {
			if err := repository.requireArtifactScanner(ctx); err != nil {
				return nil, err
			}
		}
		prepared, receipt, err := repository.stageCompletionFile(ctx, current, stringMap(lease, "projectRef"), payload.Stream, i, a)
		switch err {
		case errResultBlocked:
			refusal = "RESULT_PUBLICATION_BLOCKED"
			continue
		case errResultArchiveFiles:
			refusal = "RESULT_ARCHIVE_FILE_LIMIT"
			continue
		}
		if err != nil {
			return nil, err
		}
		staged = append(staged, receipt)
		payload.Artifacts[i].Prepared = prepared
	}
	if err := payload.Stream.Finish(); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	payload.Stream = nil
	if refusal != "" {
		// Манифест и признак успеха нужны для проверки допуска и контрольной точки
		// в основной транзакции. Подготовленные объекты удалит defer.
		for i := range payload.Artifacts {
			payload.Artifacts[i].Prepared = nil
		}
		payload.PublicationRefusal = refusal
		return nil, nil
	}
	accepted = true
	return staged, nil
}

// completionWriter refuses excess bytes before they can consume the next file's disk reservation.
// completionWriter не позволяет лишним байтам занять место, выделенное под следующий файл.
type completionWriter struct {
	ctx       context.Context
	dst       io.Writer
	remaining int64
}

// Write enforces cancellation and the declared length even when the stream adapter misbehaves.
// Write соблюдает отмену и объявленную длину даже при ошибке адаптера потока.
func (writer *completionWriter) Write(data []byte) (int, error) {
	if err := writer.ctx.Err(); err != nil {
		return 0, err
	}
	if int64(len(data)) > writer.remaining {
		writer.remaining = -1
		return 0, errs.ErrInvalid
	}
	n, err := writer.dst.Write(data)
	if err != nil || n != len(data) {
		writer.remaining = -1
		return n, errs.ErrUnavailable
	}
	writer.remaining -= int64(n)
	return n, nil
}

// consumeCompletionFile hashes the complete accepted byte sequence, including discarded replays.
// consumeCompletionFile проверяет хеш всех принятых байтов, включая отброшенные данные повтора.
func consumeCompletionFile(ctx context.Context, stream command.CompletionStream, index int, artifact command.CompletedArtifact, dst io.Writer) error {
	hash := sha256.New()
	writer := &completionWriter{ctx: ctx, dst: io.MultiWriter(dst, hash), remaining: artifact.SizeBytes}
	if err := stream.WriteArtifact(index, writer); err != nil {
		return err
	}
	if writer.remaining != 0 || hex.EncodeToString(hash.Sum(nil)) != artifact.SHA256 {
		return errs.ErrInvalid
	}
	return ctx.Err()
}

// stageCompletionFile holds one unnamed file through format inspection, scanning and upload.
// No client-selected storage key or temporary path reaches the object store.
// stageCompletionFile держит один безымянный файл до окончания проверки формата, сканирования
// и загрузки. Клиент не может выбрать ключ объекта или путь временного файла.
func (repository *Repository) stageCompletionFile(ctx context.Context, current scope, projectRef string, stream command.CompletionStream, index int, a command.CompletedArtifact) (*command.PreparedArtifact, objectstorage.Receipt, error) {
	var empty objectstorage.Receipt
	fd, err := unix.Open("/tmp", unix.O_RDWR|unix.O_TMPFILE|unix.O_EXCL|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, empty, errs.ErrUnavailable
	}
	file := os.NewFile(uintptr(fd), "completion")
	defer file.Close()
	if err := consumeCompletionFile(ctx, stream, index, a, file); err != nil {
		return nil, empty, err
	}
	reader := io.NewSectionReader(file, 0, a.SizeBytes)
	verdict, err := artifactpolicy.InspectOutputReader(a.FileName, a.MediaType, reader, a.SizeBytes)
	if err != nil {
		return nil, empty, errs.ErrUnavailable
	}
	if verdict.ScanState != artifactpolicy.ScanClean {
		return nil, empty, errResultBlocked
	}
	digest := "sha256:" + a.SHA256
	scan, err := repository.scanArtifact(ctx, reader, digest, a.SizeBytes)
	if err != nil {
		return nil, empty, err
	}
	if scan.Infected {
		if scan.ArchiveFileLimit {
			return nil, empty, errResultArchiveFiles
		}
		return nil, empty, errResultBlocked
	}
	ref, err := newRef("art")
	if err != nil {
		return nil, empty, errs.ErrUnavailable
	}
	key := artifactObjectKey(current.organizationRef, current.actorRef, projectRef, ref, digest)
	receipt, err := repository.objects.Put(ctx, objectstorage.PutInput{Key: key, MediaType: verdict.MediaType, Digest: digest, SizeBytes: a.SizeBytes, Body: io.NewSectionReader(file, 0, a.SizeBytes)})
	if err != nil {
		return nil, empty, mapObjectStorageError(err)
	}
	if receipt.Key != key || receipt.VersionID == "" || receipt.Digest != digest || receipt.SizeBytes != a.SizeBytes {
		if receipt.Key == key && receipt.VersionID != "" {
			repository.cleanupPreparedObjects(ctx, []objectstorage.Receipt{receipt}, false)
		}
		return nil, empty, errs.ErrConflict
	}
	return &command.PreparedArtifact{Ref: ref, ObjectKey: key, ObjectVersion: receipt.VersionID, ObjectETag: receipt.ETag, MediaType: verdict.MediaType, Digest: receipt.Digest, SizeBytes: receipt.SizeBytes, ScanState: artifactAdmissionState(verdict.ScanState, scan), PreviewState: verdict.PreviewState, Antivirus: scan}, receipt, nil
}
