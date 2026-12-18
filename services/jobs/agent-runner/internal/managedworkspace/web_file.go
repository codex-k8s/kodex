package managedworkspace

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"strings"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/jobs/agent-runner/internal/filetransfer"
	"golang.org/x/sys/unix"
)

// WebFileCall hands the private controller stream to one admitted workspace operation.
// WebFileCall передаёт поток закрытого канала контроллера одной разрешённой операции записи.
type WebFileCall func(context.Context, runtimecontract.RunnerInput, string, ...string) (filetransfer.WebFile, error)

// pendingDownload keeps the exact newly created inode fenced until the final owner and activity
// checks have settled. A failed operation may remove only the file it installed.
// pendingDownload удерживает блокировку до итоговой проверки прав и учёта вызова.
// В случае ошибки можно удалить только установленный этой операцией файл.
type pendingDownload struct {
	open         func() (filetransfer.WebFile, error)
	lock, parent *os.File
	identity     unix.Stat_t
	name         string
}

// sameFile requires the original single-link regular file, including its verified length.
// sameFile проверяет узел исходного обычного файла, отсутствие ссылок и проверенную длину.
func (pending *pendingDownload) sameFile(current unix.Stat_t) bool {
	return current.Dev == pending.identity.Dev && current.Ino == pending.identity.Ino && current.Nlink == 1 && current.Size == pending.identity.Size && current.Mode&unix.S_IFMT == unix.S_IFREG
}

// finish releases the writer lock after commit or verified rollback. Failure to establish the
// same inode closes further admission instead of deleting a possible replacement.
// finish освобождает блокировку после успеха или проверенного отката. При несовпадении
// файла дальнейшая работа останавливается без удаления возможной подмены.
func (pending *pendingDownload) finish(commit bool) bool {
	defer pending.lock.Close()
	if pending.parent == nil {
		return true
	}
	defer pending.parent.Close()
	if pending.name == "" {
		return true
	}
	fd := int(pending.parent.Fd())
	current, err := resultMetadata(fd, pending.name)
	if err != nil || !pending.sameFile(current) {
		return false
	}
	return commit || unix.Unlinkat(fd, pending.name, 0) == nil && unix.Fsync(fd) == nil
}

// download creates only a new regular file in work after local and current owner checks.
// The writer gate remains held until the final owner and activity acknowledgements.
// download создаёт только новый обычный файл в work после местной проверки и допуска владельца.
// Блокировка записи сохраняется до итогового подтверждения владельца и регистрации операции.
func (handler *Handler) download(ctx context.Context, id, selector, raw string, pending *pendingDownload) (string, error) {
	input := handler.store.input
	target, err := runtimecontract.ParsePublicWebURL(raw)
	if handler.openWebFile == nil || !runtimecontract.RuntimeWebDownloadAvailable(input) || err != nil || !runtimecontract.RuntimeWebAccessAllowsGET(input.EnvironmentPolicy.Network.WebAccess, target) {
		return "", filetransfer.ErrDownloadDenied
	}
	if !strings.HasPrefix(selector, "work/") || strings.Contains(selector, "/.") {
		return "", errFiles
	}
	lock, base, relative, err := handler.store.lock(ctx, selector)
	if err != nil {
		return "", errFiles
	}
	pending.lock = lock
	defer base.Close()
	if _, err := resultMetadata(int(base.Fd()), relative); !errors.Is(err, unix.ENOENT) || ctx.Err() != nil || handler.closed.Load() {
		return "", errFiles
	}
	pending.open = func() (filetransfer.WebFile, error) { return handler.openWebFile(ctx, input, target.String()) }
	return handler.store.writeUnderLock(ctx, lock, base, selector, relative, runtimecontract.RunnerArtifact{}, "ABSENT", func() bool {
		return !handler.closed.Load() && handler.authorize(ctx, id+"-publish") == nil
	}, pending)
}

// copy limits unknown-length bodies by remaining space and accepts only a matching final digest.
// copy ограничивает поток неизвестной длины остатком квоты и проверяет завершающий хеш.
func (pending *pendingDownload) copy(ctx context.Context, dst io.Writer, remaining int64) (string, error) {
	if remaining < 0 || remaining > runtimecontract.RuntimeWorkspaceWritableBytes || ctx.Err() != nil {
		return "", errFiles
	}
	source, err := pending.open()
	if err != nil {
		return "", err
	}
	if source.Body == nil {
		return "", errFiles
	}
	h := sha256.New()
	limited := &io.LimitedReader{R: resultCopyReader{ctx, source.Body}, N: remaining}
	_, err = io.Copy(io.MultiWriter(dst, h), limited)
	if err == nil && limited.N == 0 {
		var extra [1]byte
		if _, e := io.ReadFull(limited.R, extra[:]); e != io.EOF {
			err = errFiles
		}
	}
	digest := hex.EncodeToString(h.Sum(nil))
	if source.Body.Close() != nil || err != nil || ctx.Err() != nil || source.Digest == nil || source.Digest() != digest {
		return "", errFiles
	}
	return digest, nil
}
