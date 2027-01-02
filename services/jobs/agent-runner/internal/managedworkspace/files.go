// Package managedworkspace owns bounded local files and explicitly selected commands;
// current execution authority is supplied by the controller, never by model arguments.
// Пакет managedworkspace обслуживает ограниченные локальные файлы и выбранные команды;
// актуальный допуск исполнения выдаёт controller, а не аргументы модели.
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
	"path"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	workspacefs "github.com/codex-k8s/kodex/services/jobs/agent-runner/internal/workspace"
	"golang.org/x/sys/unix"
)

// maximumFileBytes bounds reads and replacements independently of the whole workspace quota.
// maximumFileBytes ограничивает чтение и замену файла независимо от общей квоты workspace.
const maximumFileBytes = 1 << 20

// maximumInlineFileBytes keeps text reads and replacements independent of streaming publication.
// maximumInlineFileBytes ограничивает чтение и замену текста независимо от потоковой публикации.
const maximumInlineFileBytes = 16 << 20

// errFiles refuses unsafe paths, metadata, quotas and compare-and-swap conflicts without paths.
// errFiles закрыто отклоняет пути, metadata, превышение квот и CAS conflict без раскрытия путей.
var errFiles = errors.New("managed workspace file operation denied")

// fileStore retains only immutable input and trusted filesystem identities. It has no secrets,
// command execution or independent authorization; its caller must serialize admitted operations.
// fileStore хранит immutable input и доверенные filesystem identities. Секретов, исполнения команд
// и самостоятельной авторизации нет; caller обязан сериализовать допущенные операции.
type fileStore struct {
	meter                       *UsageMeter
	input                       runtimecontract.RunnerInput
	root                        string
	runnerUID, writerUID, group uint32
}

// File describes a regular file or directory in the bounded local view without following links.
// File описывает обычный файл или каталог ограниченного локального вида без следования ссылкам.
type File struct {
	Path string `json:"path"`
	Kind string `json:"kind"`
	Size int64  `json:"size_bytes"`
}

// FileRead returns a bounded UTF-8 chunk and the digest of the complete admitted file, so edits
// can require the exact previous bytes. An empty last chunk is distinct from missing data.
// FileRead возвращает ограниченный UTF-8 chunk и digest полного допущенного файла для CAS edit.
// Пустой последний chunk отличается от отсутствующих данных.
type FileRead struct {
	Text       string `json:"text"`
	SHA256     string `json:"sha256"`
	Size       int64  `json:"size_bytes"`
	Offset     int64  `json:"offset_bytes"`
	NextOffset int64  `json:"next_offset_bytes"`
}

// lock opens the own work/outbox base under the shared writer lock. The one bound PVC mount
// exception reuses the existing protected mount proof; all descendants retain NO_XDEV.
// lock открывает свой work/outbox под общей writer-блокировкой. Единственное исключение PVC
// использует существующее protected mount proof; для потомков сохраняется NO_XDEV.
func (store *fileStore) lock(ctx context.Context, selector string) (*os.File, *os.File, string, error) {
	if _, ok := runtimecontract.ManagedWorkspacePath(store.input, selector); !ok {
		return nil, nil, "", errFiles
	}
	lock, err := workspacefs.Lock(ctx, store.root)
	if err != nil {
		return nil, nil, "", errFiles
	}
	base, relative := "work", strings.TrimPrefix(selector, "work")
	if selector == "outbox" || strings.HasPrefix(selector, "outbox/") {
		base = ".kodex/outbox"
		relative = strings.TrimPrefix(selector, "outbox")
	}
	relative = strings.TrimPrefix(relative, "/")
	var fd int
	if base == "work" && store.input.WorkspaceStorage != nil {
		fd, err = workspacefs.OpenBoundWorkDirectory(int(lock.Fd()), store.input)
	} else {
		fd, err = store.openDirectory(int(lock.Fd()), base)
	}
	if err != nil {
		lock.Close()
		return nil, nil, "", errFiles
	}
	return lock, os.NewFile(uintptr(fd), "managed-workspace-base"), relative, nil
}

// confinedPathError recognizes only local open errors, including the errFiles wrapper
// from resultMetadata. Never pass combined transport, audit or execution errors here.
// confinedPathError различает локальные ошибки открытия, включая обёртку errFiles из
// resultMetadata. Не применяется к совмещённым ошибкам транспорта, аудита и выполнения.
func confinedPathError(err error) error {
	switch {
	case errors.Is(err, unix.ENOENT):
		return errMissing
	case errors.Is(err, unix.ENOTDIR), errors.Is(err, unix.ENAMETOOLONG):
		return errInvalidPath
	case errors.Is(err, unix.EACCES), errors.Is(err, unix.EPERM), errors.Is(err, unix.ELOOP), errors.Is(err, unix.EXDEV):
		return errAccess
	default:
		return errFiles
	}
}

// openDirectory rejects links and mount changes in the kernel, then checks the trusted shared
// UID/GID boundary. Selectors are validated separately; names are never included in errors.
// openDirectory отклоняет ссылки и mount changes ядром и проверяет доверенные UID/GID.
// Selectors проверяются отдельно; имена никогда не включаются в ошибки.
func (store *fileStore) openDirectory(parent int, relative string) (int, error) {
	fd, err := unix.Openat2(parent, relative, &unix.OpenHow{Flags: unix.O_RDONLY | unix.O_DIRECTORY | unix.O_CLOEXEC, Resolve: unix.RESOLVE_BENEATH | unix.RESOLVE_NO_SYMLINKS | unix.RESOLVE_NO_XDEV})
	if err != nil {
		return -1, confinedPathError(err)
	}
	var info unix.Stat_t
	if unix.Fstat(fd, &info) != nil || info.Gid != store.group || (info.Uid != store.runnerUID && info.Uid != store.writerUID) || info.Mode&0o002 != 0 {
		unix.Close(fd)
		return -1, errFiles
	}
	return fd, nil
}

// readAt opens a bounded single-link regular file with descriptor-relative confinement. It
// rejects devices, FIFOs, sockets, foreign owners and changes observed during the exact read.
// readAt открывает ограниченный single-link regular file через confined descriptor. Devices,
// FIFO, sockets, чужие владельцы и замеченные изменения во время чтения отклоняются.
func (store *fileStore) readAt(parent int, name string) ([]byte, error) {
	return store.readBounded(parent, name, maximumInlineFileBytes)
}

// readBounded applies the caller's fixed transport limit with the same confinement and metadata checks.
// readBounded использует фиксированный предел транспорта при тех же проверках изоляции и метаданных.
func (store *fileStore) readBounded(parent int, name string, limit int64) ([]byte, error) {
	fd, err := unix.Openat2(parent, name, &unix.OpenHow{Flags: unix.O_RDONLY | unix.O_NONBLOCK | unix.O_CLOEXEC, Resolve: unix.RESOLVE_BENEATH | unix.RESOLVE_NO_SYMLINKS | unix.RESOLVE_NO_XDEV})
	if err != nil {
		return nil, confinedPathError(err)
	}
	file := os.NewFile(uintptr(fd), "managed-workspace-file")
	defer file.Close()
	var before, after unix.Stat_t
	if unix.Fstat(fd, &before) != nil || before.Mode&unix.S_IFMT != unix.S_IFREG || before.Nlink != 1 || before.Gid != store.group ||
		(before.Uid != store.runnerUID && before.Uid != store.writerUID) || before.Mode&0o002 != 0 || before.Size < 0 || before.Size > limit {
		return nil, errFiles
	}
	data := make([]byte, before.Size)
	if _, err := io.ReadFull(file, data); err != nil || unix.Fstat(fd, &after) != nil || !sameFileMetadata(before, after) {
		return nil, errFiles
	}
	return data, nil
}

// read selects a UTF-8 chunk without splitting codepoints and commits to the entire file's hash.
// read выбирает UTF-8 chunk без разрыва codepoints и связывает результат хешем полного файла.
func (store *fileStore) read(ctx context.Context, selector string, offset, maximum int64) (FileRead, error) {
	if !store.input.EnvironmentPolicy.Resources.EffectiveWorkspacePermissions().Read {
		return FileRead{}, errFiles
	}
	if offset < 0 || maximum < 4 || maximum > 32768 {
		return FileRead{}, errFiles
	}
	lock, base, relative, err := store.lock(ctx, selector)
	if err != nil {
		return FileRead{}, err
	}
	defer lock.Close()
	defer base.Close()
	if relative == "" {
		return FileRead{}, errInvalidPath
	}
	data, err := store.readAt(int(base.Fd()), relative)
	if err != nil {
		return FileRead{}, err
	}
	if len(data) > maximumFileBytes || !utf8.Valid(data) || offset > int64(len(data)) || (offset < int64(len(data)) && !utf8.RuneStart(data[offset])) {
		return FileRead{}, errReadContent
	}
	end := min(offset+maximum, int64(len(data)))
	for end < int64(len(data)) && end > offset && !utf8.RuneStart(data[end]) {
		end--
	}
	digest := sha256.Sum256(data)
	return FileRead{Text: string(data[offset:end]), SHA256: hex.EncodeToString(digest[:]), Size: int64(len(data)), Offset: offset, NextOffset: end}, nil
}

// list enumerates only one confined directory, validates every entry and returns a stable page
// ordered by name. Pagination cursors carry no authority and never choose a filesystem root.
// list перечисляет один confined каталог, проверяет каждую запись и возвращает стабильную страницу
// по имени. Cursor пагинации не даёт полномочий и не выбирает filesystem root.
func (store *fileStore) list(ctx context.Context, selector, after string) ([]File, bool, error) {
	if !store.input.EnvironmentPolicy.Resources.EffectiveWorkspacePermissions().Read {
		return nil, false, errFiles
	}
	lock, base, relative, err := store.lock(ctx, selector)
	if err != nil {
		return nil, false, err
	}
	defer lock.Close()
	defer base.Close()
	directory := base
	if relative != "" {
		fd, e := store.openDirectory(int(base.Fd()), relative)
		if e != nil {
			return nil, false, e
		}
		directory = os.NewFile(uintptr(fd), "managed-workspace-list")
		defer directory.Close()
	}
	entries, err := directory.ReadDir(int(store.input.WorkspacePolicy.MaximumFileCount) + 1)
	if (err != nil && !errors.Is(err, io.EOF)) || int64(len(entries)) > store.input.WorkspacePolicy.MaximumFileCount {
		return nil, false, errFiles
	}
	slices.SortFunc(entries, func(a, b os.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
	result := make([]File, 0, min(len(entries), 200))
	more := false
	for _, entry := range entries {
		if ctx.Err() != nil {
			return nil, false, errFiles
		}
		var info unix.Stat_t
		if unix.Fstatat(int(directory.Fd()), entry.Name(), &info, unix.AT_SYMLINK_NOFOLLOW) != nil || info.Gid != store.group || (info.Uid != store.runnerUID && info.Uid != store.writerUID) || info.Mode&0o002 != 0 {
			return nil, false, errFiles
		}
		kind := "FILE"
		switch info.Mode & unix.S_IFMT {
		case unix.S_IFDIR:
			kind = "DIRECTORY"
		case unix.S_IFREG:
			if info.Nlink != 1 {
				return nil, false, errFiles
			}
		default:
			return nil, false, errFiles
		}
		if !utf8.ValidString(entry.Name()) || strings.ContainsAny(entry.Name(), "\n\r\\") {
			return nil, false, errFiles
		}
		if entry.Name() <= after {
			continue
		}
		if len(result) == 200 {
			more = true
			break
		}
		result = append(result, File{Path: selector + "/" + entry.Name(), Kind: kind, Size: info.Size})
	}
	return result, more, nil
}

// parent creates missing directories only under the already confined base. Each open rechecks
// metadata and each creation is durable; earlier empty directories may remain after later failure.
// parent создаёт отсутствующие каталоги только под confined base. Каждый open проверяет metadata,
// каждое создание durable; при позднем отказе ранее созданные пустые каталоги могут сохраниться.
func (store *fileStore) parent(base int, relative string, remaining int64) (*os.File, string, error) {
	parts := strings.Split(relative, "/")
	fd, err := unix.Dup(base)
	if err != nil {
		return nil, "", errFiles
	}
	for i, name := range parts[:len(parts)-1] {
		next, e := store.openDirectory(fd, name)
		if e != nil {
			if !errors.Is(e, errMissing) || remaining < int64(len(parts)-1-i) {
				unix.Close(fd)
				return nil, "", errFiles
			}
			remaining--
			if unix.Mkdirat(fd, name, 0o2770) != nil {
				unix.Close(fd)
				return nil, "", errFiles
			}
			if unix.Fsync(fd) != nil {
				unix.Close(fd)
				return nil, "", errFiles
			}
			next, e = store.openDirectory(fd, name)
			if e == nil && unix.Fchmod(next, 0o2770) != nil {
				unix.Close(next)
				unix.Close(fd)
				return nil, "", errFiles
			}
		}
		unix.Close(fd)
		if e != nil {
			return nil, "", errFiles
		}
		fd = next
	}
	return os.NewFile(uintptr(fd), "managed-workspace-parent"), parts[len(parts)-1], nil
}

// usage accounts for every regular file and directory recursively, refusing unsafe entries and
// bounding enumeration with the remaining quota. It reads metadata only and never follows links.
// usage учитывает каждый regular file и каталог рекурсивно, отклоняет небезопасные записи и
// ограничивает перечисление оставшейся квотой. Читает лишь metadata без следования ссылкам.
func (store *fileStore) usage(ctx context.Context, fd int, files, bytes *int64, staged *outboxUsage, topLevel bool) error {
	return store.measureUsage(ctx, fd, files, bytes, staged, topLevel, nil, nil)
}

// measureUsage skips a verified boundary only for the full work walk. Narrower checks and
// staging still require direct access to every requested directory.
// measureUsage допускает проверенную границу только при полном обходе work. Для частичных
// проверок и выдачи по-прежнему нужен прямой доступ ко всем запрошенным каталогам.
func (store *fileStore) measureUsage(ctx context.Context, fd int, files, bytes *int64, staged *outboxUsage, topLevel bool, roots *workspacefs.PrivateRoots, receipt *workspacefs.PrivateUsage) error {
	if ctx.Err() != nil || *files >= store.input.WorkspacePolicy.MaximumFileCount {
		return errFiles
	}
	*files += 1
	duplicate, err := store.openDirectory(fd, ".")
	if err != nil {
		return err
	}
	directory := os.NewFile(uintptr(duplicate), "managed-workspace-usage")
	defer directory.Close()
	entries, err := directory.ReadDir(int(store.input.WorkspacePolicy.MaximumFileCount-*files) + 1)
	if (err != nil && !errors.Is(err, io.EOF)) || int64(len(entries)) > store.input.WorkspacePolicy.MaximumFileCount-*files {
		return errFiles
	}
	for _, entry := range entries {
		var info unix.Stat_t
		if ctx.Err() != nil || unix.Fstatat(fd, entry.Name(), &info, unix.AT_SYMLINK_NOFOLLOW) != nil || info.Gid != store.group || (info.Uid != store.runnerUID && info.Uid != store.writerUID) || info.Mode&0o002 != 0 {
			return errFiles
		}
		switch info.Mode & unix.S_IFMT {
		case unix.S_IFDIR:
			if roots.Observe(receipt, info) {
				if *files >= store.input.WorkspacePolicy.MaximumFileCount {
					return errFiles
				}
				*files++
				continue
			}
			child, e := store.openDirectory(fd, entry.Name())
			if e != nil {
				return e
			}
			e = store.measureUsage(ctx, child, files, bytes, staged, false, roots, receipt)
			unix.Close(child)
			if e != nil {
				return e
			}
		case unix.S_IFREG:
			if info.Nlink != 1 || info.Size < 0 {
				return errFiles
			}
			*files += 1
			if info.Size > store.input.WorkspacePolicy.MaximumWritableBytes-*bytes {
				return errFiles
			}
			*bytes += info.Size
			if staged != nil && !(topLevel && (entry.Name() == "result.md" || entry.Name() == "workspace-write-result.json")) {
				staged.count++
				staged.bytes += info.Size
			}
		default:
			return errFiles
		}
		if *files > store.input.WorkspacePolicy.MaximumFileCount || *bytes > store.input.WorkspacePolicy.MaximumWritableBytes {
			return errFiles
		}
	}
	return nil
}

// write atomically replaces an exact previous hash, or creates only an absent path. It checks
// whole-workspace quotas before publication and fsyncs bytes and parent; no write is auto-retried.
// write атомарно заменяет точный предыдущий hash либо создаёт лишь отсутствующий путь. Проверяет
// общие квоты до публикации, fsync bytes и parent; автоматического повторения записи нет.
func (store *fileStore) write(ctx context.Context, selector, text, expected string) (string, error) {
	if len(text) > maximumFileBytes || !utf8.ValidString(text) {
		return "", errFiles
	}
	return store.writeBytes(ctx, selector, []byte(text), expected)
}

// writeBytes is the internal binary-safe snapshot writer under the same quotas and CAS rules.
// Callers supply verified source bytes; the public edit tool accepts UTF-8 only.
// writeBytes — внутренний binary-safe snapshot writer с теми же квотами и CAS. Callers передают
// проверенные source bytes; публичный edit tool допускает только UTF-8.
func (store *fileStore) writeBytes(ctx context.Context, selector string, data []byte, expected string) (string, error) {
	if strings.HasPrefix(selector, "outbox/") && (TemporaryResult(path.Base(selector)) || selector == "outbox/result.md" || selector == "outbox/workspace-write-result.json") {
		return "", errFiles
	}
	if len(data) > maximumInlineFileBytes || (expected != "ABSENT" && len(expected) != 64) {
		return "", errFiles
	}
	lock, base, relative, err := store.lock(ctx, selector)
	if err != nil {
		return "", err
	}
	defer lock.Close()
	defer base.Close()
	source := runtimecontract.RunnerArtifact{FileName: path.Base(relative), SizeBytes: int64(len(data)), Open: func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(data)), nil }}
	return store.writeUnderLock(ctx, lock, base, selector, relative, source, expected, nil, nil)
}

// writeUnderLock keeps the same writer fence through the final source check and no-replace rename.
// writeUnderLock сохраняет общую блокировку до контрольной сверки источника и установки файла без замены.
func (store *fileStore) writeUnderLock(ctx context.Context, lock, base *os.File, selector, relative string, source runtimecontract.RunnerArtifact, expected string, unchanged func() bool, download *pendingDownload) (string, error) {
	p := store.input.EnvironmentPolicy.Resources.EffectiveWorkspacePermissions()
	if strings.HasPrefix(selector, "outbox/") {
		if !p.PublishFiles {
			return "", errAccess
		}
	} else if expected == "ABSENT" && !p.Create || expected != "ABSENT" && !p.Update {
		return "", errAccess
	}
	if relative == "" {
		return "", errFiles
	}
	files, used, err := store.totalUsage(ctx, int(lock.Fd()))
	if err != nil {
		return "", err
	}
	policy := store.input.WorkspacePolicy
	if files >= policy.MaximumFileCount || source.SizeBytes < 0 || source.SizeBytes > policy.MaximumWritableBytes-used {
		return "", errFiles
	}
	remaining := int64(0)
	if expected == "ABSENT" {
		remaining = store.input.WorkspacePolicy.MaximumFileCount - files - 1
	}
	parent, name, err := store.parent(int(base.Fd()), relative, remaining)
	if err != nil {
		return "", err
	}
	if download == nil {
		defer parent.Close()
	} else {
		download.parent = parent
	}
	var before unix.Stat_t
	statErr := unix.Fstatat(int(parent.Fd()), name, &before, unix.AT_SYMLINK_NOFOLLOW)
	oldBytes := int64(0)
	additional := int64(1)
	if expected == "ABSENT" {
		if !errors.Is(statErr, unix.ENOENT) {
			return "", errFiles
		}
	} else {
		if statErr != nil {
			return "", errFiles
		}
		old, e := store.readAt(int(parent.Fd()), name)
		if e != nil {
			return "", e
		}
		sum := sha256.Sum256(old)
		if hex.EncodeToString(sum[:]) != expected {
			return "", errFiles
		}
		oldBytes = int64(len(old))
		additional = 0
	}
	var staged outboxUsage
	files, bytes, err := store.workspaceUsage(ctx, int(lock.Fd()), &staged)
	if err != nil {
		return "", err
	}
	if strings.HasPrefix(selector, "outbox/") {
		files := []runtimecontract.RunnerArtifact{source}
		if !store.fitsOutbox(staged, additional, source.SizeBytes-oldBytes) || store.input.EnvironmentPolicy.Resources.WorkspaceLimits.ValidateResults(files) != nil {
			return "", errFiles
		}
	}
	// The old inode survives until rename. Only the result limit uses the final net change.
	// Старый файл существует до переименования. Только лимит результатов учитывает итоговую разницу.
	if files >= policy.MaximumFileCount || source.SizeBytes > policy.MaximumWritableBytes-bytes {
		return "", errFiles
	}
	random := make([]byte, 16)
	if _, err := rand.Read(random); err != nil {
		return "", errFiles
	}
	temporary := stagingFilePrefix + hex.EncodeToString(random)
	fd, err := unix.Openat(int(parent.Fd()), temporary, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0o600)
	if err != nil {
		return "", errFiles
	}
	file := os.NewFile(uintptr(fd), "managed-workspace-write")
	defer unix.Unlinkat(int(parent.Fd()), temporary, 0)
	mode := os.FileMode(0o660)
	if strings.HasPrefix(selector, "outbox/") {
		mode = 0o640
	}
	var digest string
	if download != nil {
		if expected != "ABSENT" || !strings.HasPrefix(selector, "work/") {
			err = errFiles
		} else {
			digest, err = download.copy(ctx, file, store.input.WorkspacePolicy.MaximumWritableBytes-bytes)
		}
	} else {
		digest, err = copyResult(ctx, file, source)
	}
	if err == nil && source.SHA256 != "" && source.SHA256 != digest {
		err = errFiles
	}
	if err == nil && download != nil {
		if expected != "ABSENT" || unchanged == nil || !unchanged() || ctx.Err() != nil {
			err = errFiles
		} else {
			err = unix.Fstat(fd, &download.identity)
		}
	}
	if err == nil {
		err = file.Chmod(mode)
	}
	if err == nil {
		err = file.Sync()
	}
	if file.Close() != nil {
		return "", errFiles
	}
	if err != nil {
		return "", err
	}
	flags := uint(0)
	if expected == "ABSENT" {
		flags = unix.RENAME_NOREPLACE
	}
	if download != nil {
		current, e := resultMetadata(int(parent.Fd()), temporary)
		if e != nil || !download.sameFile(current) {
			return "", errFiles
		}
	} else if unchanged != nil && !unchanged() {
		return "", errFiles
	}
	if ctx.Err() != nil || unix.Renameat2(int(parent.Fd()), temporary, int(parent.Fd()), name, flags) != nil {
		return "", errFiles
	}
	if download != nil {
		download.name = name
	}
	if unix.Fsync(int(parent.Fd())) != nil {
		return "", errFiles
	}
	return digest, nil
}

// openBaseUnderLock opens only the two fixed quota roots while the caller already owns the lock.
// openBaseUnderLock открывает лишь два фиксированных корня квот под уже удерживаемой блокировкой.
func (store *fileStore) openBaseUnderLock(root int, name string) (*os.File, error) {
	relative := name
	if name == "outbox" {
		relative = path.Join(".kodex", name)
	}
	var fd int
	var err error
	if name == "work" && store.input.WorkspaceStorage != nil {
		fd, err = workspacefs.OpenBoundWorkDirectory(root, store.input)
	} else {
		fd, err = store.openDirectory(root, relative)
	}
	if err != nil {
		return nil, errFiles
	}
	return os.NewFile(uintptr(fd), "managed-workspace-quota"), nil
}

// sameFileMetadata ignores read access time but binds identity, type, ownership, size and both
// change timestamps. It detects observed races without claiming a snapshot against rogue writers.
// sameFileMetadata игнорирует atime чтения, связывая identity, type, owner, размер и timestamps
// изменения. Обнаруживает замеченные races, но не обещает snapshot против произвольного writer.
func sameFileMetadata(a, b unix.Stat_t) bool {
	return a.Dev == b.Dev && a.Ino == b.Ino && a.Mode == b.Mode && a.Nlink == b.Nlink && a.Uid == b.Uid && a.Gid == b.Gid && a.Size == b.Size && a.Mtim == b.Mtim && a.Ctim == b.Ctim
}

// totalUsage counts both fixed mutable roots with one shared file/byte budget under the existing
// writer lock. It never enumerates private state, input catalogs or knowledge volumes.
// totalUsage считает оба fixed mutable roots с общим file/byte budget под существующим writer
// lock. Private state, input catalogs и knowledge volumes не перечисляются.
func (store *fileStore) totalUsage(ctx context.Context, root int) (files, bytes int64, resultErr error) {
	return store.workspaceUsage(ctx, root, nil)
}

// workspaceUsage optionally counts user results separately from workspace folders and temporary data.
// workspaceUsage при необходимости считает результаты отдельно от каталогов и временных данных рабочей области.
func (store *fileStore) workspaceUsage(ctx context.Context, root int, staged *outboxUsage) (files, bytes int64, resultErr error) {
	receipt := store.meter.Current()
	if store.meter != nil && receipt == nil {
		return 0, 0, errFiles
	}
	var err error
	bytes, files, err = workspacefs.ServiceUsageUnderLock(ctx, store.root, root, store.input.WorkspacePolicy)
	if err != nil {
		return 0, 0, errFiles
	}
	for _, name := range []string{"work", "outbox"} {
		directory, err := store.openBaseUnderLock(root, name)
		if err != nil {
			return 0, 0, err
		}
		var results *outboxUsage
		if name == "outbox" {
			results = staged
		}
		if name == "work" && receipt != nil {
			var info unix.Stat_t
			if receipt.Binding != store.input.InputDigest || unix.Fstat(int(directory.Fd()), &info) != nil ||
				receipt.Device != uint64(info.Dev) || receipt.Inode != info.Ino {
				directory.Close()
				return 0, 0, errFiles
			}
			var roots workspacefs.PrivateRoots
			err = store.measureUsage(ctx, int(directory.Fd()), &files, &bytes, nil, true, &roots, receipt)
			if err == nil && roots.Merge(receipt, store.input.WorkspacePolicy, 0, 0, &files, nil, &bytes) != nil {
				err = errFiles
			}
		} else {
			err = store.usage(ctx, int(directory.Fd()), &files, &bytes, results, true)
		}
		closeErr := directory.Close()
		if err != nil {
			return 0, 0, err
		}
		if closeErr != nil || ctx.Err() != nil || store.meter.Current() != receipt {
			return 0, 0, errFiles
		}
	}
	return files, bytes, nil
}

// stageResult pins one regular file or a complete folder under the workspace writer lock and creates the result
// with no-overwrite semantics. No user-controlled link or path crosses the mount boundary.
// stageResult фиксирует обычный файл или полную папку под блокировкой рабочей области и создаёт результат
// без перезаписи. Ссылки и пути пользователя не пересекают границу монтирования.
func (store *fileStore) stageResult(ctx context.Context, source, target, expected, explanation string) (string, error) {
	if strings.TrimSpace(explanation) == "" || len(explanation) > 2048 || !strings.HasPrefix(source, "work/") || !strings.HasPrefix(target, "outbox/") || expected != "ABSENT" || target == "outbox/result.md" || target == "outbox/workspace-write-result.json" {
		return "", errFiles
	}
	if _, ok := runtimecontract.ManagedWorkspacePath(store.input, target); !ok || len(path.Base(target)) > 255 || TemporaryResult(path.Base(target)) {
		return "", errFiles
	}
	lock, base, relative, err := store.lock(ctx, source)
	if err != nil {
		return "", err
	}
	defer lock.Close()
	defer base.Close()
	work := int(base.Fd())
	before, err := resultMetadata(work, relative)
	if err != nil {
		return "", confinedPathError(err)
	}
	if before.Mode&unix.S_IFMT == unix.S_IFDIR {
		if !store.input.EnvironmentPolicy.Resources.EffectiveWorkspacePermissions().PublishFolders {
			return "", errAccess
		}
		return store.stageFolder(ctx, int(lock.Fd()), work, relative, path.Base(target), explanation, before)
	}
	if !store.eligibleSource(before) {
		return "", errFiles
	}
	name := path.Base(target)
	pin := resultSource{parent: work, key: relative, before: before}
	file := []runtimecontract.RunnerArtifact{{FileName: name, SizeBytes: before.Size, Open: pin.open}}
	if runtimecontract.ValidateResultTree(file, true, explanation) != nil {
		return "", errFiles
	}
	outbox, err := store.openBaseUnderLock(int(lock.Fd()), "outbox")
	if err != nil {
		return "", errFiles
	}
	defer outbox.Close()
	return store.writeUnderLock(ctx, lock, outbox, target, name, file[0], expected, func() bool {
		after, err := resultMetadata(work, relative)
		return err == nil && sameFileMetadata(before, after)
	}, nil)
}
