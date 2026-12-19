package managedworkspace

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"golang.org/x/sys/unix"
)

// TestStageFolder verifies the local MCP confirmation, byte equality, stable nested names and no overwrite.
// TestStageFolder проверяет подтверждение через MCP, точность байтов, имена вложений и запрет замены.
func TestStageFolder(t *testing.T) {
	handler, _ := handlerFixture(t)
	store := handler.store
	for _, name := range []string{"A", "B"} {
		dir := filepath.Join(store.root, "work", "input", name)
		if os.MkdirAll(dir, 0o770) != nil || os.WriteFile(filepath.Join(dir, "report.pdf"), []byte(name+"\x00\xff"), 0o660) != nil {
			t.Fatal("fixture setup failed")
		}
	}
	args := []byte(`{"path":"outbox/Итог #1","source_path":"work/input","explanation":"Проверка","expected_sha256":"ABSENT"}`)
	result, err := handler.call(t.Context(), "publish-folder", runtimecontract.WorkspaceToolWrite, args)
	if err != nil || result.(map[string]any)["status"] != "STAGED" {
		t.Fatal("folder staging failed", err)
	}
	if _, err := handler.call(t.Context(), "collision", runtimecontract.WorkspaceToolWrite, args); err == nil {
		t.Fatal("duplicate target accepted")
	}
	outbox, err := os.Open(filepath.Join(store.root, ".kodex", "outbox"))
	if err != nil {
		t.Fatal(err)
	}
	defer outbox.Close()
	snapshot := resultSnapshot{remaining: 6, maximum: 2, published: true, pins: make(map[string]unix.Stat_t)}
	if err := store.snapshotDirectory(t.Context(), int(outbox.Fd()), "Итог #1", "Итог #1", &snapshot); err != nil || len(snapshot.files) != 2 {
		t.Fatal("incomplete folder", err)
	}
	for i, name := range []string{"A", "B"} {
		file := snapshot.files[i]
		var result bytes.Buffer
		if digest, err := copyResult(t.Context(), &result, file); err != nil || digest != file.SHA256 {
			t.Fatal("failed to reopen result", err)
		}
		if file.FileName != "report.pdf" || file.FolderPath != "Итог #1/"+name || result.String() != name+"\x00\xff" {
			t.Fatal("changed original")
		}
	}
	if !snapshot.unchanged(t.Context(), int(outbox.Fd())) {
		t.Fatal("stable source rejected")
	}
	if os.WriteFile(filepath.Join(outbox.Name(), "Итог #1", "A", "report.pdf"), []byte("new"), 0o640) != nil || snapshot.unchanged(t.Context(), int(outbox.Fd())) {
		t.Fatal("concurrent change not detected")
	}
}

// TestStageFolderBeyondLegacyLimits stages seventeen nested binary files, including one over 1 MiB,
// at the exact employee quotas and checks each original name and byte in the staged copy.
// TestStageFolderBeyondLegacyLimits подготавливает семнадцать вложенных двоичных файлов, один из них
// больше 1 МиБ, на точной границе квот сотрудника и сверяет имена и байты всех копий с оригиналами.
func TestStageFolderBeyondLegacyLimits(t *testing.T) {
	store := fileStoreFixture(t)
	dir := filepath.Join(store.root, "work", "batch", "Вложение")
	if err := os.MkdirAll(dir, 0o770); err != nil {
		t.Fatal(err)
	}
	expected := make(map[string][]byte)
	for i := range 17 {
		name := strconv.Itoa(i) + ".OPAQUE"
		body := []byte{byte(i)}
		if i == 0 {
			body = bytes.Repeat([]byte{0xff}, (1<<20)+1)
		}
		if err := os.WriteFile(filepath.Join(dir, name), body, 0o660); err != nil {
			t.Fatal(err)
		}
		expected[name] = body
	}
	store.input.EnvironmentPolicy.Resources.WorkspaceLimits = &runtimecontract.RuntimeWorkspaceLimits{
		MaxFiles: store.input.WorkspacePolicy.MaximumFileCount, MaxBytes: store.input.WorkspacePolicy.MaximumWritableBytes,
		ResultExtensions: "opaque", ResultCount: 17, ResultFileBytes: (1 << 20) + 1, ResultTotalBytes: (1 << 20) + 17,
	}
	if _, err := store.stageResult(t.Context(), "work/batch", "outbox/Итог", "ABSENT", "Отчёт"); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(store.root, ".kodex", "outbox", "Итог", "Вложение")
	entries, err := os.ReadDir(target)
	if err != nil || len(entries) != len(expected) {
		t.Fatalf("incomplete staged folder: count=%d error=%v", len(entries), err)
	}
	for name, original := range expected {
		body, err := os.ReadFile(filepath.Join(target, name))
		if err != nil || !bytes.Equal(body, original) {
			t.Fatalf("changed staged file %q: %v", name, err)
		}
	}
}

// TestOutboxReservesCompletionSlots checks staged totals across calls without creating thousands of files.
// The final user file may fill the staging budget while the summary and receipt must retain both slots.
// TestOutboxReservesCompletionSlots проверяет сумму нескольких операций без создания тысяч файлов.
// Последний файл может исчерпать объём подготовки, но две позиции должны остаться под текст и квитанцию.
func TestOutboxReservesCompletionSlots(t *testing.T) {
	store := fileStoreFixture(t)
	staged := outboxUsage{count: int64(runtimecontract.MaximumCompletionFiles) - 3, bytes: runtimecontract.MaximumCompletionTotalBytes - 2}
	if !store.fitsOutbox(staged, 1, 2) {
		t.Fatal("last user file rejected")
	}
	if store.fitsOutbox(staged, 2, 2) || store.fitsOutbox(staged, 1, 3) {
		t.Fatal("staging exceeded file or byte budget")
	}
}

// TestStageFolderRefusal exercises fail-closed selection before any destination becomes visible.
// TestStageFolderRefusal проверяет отказ до появления какой-либо части результата в каталоге выдачи.
func TestStageFolderRefusal(t *testing.T) {
	for _, kind := range []string{"symlink", "hardlink", "fifo", "empty", "blank", "quota", "no explanation"} {
		t.Run(kind, func(t *testing.T) {
			store := fileStoreFixture(t)
			dir := filepath.Join(store.root, "work", "data")
			first := filepath.Join(dir, "a.txt")
			if os.Mkdir(dir, 0o770) != nil || os.WriteFile(first, []byte("original"), 0o660) != nil {
				t.Fatal("fixture setup failed")
			}
			other := filepath.Join(dir, "b")
			explanation := "summary"
			var err error
			switch kind {
			case "symlink":
				err = os.Symlink("a.txt", other)
			case "hardlink":
				err = os.Link(first, other)
			case "fifo":
				err = unix.Mkfifo(other, 0o600)
			case "empty":
				err = os.Mkdir(other, 0o770)
			case "blank":
				err = os.WriteFile(other, nil, 0o660)
			case "quota":
				store.input.WorkspacePolicy, err = runtimecontract.RuntimeWorkspacePolicyWithLimits(&runtimecontract.RuntimeWorkspaceLimits{MaxBytes: 10, MaxFiles: 100})
			case "no explanation":
				explanation = " "
			}
			if err != nil {
				t.Fatal(err)
			}
			if _, err := store.stageResult(t.Context(), "work/data", "outbox/result", "ABSENT", explanation); err == nil {
				t.Fatal("unsafe publication accepted")
			}
			entries, err := os.ReadDir(filepath.Join(store.root, ".kodex", "outbox"))
			if err != nil || len(entries) != 0 {
				t.Fatal("incomplete tree visible")
			}
		})
	}
}

// stagingRaceContext changes the source only after the private output appears under the held lock.
// stagingRaceContext меняет источник только после появления временного результата под блокировкой.
type stagingRaceContext struct {
	context.Context
	outbox string
	change func()
	once   sync.Once
}

// Err schedules the competing filesystem update at a cancellation checkpoint without timing sleeps.
// Err инициирует конкурирующую запись в точке проверки отмены без зависимости от скорости диска.
func (race *stagingRaceContext) Err() error {
	entries, err := os.ReadDir(race.outbox)
	if err == nil && len(entries) > 0 && TemporaryResult(entries[0].Name()) {
		race.once.Do(race.change)
	}
	return race.Context.Err()
}

// TestStageSourceRace exercises both kinds of source, including replacements with identical content.
// TestStageSourceRace проверяет оба вида источников, включая подмену с совпадающими байтами.
func TestStageSourceRace(t *testing.T) {
	for _, kind := range []string{"file", "folder", "link", "remove", "cancel"} {
		t.Run(kind, func(t *testing.T) {
			store := fileStoreFixture(t)
			outbox := filepath.Join(store.root, ".kodex", "outbox")
			source := filepath.Join(store.root, "work", "input")
			if err := os.Mkdir(source, 0o770); err != nil {
				t.Fatal(err)
			}
			leaf := filepath.Join(source, "report.md")
			if err := os.WriteFile(leaf, []byte("abc"), 0o660); err != nil {
				t.Fatal(err)
			}
			selector := "work/input"
			if kind == "file" {
				selector += "/report.md"
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			changed := false
			race := &stagingRaceContext{Context: ctx, outbox: outbox, change: func() {
				changed = true
				if kind == "cancel" {
					cancel()
					return
				}
				if err := os.Rename(leaf, leaf+".old"); err != nil {
					t.Fatal(err)
				}
				if kind == "remove" {
					return
				}
				if kind == "link" {
					if err := os.Symlink(leaf+".old", leaf); err != nil {
						t.Fatal(err)
					}
				} else if err := os.WriteFile(leaf, []byte("abc"), 0o660); err != nil {
					t.Fatal(err)
				}
			}}
			if _, err := store.stageResult(race, selector, "outbox/target", "ABSENT", "Отчёт"); err == nil || !changed {
				t.Fatal("source race missed")
			}
			if entries, err := os.ReadDir(outbox); err != nil || len(entries) != 0 {
				t.Fatal("partial publication survived")
			}
		})
	}
}

// TestStageSelectionLimits accumulates user documents across calls, excluding only top-level system receipts.
// TestStageSelectionLimits учитывает файлы нескольких вызовов, исключая лишь служебные записи верхнего уровня.
func TestStageSelectionLimits(t *testing.T) {
	for _, kind := range []string{"count", "total", "extension", "size", "explanation", "single-last"} {
		t.Run(kind, func(t *testing.T) {
			store := fileStoreFixture(t)
			dir := filepath.Join(store.root, "work", "batch")
			if err := os.Mkdir(dir, 0o770); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "result.md"), []byte("abc"), 0o660); err != nil {
				t.Fatal(err)
			}
			limits := &runtimecontract.RuntimeWorkspaceLimits{MaxFiles: 100, MaxBytes: 1 << 20, ResultExtensions: "md", ResultFileBytes: 3, ResultTotalBytes: 6, ResultCount: 2}
			store.input.EnvironmentPolicy.Resources.WorkspaceLimits = limits
			outbox := filepath.Join(store.root, ".kodex", "outbox")
			if err := os.WriteFile(filepath.Join(outbox, "workspace-write-result.json"), []byte("receipt"), 0o640); err != nil {
				t.Fatal(err)
			}
			source, target, explanation := "work/batch/result.md", "outbox/file.md", "Отчёт"
			if kind == "count" || kind == "total" {
				if _, err := store.stageResult(t.Context(), source, target, "ABSENT", explanation); err != nil {
					t.Fatal(err)
				}
				source, target = "work/batch", "outbox/folder"
			}
			switch kind {
			case "count":
				limits.ResultCount = 1
			case "total":
				limits.ResultTotalBytes = 5
			case "extension":
				target = "outbox/file.bin"
			case "size":
				limits.ResultFileBytes = 2
			case "explanation":
				explanation = " "
			case "single-last":
				limits.ResultCount = 1
				if _, err := store.stageResult(t.Context(), "work/batch", "outbox/folder", "ABSENT", explanation); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := store.stageResult(t.Context(), source, target, "ABSENT", explanation); err == nil {
				t.Fatal("invalid staging accepted")
			}
			if _, err := os.Stat(filepath.Join(outbox, filepath.Base(target))); !os.IsNotExist(err) {
				t.Fatal("refused target appeared")
			}
		})
	}
}

// TestOutboxEditLimits checks text writes and exact replacement deltas under the same quotas as selected bytes.
// TestOutboxEditLimits сверяет квоты прямой записи текста и замены с учётом освобождённых байтов.
func TestOutboxEditLimits(t *testing.T) {
	store := fileStoreFixture(t)
	store.input.EnvironmentPolicy.Resources.WorkspaceLimits = &runtimecontract.RuntimeWorkspaceLimits{
		MaxFiles: 100, MaxBytes: 1 << 20, ResultExtensions: "md", ResultTotalBytes: 4, ResultCount: 2,
	}
	if _, err := store.write(t.Context(), "outbox/a.txt", "a", "ABSENT"); err == nil {
		t.Fatal("extension accepted")
	}
	digest, err := store.write(t.Context(), "outbox/a.md", "aa", "ABSENT")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.write(t.Context(), "outbox/b.md", "bb", "ABSENT"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.write(t.Context(), "outbox/a.md", "aaa", digest); err == nil {
		t.Fatal("excess replacement accepted")
	}
	if _, err := store.write(t.Context(), "outbox/a.md", "a", digest); err != nil {
		t.Fatal("exact replacement rejected", err)
	}
	if _, err := store.write(t.Context(), "outbox/c.md", "c", "ABSENT"); err == nil {
		t.Fatal("excess count accepted")
	}
}

// TestStageLargeSourceStreamsOriginal verifies single-file and directory publication independently
// of inline text reads and checks the workspace budget includes both copies.
// TestStageLargeSourceStreamsOriginal проверяет выдачу файла и каталога независимо от чтения текста
// и учитывает в квоте рабочей области обе копии.
func TestStageLargeSourceStreamsOriginal(t *testing.T) {
	for _, folder := range []bool{false, true} {
		t.Run(strconv.FormatBool(folder), func(t *testing.T) {
			store := fileStoreFixture(t)
			const size = 17<<20 + 37
			name := "batch/data.bin"
			original := filepath.Join(store.root, "work", name)
			if os.Mkdir(filepath.Dir(original), 0o770) != nil || os.WriteFile(original, []byte("original"), 0o660) != nil || os.Truncate(original, size) != nil {
				t.Fatal("setup failed")
			}
			target := "copy.bin"
			if folder {
				name = "batch"
				target = "copy"
			}
			stage := func() (string, error) {
				return store.stageResult(t.Context(), "work/"+name, "outbox/"+target, "ABSENT", "Отчёт")
			}
			setLimit := func(n int64) {
				policy, err := runtimecontract.RuntimeWorkspacePolicyWithLimits(&runtimecontract.RuntimeWorkspaceLimits{MaxBytes: n, MaxFiles: 100})
				if err != nil {
					t.Fatal(err)
				}
				store.input.WorkspacePolicy = policy
			}
			setLimit(2*size - 1)
			if _, err := stage(); err == nil {
				t.Fatal("staging ignored workspace capacity")
			}
			setLimit(2 * size)
			if _, err := stage(); err != nil {
				t.Fatal(err)
			}
			destination := filepath.Join(store.root, ".kodex", "outbox", target)
			if folder {
				destination = filepath.Join(destination, "data.bin")
			}
			if err := os.WriteFile(original, []byte("changed"), 0o660); err != nil {
				t.Fatal(err)
			}
			got, err := os.Open(destination)
			if err != nil {
				t.Fatal(err)
			}
			defer got.Close()
			var head [8]byte
			info, err := got.Stat()
			if err != nil || info.Size() != size || info.Mode().Perm() != 0o640 {
				t.Fatal("invalid copy")
			}
			if _, err := got.ReadAt(head[:], 0); err != nil || string(head[:]) != "original" {
				t.Fatal("staged copy changed")
			}
		})
	}
}

// TestPublishedFolderPinsAncestors detects a renamed directory even if the same original inode reappears.
// TestPublishedFolderPinsAncestors выявляет переименование каталога даже при возврате исходного inode.
func TestPublishedFolderPinsAncestors(t *testing.T) {
	store := fileStoreFixture(t)
	root := filepath.Join(store.root, ".kodex", "outbox")
	dir := filepath.Join(root, "batch")
	if os.Mkdir(dir, 0o750) != nil || unix.Chmod(dir, 0o2750) != nil || os.WriteFile(filepath.Join(dir, "data"), []byte("data"), 0o640) != nil || unix.Chmod(filepath.Join(dir, "data"), 0o640) != nil {
		t.Fatal("setup failed")
	}
	outbox, err := os.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer outbox.Close()
	snapshot := resultSnapshot{remaining: 4, maximum: 1, published: true, pins: make(map[string]unix.Stat_t)}
	if err := store.snapshotDirectory(t.Context(), int(outbox.Fd()), "batch", "batch", &snapshot); err != nil {
		t.Fatal(err)
	}
	source := snapshot.files[0]
	stream, err := source.Open()
	if err != nil {
		t.Fatal(err)
	}
	if os.Rename(dir, dir+"-moved") != nil || os.Mkdir(dir, 0o750) != nil || os.Rename(filepath.Join(dir+"-moved", "data"), filepath.Join(dir, "data")) != nil {
		t.Fatal("replacement failed")
	}
	if stream.Close() == nil {
		t.Fatal("late replacement accepted")
	}
	if replay, err := source.Open(); err == nil {
		replay.Close()
		t.Fatal("replaced directory accepted on replay")
	}
}
