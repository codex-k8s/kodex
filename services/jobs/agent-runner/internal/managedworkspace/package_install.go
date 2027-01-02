package managedworkspace

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path"
	"regexp"
	"strings"

	"github.com/codex-k8s/kodex/libs/go/internalrpcauth"
	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"golang.org/x/sys/unix"
)

// errPackageArchiveDenied reports filtered links without attributing them to a particular release.
// errPackageArchiveDenied сообщает об отфильтрованных ссылках без привязки к конкретной версии.
var errPackageArchiveDenied = errors.New("Installation failed. Some archive URLs were blocked. Check the additional archive domains and web permissions.")

// errPackageInstall reports a known installer failure without disclosing raw installer output.
// errPackageInstall сообщает о подтверждённом сбое установки без раскрытия вывода установщика.
var errPackageInstall = errors.New("Installation failed. Check the package version, registry access and dependencies.")

// packageArguments contains one exact registry package, never arbitrary installer options.
// packageArguments содержит один конкретный пакет реестра без произвольных параметров установки.
type packageArguments struct {
	Ecosystem string `json:"ecosystem"`
	Name      string `json:"name"`
	Version   string `json:"version"`
	Path      string `json:"path"`
}

// pythonVersion restricts the requested version to a numeric release with optional PEP 440 suffixes.
// pythonVersion ограничивает запрос числовой версией с необязательными суффиксами PEP 440.
var pythonVersion = regexp.MustCompile(`^[0-9]+(\.[0-9]+)*((a|b|rc)[0-9]+)?(\.post[0-9]+)?(\.dev[0-9]+)?(\+[a-zA-Z0-9.-]+)?$`)

// nodeVersion excludes registry tags, ranges, workspace selectors and remote package sources.
// nodeVersion исключает метки реестра, диапазоны, локальные пакеты и внешние ссылки.
var nodeVersion = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(-[a-zA-Z0-9.-]+)?(\+[a-zA-Z0-9.-]+)?$`)

// validPackageName limits direct and transitive project lookups to the selected registry syntax.
// validPackageName ограничивает запросы прямых и косвенных зависимостей синтаксисом реестра.
func validPackageName(ecosystem, name string) bool {
	if len(name) > 160 || strings.Contains(name, "..") {
		return false
	}
	return ecosystem == runtimecontract.PackagePython && packageName.MatchString(name) || ecosystem == runtimecontract.PackageNode && nodeName.MatchString(name)
}

// request fixes the executable, local registry, scratch cache and destination without a shell.
// request закрепляет программу, локальный реестр, временный кеш и каталог без оболочки.
func (args packageArguments) request(input runtimecontract.RunnerInput, staging, registry string, port int) ExecutorRequest {
	request := ExecutorRequest{Binding: input.InputDigest, Action: "RUN", Directory: "work/" + staging, PackagePort: port, TimeoutSeconds: min(maximumCommandSeconds, input.EnvironmentPolicy.Resources.CommandTimeoutSeconds())}
	if args.Ecosystem == runtimecontract.PackagePython {
		request.Command = "python3"
		request.Arguments = []string{"-I", "-m", "pip", "--isolated", "--disable-pip-version-check", "--no-input", "install", "--no-cache-dir", "--no-compile", "--ignore-installed", "--only-binary=:all:", "--retries=0", "--timeout=30", "--target=./modules", "--index-url=" + registry, args.Name + "==" + args.Version}
	} else {
		request.Command = "npm"
		request.Arguments = []string{"install", "--prefix=./modules", "--cache=./temp/npm", "--no-save", "--package-lock=false", "--bin-links=false", "--ignore-scripts", "--no-audit", "--no-fund", "--offline=false", "--fetch-retries=0", "--replace-registry-host=never", "--userconfig=./temp/user.conf", "--globalconfig=./temp/global.conf", "--registry=" + registry, args.Name + "@" + args.Version}
	}
	return request
}

// install creates a private scratch tree, invokes the isolated package manager and validates the
// complete tree under the writer fence before publishing it at a previously absent destination.
// install создаёт временную область, запускает изолированный менеджер пакетов и проверяет
// всё дерево под блокировкой записи до перемещения в ранее отсутствующий каталог.
func (handler *Handler) install(ctx context.Context, id string, raw json.RawMessage) (result any, resultErr error) {
	var args packageArguments
	input := handler.store.input
	if internalrpcauth.DecodeStrictJSON(raw, &args) != nil || !validPackageName(args.Ecosystem, args.Name) || len(args.Version) > 96 || args.Ecosystem == runtimecontract.PackagePython && !pythonVersion.MatchString(args.Version) || args.Ecosystem == runtimecontract.PackageNode && !nodeVersion.MatchString(args.Version) || !runtimecontract.RuntimeWorkspacePackageAllowed(input, args.Ecosystem, nil) || handler.openWebFile == nil || handler.execute == nil || !strings.HasPrefix(args.Path, "work/") || strings.Contains(args.Path, "/.") {
		return nil, errFiles
	}
	lock, base, relative, err := handler.store.lock(ctx, args.Path)
	if err != nil {
		return nil, errFiles
	}
	defer lock.Close()
	defer base.Close()
	fd := int(base.Fd())
	parent, name, err := handler.store.parent(fd, relative, 0)
	if err != nil {
		return nil, errFiles
	}
	defer parent.Close()
	if _, err := resultMetadata(int(parent.Fd()), name); !errors.Is(err, unix.ENOENT) {
		return nil, errFiles
	}
	count, used, err := handler.store.totalUsage(ctx, int(lock.Fd()))
	// Reserve the staging root, modules and temp before starting the installer.
	// До запуска установки резервируем временный каталог и его подкаталоги modules и temp.
	if err != nil || count > input.WorkspacePolicy.MaximumFileCount-3 || used >= input.WorkspacePolicy.MaximumWritableBytes {
		return nil, errFiles
	}
	nonce := make([]byte, 16)
	if _, err := rand.Read(nonce); err != nil {
		return nil, errFiles
	}
	staging := ".install-" + hex.EncodeToString(nonce)
	rooted, err := os.OpenRoot(handler.store.root)
	if err != nil {
		return nil, errFiles
	}
	defer rooted.Close()
	if unix.Mkdirat(fd, staging, 0o770) != nil {
		return nil, errFiles
	}
	defer func() {
		if rooted.RemoveAll("work/"+staging) != nil {
			handler.closed.Store(true)
			if resultErr == nil {
				result, resultErr = nil, errFiles
			}
		}
	}()
	for _, directory := range []string{staging, staging + "/modules", staging + "/temp"} {
		if directory != staging && unix.Mkdirat(fd, directory, 0o770) != nil {
			return nil, errFiles
		}
		child, err := handler.store.openDirectory(fd, directory)
		if err != nil {
			return nil, errFiles
		}
		err = unix.Fchmod(child, 0o2770)
		unix.Close(child)
		if err != nil {
			return nil, errFiles
		}
	}
	if err := handler.runWithRegistry(ctx, args, staging); err != nil {
		return nil, err
	}
	source := staging + "/modules"
	if args.Ecosystem == runtimecontract.PackageNode {
		if _, err := resultMetadata(fd, path.Join(source, "node_modules", args.Name, "package.json")); err != nil {
			return nil, errFiles
		}
	}
	modules, err := handler.store.openDirectory(fd, source)
	if err != nil {
		return nil, errFiles
	}
	defer unix.Close(modules)
	// Validate the installed tree directly, then budget every concurrent file including temp.
	// Проверяем устанавливаемое дерево напрямую, затем считаем все существующие файлы, включая temp.
	var moduleEntries, moduleBytes int64
	if handler.store.usage(ctx, modules, &moduleEntries, &moduleBytes, nil, false) != nil || moduleBytes == 0 {
		return nil, errFiles
	}
	if _, _, err := handler.store.totalUsage(ctx, int(lock.Fd())); err != nil || handler.authorize(ctx, id+"-commit") != nil || ctx.Err() != nil || handler.closed.Load() {
		return nil, errFiles
	}
	if unix.Renameat2(fd, source, int(parent.Fd()), name, unix.RENAME_NOREPLACE) != nil || unix.Fsync(int(parent.Fd())) != nil {
		return nil, errFiles
	}
	return map[string]any{"path": args.Path, "name": args.Name, "version": args.Version, "ecosystem": args.Ecosystem}, nil
}
