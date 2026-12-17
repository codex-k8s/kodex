package managedworkspace

import (
	"os"
	"path/filepath"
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
		if file.FileName != "report.pdf" || file.FolderPath != "Итог #1/"+name || string(file.Content) != name+"\x00\xff" {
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
				store.input.WorkspacePolicy.MaximumWritableBytes = 10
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
