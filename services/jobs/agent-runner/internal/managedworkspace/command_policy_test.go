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

// TestDirectCommandPolicyFencesExecutor verifies immutable binding, duplicate initialization,
// direct-command denial and the inability to replace policy in a RUN request.
// TestDirectCommandPolicyFencesExecutor проверяет неизменяемую привязку, повторную инициализацию,
// запрет прямого запуска и невозможность изменить политику в запросе RUN.
func TestDirectCommandPolicyFencesExecutor(t *testing.T) {
	executor := commandExecutor{probe: func(context.Context) error { return nil }, cleanup: func() error { return nil }}
	policy := &runtimecontract.RuntimeWorkspaceCommands{Mode: runtimecontract.WorkspaceCommandsDenylist, DeniedCommands: []string{"bash"}}
	init := ExecutorRequest{Action: "INITIALIZE", Binding: strings.Repeat("a", 64), Policy: policy}
	for range 2 {
		if result, err := executor.handle(t.Context(), init); err != nil || result.Status != "READY" {
			t.Fatal("failed to initialize direct policy", err)
		}
	}
	policy.DeniedCommands[0] = "python3"
	if _, err := executor.handle(t.Context(), init); err == nil {
		t.Fatal("executor accepted policy substitution")
	}
	run := ExecutorRequest{Action: "RUN", Binding: init.Binding, Directory: "work", Command: "bash", TimeoutSeconds: 2}
	if _, err := executor.handle(t.Context(), run); err == nil || executor.closed {
		t.Fatal("denied command reached process execution")
	}
	run.Policy = &runtimecontract.RuntimeWorkspaceCommands{Mode: runtimecontract.WorkspaceCommandsYOLO}
	if _, err := executor.handle(t.Context(), run); err == nil || executor.closed {
		t.Fatal("RUN supplied its own policy")
	}
	run.Policy = nil
	run.Command = "synthetic-program-not-installed"
	if result, err := executor.handle(t.Context(), run); err != errCommandStart || result.Status != "" || executor.closed {
		t.Fatal("missing binary was not a recoverable failure", err)
	}
}

// TestExpandedModeUsesARealProgramAndScript checks an installed utility outside the initial
// inventory and executes a local script via bash without relying on model-controlled PATH.
// TestExpandedModeUsesARealProgramAndScript проверяет программу вне исходного инвентаря
// и запускает локальный скрипт через bash без зависимости от PATH модели.
func TestExpandedModeUsesARealProgramAndScript(t *testing.T) {
	work := t.TempDir()
	if err := os.WriteFile(filepath.Join(work, "task.sh"), []byte("printf verified"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", work)
	request := ExecutorRequest{Directory: "work", TimeoutSeconds: 4, Policy: &runtimecontract.RuntimeWorkspaceCommands{Mode: runtimecontract.WorkspaceCommandsYOLO}}
	for program, arguments := range map[string][]string{"printf": {"verified"}, "bash": {"task.sh"}} {
		request.Command, request.Arguments = program, arguments
		result, err := runCommandInWork(t.Context(), request, work, func() error { return nil })
		if err != nil || result.Status != "SUCCEEDED" || result.Output != "verified" {
			t.Fatalf("program %s failed: %+v %v", program, result, err)
		}
	}
}

// TestWorkspacePolicyRoundTripRejectsDrift checks the current owner marker before the first
// command, exact input schema, direct selection and shutdown without any selected inventory.
// TestWorkspacePolicyRoundTripRejectsDrift проверяет актуальный ответ владельца до первой
// команды, точный состав входа, запуск и остановку при пустом инвентаре.
func TestWorkspacePolicyRoundTripRejectsDrift(t *testing.T) {
	handler, _ := handlerFixture(t)
	owner := handler.owner
	policy := &runtimecontract.RuntimeWorkspaceCommands{Mode: runtimecontract.WorkspaceCommandsYOLO}
	handler.store.input.EnvironmentPolicy.Resources.WorkspaceCommands = policy
	var requests []ExecutorRequest
	handler.execute = func(_ context.Context, r ExecutorRequest) (CommandResult, error) {
		requests = append(requests, r)
		return CommandResult{Status: map[string]string{"INITIALIZE": "READY", "RUN": "SUCCEEDED", "QUIESCE": "QUIESCENT"}[r.Action]}, nil
	}
	if handler.Ready(t.Context()) == nil || len(requests) != 0 {
		t.Fatal("legacy handshake silently expanded commands")
	}
	handler.owner = func(ctx context.Context, id, tool string, args map[string]any) (map[string]any, error) {
		result, err := owner(ctx, id, tool, args)
		result["command_policy"] = policy
		return result, err
	}
	if err := handler.Ready(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, tool := range Tools(handler.store.input) {
		if tool["name"] == runtimecontract.WorkspaceToolExecute {
			selector := tool["inputSchema"].(map[string]any)["properties"].(map[string]any)["command"].(map[string]any)
			if selector["enum"] != nil || selector["pattern"] == nil {
				t.Fatal("expanded schema still restricts commands to inventory")
			}
		}
	}
	args := json.RawMessage(`{"command":"ls","arguments":[],"directory":"work","timeout_seconds":2}`)
	if _, err := handler.call(t.Context(), "workspace-allowed", runtimecontract.WorkspaceToolExecute, args); err != nil {
		t.Fatal(err)
	}
	if err := handler.Close(t.Context()); err != nil || len(requests) != 3 || requests[0].Policy != policy || requests[1].Policy != nil || requests[2].Action != "QUIESCE" {
		t.Fatal("invalid command lifecycle", err)
	}
}

// TestExpandedPackageDefaults verifies that package management starts offline in the new
// modes and does not change established environments or import caller-supplied settings.
// TestExpandedPackageDefaults проверяет автономный режим пакетов для новых настроек,
// неизменность существующих окружений и исключение переменных вызывающей стороны.
func TestExpandedPackageDefaults(t *testing.T) {
	t.Setenv("PIP_INDEX_URL", "https://synthetic.invalid/")
	t.Setenv("NPM_CONFIG_IGNORE_SCRIPTS", "false")
	legacy, expanded := commandEnvironment(false), commandEnvironment(true)
	for _, setting := range []string{"PIP_NO_INDEX=1", "PIP_ONLY_BINARY=:all:", "NPM_CONFIG_OFFLINE=true", "NPM_CONFIG_IGNORE_SCRIPTS=true", "NPM_CONFIG_BIN_LINKS=false"} {
		if slices.Contains(legacy, setting) || !slices.Contains(expanded, setting) {
			t.Fatal("incorrect package defaults")
		}
	}
	if slices.Contains(expanded, "PIP_INDEX_URL=https://synthetic.invalid/") || slices.Contains(expanded, "NPM_CONFIG_IGNORE_SCRIPTS=false") {
		t.Fatal("process environment leaked into executor")
	}
}

// TestDeveloperEnvironment checks the fixed Go root on both sides of exec and keeps
// ambient toolchain settings and provider credentials out of repository commands.
// TestDeveloperEnvironment проверяет штатный корень Go до и после exec и исключает
// унаследованные настройки toolchain и реквизиты провайдера из команд репозитория.
func TestDeveloperEnvironment(t *testing.T) {
	t.Setenv("GOROOT", "/untrusted")
	t.Setenv("GH_TOKEN", "synthetic")
	t.Setenv("GITLAB_TOKEN", "synthetic")
	t.Setenv("KODEX_MCP_TOKEN", "synthetic")
	for _, expanded := range []bool{false, true} {
		env := commandEnvironment(expanded)
		if !slices.Contains(env, "GOROOT=/usr/local/go") {
			t.Fatal("missing fixed GOROOT")
		}
		for _, setting := range env {
			if strings.Contains(setting, "synthetic") || strings.Contains(setting, "/untrusted") {
				t.Fatal("inherited ambient environment")
			}
		}
	}
}
