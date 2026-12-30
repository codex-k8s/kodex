package managedworkspace

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"io"
	"os"
	"strings"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"golang.org/x/sys/unix"
)

// maximumGitBundle bounds inline transfer before base64 encoding on each side of the callback.
// maximumGitBundle ограничивает объём перед кодированием base64 с обеих сторон вызова.
const maximumGitBundle = 32 << 10

// gitCommand discards process diagnostics and fences the entire handler on unknown execution.
// gitCommand скрывает диагностику процесса и закрывает обработчик при неизвестном исходе.
func (handler *Handler) gitCommand(ctx context.Context, req ExecutorRequest) (string, error) {
	input := handler.store.input
	req.Action, req.Binding = "RUN", input.InputDigest
	req.TimeoutSeconds = min(maximumCommandSeconds, input.EnvironmentPolicy.Resources.CommandTimeoutSeconds())
	if ctx.Err() != nil || handler.closed.Load() || !runtimecontract.RuntimeWorkspaceCommandAllowed(input, req.Command) || !validCommandArguments(req) {
		return "", errGit
	}
	result, err := handler.execute(ctx, req)
	if err == errCommandStart || err == errCommandConnect {
		return "", err
	}
	if err != nil || result.Status == "UNKNOWN" {
		handler.closed.Store(true)
		return "", errCommandUnknown
	}
	if result.Status != "SUCCEEDED" || result.ExitCode != 0 || result.Truncated || ctx.Err() != nil {
		return "", errGit
	}
	return strings.TrimSpace(result.Output), nil
}

// localGit confines Git to file transport and disables hooks, replacement refs and submodules.
// localGit ограничивает Git файловым транспортом и отключает хуки, подмену ссылок и подмодули.
func (handler *Handler) localGit(ctx context.Context, directory string, args ...string) (string, error) {
	fixed := []string{"--no-replace-objects", "-c", "core.hooksPath=/dev/null", "-c", "protocol.allow=never", "-c", "protocol.file.allow=always", "-c", "submodule.recurse=false", "-c", "gc.auto=0"}
	return handler.gitCommand(ctx, ExecutorRequest{Directory: directory, Command: "git", Arguments: append(fixed, args...)})
}

// gitCheckHead requires a local working branch at the supplied commit before publication.
// gitCheckHead требует локальную рабочую ветку на указанном коммите до публикации.
func (handler *Handler) gitCheckHead(ctx context.Context, g gitRequest) error {
	head, err := handler.localGit(ctx, g.Directory, "rev-parse", "--verify", "refs/heads/"+g.Branch+"^{commit}")
	if err != nil || head != g.Head {
		return errGit
	}
	return nil
}

// gitBundle exports only the commits after base. The owner independently checks the pack,
// exact remote refs, protected branches and fast-forward before making any change.
// gitBundle экспортирует только коммиты после базы. Владелец отдельно проверяет пакет,
// точные удалённые ссылки, защиту веток и прямую перемотку до изменения.
func (handler *Handler) gitBundle(ctx context.Context, g gitRequest) (string, error) {
	lock, base, _, err := handler.store.lock(ctx, g.Directory)
	if err != nil {
		return "", errGit
	}
	defer lock.Close()
	defer base.Close()
	if handler.gitCheckHead(ctx, g) != nil {
		return "", errGit
	}
	for _, ancestor := range []string{g.Base, g.Old} {
		if ancestor != gitZero {
			if _, err := handler.localGit(ctx, g.Directory, "merge-base", "--is-ancestor", ancestor, g.Head); err != nil {
				return "", errGit
			}
		}
	}
	temp := ".git-export-" + rand.Text()
	fd := int(base.Fd())
	defer unix.Unlinkat(fd, temp, 0)
	if _, err := handler.localGit(ctx, g.Directory, "bundle", "create", "../"+temp, "refs/heads/"+g.Branch, "^"+g.Base); err != nil {
		return "", errGit
	}
	raw, err := handler.store.readAt(fd, temp)
	if err != nil || len(raw) == 0 || len(raw) > maximumGitBundle || handler.gitCheckHead(ctx, g) != nil {
		return "", errGit
	}
	return base64.StdEncoding.EncodeToString(raw), nil
}

// gitFetch verifies the single branch advertised in a bundle before making it available.
// A new checkout is published atomically. An existing checkout retains its current branch.
// gitFetch сверяет единственную ветку пакета до публикации. Новая копия появляется атомарно.
// В существующей копии сохраняется текущая локальная ветка.
func (handler *Handler) gitFetch(ctx context.Context, g gitRequest, encoded string) error {
	if encoded == "" || len(encoded) > base64.StdEncoding.EncodedLen(maximumGitBundle) {
		return errGit
	}
	raw, err := base64.StdEncoding.Strict().DecodeString(encoded)
	if err != nil || len(raw) > maximumGitBundle || base64.StdEncoding.EncodeToString(raw) != encoded {
		return errGit
	}
	lock, base, dest, err := handler.store.lock(ctx, g.Directory)
	if err != nil {
		return errGit
	}
	defer lock.Close()
	defer base.Close()
	fd := int(base.Fd())
	temp := ".git-import-" + rand.Text()
	source := runtimecontract.RunnerArtifact{FileName: temp, SizeBytes: int64(len(raw)), Open: func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(raw)), nil }}
	if _, err := handler.store.writeUnderLock(ctx, lock, base, "work/"+temp, temp, source, "ABSENT", nil, nil); err != nil {
		return errGit
	}
	defer unix.Unlinkat(fd, temp, 0)
	ref := "refs/heads/" + g.Branch
	heads, err := handler.localGit(ctx, "work", "bundle", "list-heads", temp)
	if err != nil || heads != g.Head+" "+ref {
		return errGit
	}
	_, err = resultMetadata(fd, dest)
	if err == nil {
		dir, e := handler.store.openDirectory(fd, dest+"/.git")
		if e != nil {
			return errGit
		}
		unix.Close(dir)
		if _, err = handler.localGit(ctx, g.Directory, "fetch", "--no-tags", "--no-write-fetch-head", "--no-recurse-submodules", "../"+temp, ref+":refs/remotes/kodex/"+g.Branch); err != nil {
			return errGit
		}
		head, e := handler.localGit(ctx, g.Directory, "rev-parse", "--verify", "refs/remotes/kodex/"+g.Branch+"^{commit}")
		if e != nil || head != g.Head {
			return errGit
		}
		_, _, err = handler.store.totalUsage(ctx, int(lock.Fd()))
		return err
	}
	if !errors.Is(err, unix.ENOENT) {
		return errGit
	}
	stage := ".git-stage-" + rand.Text()
	root, err := os.OpenRoot(handler.store.root)
	if err != nil {
		return errGit
	}
	defer root.Close()
	if unix.Mkdirat(fd, stage, 0o770) != nil {
		return errGit
	}
	defer func() {
		if root.RemoveAll("work/"+stage) != nil {
			handler.closed.Store(true)
		}
	}()
	if unix.Fchmodat(fd, stage, 0o2770, 0) != nil {
		return errGit
	}
	if _, err := handler.localGit(ctx, "work", "clone", "--quiet", "--single-branch", "--no-tags", "--no-local", "--branch", g.Branch, "./"+temp, stage); err != nil {
		return errGit
	}
	if _, err := handler.localGit(ctx, "work/"+stage, "remote", "remove", "origin"); err != nil {
		return errGit
	}
	head, err := handler.localGit(ctx, "work/"+stage, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil || head != g.Head {
		return errGit
	}
	if _, _, err := handler.store.totalUsage(ctx, int(lock.Fd())); err != nil || ctx.Err() != nil || handler.closed.Load() {
		return errGit
	}
	if unix.Renameat2(fd, stage, fd, dest, unix.RENAME_NOREPLACE) != nil || unix.Fsync(fd) != nil {
		return errGit
	}
	return nil
}
