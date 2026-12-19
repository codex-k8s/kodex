package codex

import (
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/jobs/agent-runner/internal/model"
	workspacepolicy "github.com/codex-k8s/kodex/services/jobs/agent-runner/internal/workspace"
	"golang.org/x/sys/unix"
)

// workspaceAccessFixture creates a private temporary setgid work root and returns a cleanup-owned
// open descriptor with the current UID/GID; synthetic tests may choose distinct provider identity inputs.
// workspaceAccessFixture создаёт временный setgid work root и возвращает очищаемый при завершении
// открытый дескриптор с текущими UID/GID; тесты могут отдельно задать идентичность провайдера.
func workspaceAccessFixture(t *testing.T) (string, *os.File, uint32, uint32) {
	t.Helper()
	path := t.TempDir()
	if unix.Chmod(path, 0o2770) != nil {
		t.Fatal("prepare synthetic working directory")
	}
	directory, err := os.Open(path)
	if err != nil {
		t.Fatal("open synthetic working directory")
	}
	t.Cleanup(func() { directory.Close() })
	return path, directory, uint32(os.Geteuid()), uint32(os.Getegid())
}

// TestProviderWorkspaceAccessNormalizesDirectoriesNotPrivateFiles requires nested provider directories
// to become group-traversable while the private file keeps its inode, mode, size and modification time.
// TestProviderWorkspaceAccessNormalizesDirectoriesNotPrivateFiles требует group-доступа вложенным каталогам
// провайдера при сохранении inode, mode, размера и времени изменения приватного файла.
func TestProviderWorkspaceAccessNormalizesDirectoriesNotPrivateFiles(t *testing.T) {
	path, directory, uid, group := workspaceAccessFixture(t)
	private := filepath.Join(path, "private", "nested")
	if os.MkdirAll(private, 0o700) != nil || os.WriteFile(filepath.Join(private, "private.txt"), []byte("synthetic sentinel"), 0o600) != nil {
		t.Fatal("prepare private working tree")
	}
	before, _ := os.Stat(filepath.Join(private, "private.txt"))
	if err := normalizeWorkspaceAccess(t.Context(), directory, runtimecontract.RuntimeWorkspacePolicyV1(), uid, uid, group); err != nil {
		t.Fatal("writer directory normalization failed")
	}
	for _, path := range []string{filepath.Dir(private), private} {
		info, err := os.Stat(path)
		if err != nil || info.Mode().Perm() != 0o750 {
			t.Fatal("private directory not group-traversable")
		}
	}
	after, _ := os.Stat(filepath.Join(private, "private.txt"))
	if before == nil || after == nil || !os.SameFile(before, after) || after.Mode().Perm() != 0o600 || before.Size() != after.Size() || before.ModTime() != after.ModTime() {
		t.Fatal("normalization changed private file")
	}
}

// TestProviderWorkspaceAccessPreservesRunnerMaterializedInput separates runner/provider IDs in the
// fixture and requires already-readable runner input directories to retain their mode and modification time.
// TestProviderWorkspaceAccessPreservesRunnerMaterializedInput разделяет идентичности runner/provider
// и требует сохранения mode и времени изменения уже доступных каталогов входных данных runner.
func TestProviderWorkspaceAccessPreservesRunnerMaterializedInput(t *testing.T) {
	path, directory, uid, group := workspaceAccessFixture(t)
	input := filepath.Join(path, "input", "aset", "files")
	if os.MkdirAll(input, 0o750) != nil || os.WriteFile(filepath.Join(input, "source.txt"), []byte("pinned input"), 0o640) != nil {
		t.Fatal("prepare runner input")
	}
	setFixtureInputModes(t, path, filepath.Join(input, "source.txt"), 0o640)
	before, _ := os.Stat(input)
	if normalizeWorkspaceAccess(t.Context(), directory, runtimecontract.RuntimeWorkspacePolicyV1(), uid, uid+1, group) != nil {
		t.Fatal("healthy runner input rejected")
	}
	after, _ := os.Stat(input)
	if before.Mode() != after.Mode() || before.ModTime() != after.ModTime() {
		t.Fatal("runner-owned input directory changed")
	}
}

// TestProviderWorkspaceAccessRejectsUnsafeTree exercises links, FIFO, identity/mode/group, quotas,
// cancellation and policy corruption, requiring the exact typed guard reason without private path disclosure.
// TestProviderWorkspaceAccessRejectsUnsafeTree проверяет ссылки, FIFO, identity/mode/group, квоты,
// отмену и повреждённую policy с требованием точной причины guard без раскрытия приватного пути.
func TestProviderWorkspaceAccessRejectsUnsafeTree(t *testing.T) {
	for _, kind := range []string{"symlink", "hardlink", "fifo", "foreign owner", "runner private directory", "root mode", "root group", "count", "bytes", "cancelled", "invalid policy"} {
		t.Run(kind, func(t *testing.T) {
			path, directory, uid, group := workspaceAccessFixture(t)
			policy := runtimecontract.RuntimeWorkspacePolicyV1()
			providerUID, runnerUID := uid, uid
			ctx := t.Context()
			file := filepath.Join(path, "file")
			if os.WriteFile(file, []byte("private sentinel"), 0o600) != nil {
				t.Fatal("prepare synthetic file")
			}
			switch kind {
			case "symlink":
				if os.Symlink(file, filepath.Join(path, "link")) != nil {
					t.Fatal("prepare symlink")
				}
			case "hardlink":
				if os.Link(file, filepath.Join(path, "link")) != nil {
					t.Fatal("prepare hardlink")
				}
			case "fifo":
				if unix.Mkfifo(filepath.Join(path, "fifo"), 0o600) != nil {
					t.Fatal("prepare FIFO")
				}
			case "foreign owner":
				providerUID, runnerUID = uid+1, uid+2
			case "runner private directory":
				providerUID = uid + 1
				if os.Mkdir(filepath.Join(path, "private"), 0o700) != nil {
					t.Fatal("prepare private runner directory")
				}
			case "root mode":
				if unix.Chmod(path, 0o770) != nil {
					t.Fatal("prepare root mode")
				}
			case "root group":
				group++
			case "count":
				policy, _ = runtimecontract.RuntimeWorkspacePolicyWithLimits(&runtimecontract.RuntimeWorkspaceLimits{MaxBytes: 4096, MaxFiles: 1})
			case "bytes":
				policy, _ = runtimecontract.RuntimeWorkspacePolicyWithLimits(&runtimecontract.RuntimeWorkspaceLimits{MaxBytes: 1, MaxFiles: 10})
			case "cancelled":
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			case "invalid policy":
				policy.Digest = strings.Repeat("0", 64)
			}
			err := normalizeWorkspaceAccess(ctx, directory, policy, runnerUID, providerUID, group)
			if !errors.Is(err, errProviderWorkspaceAccess) || strings.Contains(err.Error(), "sentinel") || strings.Contains(err.Error(), path) {
				t.Fatal("unsafe tree did not fail closed without disclosure")
			}
			want := map[string]providerFilesystemReason{
				"symlink": filesystemFileType, "hardlink": filesystemLinkCount, "fifo": filesystemFileType,
				"foreign owner": filesystemDirectoryIdentity, "runner private directory": filesystemDirectoryIdentity,
				"root mode": filesystemDirectoryIdentity, "root group": filesystemDirectoryIdentity,
				"count": filesystemEntryCount, "bytes": filesystemByteQuota, "cancelled": filesystemContext, "invalid policy": filesystemPolicy,
			}[kind]
			assertProviderFilesystemReason(t, err, errProviderWorkspaceAccess, want)
		})
	}
}

// TestProviderWorkspaceAccessRejectsReplacedDirectory replaces a child pathname after opening the old
// inode, requiring metadata-change denial and no permission change on the newly substituted directory.
// TestProviderWorkspaceAccessRejectsReplacedDirectory подменяет путь после открытия прежнего inode,
// требуя metadata-change отказа без изменения прав нового подставленного каталога.
func TestProviderWorkspaceAccessRejectsReplacedDirectory(t *testing.T) {
	path, directory, uid, group := workspaceAccessFixture(t)
	if os.Mkdir(filepath.Join(path, "child"), 0o700) != nil {
		t.Fatal("prepare child")
	}
	child, err := os.Open(filepath.Join(path, "child"))
	if err != nil {
		t.Fatal("open child")
	}
	defer child.Close()
	var before unix.Stat_t
	if unix.Fstat(int(child.Fd()), &before) != nil || os.Rename(filepath.Join(path, "child"), filepath.Join(path, "old")) != nil || os.Mkdir(filepath.Join(path, "child"), 0o700) != nil {
		t.Fatal("replace child")
	}
	usage := workspaceAccessUsage{entries: 2}
	assertProviderFilesystemReason(t, normalizeWorkspaceAccessChild(t.Context(), directory, child, "child", before, int(directory.Fd()), "child", runtimecontract.RuntimeWorkspacePolicyV1(), uid, uid, group, &usage), errProviderWorkspaceAccess, filesystemMetadataChanged)
	info, _ := os.Stat(filepath.Join(path, "child"))
	if info.Mode().Perm() != 0o700 {
		t.Fatal("replacement inode modified")
	}
}

// TestProviderWorkspaceAccessKernel is an explicit opt-in disposable root fixture, not a production UID
// switch. It runs the copied test ELF under runner/provider IDs across denial/normalization/readback stages,
// checks private-file unreadability and compares original file metadata/content hashes. Without opt-in it skips.
// TestProviderWorkspaceAccessKernel является явно включаемой одноразовой root fixture, а не production-сменой UID.
// Она запускает копию test ELF под UID runner/provider для отказа, нормализации и чтения результата,
// проверяет закрытость приватного файла и исходные метаданные/хеши. Без opt-in тест пропускается.
func TestProviderWorkspaceAccessKernel(t *testing.T) {
	if child := os.Getenv("KODEX_WORKSPACE_ACCESS_KERNEL_CHILD"); child != "" {
		workspaceAccessKernelChild(t, child)
		return
	}
	if os.Getenv("KODEX_WORKSPACE_ACCESS_KERNEL_TEST") != "1" {
		t.Skip("disposable root fixture entrypoint only")
	}
	if os.Geteuid() != 0 {
		t.Fatal("fixture root identity required")
	}
	parent := t.TempDir()
	if os.Chmod(parent, 0o711) != nil {
		t.Fatal("prepare confined fixture parent")
	}
	root := filepath.Join(parent, "root")
	for _, relative := range []string{"", ".kodex", ".kodex/outbox", "work", "work/input", "work/input/aset", "work/input/aset/files"} {
		path := filepath.Join(root, relative)
		if os.Mkdir(path, 0o700) != nil || os.Chown(path, 10001, 29000) != nil || unix.Chmod(path, 0o2770) != nil {
			t.Fatal("prepare runner-owned fixture directory")
		}
	}
	private := filepath.Join(root, "work/private")
	if os.Mkdir(private, 0o700) != nil || os.Chown(private, 10002, 10002) != nil || unix.Chmod(private, 0o700) != nil {
		t.Fatal("prepare private provider fixture directory")
	}
	file := filepath.Join(private, "private.txt")
	input := filepath.Join(root, "work/input/aset/files/source.txt")
	if os.WriteFile(file, []byte("private synthetic sentinel"), 0o600) != nil || os.Chown(file, 10002, 10002) != nil ||
		os.WriteFile(input, []byte("immutable source copy"), 0o640) != nil || os.Chown(input, 10001, 29000) != nil {
		t.Fatal("prepare private fixture files")
	}
	for _, relative := range []string{"input", "input/aset", "input/aset/files"} {
		path := filepath.Join(root, relative)
		if os.Mkdir(path, 0o700) != nil || os.Chown(path, 10001, 29000) != nil || os.Chmod(path, 0o550) != nil {
			t.Fatal("prepare read-only original fixture directory")
		}
	}
	original := filepath.Join(root, "input/aset/files/original.txt")
	if os.WriteFile(original, []byte("immutable source copy"), 0o440) != nil || os.Chown(original, 10001, 29000) != nil {
		t.Fatal("prepare read-only original fixture")
	}
	// snapshot stores independent pre-normalization inode metadata and content hash for each protected
	// fixture file; the later readback must match both rather than trusting a successful cleanup return.
	// snapshot хранит исходные inode metadata и хеш содержимого каждого защищённого fixture файла;
	// последующее чтение сверяет оба значения, не полагаясь на один успешный возврат cleanup.
	type snapshot struct {
		stat unix.Stat_t
		sum  [sha256.Size]byte
	}
	before := map[string]snapshot{}
	for _, path := range []string{file, input, original} {
		var stat unix.Stat_t
		body, err := os.ReadFile(path)
		if err != nil || unix.Lstat(path, &stat) != nil {
			t.Fatal("read confined fixture oracle")
		}
		before[path] = snapshot{stat: stat, sum: sha256.Sum256(body)}
	}
	// Копия только собственного test ELF, а не обход private artifact mode.
	source, err := os.Open("/proc/self/exe")
	if err != nil {
		t.Fatal("open fixture executable")
	}
	defer source.Close()
	executable, err := os.OpenFile(filepath.Join(parent, "fixture.test"), os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o500)
	if err != nil {
		t.Fatal("create fixture executable")
	}
	if _, err := io.Copy(executable, source); err != nil || executable.Chmod(0o555) != nil || executable.Sync() != nil || executable.Close() != nil {
		t.Fatal("seal fixture executable")
	}
	executable, err = os.Open(filepath.Join(parent, "fixture.test"))
	if err != nil {
		t.Fatal("open sealed fixture executable")
	}
	defer executable.Close()
	parentFD, err := os.Open(parent)
	if err != nil {
		t.Fatal("open fixture parent")
	}
	defer parentFD.Close()
	for _, stage := range []struct {
		mode string
		uid  uint32
	}{{"BEFORE", 10001}, {"NORMALIZE", 10002}, {"AFTER", 10001}, {"RESET_PRIVATE", 10002}, {"BEFORE", 10001}, {"NORMALIZE_SUCCEEDED", 10002}, {"AFTER", 10001}, {"PRIVATE_FILE", 10001}} {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		command := exec.CommandContext(ctx, "/proc/self/fd/4", "-test.run=^TestProviderWorkspaceAccessKernel$", "-test.timeout=4s")
		command.Env = []string{"LANG=C", "KODEX_WORKSPACE_ACCESS_KERNEL_CHILD=" + stage.mode}
		command.Stdout, command.Stderr = os.Stdout, os.Stderr
		command.ExtraFiles = []*os.File{parentFD, executable}
		command.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: stage.uid, Gid: stage.uid, Groups: []uint32{29000}}}
		err := command.Run()
		cancel()
		if err != nil {
			t.Fatal("closed dual-UID fixture stage failed: " + stage.mode)
		}
	}
	var stat unix.Stat_t
	if unix.Stat(private, &stat) != nil || stat.Uid != 10002 || stat.Gid != 29000 || stat.Mode&0o7777 != 0o750 ||
		unix.Stat(file, &stat) != nil || stat.Uid != 10002 || stat.Gid != 10002 || stat.Mode&0o7777 != 0o600 {
		t.Fatal("kernel fixture permission result mismatch")
	}
	for path, snapshot := range before {
		var after unix.Stat_t
		body, err := os.ReadFile(path)
		if err != nil || unix.Lstat(path, &after) != nil || !sameWorkspaceAccessStat(snapshot.stat, after) || sha256.Sum256(body) != snapshot.sum {
			t.Fatal("private file, input copy or original changed")
		}
	}
}

// workspaceAccessKernelChild executes only a named stage against the inherited disposable fixture fd.
// It checks its expected UID before resets/normalization/canaries and rejects unknown runner stages;
// it is not a general command runner or a way to change the production process identity.
// workspaceAccessKernelChild исполняет лишь именованный этап относительно унаследованного disposable fd.
// Она сверяет ожидаемый UID до reset, нормализации и canary, отвергая неизвестные этапы runner;
// это не общий запуск команд и не способ смены production identity.
func workspaceAccessKernelChild(t *testing.T, mode string) {
	root := "/proc/self/fd/3/root"
	if mode == "RESET_PRIVATE" {
		if os.Geteuid() != 10002 || os.Chmod(filepath.Join(root, "work/private"), 0o700) != nil {
			t.Fatal("reset exact synthetic provider directory")
		}
		return
	}
	if mode == "NORMALIZE" || mode == "NORMALIZE_SUCCEEDED" {
		if os.Geteuid() != 10002 {
			t.Fatal("wrong provider identity")
		}
		directory, err := os.Open(filepath.Join(root, "work"))
		if err != nil {
			t.Fatal("open exact fixture work")
		}
		defer directory.Close()
		want := Result{Outcome: "SUCCEEDED", FinalMessage: "synthetic completed result"}
		if mode == "NORMALIZE" {
			outbox, err := os.Open(filepath.Join(root, ".kodex/outbox"))
			if err != nil {
				t.Fatal("open exact fixture outbox")
			}
			defer outbox.Close()
			if os.WriteFile(filepath.Join(root, ".kodex/outbox/empty.md"), nil, 0o600) != nil {
				t.Fatal("prepare rejected provider artifact")
			}
			assertProviderFilesystemReason(t, publishOutboxDirectory(t.Context(), outbox, 10, 10001, 10002, 29000), errProviderOutboxPublication, filesystemFileSize)
			if os.Remove(filepath.Join(root, ".kodex/outbox/empty.md")) != nil {
				t.Fatal("remove exact synthetic rejected entry")
			}
			want.Outcome, want.FailureCode, want.FinalMessage = "FAILED", "RUNTIME_ARTIFACT_INVALID", "i18n:RUNTIME_ARTIFACT_INVALID"
		}
		got := normalizeCompletedProviderWorkspace(t.Context(), model.Input{}, want, func(ctx context.Context, _ model.Input) error {
			return normalizeWorkspaceAccess(ctx, directory, runtimecontract.RuntimeWorkspacePolicyV1(), 10001, 10002, 29000)
		})
		if got.Outcome != want.Outcome || got.FailureCode != want.FailureCode || got.FinalMessage != want.FinalMessage {
			t.Fatal("failed outbox cleanup changed the terminal failure")
		}
		return
	}
	if os.Geteuid() != 10001 {
		t.Fatal("wrong runner identity")
	}
	switch mode {
	case "BEFORE":
		if err := workspacepolicy.RunCanary(t.Context(), root, runtimecontract.RuntimeWorkspacePolicyV1()); err == nil || workspacepolicy.DenialReason(err) != runtimecontract.RuntimeWorkspaceReadOnly {
			t.Fatal("private directory did not reproduce quota traversal denial")
		}
	case "AFTER":
		if workspacepolicy.RunCanary(t.Context(), root, runtimecontract.RuntimeWorkspacePolicyV1()) != nil {
			t.Fatal("runner metadata canary rejected normalized work")
		}
	case "PRIVATE_FILE":
		if _, err := os.ReadFile(filepath.Join(root, "work/private/private.txt")); !errors.Is(err, syscall.EACCES) {
			t.Fatal("private provider file became readable")
		}
	default:
		t.Fatal("unknown fixture stage")
	}
}

// TestProviderWorkspaceDependencyLinks keeps ordinary package-manager links usable
// after provider completion without granting access outside the work directory.
// TestProviderWorkspaceDependencyLinks сохраняет обычные ссылки зависимостей после
// завершения провайдера, не предоставляя доступ за пределами work.
func TestProviderWorkspaceDependencyLinks(t *testing.T) {
	root, directory, uid, group := workspaceAccessFixture(t)
	if err := os.MkdirAll(filepath.Join(root, "node_modules/.bin"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "node_modules/pkg/bin"), 0o700); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(root, "node_modules/pkg/bin/cli")
	if err := os.WriteFile(target, []byte("synthetic cli"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "node_modules/.bin/cli")
	if err := os.Symlink("../pkg/bin/cli", link); err != nil {
		t.Fatal(err)
	}
	if err := normalizeWorkspaceAccess(t.Context(), directory, runtimecontract.RuntimeWorkspacePolicyV1(), uid, uid, group); err != nil {
		t.Fatal(err)
	}
	if value, err := os.Readlink(link); err != nil || value != "../pkg/bin/cli" {
		t.Fatal("dependency link changed")
	}
	if info, err := os.Stat(target); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatal("target permissions changed")
	}
}

// TestProviderWorkspaceExplicitRepositoryQuota exercises a real metadata walk
// above the default file count while keeping both the default denial and timeout.
// TestProviderWorkspaceExplicitRepositoryQuota проверяет реальный обход метаданных
// сверх default-квоты, сохраняя отказ по умолчанию и ограничение времени.
func TestProviderWorkspaceExplicitRepositoryQuota(t *testing.T) {
	root, _, uid, group := workspaceAccessFixture(t)
	for index := int64(0); index <= runtimecontract.RuntimeWorkspaceDefaultFiles; index++ {
		if err := os.WriteFile(filepath.Join(root, "entry-"+strconv.FormatInt(index, 10)), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	expanded, err := runtimecontract.RuntimeWorkspacePolicyWithLimits(&runtimecontract.RuntimeWorkspaceLimits{MaxBytes: runtimecontract.RuntimeWorkspaceWritableBytes, MaxFiles: 50_000})
	if err != nil {
		t.Fatal(err)
	}
	for _, scenario := range []struct {
		name    string
		policy  runtimecontract.RuntimeWorkspacePolicy
		allowed bool
	}{
		{"default", runtimecontract.RuntimeWorkspacePolicyV1(), false}, {"explicit", expanded, true},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			directory, err := os.Open(root)
			if err != nil {
				t.Fatal(err)
			}
			defer directory.Close()
			ctx, cancel := context.WithTimeout(t.Context(), workspaceAccessBudget)
			defer cancel()
			err = normalizeWorkspaceAccess(ctx, directory, scenario.policy, uid, uid, group)
			if (err == nil) != scenario.allowed {
				t.Fatalf("allowed=%v err=%v", scenario.allowed, err)
			}
		})
	}
}
