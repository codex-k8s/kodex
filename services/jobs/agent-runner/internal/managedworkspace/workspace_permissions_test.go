package managedworkspace

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
)

// permissionsFixture checks policy adhesion with the same serialized owner response as the live handler.
// permissionsFixture сверяет привязку к политике с таким же ответом владельца, как в рабочем обработчике.
func permissionsFixture(t *testing.T, rights *runtimecontract.RuntimeWorkspacePermissions) *Handler {
	t.Helper()
	h, _ := handlerFixture(t)
	h.store.input.EnvironmentPolicy.Resources.WorkspacePermissions = rights
	h.owner = func(_ context.Context, _, _ string, _ map[string]any) (map[string]any, error) {
		return map[string]any{"profile": "managed-workspace-v1", "input_digest": h.store.input.InputDigest, "tools": runtimecontract.RuntimeWorkspaceToolNames(h.store.input), "permissions": rights}, nil
	}
	return h
}

// TestWorkspacePermissionMatrix exercises all non-overlapping rights on physical files. Folder
// publication is independent of writing into subdirectories and of standalone file publication.
// TestWorkspacePermissionMatrix проверяет независимые права на реальных файлах. Публикация
// папки отделена от записи внутри подкаталогов и передачи отдельных файлов.
func TestWorkspacePermissionMatrix(t *testing.T) {
	ctx := t.Context()
	p := &runtimecontract.RuntimeWorkspacePermissions{}
	h := permissionsFixture(t, p)
	if len(Tools(h.store.input)) != 0 || h.Ready(ctx) != nil {
		t.Fatal("empty catalog was not closed and usable")
	}
	const create = `{"path":"work/sub/report.txt","text":"hello","expected_sha256":"ABSENT"}`
	call := func(tool, args string, allowed bool) any {
		t.Helper()
		value, err := h.call(ctx, "test-permission", tool, json.RawMessage(args))
		if (err == nil) != allowed {
			t.Fatalf("tool %s allowed=%t: %v", tool, allowed, err)
		}
		return value
	}
	call(runtimecontract.WorkspaceToolWrite, create, false)
	p.Create = true
	result := call(runtimecontract.WorkspaceToolWrite, create, true)
	digest := result.(map[string]any)["sha256"].(string)
	update := strings.Replace(create, "ABSENT", digest, 1)
	call(runtimecontract.WorkspaceToolWrite, update, false)
	call(runtimecontract.WorkspaceToolRead, `{"path":"work/sub/report.txt"}`, false)
	call(runtimecontract.WorkspaceToolList, `{"path":"work"}`, false)
	const file = `{"source_path":"work/sub/report.txt","path":"outbox/report.txt","expected_sha256":"ABSENT","explanation":"report"}`
	const folder = `{"source_path":"work/sub","path":"outbox/folder","expected_sha256":"ABSENT","explanation":"folder"}`
	call(runtimecontract.WorkspaceToolWrite, file, false)
	call(runtimecontract.WorkspaceToolWrite, folder, false)
	call(runtimecontract.WorkspaceToolWrite, strings.Replace(create, "work/sub", "outbox", 1), false)
	p.Create = false
	p.Update = true
	call(runtimecontract.WorkspaceToolWrite, update, true)
	call(runtimecontract.WorkspaceToolWrite, strings.Replace(create, "report", "new", 1), false)
	p.Update = false
	p.Read = true
	call(runtimecontract.WorkspaceToolRead, `{"path":"work/sub/report.txt"}`, true)
	call(runtimecontract.WorkspaceToolList, `{"path":"work"}`, true)
	p.PublishFiles = true
	call(runtimecontract.WorkspaceToolWrite, folder, false)
	call(runtimecontract.WorkspaceToolWrite, file, true)
	p.PublishFiles = false
	p.PublishFolders = true
	call(runtimecontract.WorkspaceToolWrite, strings.Replace(file, "outbox/report", "outbox/new", 1), false)
	call(runtimecontract.WorkspaceToolWrite, folder, true)
	p.PublishFolders = false
	call(runtimecontract.WorkspaceToolRemove, `{"path":"work/sub/report.txt","expected_sha256":"`+digest+`"}`, false)
}

// TestWorkspacePermissionsProtectOriginal verifies that even a fully privileged
// file tool can edit, stage and delete only a distinct working copy of the input.
// TestWorkspacePermissionsProtectOriginal проверяет, что при всех выданных правах
// инструмент меняет, публикует и удаляет только отдельную рабочую копию оригинала.
func TestWorkspacePermissionsProtectOriginal(t *testing.T) {
	h := permissionsFixture(t, &runtimecontract.RuntimeWorkspacePermissions{
		Read: true, Create: true, Update: true, Remove: true, PublishFiles: true, PublishFolders: true,
	})
	const original = "input/aset_source/files/source.txt"
	const copyPath = "work/" + original
	source := filepath.Join(h.store.root, original)
	if err := os.MkdirAll(filepath.Dir(source), 0o770); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(source, []byte("original"), 0o600); err != nil {
		t.Fatal(err)
	}
	digest, err := h.store.write(t.Context(), copyPath, "original", "ABSENT")
	if err != nil {
		t.Fatal(err)
	}
	invoke := func(tool string, args map[string]string, allowed bool) map[string]any {
		t.Helper()
		raw, err := json.Marshal(args)
		if err != nil {
			t.Fatal(err)
		}
		result, err := h.call(t.Context(), "permission-copy", tool, raw)
		if (err == nil) != allowed {
			t.Fatalf("tool %s allowed=%t: %v", tool, allowed, err)
		}
		if !allowed {
			return nil
		}
		return result.(map[string]any)
	}
	for _, selector := range []string{original, "/workspace/" + original, "work/../" + original} {
		invoke(runtimecontract.WorkspaceToolWrite, map[string]string{"path": selector, "text": "changed", "expected_sha256": digest}, false)
		invoke(runtimecontract.WorkspaceToolRemove, map[string]string{"path": selector, "expected_sha256": digest}, false)
		invoke(runtimecontract.WorkspaceToolWrite, map[string]string{"source_path": selector, "path": "outbox/result.txt", "expected_sha256": "ABSENT", "explanation": "result"}, false)
	}
	update := invoke(runtimecontract.WorkspaceToolWrite, map[string]string{"path": copyPath, "text": "changed", "expected_sha256": digest}, true)
	invoke(runtimecontract.WorkspaceToolWrite, map[string]string{"source_path": copyPath, "path": "outbox/result.txt", "expected_sha256": "ABSENT", "explanation": "result"}, true)
	invoke(runtimecontract.WorkspaceToolRemove, map[string]string{"path": copyPath, "expected_sha256": update["sha256"].(string)}, true)
	for selector, expected := range map[string]string{original: "original", ".kodex/outbox/result.txt": "changed"} {
		if raw, err := os.ReadFile(filepath.Join(h.store.root, selector)); err != nil || string(raw) != expected {
			t.Fatalf("unexpected bytes at %s: %v", selector, err)
		}
	}
	if _, err := os.Stat(filepath.Join(h.store.root, copyPath)); !os.IsNotExist(err) {
		t.Fatal("working copy still exists")
	}
}

// TestWorkspaceEntryRemoval confines deletes to one exact hash or empty directory and rechecks
// current authority under the writer fence immediately before unlinking.
// TestWorkspaceEntryRemoval ограничивает удаление одним файлом с точным хешем или пустой
// папкой и проверяет актуальность допуска под блокировкой прямо перед удалением.
func TestWorkspaceEntryRemoval(t *testing.T) {
	p := &runtimecontract.RuntimeWorkspacePermissions{Create: true, Remove: true}
	h := permissionsFixture(t, p)
	ctx := t.Context()
	invoke := func(tool, selector, expected string, ok bool) {
		t.Helper()
		values := map[string]string{"path": selector}
		if expected != "" {
			values["expected_sha256"] = expected
		}
		raw, _ := json.Marshal(values)
		if _, err := h.call(ctx, "entry-test", tool, raw); (err == nil) != ok {
			t.Fatalf("entry %q: allowed=%t, err=%v", selector, ok, err)
		}
	}
	mkdir, remove := runtimecontract.WorkspaceToolMkdir, runtimecontract.WorkspaceToolRemove
	for _, selector := range []string{"work", "outbox/new", "input/a", "work/../file", "work/missing/sub", "/tmp/x"} {
		invoke(mkdir, selector, "", false)
		invoke(remove, selector, "EMPTY_DIRECTORY", false)
	}
	invoke(mkdir, "work/test", "", true)
	invoke(mkdir, "work/test", "", false)
	const name = "work/test/item"
	digest, err := h.store.write(ctx, name, "immutable", "ABSENT")
	if err != nil {
		t.Fatal(err)
	}
	invoke(remove, "work/test", "EMPTY_DIRECTORY", false)
	invoke(remove, name, strings.Repeat("0", 64), false)
	invoke(remove, name, "EMPTY_DIRECTORY", false)
	root := h.store.root
	if os.Symlink("item", filepath.Join(root, "work/test/link")) != nil || os.Link(filepath.Join(root, name), filepath.Join(root, "work/test/alias")) != nil {
		t.Fatal("synthetic links unavailable")
	}
	invoke(remove, "work/test/link", digest, false)
	invoke(remove, name, digest, false)
	for _, link := range []string{"link", "alias"} {
		if err := os.Remove(filepath.Join(root, "work/test", link)); err != nil {
			t.Fatal(err)
		}
	}
	original := h.owner
	h.owner = func(ctx context.Context, id, tool string, args map[string]any) (map[string]any, error) {
		if strings.HasSuffix(id, "-commit") {
			return nil, errFiles
		}
		return original(ctx, id, tool, args)
	}
	invoke(remove, name, digest, false)
	h.owner = original
	invoke(remove, name, digest, true)
	invoke(remove, name, digest, false)
	invoke(remove, "work/test", "EMPTY_DIRECTORY", true)
}

// TestWorkspacePolicyMismatchAndCommandIsolation checks revocation despite an unchanged catalog
// and suppresses direct command execution whenever a single working copy right is disabled.
// TestWorkspacePolicyMismatchAndCommandIsolation проверяет отзыв при неизменном каталоге
// и блокирует прямой запуск команд при запрете хотя бы одной операции над копией.
func TestWorkspacePolicyMismatchAndCommandIsolation(t *testing.T) {
	p := &runtimecontract.RuntimeWorkspacePermissions{Read: true, Create: true, Update: true, Remove: true}
	h := permissionsFixture(t, p)
	changed := *p
	changed.PublishFiles = true
	h.store.input.EnvironmentPolicy.Resources.WorkspacePermissions = &changed
	if h.Ready(t.Context()) == nil {
		t.Fatal("mismatched policy admitted")
	}
	input := h.store.input
	input.EnvironmentPolicy.Resources.WorkspaceCommands = &runtimecontract.RuntimeWorkspaceCommands{Mode: runtimecontract.WorkspaceCommandsYOLO}
	if !runtimecontract.RuntimeWorkspaceExecutorAvailable(input) {
		t.Fatal("publication flags blocked commands")
	}
	for _, right := range []*bool{&changed.Read, &changed.Create, &changed.Update, &changed.Remove} {
		*right = false
		if runtimecontract.RuntimeWorkspaceExecutorAvailable(input) || slices.Contains(runtimecontract.RuntimeWorkspaceToolNames(input), runtimecontract.WorkspaceToolExecute) {
			t.Fatal("command may bypass operation rights")
		}
		*right = true
	}
}
