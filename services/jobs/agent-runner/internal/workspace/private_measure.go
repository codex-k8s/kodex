package workspace

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"golang.org/x/sys/unix"
)

// privateWalk runs in the isolated writer process after command reaping. It holds metadata only.
// privateWalk работает в изолированном процессе записи после сбора потомков. Хранит только метаданные.
type privateWalk struct {
	usage         PrivateUsage
	roots         PrivateRoots
	visited       int64
	writer, group uint32
}

// MeasurePrivateUsage scans the executor's sole work mount with a bounded lifetime and no file reads.
// A failed scan never yields a partial receipt, including after cancellation or quota overflow.
// MeasurePrivateUsage за ограниченное время обходит единственный рабочий том исполнителя без чтения файлов.
// Ошибка, включая отмену или переполнение квоты, никогда не возвращает частичный результат.
func MeasurePrivateUsage(ctx context.Context, binding string) *PrivateUsage {
	if os.Geteuid() != 10002 || os.Getegid() != 29000 || !validSHA256(binding) {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	return measurePrivateAt(ctx, runtimecontract.RuntimeWorkspaceWorkingRoot, binding, 10002, 29000)
}

// measurePrivateAt anchors the walk to a descriptor. Only tests substitute root and local IDs.
// measurePrivateAt привязывает обход к дескриптору. Только тесты подставляют корень и локальные ID.
func measurePrivateAt(ctx context.Context, root, binding string, writer, group uint32) *PrivateUsage {
	fd, err := unix.Open(root, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil
	}
	directory := os.NewFile(uintptr(fd), "executor-work")
	defer directory.Close()
	var info unix.Stat_t
	if unix.Fstat(fd, &info) != nil {
		return nil
	}
	walk := privateWalk{writer: writer, group: group, usage: PrivateUsage{Binding: binding, Device: uint64(info.Dev), Inode: info.Ino}}
	if !walk.scan(ctx, directory, 0, false) {
		return nil
	}
	walk.usage.Roots = walk.roots.digest()
	if walk.usage.Roots == "" || ctx.Err() != nil {
		return nil
	}
	return &walk.usage
}

// scan limits descriptors, batch size and total entries, and never opens data files.
// Only role-visible boundaries are fingerprinted. Nested private directories count once.
// scan ограничивает дескрипторы, размер порции и число записей, не открывая файлы данных.
// Отпечаток строится только по видимым роли границам. Вложенные закрытые каталоги учитываются один раз.
func (walk *privateWalk) scan(ctx context.Context, directory *os.File, depth int, hidden bool) bool {
	if depth > 128 {
		return false
	}
	fd := int(directory.Fd())
	for ctx.Err() == nil {
		entries, err := directory.ReadDir(128)
		if err != nil && !errors.Is(err, io.EOF) {
			return false
		}
		for _, entry := range entries {
			var info unix.Stat_t
			if ctx.Err() != nil || walk.visited >= runtimecontract.RuntimeWorkspaceMaximumFiles ||
				unix.Fstatat(fd, entry.Name(), &info, unix.AT_SYMLINK_NOFOLLOW) != nil || uint64(info.Dev) != walk.usage.Device {
				return false
			}
			walk.visited++
			if hidden {
				if !utf8.ValidString(entry.Name()) || strings.ContainsRune(entry.Name(), '\\') || info.Gid != walk.group || (info.Uid != walk.writer && info.Uid != 10001) || info.Mode&0o002 != 0 {
					return false
				}
				walk.usage.Entries++
				switch info.Mode & unix.S_IFMT {
				case unix.S_IFREG:
					if info.Nlink != 1 || info.Size < 0 || info.Size > runtimecontract.RuntimeWorkspaceWritableBytes-walk.usage.Bytes {
						return false
					}
					walk.usage.Files++
					walk.usage.Bytes += info.Size
				case unix.S_IFDIR:
				default:
					return false
				}
			}
			if info.Mode&unix.S_IFMT != unix.S_IFDIR {
				continue
			}
			boundary := !hidden && privateDirectoryFor(info, walk.writer, walk.group)
			if boundary {
				walk.roots.record(info)
			}
			child, openErr := unix.Openat2(fd, entry.Name(), &unix.OpenHow{
				Flags:   unix.O_RDONLY | unix.O_DIRECTORY | unix.O_CLOEXEC,
				Resolve: unix.RESOLVE_NO_XDEV | unix.RESOLVE_NO_SYMLINKS | unix.RESOLVE_BENEATH,
			})
			if openErr != nil {
				if !hidden && info.Uid == 10001 && errors.Is(openErr, unix.EACCES) {
					continue
				}
				return false
			}
			next := os.NewFile(uintptr(child), "executor-subtree")
			var actual unix.Stat_t
			valid := unix.Fstat(child, &actual) == nil && actual.Ino == info.Ino && actual.Dev == info.Dev &&
				actual.Ctim == info.Ctim && walk.scan(ctx, next, depth+1, hidden || boundary)
			if next.Close() != nil || !valid {
				return false
			}
		}
		if errors.Is(err, io.EOF) {
			return true
		}
	}
	return false
}
