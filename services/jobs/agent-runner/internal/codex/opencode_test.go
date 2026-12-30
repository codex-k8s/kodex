package codex

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/jobs/agent-runner/internal/filetransfer"
	"github.com/codex-k8s/kodex/services/jobs/agent-runner/internal/model"
	native "github.com/codex-k8s/kodex/services/jobs/agent-runner/internal/opencode"
)

// TestOpenCodePreparationCleanupPreservesUncertainWriter distinguishes known setup failure from
// possible restore/start writers without deleting the current materialization of a live process.
// TestOpenCodePreparationCleanupPreservesUncertainWriter отличает известный setup failure от
// возможного restore/start writer, не удаляя current materialization живого процесса.
func TestOpenCodePreparationCleanupPreservesUncertainWriter(t *testing.T) {
	for _, phase := range []string{"preparation", "restore-uncertain", "start-uncertain"} {
		t.Run(phase, func(t *testing.T) {
			home := t.TempDir()
			if os.Chmod(home, 0o700) != nil {
				t.Fatal("prepare private HOME")
			}
			path, err := native.InstallCurrentInstructions(home, "Synthetic current owner text")
			if err != nil {
				t.Fatal(err)
			}
			preparing := true
			if phase != "preparation" {
				preparing = false
			}
			cleanupOpenCodePreparation(home, &preparing)
			if phase == "preparation" {
				if _, err := os.Lstat(home); !os.IsNotExist(err) {
					t.Fatal("known preparation failure retained current owner text")
				}
				return
			}
			data, err := os.ReadFile(path)
			if err != nil || string(data) != "Synthetic current owner text" {
				t.Fatal("uncertain native writer lost its current materialization")
			}
		})
	}
}

// openCodeInputFixture constructs inert provider metadata, not an authorized live runner snapshot.
// openCodeInputFixture создаёт неактивные metadata, не авторизованный live runner snapshot.
func openCodeInputFixture() model.Input {
	return model.Input{Provider: "opencode", Model: "model-a", ReasoningMode: runtimecontract.ReasoningUnsupported, ModelProvider: &runtimecontract.ModelProviderConfiguration{
		Schema: runtimecontract.ModelProviderConfigurationSchema, ManagedBy: "git", SourceRevision: strings.Repeat("a", 40),
		Engine: "opencode", EngineVersion: runtimecontract.OpenCodeVersion, ToolMode: "managed_mcp", ProviderID: "test-gateway",
		BaseURL: "https://gateway.example.invalid/v1", AddressCIDRs: []string{"192.0.2.40/32"},
		Models: []runtimecontract.ModelProviderModel{{ID: "model-a", ContextWindowTokens: 32768, MaximumOutputTokens: 1024}},
	}}
}

// TestOpenCodeConfigurationKeepsCredentialsOutOfConfigAndDeniesNativeTools verifies the managed-only projection.
// TestOpenCodeConfigurationKeepsCredentialsOutOfConfigAndDeniesNativeTools проверяет managed-only projection.
func TestOpenCodeConfigurationKeepsCredentialsOutOfConfigAndDeniesNativeTools(t *testing.T) {
	input := openCodeInputFixture()
	raw, err := OpenCodeConfiguration(input, "http://127.0.0.1:12345/mcp")
	if err != nil {
		t.Fatal(err)
	}
	var config map[string]any
	if json.Unmarshal(raw, &config) != nil {
		t.Fatal("invalid generated config")
	}
	if _, boundedByHiddenSteps := config["agent"]; boundedByHiddenSteps {
		t.Fatal("managed turn acquired a hidden provider step ceiling")
	}
	permission := nativeTestPermissions(config)
	if permission["*"] != "deny" || permission["kodex_*"] != "allow" || config["share"] != "disabled" || config["update"] != "disable" {
		t.Fatal("managed profile enabled an unsupported native capability")
	}
	providers := config["providers"].(map[string]any)
	options := providers["test-gateway"].(map[string]any)["settings"].(map[string]any)
	if options["apiKey"] != "{env:KODEX_MODEL_PROVIDER_API_KEY}" || options["baseURL"] != input.ModelProvider.BaseURL {
		t.Fatal("credential source or provider endpoint changed")
	}
	for _, endpoint := range []string{"http://127.0.0.1:12345/mcp?", "http://localhost:12345/mcp", "https://127.0.0.1:12345/mcp", "http://127.0.0.1:12345/other"} {
		if _, err := OpenCodeConfiguration(input, endpoint); err == nil {
			t.Fatal("noncanonical MCP bridge accepted")
		}
	}
}

// TestOpenCodeConfigurationRejectsCodexStateAndUnknownModels closes incompatible engine selections.
// TestOpenCodeConfigurationRejectsCodexStateAndUnknownModels закрывает несовместимые engine selections.
func TestOpenCodeConfigurationRejectsCodexStateAndUnknownModels(t *testing.T) {
	for name, mutate := range map[string]func(*model.Input){
		"old engine":  func(i *model.Input) { i.Provider = "openai" },
		"model typo":  func(i *model.Input) { i.Model = "unconfigured-model" },
		"old overlay": func(i *model.Input) { i.ConfigOverlay = "personality = \"friendly\"\n" },
	} {
		t.Run(name, func(t *testing.T) {
			input := openCodeInputFixture()
			mutate(&input)
			if validateRuntimeSelection(input) == nil {
				t.Fatal("incompatible engine input passed runner preflight")
			}
			if _, err := OpenCodeConfiguration(input, "http://127.0.0.1:12345/mcp"); err == nil {
				t.Fatal("incompatible engine input accepted")
			}
		})
	}
}

// TestOpenCodeEnvironmentRetainsManagedTransportOnly excludes unrelated secrets/config while keeping exact proxy and CA values unique.
// TestOpenCodeEnvironmentRetainsManagedTransportOnly исключает unrelated secrets/config, сохраняя unique exact proxy и CA values.
func TestOpenCodeEnvironmentRetainsManagedTransportOnly(t *testing.T) {
	setRuntimeTransportFixture(t)
	t.Setenv("UNRELATED_ROLE_SECRET", "synthetic-unrelated")
	t.Setenv("OPENCODE_CONFIG", "/untrusted/config.json")
	env, err := openCodeEnvironment("/private/home", []byte(`{}`), "synthetic-model-key", "synthetic-mcp-key")
	if err != nil {
		t.Fatal(err)
	}
	values := map[string]string{}
	for _, entry := range env {
		key, value, ok := strings.Cut(entry, "=")
		if !ok {
			t.Fatal("malformed environment")
		}
		if _, exists := values[key]; exists {
			t.Fatal("duplicate environment key")
		}
		values[key] = value
	}
	if _, ok := values["UNRELATED_ROLE_SECRET"]; ok {
		t.Fatal("unrelated credential inherited")
	}
	if _, ok := values["OPENCODE_CONFIG"]; ok {
		t.Fatal("foreign configuration inherited")
	}
	if values["HTTPS_PROXY"] != syntheticRuntimeProxy || values["NODE_EXTRA_CA_CERTS"] != runtimeTrustBundle || values[openCodeAPIKeyEnvironment] != "synthetic-model-key" {
		t.Fatal("managed environment boundary changed")
	}
}

// TestOpenCodeWorkspaceIsExplicitAndKeepsNativeToolsDenied checks the separate loopback catalog,
// exact local permission names and the shared finite timeout. No SDK or live model is executed.
// TestOpenCodeWorkspaceIsExplicitAndKeepsNativeToolsDenied проверяет отдельный loopback catalog,
// exact local permission names и общий конечный timeout без запуска SDK либо живой модели.
func TestOpenCodeWorkspaceIsExplicitAndKeepsNativeToolsDenied(t *testing.T) {
	input := openCodeInputFixture()
	input.Mode = runtimecontract.RunnerModeTurn
	input.AssistantScope = runtimecontract.AssistantScopeNone
	input.ProjectRef = "prj_fixture"
	input.LeaseRef = "lea_fixture"
	input.LeaseFence = "fixture-fence"
	input.LeaseGeneration = 1
	input.InputDigest = strings.Repeat("a", 64)
	input.RuntimeRevisionDigest = strings.Repeat("b", 64)
	input.WorkspaceAccess = "workspace-write"
	input.Capabilities = []string{runtimecontract.ArtifactCapability}
	input.WorkspacePolicy = runtimecontract.RuntimeWorkspacePolicyV1()
	input.EnvironmentPolicy = runtimecontract.DefaultRuntimeEnvironmentPolicy()
	input.EnvironmentPolicy.ManagedWorkspace = true
	input.EnvironmentTools = []runtimecontract.RuntimeEnvironmentTool{{Name: "Go", Command: "go"}}
	raw, err := OpenCodeConfiguration(input, "http://127.0.0.1:12345/mcp")
	if err != nil {
		t.Fatal(err)
	}
	var config map[string]any
	if json.Unmarshal(raw, &config) != nil {
		t.Fatal("invalid config")
	}
	workspace := config["mcp"].(map[string]any)["servers"].(map[string]any)["workspace"].(map[string]any)
	if workspace["url"] != "http://127.0.0.1:12345/workspace/mcp" || workspace["timeout"].(map[string]any)["execution"] != float64(runtimecontract.MaximumSynchronousMCPToolTimeoutSeconds*1000) {
		t.Fatal("local catalog or timeout lost")
	}
	toolLimit := int64(7)
	input.EnvironmentPolicy.Resources.ToolSeconds = &toolLimit
	limited, err := OpenCodeConfiguration(input, "http://127.0.0.1:12345/mcp")
	var bound map[string]any
	if err != nil || json.Unmarshal(limited, &bound) != nil {
		t.Fatal("invalid limited config", err)
	}
	for _, name := range []string{"workspace", "kodex"} {
		server := bound["mcp"].(map[string]any)["servers"].(map[string]any)[name].(map[string]any)
		if server["timeout"].(map[string]any)["execution"] != float64(7000) {
			t.Fatal("MCP deadline not applied", name)
		}
	}
	input.EnvironmentPolicy.Resources.ToolSeconds = nil
	permission := nativeTestPermissions(config)
	if permission["*"] != "deny" || permission["workspace_*"] != nil || permission["bash"] != nil {
		t.Fatal("native/wildcard local authority enabled")
	}
	for _, name := range runtimecontract.RuntimeWorkspaceToolNames(input) {
		if permission["workspace_"+name] != "allow" || !allowedOpenCodeTool(input, "workspace_"+name) {
			t.Fatal("exact local tool missing", name)
		}
	}
	if allowedOpenCodeTool(input, "workspace_unpublished") || allowedOpenCodeTool(input, "bash") {
		t.Fatal("unpublished tool accepted")
	}
	input.EnvironmentPolicy.ManagedWorkspace = false
	if _, err := OpenCodeConfiguration(input, "http://127.0.0.1:12345/mcp"); err == nil {
		t.Fatal("unqualified command profile accepted")
	}
}

// TestOpenCodeCoordinatorKeepsInstalledToolsUnexposed preserves environment metadata while omitting
// the workspace MCP and every native shell/file permission from a delegate-only coordinator profile.
// TestOpenCodeCoordinatorKeepsInstalledToolsUnexposed сохраняет environment metadata без
// workspace MCP и любых native shell/file permissions в профиле delegate-only coordinator.
func TestOpenCodeCoordinatorKeepsInstalledToolsUnexposed(t *testing.T) {
	input := openCodeInputFixture()
	input.EnvironmentPolicy.ManagedWorkspace = true
	input.EnvironmentTools = []runtimecontract.RuntimeEnvironmentTool{{Name: "Go", Command: "go"}}
	input.Capabilities = []string{"platform.run.delegate"}
	raw, err := OpenCodeConfiguration(input, "http://127.0.0.1:12345/mcp")
	if err != nil {
		t.Fatal(err)
	}
	var config map[string]any
	if json.Unmarshal(raw, &config) != nil {
		t.Fatal("invalid coordinator configuration")
	}
	if config["mcp"].(map[string]any)["servers"].(map[string]any)["workspace"] != nil || runtimecontract.RuntimeWorkspaceCommandAllowed(input, "go") {
		t.Fatal("coordinator received a file/command catalog")
	}
	permission := nativeTestPermissions(config)
	if permission["*"] != "deny" || permission["bash"] != nil || permission["workspace_*"] != nil {
		t.Fatal("native authority expanded")
	}
}

// TestOpenCodeReasoningProjection passes owner-validated effort through runner preflight and native model options without arbitrary overlay passthrough.
// TestOpenCodeReasoningProjection проводит проверенное владельцем усилие через runner preflight и native параметры модели без произвольного переноса overlay.
func TestOpenCodeReasoningProjection(t *testing.T) {
	for _, api := range []string{runtimecontract.ModelAPIResponses, runtimecontract.ModelAPIChatCompletions} {
		input := openCodeInputFixture()
		input.ModelProvider.API = api
		input.ConfigOverlay = "model_reasoning_effort = \"high\"\n"
		input.EffectiveReasoningEffort = "high"
		input.ReasoningMode = runtimecontract.ReasoningSupported
		if err := validateRuntimeSelection(input); err != nil {
			t.Fatal("runner preflight rejected valid reasoning", err)
		}

		raw, err := OpenCodeConfiguration(input, "http://127.0.0.1:12345/mcp")
		if err != nil {
			t.Fatal("valid reasoning profile rejected", err)
		}
		var config map[string]any
		if json.Unmarshal(raw, &config) != nil {
			t.Fatal("invalid configuration")
		}
		options := config["providers"].(map[string]any)[input.ModelProvider.ProviderID].(map[string]any)["models"].(map[string]any)[input.Model].(map[string]any)["settings"].(map[string]any)
		if len(options) != 1 || options["reasoningEffort"] != "high" {
			t.Fatal("model reasoning projection changed")
		}
	}
}

// TestOpenCodeRejectsUnqualifiedReasoningChoice checks the production configuration before spawn, including a rejected supported enum outside the model's policy.
// TestOpenCodeRejectsUnqualifiedReasoningChoice проверяет конфигурацию до запуска процесса, включая отказ известной степени вне политики точной модели.
func TestOpenCodeRejectsUnqualifiedReasoningChoice(t *testing.T) {
	input := openCodeInputFixture()
	input.ModelProvider.API = runtimecontract.ModelAPIChatCompletions
	input.ModelProvider.Models[0].ReasoningEffort = &runtimecontract.ModelReasoningEffortPolicy{
		AllowedEfforts: []string{"low", "high"}, DefaultEffort: "high",
	}
	input.ReasoningMode = runtimecontract.ReasoningSupported
	for _, effort := range []string{"low", "high", "medium"} {
		input.ConfigOverlay = "model_reasoning_effort = \"" + effort + "\"\n"
		input.EffectiveReasoningEffort = effort
		raw, err := OpenCodeConfiguration(input, "http://127.0.0.1:12345/mcp")
		if effort == "medium" {
			if err == nil {
				t.Fatal("configured runner accepted an unqualified effort")
			}
			continue
		}
		if err != nil || !strings.Contains(string(raw), `"reasoningEffort":"`+effort+`"`) {
			t.Fatalf("qualified effort %q did not reach native configuration: %v", effort, err)
		}
	}
}

// TestOpenCodeMessagesThinkingProjection verifies the numeric native setting of the exact selected model, without enabling user-controlled effort.
// TestOpenCodeMessagesThinkingProjection проверяет числовой параметр точной модели без включения пользовательского выбора степени.
func TestOpenCodeMessagesThinkingProjection(t *testing.T) {
	input := openCodeInputFixture()
	input.ModelProvider.API = runtimecontract.ModelAPIMessages
	input.ModelProvider.Models[0].MaximumOutputTokens = 4096
	budget := int32(2048)
	input.ModelProvider.Models[0].ThinkingBudgetTokens = &budget
	raw, err := OpenCodeConfiguration(input, "http://127.0.0.1:12345/mcp")
	if err != nil {
		t.Fatal("Messages profile rejected", err)
	}
	var config map[string]any
	if json.Unmarshal(raw, &config) != nil {
		t.Fatal("invalid configuration")
	}
	provider := config["providers"].(map[string]any)[input.ModelProvider.ProviderID].(map[string]any)
	options := provider["models"].(map[string]any)[input.Model].(map[string]any)["settings"].(map[string]any)
	thinking, ok := options["thinking"].(map[string]any)
	if provider["package"] != "@opencode/ai/providers/anthropic" || len(options) != 1 || !ok ||
		len(thinking) != 2 || thinking["type"] != "enabled" || thinking["budgetTokens"] != float64(budget) {
		t.Fatal("numeric Messages setting was not projected exactly")
	}
	input.ConfigOverlay = "model_thinking_budget_tokens = 1024\n"
	if raw, err := OpenCodeConfiguration(input, "http://127.0.0.1:12345/mcp"); err != nil ||
		!strings.Contains(string(raw), `"thinking":{"budgetTokens":1024,"type":"enabled"}`) {
		t.Fatal("lowered Messages budget did not reach native settings", err)
	}
	input.ConfigOverlay = "model_reasoning_effort = \"high\"\n"
	input.EffectiveReasoningEffort = "high"
	input.ReasoningMode = runtimecontract.ReasoningSupported
	if _, err := OpenCodeConfiguration(input, "http://127.0.0.1:12345/mcp"); err == nil {
		t.Fatal("fixed Messages budget accepted an effort override")
	}
}

// TestOpenCodeConfigurationConsumesNativePreferences binds an owner overlay to actual native config and refuses unsupported strict policy before a process starts.
// TestOpenCodeConfigurationConsumesNativePreferences связывает owner overlay с native config и отклоняет неподдержанную строгую policy до запуска процесса.
func TestOpenCodeConfigurationConsumesNativePreferences(t *testing.T) {
	input := openCodeInputFixture()
	input.ConfigOverlay = "[context]\nauto_compaction = false\nprune = false\n[cache]\noptimization = \"NO_HINTS\""
	if err := validateRuntimeSelection(input); err != nil {
		t.Fatal("runner preflight rejected native preferences", err)
	}

	raw, err := OpenCodeConfiguration(input, "http://127.0.0.1:12345/mcp")
	var config map[string]any
	if err != nil || json.Unmarshal(raw, &config) != nil {
		t.Fatal("native preferences rejected")
	}
	compaction := config["compaction"].(map[string]any)
	if compaction["auto"] != false || compaction["background"] != false {
		t.Fatal("native preferences lost")
	}
	input.ConfigOverlay = "[cache]\nno_store = true\nrequired = false"
	if validateRuntimeSelection(input) == nil {
		t.Fatal("strict unsupported preference passed runner preflight")
	}
	if _, err := OpenCodeConfiguration(input, "http://127.0.0.1:12345/mcp"); err == nil {
		t.Fatal("strict unsupported preference reached native config")
	}
}

// TestOpenCodeContextWindowMaterializationReducesOnlyNativeLimit proves the actual adapter
// changes only the native model context field; catalog/route/cache/output stay identical.
// TestOpenCodeContextWindowMaterializationReducesOnlyNativeLimit проверяет actual adapter:
// меняется только native context field; catalog/route/cache/output остаются прежними.
func TestOpenCodeContextWindowMaterializationReducesOnlyNativeLimit(t *testing.T) {
	input := openCodeInputFixture()
	before, _ := json.Marshal(input.ModelProvider)
	route, _ := input.ModelProvider.Route()
	original, err := OpenCodeConfiguration(input, "http://127.0.0.1:12345/mcp")
	if err != nil {
		t.Fatal(err)
	}
	input.ConfigOverlay = "[context]\nwindow_tokens = 16384"
	lowered, err := OpenCodeConfiguration(input, "http://127.0.0.1:12345/mcp")
	if err != nil {
		t.Fatal(err)
	}
	var a, b map[string]any
	if json.Unmarshal(original, &a) != nil || json.Unmarshal(lowered, &b) != nil {
		t.Fatal("native materialization is invalid")
	}
	limits := b["providers"].(map[string]any)[input.ModelProvider.ProviderID].(map[string]any)["models"].(map[string]any)[input.Model].(map[string]any)["limit"].(map[string]any)
	if limits["context"] != float64(16384) || limits["output"] != float64(1024) {
		t.Fatal("native effective limit changed output or ignored overlay")
	}
	limits["context"] = float64(32768)
	left, _ := json.Marshal(a)
	right, _ := json.Marshal(b)
	after, _ := json.Marshal(input.ModelProvider)
	currentRoute, _ := input.ModelProvider.Route()
	if string(left) != string(right) || string(before) != string(after) || route.ConfigurationSHA256 != currentRoute.ConfigurationSHA256 {
		t.Fatal("lower budget mutated unrelated configuration or route authority")
	}
	input.ConfigOverlay = "[context]\nwindow_tokens = 32769"
	if _, err := OpenCodeConfiguration(input, "http://127.0.0.1:12345/mcp"); err == nil {
		t.Fatal("adapter accepted an upsize")
	}
}

// nativeTestPermissions flattens the generated V2 rules for simple assertions on their exact entries.
// nativeTestPermissions преобразует native V2 rules для проверки конкретных записей в тестах.
func nativeTestPermissions(config map[string]any) map[string]any {
	permissions := map[string]any{}
	for _, raw := range config["permissions"].([]any) {
		rule := raw.(map[string]any)
		permissions[rule["action"].(string)] = rule["effect"]
	}
	return permissions
}

// TestWorkingCopiesRequireBoundExecution checks loss of the executor, workspace and turn grant.
// TestWorkingCopiesRequireBoundExecution проверяет потерю исполнителя, рабочей области и допуска.
func TestWorkingCopiesRequireBoundExecution(t *testing.T) {
	input := managedOutboxInputFixture()
	binding, _, _ := persistentWorkingFixture(t)
	input.ProjectRef, input.AgentRef, input.SessionRef, input.OrganizationRef = binding.ProjectRef, binding.AgentRef, binding.SessionRef, binding.OrganizationRef
	input.RoleRuntimeContractRevision = binding.RoleRuntimeContractRevision
	input.WorkspaceStorage = binding.WorkspaceStorage
	if !filetransfer.UseWorkingCopies(input) {
		t.Fatal("corporate profile lost its working copies")
	}
	input.EnvironmentPolicy.Resources.WorkspaceCommands = &runtimecontract.RuntimeWorkspaceCommands{Mode: runtimecontract.WorkspaceCommandsYOLO}
	if !filetransfer.UseWorkingCopies(input) {
		t.Fatal("managed workspace forced conversion")
	}
	input.WorkMessagePump = true
	if filetransfer.UseWorkingCopies(input) {
		t.Fatal("inbox delivery assumed a materialized copy")
	}
	input.WorkMessagePump = false
	input.AgentRef = "other"
	if filetransfer.UseWorkingCopies(input) {
		t.Fatal("foreign workspace accepted")
	}
}

// TestCheckpointBudgetAfterCancellation ensures the optional limit shortens the offline writer deadline.
// TestCheckpointBudgetAfterCancellation проверяет сокращение срока локальной записи после остановки.
func TestCheckpointBudgetAfterCancellation(t *testing.T) {
	parent, stop := context.WithCancel(t.Context())
	stop()
	short := int64(3)
	for _, limit := range []*int64{nil, &short} {
		input := openCodeInputFixture()
		input.EnvironmentPolicy.Resources.CheckpointSeconds = limit
		want := 20 * time.Second
		if limit != nil {
			want = 3 * time.Second
		}
		before := time.Now()
		ctx, cancel := nativeCheckpointContext(parent, input)
		deadline, ok := ctx.Deadline()
		if !ok || ctx.Err() != nil || deadline.Before(before.Add(want)) || deadline.After(time.Now().Add(want)) {
			cancel()
			t.Fatal("unexpected checkpoint budget")
		}
		cancel()
	}
}

// TestOpenCodeModelRequestDeadline keeps the provider header and stream clocks in milliseconds
// while preserving the independent tool ceiling and bounded defaults for an absent request limit.
// TestOpenCodeModelRequestDeadline проверяет сроки заголовков и потока в миллисекундах,
// независимый предел инструментов и стандартный предел при отсутствии явного срока.
func TestOpenCodeModelRequestDeadline(t *testing.T) {
	input := openCodeInputFixture()
	toolSeconds := int64(9)
	input.EnvironmentPolicy.Resources.ToolSeconds = &toolSeconds
	for _, seconds := range []int64{0, 5, 14401, 604800, 604801} {
		if seconds != 0 {
			input.EnvironmentPolicy.Resources.ModelRequestSeconds = &seconds
		}
		raw, err := OpenCodeConfiguration(input, "http://127.0.0.1:12345/mcp")
		if seconds > 604800 {
			if err == nil {
				t.Fatal("excessive model request limit was accepted")
			}
			continue
		}
		var config map[string]any
		if err != nil || json.Unmarshal(raw, &config) != nil {
			t.Fatalf("cannot configure model request duration %d: %v", seconds, err)
		}
		settings := config["providers"].(map[string]any)[input.ModelProvider.ProviderID].(map[string]any)["settings"].(map[string]any)
		for _, key := range []string{"headerTimeout", "chunkTimeout"} {
			got, found := settings[key]
			if !found || seconds == 0 && got != float64(900000) || seconds > 0 && got != float64(seconds*1000) {
				t.Fatalf("unexpected %s for %d seconds", key, seconds)
			}
		}
		servers := config["mcp"].(map[string]any)["servers"].(map[string]any)
		timeout := servers["kodex"].(map[string]any)["timeout"].(map[string]any)
		if timeout["execution"] != float64(toolSeconds*1000) {
			t.Fatal("model request deadline changed tool execution limit")
		}
	}
}

// TestMayBindRestoredTurnModel keeps cold starts, assistants and accepted inbox work on the strict
// session path, even if an incomplete lease contains a model.
// TestMayBindRestoredTurnModel сохраняет строгую привязку при первом запуске, для помощников
// и принятых сообщений, даже если в неполной аренде указана модель.
func TestMayBindRestoredTurnModel(t *testing.T) {
	input := model.Input{
		Mode: runtimecontract.RunnerModeTurn, AssistantScope: runtimecontract.AssistantScopeNone,
		NativeSession: &runtimecontract.NativeSessionCheckpoint{}, RootInitiatorRef: "actor",
		ProjectRef: "project", TurnRef: "turn",
	}
	if !mayBindRestoredTurnModel(input) {
		t.Fatal("ordinary restored turn cannot select its leased model")
	}
	for name, modify := range map[string]func(*model.Input){
		"cold":              func(i *model.Input) { i.NativeSession = nil },
		"warm":              func(i *model.Input) { i.Mode = runtimecontract.RunnerModeWarm },
		"system assistant":  func(i *model.Input) { i.AssistantScope = runtimecontract.AssistantScopeSystem },
		"project assistant": func(i *model.Input) { i.AssistantScope = runtimecontract.AssistantScopeProject },
		"unscoped profile":  func(i *model.Input) { i.AssistantProfileRef = "other" },
		"inbox":             func(i *model.Input) { i.WorkMessagePump = true },
		"unknown actor":     func(i *model.Input) { i.RootInitiatorRef = "" },
		"unknown project":   func(i *model.Input) { i.ProjectRef = "" },
		"unknown turn":      func(i *model.Input) { i.TurnRef = "" },
	} {
		candidate := input
		modify(&candidate)
		if mayBindRestoredTurnModel(candidate) {
			t.Errorf("%s unexpectedly permits a model switch", name)
		}
	}
}

// TestLocalModelWindowMaterialization checks the limit actually passed to OpenCode.
// TestLocalModelWindowMaterialization проверяет лимит, передаваемый в OpenCode.
func TestLocalModelWindowMaterialization(t *testing.T) {
	input := openCodeInputFixture()
	provider := input.ModelProvider
	provider.RouteKind = "DIRECT"
	provider.API = runtimecontract.ModelAPIChatCompletions
	provider.Models = []runtimecontract.ModelProviderModel{}
	provider.AddressCIDRs = []string{"192.168.10.50/32"}
	provider.BaseURL = "http://192.168.10.50:8080/v1"
	input.ConfigOverlay = "[context.local_windows]\n\"opencode-test-gateway/model-a\" = 262144\n\"opencode-test-gateway/model-b\" = 131072"
	for id, want := range map[string]float64{"model-a": 262144, "model-b": 131072, "unknown": 8192} {
		input.Model = id
		raw, err := OpenCodeConfiguration(input, "http://127.0.0.1:12345/mcp")
		if err != nil {
			t.Fatal(err)
		}
		var result map[string]any
		if err := json.Unmarshal(raw, &result); err != nil {
			t.Fatal(err)
		}
		limits := result["providers"].(map[string]any)[provider.ProviderID].(map[string]any)["models"].(map[string]any)[id].(map[string]any)["limit"].(map[string]any)
		if limits["context"] != want || limits["output"] != float64(1024) {
			t.Fatal("wrong native limits", limits)
		}
	}
}
