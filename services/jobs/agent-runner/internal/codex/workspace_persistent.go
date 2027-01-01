package codex

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/jobs/agent-runner/internal/model"
	workspacepolicy "github.com/codex-k8s/kodex/services/jobs/agent-runner/internal/workspace"
	"golang.org/x/sys/unix"
)

// persistentInput records a validated original and whether its untrusted working copy is absent.
// It carries no capability and is used only while the caller holds the stopped workspace lock.
// persistentInput хранит проверенный оригинал и отсутствие его недоверенной рабочей копии.
// Это не capability; запись используется только под lock остановленной рабочей области.
type persistentInput struct {
	relative string
	artifact runtimecontract.RunnerInputArtifact
	missing  bool
}

// preparePersistentWorkingTree keeps source files, edited copies and any existing guide.
// Originals are revalidated even when copies exist; any unsafe entry refuses without deleting work.
// preparePersistentWorkingTree сохраняет исходники, изменённые копии и существующий справочник.
// Оригиналы проверяются и при существующей копии; unsafe entry даёт отказ без удаления работы.
func preparePersistentWorkingTree(ctx context.Context, input model.Input, root *os.Root, directory *os.File, sourceUID uint32) error {
	receipt, err := workspacepolicy.RestoredUsage(input)
	if err != nil {
		return errWorkingDirectory
	}
	ctx = workspacepolicy.WithPrivateUsage(ctx, receipt)
	workFD := int(directory.Fd())
	var workInfo unix.Stat_t
	if input.WorkspaceStorage.ValidateForInput(input) != nil ||
		unix.Fstat(workFD, &workInfo) != nil ||
		validatePersistentTree(ctx, workFD, workFD, "", sourceUID, input.WorkspacePolicy, new(workspaceAccessUsage)) != nil {
		return errWorkingDirectory
	}
	bytes, _, entries, err := workspacepolicy.WritableUsageUnderLock(ctx, input.WorkspaceRoot, input.WorkspacePolicy)
	if err != nil {
		return errWorkingDirectory
	}
	guide := materializedWorkspaceGuide(input)
	additionalBytes, additionalEntries := int64(len(guide)), int64(1)
	if info, err := root.Lstat(workspaceGuideName); err == nil {
		if !info.Mode().IsRegular() {
			return errWorkingDirectory
		}
		guide = ""
		additionalBytes = 0
		additionalEntries = 0
	} else if !errors.Is(err, os.ErrNotExist) {
		return errWorkingDirectory
	}
	inputs := make([]persistentInput, 0, len(input.InputArtifacts))
	newDirectories := make(map[string]struct{})
	for _, artifact := range input.InputArtifacts {
		if artifact.Scope != runtimecontract.AttachmentScopeInput {
			continue
		}
		canonical, err := runtimecontract.ArtifactWorkspacePath(input.AttachmentSetRef, artifact)
		if err != nil || !strings.HasPrefix(canonical, "/workspace/input/") {
			return errWorkingDirectory
		}
		relative := strings.TrimPrefix(canonical, "/workspace/")
		if validatePersistentOriginal(input.WorkspaceRoot, relative, artifact, sourceUID) != nil {
			return errWorkingDirectory
		}
		for parent := filepath.Dir(relative); parent != "."; parent = filepath.Dir(parent) {
			info, err := root.Lstat(parent)
			if errors.Is(err, os.ErrNotExist) {
				newDirectories[parent] = struct{}{}
			} else if err != nil || !info.IsDir() || !workingInputGroupMatches(info, workInfo.Gid) {
				return errWorkingDirectory
			}
		}
		info, err := root.Lstat(relative)
		missing := errors.Is(err, os.ErrNotExist)
		if !missing && (err != nil || !info.Mode().IsRegular() || !workingInputGroupMatches(info, workInfo.Gid)) {
			return errWorkingDirectory
		}
		if missing {
			additionalBytes += artifact.SizeBytes
			additionalEntries++
		}
		inputs = append(inputs, persistentInput{relative: relative, artifact: artifact, missing: missing})
	}
	additionalEntries += int64(len(newDirectories))
	if ctx.Err() != nil || additionalBytes > input.WorkspacePolicy.MaximumWritableBytes-bytes ||
		additionalEntries > input.WorkspacePolicy.MaximumFileCount-entries {
		return errWorkingDirectory
	}
	for _, relative := range slices.Sorted(maps.Keys(newDirectories)) {
		if ctx.Err() != nil || createBoundWorkingDirectory(workFD, relative) != nil {
			return errWorkingDirectory
		}
	}
	for _, item := range inputs {
		if !item.missing {
			continue
		}
		if err := copyBoundWorkingInput(ctx, workFD, input.WorkspaceRoot, item, sourceUID); err != nil {
			return errWorkingDirectory
		}
	}
	if guide != "" {
		return publishNewWorkingFile(ctx, workFD, workspaceGuideName, 0o640, func(target *os.File) error {
			_, err := io.WriteString(target, guide)
			return err
		})
	}
	return nil
}

// workingInputGroupMatches requires the workspace group on the exact copy and its directories.
// workingInputGroupMatches требует группу workspace у точной копии и её каталогов.
func workingInputGroupMatches(info os.FileInfo, group uint32) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && stat.Gid == group && info.Mode().Perm()&0o002 == 0
}

// createBoundWorkingDirectory creates one known missing path through its pinned parent descriptor.
// The parent supplies the workspace group. Existing user directories and their modes are preserved.
// createBoundWorkingDirectory создаёт один отсутствующий каталог через закреплённый родительский
// дескриптор. Группа наследуется от родителя, прежние каталоги и их права сохраняются.
func createBoundWorkingDirectory(workFD int, relative string) error {
	parentFD, err := openWorkspaceAccessDirectory(workFD, filepath.Dir(relative))
	if err != nil {
		return errWorkingDirectory
	}
	defer unix.Close(parentFD)
	name := filepath.Base(relative)
	if unix.Mkdirat(parentFD, name, 0o2770) != nil {
		return errWorkingDirectory
	}
	fd, err := openWorkspaceAccessDirectory(parentFD, name)
	if err != nil {
		return errWorkingDirectory
	}
	defer unix.Close(fd)
	if unix.Fchmod(fd, 0o2770) != nil || unix.Fsync(fd) != nil || unix.Fsync(parentFD) != nil {
		return errWorkingDirectory
	}
	return nil
}

// copyBoundWorkingInput prepares a retry-safe editable file in the exact workspace generation.
// The closed descriptor-relative path cannot cross another mount or follow a replaced parent.
// copyBoundWorkingInput готовит безопасную при повторе копию в точном поколении рабочего каталога.
// Путь от дескриптора не пересекает другой mount и не следует подменённому родителю.
func copyBoundWorkingInput(ctx context.Context, workFD int, workspaceRoot string, item persistentInput, sourceUID uint32) error {
	source, info, err := openProtectedFile(workspaceRoot, filepath.Join(workspaceRoot, item.relative))
	if err != nil {
		return errWorkingDirectory
	}
	defer source.Close()
	parentFD, err := openWorkspaceAccessDirectory(workFD, filepath.Dir(item.relative))
	if err != nil {
		return errWorkingDirectory
	}
	defer unix.Close(parentFD)
	return publishNewWorkingFile(ctx, parentFD, filepath.Base(item.relative), 0o660, func(target *os.File) error {
		return writeVerifiedWorkingInput(target, source, info, item.artifact, sourceUID)
	})
}

// publishNewWorkingFile syncs a private staged file before renaming it to an absent target and
// syncing the parent. A failed copy can leave directories but never an incomplete final file.
// publishNewWorkingFile синхронизирует приватный временный файл перед переименованием на свободное
// имя и синхронизирует родителя. Отказ может оставить каталоги, но не частичный конечный файл.
func publishNewWorkingFile(ctx context.Context, parentFD int, name string, mode os.FileMode, write func(*os.File) error) error {
	stage := ".kodex-work-input-" + rand.Text()
	fd, err := unix.Openat(parentFD, stage, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0o600)
	if err != nil {
		return errWorkingDirectory
	}
	defer unix.Unlinkat(parentFD, stage, 0)
	file := os.NewFile(uintptr(fd), "bound-workspace-staged-file")
	defer file.Close()
	if write(file) != nil || file.Chmod(mode) != nil || file.Sync() != nil || file.Close() != nil || ctx.Err() != nil ||
		unix.Renameat2(parentFD, stage, parentFD, name, unix.RENAME_NOREPLACE) != nil || unix.Fsync(parentFD) != nil {
		return errWorkingDirectory
	}
	return nil
}

// validatePersistentOriginal proves the current read-only INPUT bytes without trusting an edited copy.
// It opens no writable target and preserves inode/time, owner, link and exact digest checks.
// validatePersistentOriginal доказывает текущие read-only INPUT bytes без доверия изменённой копии.
// Writable target не открывается; сохраняются inode/time, owner, link и exact digest проверки.
func validatePersistentOriginal(workspaceRoot, relative string, artifact runtimecontract.RunnerInputArtifact, sourceUID uint32) error {
	file, before, err := openProtectedFile(workspaceRoot, filepath.Join(workspaceRoot, relative))
	if err != nil {
		return errWorkingDirectory
	}
	defer file.Close()
	return writeVerifiedWorkingInput(io.Discard, file, before, artifact, sourceUID)
}

// validatePersistentTree rejects foreign ownership, hardlinks and nested mounts before any writes.
// Contained links use the existing work-root confinement; the walk never follows them for counting.
// validatePersistentTree отвергает чужих owner, hardlinks и nested mounts до любой записи.
// Внутренние ссылки проходят прежнюю work-root проверку; обход не следует им при подсчёте.
func validatePersistentTree(ctx context.Context, parent, workFD int, relative string, sourceUID uint32, policy runtimecontract.RuntimeWorkspacePolicy, usage *workspaceAccessUsage) error {
	if ctx.Err() != nil || usage.entries >= policy.MaximumFileCount {
		return errWorkingDirectory
	}
	usage.entries++
	fd, err := unix.Openat(parent, ".", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return errWorkingDirectory
	}
	directory := os.NewFile(uintptr(fd), "persistent-working-tree")
	defer directory.Close()
	entries, err := directory.ReadDir(int(policy.MaximumFileCount-usage.entries) + 1)
	if err != nil && !errors.Is(err, io.EOF) {
		return errWorkingDirectory
	}
	for _, entry := range entries {
		if ctx.Err() != nil || usage.entries >= policy.MaximumFileCount || !sameWorkspaceAccessMount(fd, entry.Name()) {
			return errWorkingDirectory
		}
		var info unix.Stat_t
		if unix.Fstatat(fd, entry.Name(), &info, unix.AT_SYMLINK_NOFOLLOW) != nil || info.Uid != sourceUID && info.Uid != providerWriterUID {
			return errWorkingDirectory
		}
		name := filepath.ToSlash(filepath.Join(relative, entry.Name()))
		if info.Mode&unix.S_IFMT == unix.S_IFDIR {
			if workspacepolicy.CurrentPrivateUsage(ctx) != nil && workspacepolicy.PrivateDirectory(info) {
				usage.entries++
				continue
			}
			child, err := openWorkspaceAccessDirectory(fd, entry.Name())
			if err != nil {
				return errWorkingDirectory
			}
			err = validatePersistentTree(ctx, child, workFD, name, sourceUID, policy, usage)
			unix.Close(child)
			if err != nil {
				return err
			}
			continue
		}
		usage.entries++
		if info.Nlink != 1 || info.Size < 0 || info.Size > policy.MaximumWritableBytes-usage.bytes {
			return errWorkingDirectory
		}
		usage.bytes += info.Size
		switch info.Mode & unix.S_IFMT {
		case unix.S_IFREG:
		case unix.S_IFLNK:
			if workspacepolicy.CheckWorkLink(workFD, name) != nil {
				return errWorkingDirectory
			}
		default:
			return errWorkingDirectory
		}
	}
	return nil
}
