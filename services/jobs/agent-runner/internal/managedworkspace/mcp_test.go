package managedworkspace

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
)

// handlerFixture supplies a synthetic current-owner read and validates every redacted native
// activity. It grants no real platform permission and does not contact any external service.
// handlerFixture подставляет synthetic current-owner read и проверяет каждую redacted native
// activity. Реальных platform permissions не выдаёт, внешних сервисов не вызывает.
func handlerFixture(t *testing.T) (*Handler, *[]runtimecontract.NativeToolCall) {
	t.Helper()
	store := fileStoreFixture(t)
	calls := []runtimecontract.NativeToolCall{}
	handler := &Handler{logger: slog.New(slog.NewJSONHandler(io.Discard, nil)), store: store, gate: make(chan struct{}, 1), owner: func(_ context.Context, _, name string, _ map[string]any) (map[string]any, error) {
		if name != runtimecontract.WorkspacePolicyTool {
			t.Fatal("unexpected owner tool", name)
		}
		return map[string]any{"profile": "managed-workspace-v1", "input_digest": store.input.InputDigest, "tools": runtimecontract.RuntimeWorkspaceToolNames(store.input)}, nil
	}, record: func(_ context.Context, call runtimecontract.NativeToolCall) error {
		if err := call.Validate(); err != nil {
			t.Fatal("invalid native activity", err)
		}
		calls = append(calls, call)
		return nil
	}}
	return handler, &calls
}

// TestLocalMCPUsesFreshOwnerBeforeEffectAndBeforeReturningBytes verifies denial before a file
// write, a later revoked read, and exact redacted RUNNING/terminal activity without raw contents.
// TestLocalMCPUsesFreshOwnerBeforeEffectAndBeforeReturningBytes проверяет отказ до file write,
// поздний revoked read и exact redacted RUNNING/terminal activity без raw contents.
func TestLocalMCPUsesFreshOwnerBeforeEffectAndBeforeReturningBytes(t *testing.T) {
	handler, calls := handlerFixture(t)
	ctx := context.Background()
	owner := handler.owner
	handler.owner = func(context.Context, string, string, map[string]any) (map[string]any, error) {
		return nil, errors.New("denied")
	}
	args := json.RawMessage(`{"path":"work/file","text":"synthetic source","expected_sha256":"ABSENT"}`)
	if _, err := handler.call(ctx, "workspace-write-denied", runtimecontract.WorkspaceToolWrite, args); err == nil {
		t.Fatal("missing owner admission accepted")
	}
	if _, err := os.Stat(filepath.Join(handler.store.root, "work/file")); !os.IsNotExist(err) {
		t.Fatal("denied write changed files")
	}
	handler.owner = owner
	if _, err := handler.call(ctx, "workspace-write-allowed", runtimecontract.WorkspaceToolWrite, args); err != nil {
		t.Fatal(err)
	}
	if len(*calls) != 2 || (*calls)[0].State != "RUNNING" || (*calls)[1].State != "SUCCEEDED" {
		t.Fatal("missing native lifecycle", *calls)
	}
	read := json.RawMessage(`{"path":"work/file"}`)
	count := 0
	handler.owner = func(ctx context.Context, id, name string, args map[string]any) (map[string]any, error) {
		count++
		if count == 2 {
			return nil, errors.New("revoked")
		}
		return owner(ctx, id, name, args)
	}
	value, err := handler.call(ctx, "workspace-read-revoked", runtimecontract.WorkspaceToolRead, read)
	if err == nil || value != nil {
		t.Fatal("revoked owner released bytes", value, err)
	}
	raw, _ := json.Marshal((*calls)[2:])
	if strings.Contains(string(raw), "synthetic source") {
		t.Fatal("revoked read exposed file bytes")
	}
}

// TestWorkspaceMCPCatalogAndClosedArguments checks actual stateless JSON-RPC and rejects duplicate
// keys and attempted credential/endpoint fields before any file effect.
// TestWorkspaceMCPCatalogAndClosedArguments проверяет actual stateless JSON-RPC и отклоняет
// duplicate keys и credential/endpoint fields до какого-либо file effect.
func TestWorkspaceMCPCatalogAndClosedArguments(t *testing.T) {
	handler, _ := handlerFixture(t)
	for _, body := range []string{`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"write_workspace_file","arguments":{"path":"work/file","text":"ok","expected_sha256":"ABSENT"}}}`} {
		writer := httptest.NewRecorder()
		request := httptest.NewRequest("POST", "http://workspace/workspace/mcp", strings.NewReader(body))
		handler.ServeHTTP(writer, request)
		if writer.Code != 200 || strings.Contains(writer.Body.String(), `"isError":true`) {
			t.Fatal(writer.Code, writer.Body.String())
		}
	}
	for _, args := range []string{`{"path":"work/file","Path":"work/private"}`, `{"path":null}`, `{"path":"work/file","path":"work/private"}`, `{"path":"work/file","authorization":"synthetic"}`, `{"path":"work/file","endpoint":"https://example.invalid"}`} {
		if _, err := handler.call(context.Background(), "workspace-invalid-args", runtimecontract.WorkspaceToolRead, json.RawMessage(args)); err == nil {
			t.Fatal("unknown or duplicate argument accepted")
		}
	}
	if err := handler.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := handler.call(context.Background(), "workspace-after-close", runtimecontract.WorkspaceToolRead, json.RawMessage(`{"path":"work/file"}`)); err == nil {
		t.Fatal("closed handler admitted read")
	}
}

// TestWorkspaceReadRangeCanBeCorrected exercises the real MCP boundary after an oversized
// model request: the bounded diagnostic exposes no file bytes and a corrected read retains
// fresh owner admission and the complete file hash. Unknown effect errors stay conservative.
// TestWorkspaceReadRangeCanBeCorrected проверяет MCP после слишком большого запроса модели:
// ограниченная диагностика не раскрывает файл, исправленное чтение сохраняет свежий owner
// admission и полный hash. Ошибки с неопределённым эффектом остаются консервативными.
func TestWorkspaceReadRangeCanBeCorrected(t *testing.T) {
	handler, _ := handlerFixture(t)
	hash, err := handler.store.write(context.Background(), "work/proof.txt", "synthetic proof\n", "ABSENT")
	if err != nil {
		t.Fatal(err)
	}
	for _, arguments := range []string{
		`{"path":"work/proof.txt","maximum_bytes":1048576}`,
		`{"path":"work/proof.txt","maximum_bytes":3}`,
		`{"path":"work/proof.txt","maximum_bytes":0}`,
		`{"path":"work/proof.txt","offset_bytes":-1}`,
		`{"path":"work/proof.txt","offset_bytes":1048577}`,
	} {
		writer := httptest.NewRecorder()
		request := httptest.NewRequest("POST", "http://workspace/workspace/mcp", strings.NewReader(
			`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"read_workspace_file","arguments":`+arguments+`}}`))
		handler.ServeHTTP(writer, request)
		body := writer.Body.String()
		if writer.Code != 200 || !strings.Contains(body, `"isError":true`) ||
			!strings.Contains(body, "maximum_bytes must be 4..32768") || strings.Contains(body, "synthetic proof") {
			t.Fatal("invalid range diagnostic", writer.Code, body)
		}
	}
	value, err := handler.call(context.Background(), "corrected-read", runtimecontract.WorkspaceToolRead,
		json.RawMessage(`{"path":"work/proof.txt","maximum_bytes":32768}`))
	if err != nil {
		t.Fatal(err)
	}
	read, ok := value.(FileRead)
	if !ok || read.Text != "synthetic proof\n" || read.SHA256 != hash {
		t.Fatal("corrected read lost bytes or hash", value)
	}
}

// TestWorkspaceReadNeverAdoptsAnotherSessionPath keeps equal relative names isolated and
// rejects absolute model paths, including the current root, without silently rewriting them.
// TestWorkspaceReadNeverAdoptsAnotherSessionPath сохраняет изоляцию одинаковых относительных
// имён и отклоняет абсолютные пути модели, включая текущий root, без скрытого преобразования.
func TestWorkspaceReadNeverAdoptsAnotherSessionPath(t *testing.T) {
	current, _ := handlerFixture(t)
	other, _ := handlerFixture(t)
	ctx := context.Background()
	for handler, content := range map[*Handler]string{current: "current session", other: "other session"} {
		if _, err := handler.store.write(ctx, "work/result.txt", content, "ABSENT"); err != nil {
			t.Fatal(err)
		}
	}
	for _, path := range []string{"/workspace/work/result.txt", filepath.Join(current.store.root, "work/result.txt"), filepath.Join(other.store.root, "work/result.txt")} {
		args, _ := json.Marshal(map[string]string{"path": path})
		if value, err := current.call(ctx, "rejected-absolute-read", runtimecontract.WorkspaceToolRead, args); err == nil || value != nil {
			t.Fatal("absolute path accepted or released file bytes")
		}
	}
	value, err := current.call(ctx, "own-relative-read", runtimecontract.WorkspaceToolRead, json.RawMessage(`{"path":"work/result.txt"}`))
	if err != nil {
		t.Fatal(err)
	}
	if read, ok := value.(FileRead); !ok || read.Text != "current session" {
		t.Fatal("relative path did not resolve only within the current session")
	}
}

// TestUnknownCommandClosesLocalFileAdmission proves a lost/unknown command reply cannot be
// followed by file access under an unproven writer-stop assumption; there is no automatic retry.
// TestUnknownCommandClosesLocalFileAdmission доказывает, что lost/unknown command reply закрывает
// file access при недоказанной остановке writer; автоматического повтора нет.
func TestUnknownCommandClosesLocalFileAdmission(t *testing.T) {
	handler, _ := handlerFixture(t)
	handler.store.input.EnvironmentTools = []runtimecontract.RuntimeEnvironmentTool{{Name: "Bash", Command: "bash"}}
	attempts := 0
	handler.execute = func(context.Context, ExecutorRequest) (CommandResult, error) {
		attempts++
		return CommandResult{Status: "UNKNOWN", ExitCode: -1}, errExecutor
	}
	args := json.RawMessage(`{"command":"bash","arguments":[],"directory":"work","timeout_seconds":1}`)
	if _, err := handler.call(context.Background(), "workspace-unknown-command", runtimecontract.WorkspaceToolExecute, args); err == nil {
		t.Fatal("unknown command accepted")
	}
	if _, err := handler.call(context.Background(), "workspace-file-after-unknown", runtimecontract.WorkspaceToolList, json.RawMessage(`{"path":"work"}`)); err == nil {
		t.Fatal("unproven writer state allowed files")
	}
	if attempts != 1 {
		t.Fatal("unknown command repeated", attempts)
	}
}

func TestPublishedWorkspaceProgramsGateDirectCalls(t *testing.T) {
	handler, _ := handlerFixture(t)
	handler.store.input.EnvironmentTools = []runtimecontract.RuntimeEnvironmentTool{
		{Name: "Git", Command: "git", Description: "Inspect the test repository"},
	}
	var requests []ExecutorRequest
	handler.execute = func(_ context.Context, request ExecutorRequest) (CommandResult, error) {
		requests = append(requests, request)
		return CommandResult{Status: "SUCCEEDED", Output: "git version 2.54.0\n"}, nil
	}
	checked := json.RawMessage(`{"command":"git","arguments":["--version"],"directory":"work","timeout_seconds":1}`)
	result, err := handler.call(context.Background(), "workspace-program-selected", runtimecontract.WorkspaceToolExecute, checked)
	if version, ok := result.(CommandResult); err != nil || !ok || version.Status != "SUCCEEDED" || version.Output != "git version 2.54.0\n" {
		t.Fatalf("selected program result = %#v, %v", result, err)
	}
	rejected := json.RawMessage(`{"command":"jq","arguments":["--version"],"directory":"work","timeout_seconds":1}`)
	if result, err := handler.call(context.Background(), "workspace-program-unselected", runtimecontract.WorkspaceToolExecute, rejected); !errors.Is(err, errExecutor) || result != nil {
		t.Fatalf("unselected program result = %#v, %v", result, err)
	}
	if len(requests) != 1 || requests[0].Command != "git" || requests[0].Binding != handler.store.input.InputDigest {
		t.Fatalf("executor requests = %#v", requests)
	}
}

// TestMCPRequestCancellationStopsTheOwnCommand verifies the actual notification route cancels
// the active request, never repeats its command, and closes file admission after uncertain I/O.
// TestMCPRequestCancellationStopsTheOwnCommand проверяет, что actual notification route отменяет
// свой active request, не повторяет команду и закрывает file admission после uncertain I/O.
func TestMCPRequestCancellationStopsTheOwnCommand(t *testing.T) {
	handler, _ := handlerFixture(t)
	handler.store.input.EnvironmentTools = []runtimecontract.RuntimeEnvironmentTool{{Name: "Bash", Command: "bash"}}
	started := make(chan struct{})
	done := make(chan struct{})
	attempts := 0
	handler.execute = func(ctx context.Context, _ ExecutorRequest) (CommandResult, error) {
		attempts++
		close(started)
		<-ctx.Done()
		return CommandResult{}, ctx.Err()
	}
	go func() {
		defer close(done)
		writer := httptest.NewRecorder()
		handler.ServeHTTP(writer, httptest.NewRequest("POST", "http://workspace/workspace/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":17,"method":"tools/call","params":{"name":"run_workspace_tool","arguments":{"command":"bash","arguments":[],"directory":"work","timeout_seconds":1}}}`)))
	}()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("command never started")
	}
	writer := httptest.NewRecorder()
	handler.ServeHTTP(writer, httptest.NewRequest("POST", "http://workspace/workspace/mcp", strings.NewReader(`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":17}}`)))
	if writer.Code != 202 {
		t.Fatal("cancellation notification rejected", writer.Code)
	}
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("cancelled command did not join")
	}
	if attempts != 1 || !handler.closed.Load() {
		t.Fatal("cancelled uncertain command repeated or kept file admission")
	}
}

// TestWorkspaceMCPNegotiatesItsImplementedProtocol admits a newer client's valid initialization
// but advertises only the protocol actually implemented by this stateless local server.
// TestWorkspaceMCPNegotiatesItsImplementedProtocol допускает valid initialization нового клиента,
// но сообщает лишь фактически реализованный protocol stateless local server.
func TestWorkspaceMCPNegotiatesItsImplementedProtocol(t *testing.T) {
	handler, _ := handlerFixture(t)
	writer := httptest.NewRecorder()
	handler.ServeHTTP(writer, httptest.NewRequest("POST", "http://workspace/workspace/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"synthetic","version":"1"}}}`)))
	if writer.Code != 200 || !strings.Contains(writer.Body.String(), `"protocolVersion":"2025-06-18"`) {
		t.Fatal("protocol negotiation failed", writer.Code, writer.Body.String())
	}
}

// TestWorkspaceActivitySnapshots verifies immutable phase-specific command results and public
// file coordinates with the initiator's command streams but without credentials in either callback.
// TestWorkspaceActivitySnapshots проверяет неизменяемые снимки команды и координаты файлов
// с потоками команды инициатора и без реквизитов в обеих версиях события.
func TestWorkspaceActivitySnapshots(t *testing.T) {
	handler, calls := handlerFixture(t)
	handler.store.input.EnvironmentTools = []runtimecontract.RuntimeEnvironmentTool{{Name: "Bash", Command: "bash"}}
	handler.execute = func(context.Context, ExecutorRequest) (CommandResult, error) {
		return CommandResult{Status: "FAILED", ExitCode: 7, Output: "42bad", streams: &commandStreams{Stdout: "42", Stderr: "bad"}, Truncated: true}, nil
	}
	if _, err := handler.call(t.Context(), "workspace-commands", runtimecontract.WorkspaceToolExecute, json.RawMessage(`{"command":"bash","arguments":["convert.sh","file.pdf"],"directory":"work","timeout_seconds":20}`)); err != nil {
		t.Fatal(err)
	}
	start := (*calls)[0].SafeParameters["workspaceActivity"].(map[string]any)
	end := (*calls)[1].SafeParameters["workspaceActivity"].(map[string]any)
	if start["exitCode"] != nil || start["command"] != "bash" || end["exitCode"] != 7 || end["outputBytes"] != 5 || end["truncated"] != true || end["status"] != "FAILED" || (*calls)[1].State != "FAILED" {
		t.Fatal("phase or command result lost")
	}
	if _, err := handler.call(t.Context(), "workspace-write", runtimecontract.WorkspaceToolWrite, json.RawMessage(`{"path":"work/test.txt","text":"safe token=NEVER","expected_sha256":"ABSENT"}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := handler.call(t.Context(), "workspace-read", runtimecontract.WorkspaceToolRead, json.RawMessage(`{"path":"work/test.txt","maximum_bytes":4}`)); err != nil {
		t.Fatal(err)
	}
	first := (*calls)[0].SafeParameters[runtimecontract.UserActivityKey].(map[string]any)
	last := (*calls)[1].SafeParameters[runtimecontract.UserActivityKey].(map[string]any)
	page := (*calls)[5].SafeParameters[runtimecontract.UserActivityKey].(map[string]any)
	if first["stdout"] != nil || last["stdout"] != "42" || last["stderr"] != "bad" || page["response"] != "safe" {
		t.Fatal("incorrect command or page details")
	}
	read := (*calls)[5].SafeParameters["workspaceActivity"].(map[string]any)
	raw, _ := json.Marshal(*calls)
	if read["path"] != "work/test.txt" || read["bytes"] != 4 || read["more"] != true || strings.Contains(string(raw), "NEVER") || !strings.Contains(string(raw), "convert.sh") {
		t.Fatal("file coordinates or command masking invalid")
	}
}

// TestCommandDeadlineMatchesCatalog pins the smaller of the command limit and the remaining tool
// budget to the local executor. A model cannot request an extra second beyond that advertised limit.
// TestCommandDeadlineMatchesCatalog закрепляет меньший из предела команды и остатка срока инструмента
// в исполнителе. Модель не может добавить секунду сверх указанного в каталоге срока.
func TestCommandDeadlineMatchesCatalog(t *testing.T) {
	for _, test := range []struct {
		name                   string
		tool, command, maximum int64
	}{{"tool", 4, 15, 3}, {"command", 20, 3, 3}} {
		t.Run(test.name, func(t *testing.T) {
			handler, _ := handlerFixture(t)
			input := &handler.store.input
			input.EnvironmentTools = []runtimecontract.RuntimeEnvironmentTool{{Name: "Bash", Command: "bash"}}
			input.EnvironmentPolicy.Resources.ToolSeconds = &test.tool
			input.EnvironmentPolicy.Resources.CommandSeconds = &test.command
			found := false
			for _, tool := range Tools(*input) {
				if tool["name"] != runtimecontract.WorkspaceToolExecute {
					continue
				}
				schema := tool["inputSchema"].(map[string]any)["properties"].(map[string]any)["timeout_seconds"].(map[string]any)
				found = schema["maximum"] == test.maximum
			}
			if !found {
				t.Fatal("wrong timeout schema")
			}
			initialized, executions := false, 0
			handler.execute = func(ctx context.Context, request ExecutorRequest) (CommandResult, error) {
				if request.Action == "INITIALIZE" {
					initialized = request.CommandLimitSeconds == int(test.maximum)
					return CommandResult{Status: "READY"}, nil
				}
				deadline, ok := ctx.Deadline()
				if !ok || time.Until(deadline) > time.Duration(test.tool)*time.Second || time.Until(deadline) <= 0 || request.TimeoutSeconds != 3 {
					t.Fatal("wrong execution deadline")
				}
				executions++
				return CommandResult{Status: "SUCCEEDED"}, nil
			}
			if err := handler.Ready(t.Context()); err != nil || !initialized {
				t.Fatal("initial deadline not pinned", err)
			}
			rejected := json.RawMessage(`{"command":"bash","arguments":[],"directory":"work","timeout_seconds":4}`)
			if _, err := handler.call(t.Context(), "request-too-long", runtimecontract.WorkspaceToolExecute, rejected); !errors.Is(err, errExecutor) {
				t.Fatal("long command accepted", err)
			}
			writer := httptest.NewRecorder()
			handler.ServeHTTP(writer, httptest.NewRequest("POST", "http://workspace/workspace/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":17,"method":"tools/call","params":{"name":"run_workspace_tool","arguments":{"command":"bash","arguments":[],"directory":"work","timeout_seconds":3}}}`)))
			if executions != 1 || writer.Code != 200 || !strings.Contains(writer.Body.String(), `"isError":false`) {
				t.Fatal("authorized command failed")
			}
		})
	}
}

// TestActivityCommandWithAttachment retains the script and diagnostics of a failed file read.
// TestActivityCommandWithAttachment сохраняет сценарий и диагностику неуспешного чтения файла.
func TestActivityCommandWithAttachment(t *testing.T) {
	const file = "input/aset_abcdefghijklmnopqrstuvwx/files/0001-_______________________________.XLS"
	body, err := json.Marshal(map[string]any{"command": "python3", "arguments": []string{"-c", "import xlrd\nbook = xlrd.open_workbook('" + file + "')"}, "directory": "work", "timeout_seconds": 30})
	if err != nil {
		t.Fatal(err)
	}
	command := CommandResult{Status: "FAILED", ExitCode: 1, Output: "UnicodeDecodeError", streams: &commandStreams{Stderr: "UnicodeDecodeError"}}
	receipt := workspaceActivity(runtimecontract.WorkspaceToolExecute, 4, body, command, nil)
	detail := receipt[runtimecontract.UserActivityKey].(map[string]any)
	if !strings.Contains(detail["request"].(string), file) || detail["stderr"] != "UnicodeDecodeError" || !runtimecontract.ValidUserActivity(detail, false, true, false) {
		t.Fatal("attachment command details lost")
	}
}

// TestCommandEvidence keeps dispatch uncertainty separate from confirmed exit and redacts private data.
// TestCommandEvidence отделяет неизвестный исход от кода завершения и проверяет скрытие закрытых данных.
func TestCommandEvidence(t *testing.T) {
	for _, tc := range []struct {
		err     error
		status  string
		code    int
		outcome string
	}{
		{errCommandStart, "", 0, "START_FAILED"}, {errCommandDenied, "", 0, "POLICY_DENIED"}, {errCommandConnect, "", 0, "EXECUTOR_UNAVAILABLE"}, {errCommandAfter, "", 0, "RESULT_WITHHELD"}, {errCommandUnknown, "", 0, "RESULT_UNCONFIRMED"}, {nil, "CANCELLED", -1, "CANCELLED"}, {nil, "TIMED_OUT", -1, "TIMEOUT"}, {nil, "FAILED", 1, "PROCESS_EXIT"},
	} {
		args := json.RawMessage(`{"command":"bash","arguments":["-c","SECRET_SENTINEL"],"directory":"work","timeout_seconds":2}`)
		value := workspaceActivity(runtimecontract.WorkspaceToolExecute, 4, args, CommandResult{Status: tc.status, ExitCode: tc.code}, tc.err)
		fields := value["workspaceActivity"].(map[string]any)
		_, hasExit := fields["exitCode"]
		if fields["commandOutcome"] != tc.outcome || hasExit != (tc.code == 1) || !runtimecontract.ValidWorkspaceActivity(runtimecontract.WorkspaceToolExecute, fields) {
			t.Fatal(tc.outcome)
		}
		if tc.err != nil && (len(fields) != 1 || value[runtimecontract.UserActivityKey] != nil) {
			t.Fatal("unconfirmed command details escaped")
		}
	}
}
