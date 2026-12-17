package managedworkspace

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"mime"
	"os"
	"path"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	workspacefs "github.com/codex-k8s/kodex/services/jobs/agent-runner/internal/workspace"
	"golang.org/x/sys/unix"
)

// resultSource binds one regular file to its exact inode and ancestors. During staging the caller
// owns the locked work descriptor. Delivery reopens outbox for each attempt without retaining FDs.
// resultSource связывает обычный файл с его inode и родителями. При подготовке вызывающий удерживает
// заблокированный дескриптор work. Доставка открывает outbox заново для каждой попытки.
type resultSource struct {
	parent      int
	root, key   string
	before      unix.Stat_t
	directories map[string]unix.Stat_t
}

// resolve verifies the original directory chain before opening and after reading the file.
// resolve проверяет исходную цепочку каталогов до открытия и после чтения файла.
func (source resultSource) resolve() (*os.File, int, error) {
	parent := source.parent
	var dir *os.File
	if source.root != "" {
		var err error
		dir, err = workspacefs.OpenOutbox(source.root)
		if err != nil {
			return nil, -1, errFiles
		}
		parent = int(dir.Fd())
		for key := path.Dir(source.key); ; key = path.Dir(key) {
			current, err := resultMetadata(parent, key)
			if err != nil || !sameFileMetadata(current, source.directories[key]) {
				dir.Close()
				return nil, -1, errFiles
			}
			if key == "." {
				break
			}
		}
	}
	return dir, parent, nil
}

// open rejects links, mount crossings, replacement inodes and stale metadata on every attempt.
// open отклоняет ссылки, смену тома, подмену inode и устаревшие метаданные при каждой попытке.
func (source resultSource) open() (io.ReadCloser, error) {
	dir, parent, err := source.resolve()
	if err != nil {
		return nil, err
	}
	if dir != nil {
		defer dir.Close()
	}
	fd, err := unix.Openat2(parent, source.key, &unix.OpenHow{Flags: unix.O_RDONLY | unix.O_NONBLOCK | unix.O_CLOEXEC | unix.O_NOFOLLOW, Resolve: unix.RESOLVE_BENEATH | unix.RESOLVE_NO_SYMLINKS | unix.RESOLVE_NO_XDEV})
	if err != nil {
		return nil, err
	}
	var info unix.Stat_t
	if unix.Fstat(fd, &info) != nil || info.Mode&unix.S_IFMT != unix.S_IFREG || info.Nlink != 1 || !sameFileMetadata(source.before, info) {
		unix.Close(fd)
		return nil, errFiles
	}
	return &resultReader{File: os.NewFile(uintptr(fd), "result-file"), source: source}, nil
}

// resultReader retains only the current descriptor until the stream consumer closes it.
// resultReader удерживает только текущий дескриптор до закрытия потребителем потока.
type resultReader struct {
	*os.File
	source resultSource
}

// Close validates both the open inode and the currently reachable path before allowing commit.
// Close проверяет открытый inode и доступный по имени файл до разрешения фиксации.
func (reader *resultReader) Close() error {
	var after unix.Stat_t
	statErr := unix.Fstat(int(reader.Fd()), &after)
	closeErr := reader.File.Close()
	if statErr != nil || closeErr != nil || !sameFileMetadata(after, reader.source.before) {
		return errFiles
	}
	dir, parent, err := reader.source.resolve()
	if err != nil {
		return err
	}
	if dir != nil {
		defer dir.Close()
	}
	current, err := resultMetadata(parent, reader.source.key)
	if err != nil || !sameFileMetadata(current, after) {
		return errFiles
	}
	return nil
}

// resultCopyReader checks cancellation on every bounded local read, including the final EOF probe.
// resultCopyReader проверяет отмену перед каждым ограниченным чтением, включая проверку конца файла.
type resultCopyReader struct {
	ctx context.Context
	src io.Reader
}

// Read stops copying immediately after observed cancellation without changing source metadata.
// Read прекращает копирование при обнаружении отмены без изменения исходных метаданных.
func (reader resultCopyReader) Read(p []byte) (int, error) {
	if err := reader.ctx.Err(); err != nil {
		return 0, err
	}
	return reader.src.Read(p)
}

// copyResult hashes the bounded stream as it is staged or inventoried. A close error invalidates all bytes.
// copyResult считает хеш потока при копировании или составлении описи. Ошибка закрытия отвергает все байты.
func copyResult(ctx context.Context, dst io.Writer, file runtimecontract.RunnerArtifact) (string, error) {
	if ctx.Err() != nil || file.SizeBytes < 0 || file.SizeBytes > runtimecontract.MaximumCompletionFileBytes || file.Open == nil {
		return "", errFiles
	}
	src, err := file.Open()
	if err != nil {
		return "", err
	}
	h := sha256.New()
	size, err := io.Copy(io.MultiWriter(dst, h), io.LimitReader(resultCopyReader{ctx, src}, file.SizeBytes+1))
	if src.Close() != nil || err != nil || size != file.SizeBytes || ctx.Err() != nil {
		return "", errFiles
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// publishedResult computes the immutable digest once and keeps only a checked reopen operation.
// publishedResult однократно вычисляет хеш и сохраняет только проверяемое повторное открытие.
func (source resultSource) publishedResult(ctx context.Context, folder string) (runtimecontract.RunnerArtifact, error) {
	file := runtimecontract.RunnerArtifact{FolderPath: folder, FileName: path.Base(source.key), SizeBytes: source.before.Size, Open: source.open}
	if source.root == "" || file.SizeBytes < 1 {
		return runtimecontract.RunnerArtifact{}, errFiles
	}
	file.MediaType = mime.TypeByExtension(path.Ext(file.FileName))
	if file.MediaType == "" {
		file.MediaType = "application/octet-stream"
	}
	digest, err := copyResult(ctx, io.Discard, file)
	file.SHA256 = digest
	return file, err
}

// CollectResultFile pins a top-level outbox file after writer join, preserving the managed receipt mode.
// CollectResultFile закрепляет файл верхнего уровня outbox после остановки записи, учитывая режим квитанции.
func CollectResultFile(ctx context.Context, input runtimecontract.RunnerInput, outbox int, name string, remaining int64) (runtimecontract.RunnerArtifact, error) {
	if name == "" || name == "." || name == ".." || path.Base(name) != name || TemporaryResult(name) {
		return runtimecontract.RunnerArtifact{}, errFiles
	}
	root, err := resultMetadata(outbox, ".")
	if err != nil {
		return runtimecontract.RunnerArtifact{}, errFiles
	}
	info, err := resultMetadata(outbox, name)
	if err != nil {
		return runtimecontract.RunnerArtifact{}, err
	}
	receipt := name == "workspace-write-result.json" && info.Mode&0o7777 == 0o600
	if info.Size > remaining || runtimecontract.RuntimeWorkspaceToolsAvailable(input) &&
		(info.Uid != 10001 || info.Gid != 29000 || info.Mode&0o7777 != 0o640 && !receipt) {
		return runtimecontract.RunnerArtifact{}, errFiles
	}
	return (resultSource{root: input.WorkspaceRoot, key: name, before: info, directories: map[string]unix.Stat_t{".": root}}).publishedResult(ctx, "")
}
