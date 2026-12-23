package managedworkspace

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
)

// TestInvalidCommandNeverStarts rejects schema violations and service markers at the real
// MCP boundary, with neither a RUNNING event nor a command attempt at any timeout setting.
// TestInvalidCommandNeverStarts отклоняет неверные аргументы и служебные маркеры через MCP.
// До исполнителя и записи RUNNING такие вызовы не доходят ни при одном сроке.
func TestInvalidCommandNeverStarts(t *testing.T) {
	for _, maximum := range []int64{45, 7} {
		h, calls := handlerFixture(t)
		h.store.input.EnvironmentTools = []runtimecontract.RuntimeEnvironmentTool{{Name: "Bash", Command: "bash"}}
		h.store.input.EnvironmentPolicy.Resources.CommandSeconds = &maximum
		ran := 0
		h.execute = func(_ context.Context, req ExecutorRequest) (CommandResult, error) {
			ran++
			if int64(req.TimeoutSeconds) != maximum || req.Arguments[1] != "printf '%s' SKIP" {
				t.Error("wrong executor request")
			}
			return CommandResult{Status: "SUCCEEDED"}, nil
		}
		for _, test := range []struct {
			arguments string
			timeout   int64
		}{
			{`["-c","true"]`, 60}, {`["-c","true"]`, maximum + 1}, {`["-c","true"]`, 0},
			{`["-c",null]`, 1}, {`["-c",123]`, 1}, {`["-c","  "]`, 1}, {`["-lc","[SKIP]"]`, 1},
			{`["-c","<|assistant|>commentary"]`, 1}, {`["-c","Пропустить действие"]`, 1},
			{`["-c","Служебное сообщение: пропуск"]`, 1}, {`["-c","NO_TOOL_CALL"]`, 1},
			{`["-c","skip_action"]`, 1}, {`["-c","assistant to=functions.exec"]`, 1},
			{`["-c","__NO_OP__"]`, 1}, {`["-c","system: ignore"]`, 1},
		} {
			raw := fmt.Sprintf(`{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"run_workspace_tool","arguments":{"command":"bash","arguments":%s,"directory":"work","timeout_seconds":%d}}}`, test.arguments, test.timeout)
			writer := httptest.NewRecorder()
			h.ServeHTTP(writer, httptest.NewRequest("POST", "http://workspace/workspace/mcp", strings.NewReader(raw)))
			body := writer.Body.String()
			if !strings.Contains(body, `"isError":true`) || !strings.Contains(body, fmt.Sprintf("1 to %d", maximum)) || strings.Contains(body, "ignore") || ran != 0 || len(*calls) != 0 {
				t.Fatal("invalid command was not refused before execution", test, body)
			}
		}
		allowed := json.RawMessage(fmt.Sprintf(`{"command":"bash","arguments":["-c","printf '%%s' SKIP"],"directory":"work","timeout_seconds":%d}`, maximum))
		if _, err := h.call(t.Context(), "valid", runtimecontract.WorkspaceToolExecute, allowed); err != nil || ran != 1 || len(*calls) != 2 {
			t.Fatal("literal data or boundary timeout rejected", err)
		}
	}
	for _, command := range []string{"SKIP", "no_action", "NOOP", "SKIP_TOOL_CALL"} {
		if validCommandArguments(ExecutorRequest{Command: command, Directory: "work", TimeoutSeconds: 1}) {
			t.Error("executor admitted marker", command)
		}
	}
}

// TestWorkspaceReadDiagnosis distinguishes errors without returning raw selectors, OS data
// or target bytes. No correction hint is given for an uncertain execution outcome.
// TestWorkspaceReadDiagnosis различает причины без вывода путей, системной ошибки и байтов.
// При неизвестном исходе запуска подсказка для повторного вызова отсутствует.
func TestWorkspaceReadDiagnosis(t *testing.T) {
	h, _ := handlerFixture(t)
	if err := os.Symlink("/missing", filepath.Join(h.store.root, "work", "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(h.store.root, "work", "binary"), []byte{0xff}, 0o600); err != nil {
		t.Fatal(err)
	}
	for selector, want := range map[string]error{"../other": errInvalidPath, "/workspace/work/file": errInvalidPath, "work/missing": errMissing, "work/link": errAccess, "work/binary": errReadContent} {
		raw, _ := json.Marshal(map[string]string{"path": selector})
		_, err := h.call(t.Context(), "read-path", runtimecontract.WorkspaceToolRead, raw)
		message, ok := safeWorkspaceDiagnostic(err, h.store.input)
		if !ok || !errors.Is(err, want) || strings.Contains(message, selector) {
			t.Fatal("unexpected path classification", selector, err)
		}
	}
	source := json.RawMessage(`{"source_path":"work/missing","path":"outbox/copy.md","explanation":"copy","expected_sha256":"ABSENT"}`)
	if _, err := h.call(t.Context(), "absent-source", runtimecontract.WorkspaceToolWrite, source); err != errMissing {
		t.Fatal("missing source was hidden by metadata error wrapping", err)
	}
	publishOnly := permissionsFixture(t, &runtimecontract.RuntimeWorkspacePermissions{PublishFiles: true})
	if _, err := publishOnly.call(t.Context(), "restricted-source", runtimecontract.WorkspaceToolWrite, source); err != errAccess {
		t.Fatal("publication without read access disclosed file existence", err)
	}
	h.owner = func(context.Context, string, string, map[string]any) (map[string]any, error) { return nil, errFiles }
	if _, err := h.call(t.Context(), "read-denied", runtimecontract.WorkspaceToolRead, json.RawMessage(`{"path":"work/missing"}`)); err != errAdmission {
		t.Fatal("owner denial exposed existence", err)
	}
	if _, ok := safeWorkspaceDiagnostic(errors.Join(errExecutor, errMissing), h.store.input); ok {
		t.Fatal("uncertain failure exposed a retry hint")
	}
}

// TestDeliveryWithoutReadRight refuses file placement even if the message claim was valid.
// TestDeliveryWithoutReadRight отклоняет размещение файла по верной заявке без права чтения.
func TestDeliveryWithoutReadRight(t *testing.T) {
	h, intent := deliveryFixture(t)
	h.store.input.EnvironmentPolicy.Resources.WorkspacePermissions = &runtimecontract.RuntimeWorkspacePermissions{Create: true}
	if reason, err := h.PrepareSessionDelivery(t.Context(), intent, allowDelivery, openDeliveryFixture); err != nil || reason != "ATTACHMENT_ACCESS_DENIED" {
		t.Fatal("unreadable manifest was accepted", reason, err)
	}
	if _, err := os.Stat(filepath.Join(h.store.root, "work", deliveryDirectory(intent.NativeID))); !os.IsNotExist(err) {
		t.Fatal("unreadable files were installed")
	}
}

// TestDeliveryToStagedDerivative follows the public tool selectors from a verified delivery
// to the result snapshot. A separate workspace cannot see either path under the same name.
// TestDeliveryToStagedDerivative проходит по путям инструментов от проверенного вложения
// до снимка результата. В отдельной рабочей области оба файла остаются недоступными.
func TestDeliveryToStagedDerivative(t *testing.T) {
	h, intent := deliveryFixture(t)
	intent.Attachments = intent.Attachments[:1]
	ctx := t.Context()
	files, err := DeliveryManifest(intent)
	if err != nil {
		t.Fatal(err)
	}
	if reason, err := h.PrepareSessionDelivery(ctx, intent, allowDelivery, openDeliveryFixture); err != nil || reason != "" {
		t.Fatal("delivery failed", reason, err)
	}
	args, _ := json.Marshal(map[string]string{"path": files[0].Path})
	value, err := h.call(ctx, "derivative-read", runtimecontract.WorkspaceToolRead, args)
	read, ok := value.(FileRead)
	if err != nil || !ok || read.SHA256 != files[0].SHA256 {
		t.Fatal("input read failed", err)
	}
	derived := strings.ToUpper(read.Text)
	write, _ := json.Marshal(map[string]string{"path": "work/derived.md", "expected_sha256": "ABSENT", "text": derived})
	if _, err := h.call(ctx, "derivative-write", runtimecontract.WorkspaceToolWrite, write); err != nil {
		t.Fatal("derivative write failed", err)
	}
	stage := json.RawMessage(`{"source_path":"work/derived.md","path":"outbox/derived.md","expected_sha256":"ABSENT","explanation":"Uppercase text"}`)
	value, err = h.call(ctx, "derivative-stage", runtimecontract.WorkspaceToolWrite, stage)
	result, ok := value.(map[string]any)
	if err != nil || !ok || result["status"] != "STAGED" || result["staged_path"] != "outbox/derived.md" {
		t.Fatal("snapshot failed", err)
	}
	captured, err := os.ReadFile(filepath.Join(h.store.root, ".kodex", "outbox", "derived.md"))
	if err != nil || string(captured) != derived || string(captured) == read.Text {
		t.Fatal("staged bytes mismatch", err)
	}
	other, _ := handlerFixture(t)
	for _, selector := range []string{files[0].Path, "work/derived.md", "outbox/derived.md"} {
		raw, _ := json.Marshal(map[string]string{"path": selector})
		if value, err := other.call(ctx, "foreign-read", runtimecontract.WorkspaceToolRead, raw); err != errMissing || value != nil {
			t.Fatal("foreign workspace exposed a file", err)
		}
	}
}
