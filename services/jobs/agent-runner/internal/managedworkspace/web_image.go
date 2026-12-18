package managedworkspace

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path"
	"strings"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/jobs/agent-runner/internal/filetransfer"
	"golang.org/x/sys/unix"
)

// WebImageCall hands the private controller stream to one admitted workspace operation.
// WebImageCall передаёт поток закрытого канала контроллера одной разрешённой операции записи.
type WebImageCall func(context.Context, runtimecontract.RunnerInput, string) (filetransfer.WebImage, error)

// pendingImage keeps the exact newly created inode fenced until the final owner and activity
// checks have settled. A failed operation may remove only the file it installed.
// pendingImage удерживает блокировку до итоговой проверки прав и учёта вызова.
// В случае ошибки можно удалить только установленный этой операцией файл.
type pendingImage struct {
	lock, parent *os.File
	identity     unix.Stat_t
	name         string
}

// sameFile requires the original single-link regular file, including its verified length.
// sameFile проверяет узел исходного обычного файла, отсутствие ссылок и проверенную длину.
func (image *pendingImage) sameFile(current unix.Stat_t) bool {
	return current.Dev == image.identity.Dev && current.Ino == image.identity.Ino && current.Nlink == 1 && current.Size == image.identity.Size && current.Mode&unix.S_IFMT == unix.S_IFREG
}

// finish releases the writer lock after commit or verified rollback. Failure to establish the
// same inode closes further admission instead of deleting a possible replacement.
// finish освобождает блокировку после успеха или проверенного отката. При несовпадении
// файла дальнейшая работа останавливается без удаления возможной подмены.
func (image *pendingImage) finish(commit bool) bool {
	defer image.lock.Close()
	if image.parent == nil {
		return true
	}
	defer image.parent.Close()
	if image.name == "" {
		return true
	}
	fd := int(image.parent.Fd())
	current, err := resultMetadata(fd, image.name)
	if err != nil || !image.sameFile(current) {
		return false
	}
	return commit || unix.Unlinkat(fd, image.name, 0) == nil && unix.Fsync(fd) == nil
}

// imageMedia maps only supported raster extensions to their exact response types.
// imageMedia сопоставляет только допустимые растровые расширения точным типам ответа.
func imageMedia(selector string) string {
	switch strings.ToLower(path.Ext(selector)) {
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".png":
		return "image/png"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	default:
		return ""
	}
}

// saveImage passes only a canonical authorized URL to the private callback. The prefix read
// for signature verification rejoins the stream before the bounded copy and digest check.
// saveImage передаёт закрытому каналу только канонический разрешённый адрес. Прочитанный
// для проверки сигнатуры префикс возвращается в поток перед записью и сверкой хеша.
func (handler *Handler) saveImage(ctx context.Context, id, selector, raw string, pending *pendingImage) (string, error) {
	input := handler.store.input
	target, err := runtimecontract.ParseRuntimeWebReadURL(raw)
	if handler.openImage == nil || !runtimecontract.RuntimeWebImageAvailable(input) || err != nil ||
		!runtimecontract.RuntimeWebAccessAllowsGET(input.EnvironmentPolicy.Network.WebAccess, target) {
		return "", filetransfer.ErrImageDenied
	}
	if !strings.HasPrefix(selector, "work/") || strings.Contains(selector, "/.") || imageMedia(selector) == "" {
		return "", filetransfer.ErrImageFormat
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
	image, err := handler.openImage(ctx, input, target.String())
	if err != nil {
		return "", err
	}
	if image.Body == nil {
		return "", errFiles
	}
	defer func() {
		if image.Body != nil {
			_ = image.Body.Close()
		}
	}()
	if image.Size < 1 || image.Size > runtimecontract.MaxWebImageBytes || len(image.Digest) != 64 || image.MediaType != imageMedia(selector) {
		return "", filetransfer.ErrImageFormat
	}
	prefix := make([]byte, min(image.Size, 512))
	if _, err = io.ReadFull(image.Body, prefix); err != nil || http.DetectContentType(prefix) != image.MediaType {
		return "", filetransfer.ErrImageFormat
	}
	source := runtimecontract.RunnerArtifact{FileName: path.Base(selector), MediaType: image.MediaType, SizeBytes: image.Size, SHA256: image.Digest, Open: func() (io.ReadCloser, error) {
		stream := struct {
			io.Reader
			io.Closer
		}{io.MultiReader(bytes.NewReader(prefix), image.Body), image.Body}
		image.Body = nil
		return stream, nil
	}}
	return handler.store.writeUnderLock(ctx, lock, base, selector, relative, source, "ABSENT", func() bool {
		return !handler.closed.Load() && handler.authorize(ctx, id+"-publish") == nil
	}, pending)
}
