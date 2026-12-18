package managedworkspace

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"strings"
	"unicode"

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
		media, ok := runtimecontract.NormalizeDocumentMediaType(attachment.Name, attachment.MediaType)
		digest, err := hex.DecodeString(attachment.SHA256)
		if !ok || strings.ContainsFunc(attachment.Name, unicode.IsControl) ||
			len(attachment.Ref) < 8 || len(attachment.Ref) > 128 || !strings.HasPrefix(attachment.Ref, "art_") ||
			err != nil || len(digest) != sha256.Size || hex.EncodeToString(digest) != attachment.SHA256 ||
			attachment.SizeBytes < 1 || attachment.SizeBytes > runtimecontract.MaximumSessionDeliveryAttachmentBytes-total {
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
			MediaType: media, SHA256: attachment.SHA256, SizeBytes: attachment.SizeBytes,
		})
	}
	return files, nil
}

// PrepareSessionDelivery serializes publication with commands and file tools. A fresh exact
// owner check permits copying but never substitutes for the subsequent model authorization.
// PrepareSessionDelivery исключает одновременную запись командами и файловыми инструментами.
// Свежая адресная проверка разрешает копирование и не заменяет последующую авторизацию модели.
func (handler *Handler) PrepareSessionDelivery(ctx context.Context, intent runtimecontract.SessionDeliveryIntent,
	authorize func(context.Context, runtimecontract.RunnerInput, runtimecontract.SessionDeliveryAccessRequest) (bool, error)) (string, error) {
	// unavailable reports a file failure separately from an explicit owner denial.
	// unavailable отделяет ошибку размещения файла от явного отказа владельца.
	const unavailable = "ATTACHMENT_UNAVAILABLE"
	input := handler.store.input
	files, err := DeliveryManifest(intent)
	if err != nil || input.SessionRef == "" || input.SessionRef != intent.SessionRef || authorize == nil {
		return unavailable, nil
	}
	for i, file := range files {
		path, ok := runtimecontract.ManagedWorkspacePath(input, file.Path)
		content := intent.Attachments[i].Content
		hash := sha256.Sum256(content)
		if !ok || path != file.CommandPath || int64(len(content)) != file.SizeBytes || hex.EncodeToString(hash[:]) != file.SHA256 {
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
	allowed, err := authorize(ctx, input, check)
	if err != nil {
		return "", err
	}
	if !allowed {
		return "ATTACHMENT_ACCESS_DENIED", nil
	}
	if handler.closed.Load() || handler.store.installDelivery(ctx, intent) != nil {
		return unavailable, nil
	}
	return "", nil
}

// installDelivery keeps quota accounting and no-replace publication under the same workspace
// lock. Replays verify the entire existing directory and never repair or replace an edited file.
// installDelivery учитывает квоту и публикует без замены под общей блокировкой. Повтор сверяет
// весь существующий каталог и не исправляет либо заменяет изменённые файлы.
func (store *fileStore) installDelivery(ctx context.Context, intent runtimecontract.SessionDeliveryIntent) error {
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
		return store.verifyDelivery(ctx, parent, target, intent.Attachments)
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
			return io.NopCloser(bytes.NewReader(attachment.Content)), nil
		}}
		if store.stageLeaf(ctx, parent, stage, &file) != nil || file.SHA256 != attachment.SHA256 {
			return errFiles
		}
	}
	if ctx.Err() != nil || unix.Renameat2(parent, stage, parent, target, unix.RENAME_NOREPLACE) != nil {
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
		data, err := store.readAt(fd, a.Name)
		after, e := resultMetadata(fd, a.Name)
		if err != nil || e != nil || !sameFileMetadata(info, after) || !bytes.Equal(data, a.Content) {
			return errFiles
		}
	}
	after, err := resultMetadata(parent, target)
	if err != nil || !sameFileMetadata(before, after) {
		return errFiles
	}
	return nil
}
