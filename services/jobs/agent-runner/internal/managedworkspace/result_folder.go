package managedworkspace

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"golang.org/x/sys/unix"
)

// stagingPrefix marks incomplete private trees that must never enter a completion after interruption.
// stagingPrefix отмечает незавершённые приватные деревья, исключённые из результата после прерывания.
const stagingPrefix = ".kodex-folder-"

// stagingFilePrefix reserves incomplete outbox writes until the final no-replace rename.
// stagingFilePrefix отделяет незаконченные записи до переименования без замены.
const stagingFilePrefix = ".kodex-write-"

// TemporaryResult prevents publishing either kind of partial output after an interrupted write.
// TemporaryResult исключает оба вида незаконченного результата после прерывания записи.
func TemporaryResult(name string) bool {
	return strings.HasPrefix(name, stagingPrefix) || strings.HasPrefix(name, stagingFilePrefix)
}

// outboxUsage counts staged user leaves without loading their contents or counting directories.
// outboxUsage считает уже отложенные файлы пользователя без чтения содержимого и учёта каталогов.
type outboxUsage struct{ count, bytes int64 }

// fitsOutbox checks aggregate limits across repeated tool calls. Completion rechecks the final set.
// fitsOutbox сверяет общие квоты нескольких вызовов. При завершении весь набор проверяется заново.
func (store *fileStore) fitsOutbox(staged outboxUsage, count, bytes int64) bool {
	total := staged.bytes + bytes
	files := staged.count + count
	limits := store.input.EnvironmentPolicy.Resources.WorkspaceLimits
	if total > runtimecontract.MaximumCompletionTotalBytes || files > int64(runtimecontract.MaximumCompletionFiles-2) {
		return false
	}
	return limits == nil || ((limits.ResultCount == 0 || files <= limits.ResultCount) &&
		(limits.ResultTotalBytes == 0 || total <= limits.ResultTotalBytes))
}

// resultMetadata resolves a source relative to the locked directory without traversing links or other mounts.
// resultMetadata разрешает источник от закреплённого каталога без перехода по ссылкам и на другие тома.
func resultMetadata(parent int, key string) (unix.Stat_t, error) {
	var info unix.Stat_t
	fd, err := unix.Openat2(parent, key, &unix.OpenHow{Flags: unix.O_PATH | unix.O_CLOEXEC, Resolve: unix.RESOLVE_BENEATH | unix.RESOLVE_NO_SYMLINKS | unix.RESOLVE_NO_XDEV})
	if err != nil {
		return info, errors.Join(errFiles, err)
	}
	defer unix.Close(fd)
	if unix.Fstat(fd, &info) != nil {
		return info, errFiles
	}
	return info, nil
}

// eligibleSource restricts streamed copies to single-link regular files owned by workspace writers.
// eligibleSource разрешает копирование обычных файлов писателей рабочей области с одной ссылкой.
func (store *fileStore) eligibleSource(info unix.Stat_t) bool {
	return info.Mode&unix.S_IFMT == unix.S_IFREG && info.Nlink == 1 && info.Size >= 1 && info.Size <= runtimecontract.MaximumCompletionFileBytes &&
		info.Gid == store.group && (info.Uid == store.runnerUID || info.Uid == store.writerUID) && info.Mode&0o002 == 0
}

// resultSnapshot keeps bounded metadata and reopen operations for the final consistency check.
// resultSnapshot хранит ограниченные метаданные и операции открытия для итоговой сверки.
type resultSnapshot struct {
	files     []runtimecontract.RunnerArtifact
	pins      map[string]unix.Stat_t
	remaining int64
	maximum   int
	published bool
}

// snapshotDirectory reads every leaf through confined descriptors and rejects empty branches, links,
// foreign owners and changes observed between listing and opening. Collection also checks runner modes.
// snapshotDirectory читает файлы через ограниченные дескрипторы, отклоняет пустые ветки, ссылки,
// чужих владельцев и подмену после перечисления. При выдаче также проверяет права исполнителя.
func (store *fileStore) snapshotDirectory(ctx context.Context, parent int, relative, folder string, snapshot *resultSnapshot) error {
	if snapshot.published && len(snapshot.pins) == 0 {
		root, err := resultMetadata(parent, ".")
		if err != nil {
			return errFiles
		}
		snapshot.pins["."] = root
	}
	if ctx.Err() != nil || !runtimecontract.ValidResultFolder(folder) {
		return errFiles
	}
	fd, err := store.openDirectory(parent, relative)
	if err != nil {
		return errFiles
	}
	dir := os.NewFile(uintptr(fd), "result-folder")
	defer dir.Close()
	var before unix.Stat_t
	if unix.Fstat(fd, &before) != nil || snapshot.published && (before.Uid != store.runnerUID || before.Mode&0o7777 != 0o2750) {
		return errFiles
	}
	snapshot.pins[relative] = before
	maximumPins := int(store.input.WorkspacePolicy.MaximumFileCount)
	if snapshot.published {
		// Корень уже учтён при проверке рабочей области и не входит в выдаваемую папку.
		maximumPins++
	}
	count := maximumPins - len(snapshot.pins)
	if count < 1 {
		return errFiles
	}
	entries, err := dir.ReadDir(count + 1)
	if err != nil && !errors.Is(err, io.EOF) || len(entries) == 0 || len(entries) > count {
		return errFiles
	}
	slices.SortFunc(entries, func(a, b os.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
	for _, entry := range entries {
		name := entry.Name()
		var info unix.Stat_t
		if ctx.Err() != nil || len(snapshot.pins) >= maximumPins ||
			unix.Fstatat(fd, name, &info, unix.AT_SYMLINK_NOFOLLOW) != nil {
			return errFiles
		}
		key := relative + "/" + name
		if info.Mode&unix.S_IFMT == unix.S_IFDIR {
			if store.snapshotDirectory(ctx, parent, key, folder+"/"+name, snapshot) != nil || !sameFileMetadata(info, snapshot.pins[key]) {
				return errFiles
			}
			continue
		}
		if !store.eligibleSource(info) || info.Size > snapshot.remaining || len(snapshot.files) >= snapshot.maximum ||
			snapshot.published && (info.Uid != store.runnerUID || info.Mode&0o7777 != 0o640) {
			return errFiles
		}
		pin := resultSource{parent: parent, key: key, before: info}
		file := runtimecontract.RunnerArtifact{FolderPath: folder, FileName: name, SizeBytes: info.Size, Open: pin.open}
		if snapshot.published {
			pin.root = store.root
			pin.directories = snapshot.pins
			file, err = pin.publishedResult(ctx, folder)
			if err != nil {
				return errFiles
			}
		}
		snapshot.files = append(snapshot.files, file)
		snapshot.remaining -= info.Size
		snapshot.pins[key] = info
	}
	return nil
}

// unchanged reopens every pinned inode beneath the original directory without traversing links or mounts.
// unchanged повторно открывает каждый закреплённый узел от исходного каталога без перехода по ссылкам и монтированиям.
func (snapshot *resultSnapshot) unchanged(ctx context.Context, parent int) bool {
	for key, before := range snapshot.pins {
		if ctx.Err() != nil {
			return false
		}
		after, err := resultMetadata(parent, key)
		if err != nil || !sameFileMetadata(before, after) {
			return false
		}
	}
	return true
}

// CollectResultFolder accepts only managed runner-owned trees after writer join and never returns a partial set.
// CollectResultFolder допускает только деревья управляемого исполнителя после остановки записи и исключает частичную выдачу.
func CollectResultFolder(ctx context.Context, input runtimecontract.RunnerInput, outbox int, name string, remaining int64, maximum int) ([]runtimecontract.RunnerArtifact, error) {
	if !runtimecontract.RuntimeWorkspaceToolsAvailable(input) || TemporaryResult(name) || strings.Contains(name, "/") {
		return nil, errFiles
	}
	store := fileStore{input: input, root: input.WorkspaceRoot, runnerUID: 10001, writerUID: 10001, group: 29000}
	snapshot := resultSnapshot{remaining: remaining, maximum: maximum, pins: make(map[string]unix.Stat_t), published: true}
	if store.snapshotDirectory(ctx, outbox, name, name, &snapshot) != nil || !snapshot.unchanged(ctx, outbox) {
		return nil, errFiles
	}
	return snapshot.files, nil
}

// stageFolder installs a full immutable copy with a single no-replace rename under the caller's lock.
// A digest commits to ordered relative paths and content digests. It confirms staging only.
// stageFolder устанавливает полную копию одним переименованием без замены под блокировкой вызывающего.
// Хеш связывает упорядоченные пути и хеши содержимого. Подтверждается только локальная подготовка.
func (store *fileStore) stageFolder(ctx context.Context, root, work int, relative, target, explanation string, source unix.Stat_t) (string, error) {
	outbox, err := store.openBaseUnderLock(root, "outbox")
	if err != nil {
		return "", errFiles
	}
	defer outbox.Close()
	parent := int(outbox.Fd())
	var staged outboxUsage
	files, used, err := store.workspaceUsage(ctx, root, &staged)
	if err != nil {
		return "", errFiles
	}
	snapshot := resultSnapshot{remaining: min(store.input.WorkspacePolicy.MaximumWritableBytes-used, runtimecontract.MaximumCompletionTotalBytes), maximum: runtimecontract.MaximumCompletionFiles - 2, pins: make(map[string]unix.Stat_t)}
	available := snapshot.remaining
	if store.snapshotDirectory(ctx, work, relative, target, &snapshot) != nil || !sameFileMetadata(source, snapshot.pins[relative]) || !store.fitsOutbox(staged, int64(len(snapshot.files)), available-snapshot.remaining) || files+int64(len(snapshot.pins)) > store.input.WorkspacePolicy.MaximumFileCount ||
		runtimecontract.ValidateResultTree(snapshot.files, true, explanation) != nil || store.input.EnvironmentPolicy.Resources.WorkspaceLimits.ValidateResults(snapshot.files) != nil {
		return "", errFiles
	}
	random := make([]byte, 16)
	if _, err := rand.Read(random); err != nil {
		return "", errFiles
	}
	temp := stagingPrefix + hex.EncodeToString(random)
	if unix.Mkdirat(parent, temp, 0o700) != nil {
		return "", errFiles
	}
	installed := false
	defer func() {
		if !installed {
			if base, e := os.OpenRoot(store.root); e == nil {
				defer base.Close()
				_ = base.RemoveAll(".kodex/outbox/" + temp)
			}
		}
	}()
	digest := sha256.New()
	for i := range snapshot.files {
		file := &snapshot.files[i]
		if ctx.Err() != nil {
			return "", errFiles
		}
		folder := temp + strings.TrimPrefix(file.FolderPath, target)
		if store.stageLeaf(ctx, parent, folder, file) != nil {
			return "", errFiles
		}
		_, _ = io.WriteString(digest, file.FolderPath+"/"+file.FileName+"\x00"+file.SHA256)
	}
	if !snapshot.unchanged(ctx, work) || ctx.Err() != nil || unix.Renameat2(parent, temp, parent, target, unix.RENAME_NOREPLACE) != nil {
		return "", errFiles
	}
	installed = true
	if unix.Fsync(parent) != nil {
		return "", errFiles
	}
	return hex.EncodeToString(digest.Sum(nil)), nil
}

// stageLeaf syncs one exclusive regular file and its runner-owned ancestors in a private staging tree.
// stageLeaf синхронизирует новый обычный файл и его родительские каталоги исполнителя во временном дереве.
func (store *fileStore) stageLeaf(ctx context.Context, parent int, folder string, file *runtimecontract.RunnerArtifact) error {
	first, rest, nested := strings.Cut(folder, "/")
	fd, err := store.openDirectory(parent, first)
	if err != nil {
		return errFiles
	}
	defer unix.Close(fd)
	if unix.Fchmod(fd, 0o2750) != nil {
		return errFiles
	}
	if nested {
		next, _, _ := strings.Cut(rest, "/")
		if e := unix.Mkdirat(fd, next, 0o700); e != nil && !errors.Is(e, unix.EEXIST) {
			return errFiles
		}
		if store.stageLeaf(ctx, fd, rest, file) != nil {
			return errFiles
		}
	} else {
		if writeStagedLeaf(ctx, fd, file) != nil {
			return errFiles
		}
	}
	if unix.Fsync(fd) != nil {
		return errFiles
	}
	return nil
}

// writeStagedLeaf creates a single file exclusively relative to a private, already opened directory.
// It closes the bounded source and output, retaining the observed hash for the caller's check.
// writeStagedLeaf создаёт файл без замены относительно уже открытого закрытого каталога.
// Закрывает ограниченный источник и выходной файл, сохраняя вычисленный хеш для сверки.
func writeStagedLeaf(ctx context.Context, fd int, file *runtimecontract.RunnerArtifact) error {
	leaf, e := unix.Openat(fd, file.FileName, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o640)
	if e != nil {
		return errFiles
	}
	output := os.NewFile(uintptr(leaf), "result-file")
	digest, writeErr := copyResult(ctx, output, *file)
	file.SHA256 = digest
	modeErr := output.Chmod(0o640)
	syncErr := output.Sync()
	closeErr := output.Close()
	return errors.Join(writeErr, modeErr, syncErr, closeErr)
}
