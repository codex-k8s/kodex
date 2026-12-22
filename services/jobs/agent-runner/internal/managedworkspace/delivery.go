package managedworkspace

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"strings"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"golang.org/x/sys/unix"
)

// DeliveryFile carries only owner-pinned metadata and the two selectors of the same workspace file.
// DeliveryFile содержит только закреплённые владельцем метаданные и два пути к одному рабочему файлу.
type DeliveryFile struct {
	Ref         string `json:"ref"`
	Path        string `json:"working_copy_path"`
	CommandPath string `json:"command_path"`
	MediaType   string `json:"media_type"`
	SHA256      string `json:"sha256"`
	SizeBytes   int64  `json:"size_bytes"`
}

// deliveryDirectory derives a single component from the owner's validated native ID, stable across retries.
// deliveryDirectory выводит устойчивое при повторе имя каталога из проверенного владельцем native ID.
func deliveryDirectory(id string) string { return "delivery-" + id }

// DeliveryManifest checks the exact metadata and binds the prompt to ordered paths, sizes and
// digests. It never interprets document bytes or derives a filesystem path from a free-form ref.
// DeliveryManifest проверяет метаданные и связывает запрос с упорядоченными путями, размерами
// и хешами. Байты документа не разбираются, произвольный идентификатор не попадает в путь.
func DeliveryManifest(intent runtimecontract.SessionDeliveryIntent) ([]DeliveryFile, error) {
	if !runtimecontract.ValidSessionDeliveryNativeID(intent.NativeID) || len(intent.Attachments) == 0 || len(intent.Attachments) > runtimecontract.MaximumSessionDeliveryAttachments {
		return nil, errFiles
	}
	var total int64
	files := make([]DeliveryFile, 0, len(intent.Attachments))
	for i, attachment := range intent.Attachments {
		if !attachment.Valid() || attachment.SizeBytes > runtimecontract.MaximumSessionDeliveryAttachmentBytes-total {
			return nil, errFiles
		}
		for _, previous := range intent.Attachments[:i] {
			if attachment.Ref == previous.Ref || strings.EqualFold(attachment.Name, previous.Name) {
				return nil, errFiles
			}
		}
		total += attachment.SizeBytes
		selector := "work/" + deliveryDirectory(intent.NativeID) + "/" + attachment.Name
		files = append(files, DeliveryFile{
			Ref: attachment.Ref, Path: selector, CommandPath: runtimecontract.RuntimeWorkspaceRoot + "/" + selector,
			MediaType: attachment.MediaType, SHA256: attachment.SHA256, SizeBytes: attachment.SizeBytes,
		})
	}
	return files, nil
}

// deliveryOpener fetches only the pinned file, returning a stream owned by the workspace writer.
// deliveryOpener получает точную версию файла. Поток закрывает исполнитель записи.
type deliveryOpener func(context.Context, runtimecontract.RunnerInput, runtimecontract.SessionDeliveryArtifactBinding) (io.ReadCloser, error)

// PrepareSessionDelivery serializes publication with commands and file tools. A fresh exact
// owner check permits copying but never substitutes for the subsequent model authorization.
// PrepareSessionDelivery исключает одновременную запись командами и файловыми инструментами.
// Свежая адресная проверка разрешает копирование и не заменяет последующую авторизацию модели.
func (handler *Handler) PrepareSessionDelivery(ctx context.Context, intent runtimecontract.SessionDeliveryIntent,
	authorize func(context.Context, runtimecontract.RunnerInput, runtimecontract.SessionDeliveryAccessRequest) (bool, error), open deliveryOpener) (string, error) {
	// unavailable reports a file failure separately from an explicit owner denial.
	// unavailable отделяет ошибку размещения файла от явного отказа владельца.
	const unavailable = "ATTACHMENT_UNAVAILABLE"
	input := handler.store.input
	files, err := DeliveryManifest(intent)
	if err != nil || input.SessionRef == "" || input.SessionRef != intent.SessionRef || authorize == nil || open == nil {
		return unavailable, nil
	}
	if !input.EnvironmentPolicy.Resources.EffectiveWorkspacePermissions().Read {
		return "ATTACHMENT_ACCESS_DENIED", nil
	}
	for i, file := range files {
		path, ok := runtimecontract.ManagedWorkspacePath(input, file.Path)
		binding := runtimecontract.SessionDeliveryArtifactBinding{DeliveryRef: intent.Ref, ClaimToken: intent.ClaimToken, NativeID: intent.NativeID, Attachment: intent.Attachments[i]}
		if !ok || path != file.CommandPath || !binding.Valid() {
			return unavailable, nil
		}
	}
	select {
	case handler.gate <- struct{}{}:
		defer func() { <-handler.gate }()
	case <-ctx.Done():
		return "", ctx.Err()
	}
	if handler.closed.Load() || handler.authorize(ctx, "delivery-"+rand.Text()) != nil {
		return "", errFiles
	}
	check := runtimecontract.SessionDeliveryAccessRequest{Purpose: "MODEL", NativeIDs: []string{intent.NativeID}}
	// denied is local to this batch, so unrelated file errors cannot be mistaken for revocation.
	// denied действует только в этой партии и отличает отзыв доступа от файловых ошибок.
	denied := errors.New("session delivery authorization denied")
	// permit revalidates the native message before opening a stream and again before publication.
	// permit повторно проверяет сообщение перед получением потока и перед публикацией.
	permit := func() error {
		if handler.closed.Load() || ctx.Err() != nil {
			return errFiles
		}
		allowed, err := authorize(ctx, input, check)
		if err != nil {
			return err
		}
		if !allowed {
			return denied
		}
		return nil
	}
	if err = permit(); err == nil {
		err = handler.store.installDelivery(ctx, intent, open, permit)
	}
	switch {
	case ctx.Err() != nil:
		return "", ctx.Err()
	case errors.Is(err, denied):
		return "ATTACHMENT_ACCESS_DENIED", nil
	case errors.Is(err, errFiles):
		return unavailable, nil
	default:
		return "", err
	}
}

// installDelivery keeps quota accounting and no-replace publication under the same workspace
// lock. Replays verify the entire existing directory and never repair or replace an edited file.
// installDelivery учитывает квоту и публикует без замены под общей блокировкой. Повтор сверяет
// весь существующий каталог и не исправляет либо заменяет изменённые файлы.
func (store *fileStore) installDelivery(ctx context.Context, intent runtimecontract.SessionDeliveryIntent, open deliveryOpener, permit func() error) error {
	lock, work, _, err := store.lock(ctx, "work")
	if err != nil {
		return errFiles
	}
	defer lock.Close()
	defer work.Close()
	parent := int(work.Fd())
	target := deliveryDirectory(intent.NativeID)
	used, size, err := store.totalUsage(ctx, int(lock.Fd()))
	if err != nil {
		return errFiles
	}
	if _, err := resultMetadata(parent, target); err == nil {
		if err := store.verifyDelivery(ctx, parent, target, intent.Attachments); err != nil {
			return err
		}
		return permit()
	} else if !errors.Is(err, unix.ENOENT) || intent.ReadbackOnly && !store.input.WorkMessagePump {
		return errFiles
	}
	for _, attachment := range intent.Attachments {
		size += attachment.SizeBytes
	}
	if used+1+int64(len(intent.Attachments)) > store.input.WorkspacePolicy.MaximumFileCount || size > store.input.WorkspacePolicy.MaximumWritableBytes || ctx.Err() != nil {
		return errFiles
	}
	stage := stagingPrefix + rand.Text()
	if unix.Mkdirat(parent, stage, 0o700) != nil {
		return errFiles
	}
	fd, err := store.openDirectory(parent, stage)
	if err != nil {
		_ = unix.Unlinkat(parent, stage, unix.AT_REMOVEDIR)
		return errFiles
	}
	defer unix.Close(fd)
	installed := false
	defer func() {
		if !installed {
			for _, attachment := range intent.Attachments {
				_ = unix.Unlinkat(fd, attachment.Name, 0)
			}
			_ = unix.Unlinkat(parent, stage, unix.AT_REMOVEDIR)
		}
	}()
	for _, attachment := range intent.Attachments {
		file := runtimecontract.RunnerArtifact{FileName: attachment.Name, SizeBytes: attachment.SizeBytes, Open: func() (io.ReadCloser, error) {
			return open(ctx, store.input, runtimecontract.SessionDeliveryArtifactBinding{
				DeliveryRef: intent.Ref, ClaimToken: intent.ClaimToken, NativeID: intent.NativeID, Attachment: attachment,
			})
		}}
		if writeStagedLeaf(ctx, fd, &file) != nil || file.SHA256 != attachment.SHA256 {
			return errFiles
		}
	}
	if err := permit(); err != nil {
		return err
	}
	if ctx.Err() != nil || unix.Fchmod(fd, 0o2750) != nil || unix.Fsync(fd) != nil ||
		ctx.Err() != nil || unix.Renameat2(parent, stage, parent, target, unix.RENAME_NOREPLACE) != nil {
		return errFiles
	}
	installed = true
	if unix.Fsync(parent) != nil {
		return errFiles
	}
	return store.verifyDelivery(ctx, parent, target, intent.Attachments)
}

// verifyDelivery rejects mismatched names, foreign ownership, aliases and changed bytes before
// the provider receives a path. Exclusive runner ownership keeps the command group read-only.
// verifyDelivery до выдачи пути исключает лишние имена, чужие файлы, ссылки и изменение байтов.
// Группа, запускающая команды, получает только чтение принадлежащих исполнителю файлов.
func (store *fileStore) verifyDelivery(ctx context.Context, parent int, target string, attachments []runtimecontract.SessionDeliveryAttachment) error {
	fd, err := store.openDirectory(parent, target)
	if err != nil {
		return errFiles
	}
	dir := os.NewFile(uintptr(fd), "session-delivery")
	defer dir.Close()
	var before unix.Stat_t
	if unix.Fstat(fd, &before) != nil || before.Uid != store.runnerUID || before.Mode&0o7777 != 0o2750 {
		return errFiles
	}
	names, err := dir.Readdirnames(len(attachments) + 1)
	if err != nil && !errors.Is(err, io.EOF) || len(names) != len(attachments) {
		return errFiles
	}
	for _, a := range attachments {
		info, err := resultMetadata(fd, a.Name)
		if ctx.Err() != nil || err != nil || info.Mode&unix.S_IFMT != unix.S_IFREG || info.Mode&0o7777 != 0o640 || info.Uid != store.runnerUID || info.Nlink != 1 || info.Size != a.SizeBytes {
			return errFiles
		}
		err = store.checkDeliveryFile(ctx, fd, a, info)
		after, e := resultMetadata(fd, a.Name)
		if err != nil || e != nil || !sameFileMetadata(info, after) {
			return errFiles
		}
	}
	after, err := resultMetadata(parent, target)
	if err != nil || !sameFileMetadata(before, after) {
		return errFiles
	}
	return nil
}

// checkDeliveryFile compares the descriptor and hash without loading a potentially large file into memory.
// checkDeliveryFile сверяет открытый файл и его хеш без загрузки крупного вложения в память.
func (store *fileStore) checkDeliveryFile(ctx context.Context, parent int, a runtimecontract.SessionDeliveryAttachment, info unix.Stat_t) error {
	fd, err := unix.Openat2(parent, a.Name, &unix.OpenHow{Flags: unix.O_RDONLY | unix.O_NONBLOCK | unix.O_CLOEXEC, Resolve: unix.RESOLVE_BENEATH | unix.RESOLVE_NO_SYMLINKS | unix.RESOLVE_NO_XDEV})
	if err != nil {
		return errFiles
	}
	file := os.NewFile(uintptr(fd), "session-delivery-file")
	defer file.Close()
	var current unix.Stat_t
	if unix.Fstat(fd, &current) != nil || current.Gid != store.group || !sameFileMetadata(current, info) {
		return errFiles
	}
	hash := sha256.New()
	n, err := io.Copy(hash, io.LimitReader(resultCopyReader{ctx, file}, a.SizeBytes+1))
	if err != nil || n != a.SizeBytes || hex.EncodeToString(hash.Sum(nil)) != a.SHA256 ||
		ctx.Err() != nil || unix.Fstat(fd, &current) != nil || !sameFileMetadata(current, info) {
		return errFiles
	}
	return nil
}
