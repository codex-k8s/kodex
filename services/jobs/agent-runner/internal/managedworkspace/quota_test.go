package managedworkspace

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	workspacefs "github.com/codex-k8s/kodex/services/jobs/agent-runner/internal/workspace"
	"golang.org/x/sys/unix"
)

// setTestQuota installs a validated byte and entry budget on a disposable workspace.
// setTestQuota задаёт проверенный лимит байтов и записей в одноразовой рабочей области.
func setTestQuota(t *testing.T, store *fileStore, bytes, entries int64) {
	t.Helper()
	var err error
	store.input.WorkspacePolicy, err = runtimecontract.RuntimeWorkspacePolicyWithLimits(&runtimecontract.RuntimeWorkspaceLimits{MaxBytes: bytes, MaxFiles: entries})
	if err != nil {
		t.Fatal(err)
	}
}

// TestManagedQuotaMatchesCanary compares the two locked counters and the actual write
// decision, including staging a replacement while its previous inode still exists.
// TestManagedQuotaMatchesCanary сверяет под блокировкой оба расчёта и фактический допуск
// записи, включая подготовку замены при существовании предыдущего файла.
func TestManagedQuotaMatchesCanary(t *testing.T) {
	for _, tc := range []struct {
		name           string
		bytes, entries int64
		replace, allow bool
	}{
		{"create exact", 7, 8, false, true},
		{"create byte", 6, 8, false, false},
		{"create entry", 7, 7, false, false},
		{"replace exact", 10, 9, true, true},
		{"replace byte", 9, 9, true, false},
		{"replace entry", 10, 8, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := fileStoreFixture(t)
			for _, dir := range []string{".kodex/inbox", ".kodex/state", "input"} {
				if err := os.Mkdir(filepath.Join(store.root, dir), 0o750); err != nil {
					t.Fatal(err)
				}
			}
			for _, p := range []string{"AGENTS.md", ".kodex/inbox/prompt.md", "input/original", ".kodex/state/other"} {
				if err := os.WriteFile(filepath.Join(store.root, p), []byte("ab"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			ctx := t.Context()
			expected := "ABSENT"
			if tc.replace {
				var err error
				expected, err = store.write(ctx, "work/item", "old", expected)
				if err != nil {
					t.Fatal(err)
				}
			}
			var info unix.Stat_t
			if err := unix.Lstat(filepath.Join(store.root, "work"), &info); err != nil {
				t.Fatal(err)
			}
			digest := sha256.Sum256(nil)
			receipt := &workspacefs.PrivateUsage{Binding: store.input.InputDigest, Device: uint64(info.Dev), Inode: info.Ino, Roots: hex.EncodeToString(digest[:])}
			store.meter = new(UsageMeter)
			store.meter.current.Store(receipt)
			setTestQuota(t, store, tc.bytes, tc.entries)
			lock, err := workspacefs.Lock(ctx, store.root)
			if err != nil {
				t.Fatal(err)
			}
			entries, size, countErr := store.totalUsage(ctx, int(lock.Fd()))
			sizeWant, _, entriesWant, fullErr := workspacefs.WritableUsageUnderLock(workspacefs.WithPrivateUsage(ctx, receipt), store.root, store.input.WorkspacePolicy)
			if lock.Close() != nil || countErr != nil || fullErr != nil || size != sizeWant || entries != entriesWant {
				t.Errorf("managed usage (%d, %d, %v), full (%d, %d, %v)", size, entries, countErr, sizeWant, entriesWant, fullErr)
			}
			_, err = store.write(ctx, "work/item", "new", expected)
			if (err == nil) != tc.allow {
				t.Errorf("write admission: %v", err)
			}
			actual, err := os.ReadFile(filepath.Join(store.root, "work/item"))
			switch {
			case tc.allow:
				if err != nil || string(actual) != "new" {
					t.Fatal("missing replacement")
				}
			case tc.replace:
				if err != nil || string(actual) != "old" {
					t.Fatal("previous file changed")
				}
			default:
				if !os.IsNotExist(err) {
					t.Fatal("unexpected file")
				}
			}
		})
	}
}

// TestManagedQuotaInstall checks the shared budget before starting and before publishing
// a synthetic installation. No real manager or external registry participates.
// TestManagedQuotaInstall проверяет общий лимит перед началом и публикацией тестовой
// установки. Реальный менеджер пакетов и внешний реестр не используются.
func TestManagedQuotaInstall(t *testing.T) {
	for _, tc := range []struct {
		name           string
		bytes, entries int64
		start, allow   bool
	}{
		{"before staging", 5, 6, false, false},
		{"temporary bytes", 4, 9, true, false},
		{"temporary entries", 5, 8, true, false},
		{"exact", 5, 9, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := installerFixture(t, runtimecontract.PackagePython)
			setTestQuota(t, h.store, tc.bytes, tc.entries)
			started := false
			h.execute = func(_ context.Context, r ExecutorRequest) (CommandResult, error) {
				started = true
				for path, data := range map[string]string{"modules/main.py": "ab", "temp/log": "abc"} {
					if err := os.WriteFile(filepath.Join(h.store.root, r.Directory, path), []byte(data), 0o600); err != nil {
						t.Fatal(err)
					}
				}
				return CommandResult{Status: "SUCCEEDED"}, nil
			}
			raw, err := json.Marshal(packageArguments{Ecosystem: runtimecontract.PackagePython, Name: "fixturemain", Version: "1.0.0", Path: "work/modules"})
			if err != nil {
				t.Fatal(err)
			}
			_, err = h.install(t.Context(), "package-quota", raw)
			if started != tc.start || (err == nil) != tc.allow {
				t.Errorf("start %t, admission %v", started, err)
			}
			entries, err := os.ReadDir(filepath.Join(h.store.root, "work"))
			if err != nil || !tc.allow && len(entries) != 0 || tc.allow && (len(entries) != 1 || entries[0].Name() != "modules") {
				t.Fatal("unexpected installation directory")
			}
		})
	}
}

// TestManagedQuotaGitExport checks the transient bundle while it still occupies the
// workspace. The fake executor only writes the requested synthetic local file.
// TestManagedQuotaGitExport проверяет временный пакет, пока он занимает место.
// Тестовый исполнитель записывает только запрошенный локальный файл с тестовыми данными.
func TestManagedQuotaGitExport(t *testing.T) {
	for _, tc := range []struct {
		name           string
		bytes, entries int64
		allow          bool
	}{
		{"exact", 5, 7, true}, {"bytes", 4, 7, false}, {"entries", 5, 6, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, _ := gitFixture(t, "gitlab")
			setTestQuota(t, h.store, tc.bytes, tc.entries)
			if err := os.Mkdir(filepath.Join(h.store.root, "work/source"), 0o750); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(h.store.root, "AGENTS.md"), []byte("ab"), 0o600); err != nil {
				t.Fatal(err)
			}
			g := gitRequest{Directory: "work/source", Head: strings.Repeat("a", 40), Base: gitZero, Old: gitZero, Branch: "test"}
			h.execute = func(_ context.Context, r ExecutorRequest) (CommandResult, error) {
				if i := slices.Index(r.Arguments, "bundle"); i >= 0 {
					name := r.Arguments[i+2]
					if !strings.HasPrefix(name, "../.git-export-") {
						t.Fatal("unexpected staging path")
					}
					if err := os.WriteFile(filepath.Join(h.store.root, "work", filepath.Base(name)), []byte("abc"), 0o600); err != nil {
						t.Fatal(err)
					}
				}
				return CommandResult{Status: "SUCCEEDED", Output: g.Head}, nil
			}
			raw, err := h.gitBundle(t.Context(), g)
			if (err == nil) != tc.allow || tc.allow && string(raw) != "abc" || !tc.allow && len(raw) > 0 {
				t.Errorf("bundle admission: %v", err)
			}
			entries, err := os.ReadDir(filepath.Join(h.store.root, "work"))
			if err != nil || len(entries) != 1 || entries[0].Name() != "source" {
				t.Fatal("bundle retained")
			}
		})
	}
}

// TestManagedQuotaFailsClosed denies effects if a preflight cannot establish the complete
// budget, even for an otherwise empty workspace. No partial parent directory is left.
// TestManagedQuotaFailsClosed запрещает запись при неполном расчёте даже в пустой рабочей
// области. Не должны оставаться частично созданные родительские каталоги.
func TestManagedQuotaFailsClosed(t *testing.T) {
	for _, tc := range []string{"missing receipt", "service path", "entries", "bytes", "cancel"} {
		t.Run(tc, func(t *testing.T) {
			store := fileStoreFixture(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			switch tc {
			case "missing receipt":
				store.meter = new(UsageMeter)
			case "service path":
				if err := os.Symlink("work", filepath.Join(store.root, "link")); err != nil {
					t.Fatal(err)
				}
			case "entries":
				setTestQuota(t, store, 10, 6)
			case "bytes":
				setTestQuota(t, store, 1, 7)
			case "cancel":
				cancel()
			}
			if _, err := store.write(ctx, "work/a/b/item", "12", "ABSENT"); err == nil {
				t.Fatal("incomplete budget allowed a write")
			}
			if _, err := os.Stat(filepath.Join(store.root, "work/a")); !os.IsNotExist(err) {
				t.Fatal("unexpected parent")
			}
		})
	}
}

// TestManagedQuotaLockedRoot rejects combining counts taken from separate workspace roots.
// TestManagedQuotaLockedRoot отклоняет объединение счётчиков из разных рабочих каталогов.
func TestManagedQuotaLockedRoot(t *testing.T) {
	store := fileStoreFixture(t)
	other := fileStoreFixture(t)
	lock, err := workspacefs.Lock(t.Context(), other.root)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if _, _, err := store.totalUsage(t.Context(), int(lock.Fd())); err == nil {
		t.Fatal("mismatched lock accepted")
	}
}
