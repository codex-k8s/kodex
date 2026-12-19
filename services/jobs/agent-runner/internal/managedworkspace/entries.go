package managedworkspace

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"strings"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"golang.org/x/sys/unix"
)

// changeEntry edits a single child under the writer fence. No intermediate directory is
// created while resolving a delete. The last owner check follows any expensive hashing.
// changeEntry меняет один объект под общей блокировкой записи. Удаление никогда не создаёт
// промежуточные каталоги. После долгого подсчёта хеша допуск проверяется повторно.
func (handler *Handler) changeEntry(ctx context.Context, id, tool, selector, expected string) error {
	store := handler.store
	p := store.input.EnvironmentPolicy.Resources.WorkspacePermissions
	if p == nil || !strings.HasPrefix(selector, "work/") {
		return errFiles
	}
	lock, base, relative, err := store.lock(ctx, selector)
	if err != nil {
		return errFiles
	}
	defer lock.Close()
	defer base.Close()
	parent, name, err := store.parent(int(base.Fd()), relative, 0)
	if err != nil {
		return errFiles
	}
	defer parent.Close()
	fd := int(parent.Fd())
	admitted := func() bool {
		return handler.authorize(ctx, id+"-commit") == nil && !handler.closed.Load() && ctx.Err() == nil
	}
	switch tool {
	case runtimecontract.WorkspaceToolMkdir:
		if !p.Create || expected != "" {
			return errFiles
		}
		count, _, err := store.totalUsage(ctx, int(lock.Fd()))
		if err != nil || count >= store.input.WorkspacePolicy.MaximumFileCount || !admitted() || unix.Mkdirat(fd, name, 0o2770) != nil {
			return errFiles
		}
		child, err := store.openDirectory(fd, name)
		if err != nil {
			return errFiles
		}
		defer unix.Close(child)
		if unix.Fchmod(child, 0o2770) != nil {
			return errFiles
		}
	case runtimecontract.WorkspaceToolRemove:
		if !p.Remove {
			return errFiles
		}
		before, err := resultMetadata(fd, name)
		if err != nil || before.Gid != store.group || before.Uid != store.runnerUID && before.Uid != store.writerUID || before.Mode&0o002 != 0 {
			return errFiles
		}
		flags := 0
		switch before.Mode & unix.S_IFMT {
		case unix.S_IFDIR:
			if expected != "EMPTY_DIRECTORY" {
				return errFiles
			}
			flags = unix.AT_REMOVEDIR
		case unix.S_IFREG:
			if before.Nlink != 1 || before.Size < 0 || before.Size > store.input.WorkspacePolicy.MaximumWritableBytes || len(expected) != 64 {
				return errFiles
			}
			src, err := (resultSource{parent: fd, key: name, before: before}).open()
			if err != nil {
				return errFiles
			}
			sum := sha256.New()
			size, err := io.Copy(sum, io.LimitReader(resultCopyReader{ctx, src}, before.Size+1))
			if src.Close() != nil || err != nil || size != before.Size || hex.EncodeToString(sum.Sum(nil)) != expected {
				return errFiles
			}
		default:
			return errFiles
		}
		if !admitted() {
			return errFiles
		}
		current, err := resultMetadata(fd, name)
		if err != nil || !sameFileMetadata(current, before) || unix.Unlinkat(fd, name, flags) != nil {
			return errFiles
		}
	default:
		return errFiles
	}
	if unix.Fsync(fd) != nil {
		return errFiles
	}
	return nil
}
