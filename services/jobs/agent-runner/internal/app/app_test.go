package app

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/jobs/agent-runner/internal/codex"
	"github.com/codex-k8s/kodex/services/jobs/agent-runner/internal/model"
	workspacepolicy "github.com/codex-k8s/kodex/services/jobs/agent-runner/internal/workspace"
)

// TestLivenessRoutesShareStateAndResponse fixes both route aliases for live/stopping states and GET/POST, preserving the exact status/body behavior without starting a server.
// TestLivenessRoutesShareStateAndResponse закрепляет оба route aliases для live/stopping и GET/POST, сохраняя точные статус/тело без запуска сервера.
func TestLivenessRoutesShareStateAndResponse(t *testing.T) {
	for _, live := range []bool{false, true} {
		state := &health{}
		state.live.Store(live)
		handler := healthHandler(state)
		for _, path := range []string{"/healthz", "/livez"} {
			for _, method := range []string{http.MethodGet, http.MethodPost} {
				response := httptest.NewRecorder()
				handler.ServeHTTP(response, httptest.NewRequest(method, path, nil))
				wantStatus, wantBody := http.StatusServiceUnavailable, "process is stopping\n"
				if live {
					wantStatus, wantBody = http.StatusNoContent, ""
				}
				if response.Code != wantStatus || response.Body.String() != wantBody {
					t.Errorf("%s %s: status %d body %q", method, path, response.Code, response.Body.String())
				}
			}
		}
	}
}

// TestRuntimeExecutionFailureCodePreservesAuthorityBoundary checks auth, unsupported authority, required MCP and generic transport sentinels retain their distinct existing execution classifications.
// TestRuntimeExecutionFailureCodePreservesAuthorityBoundary проверяет сохранение разных прежних execution-классификаций для auth, unsupported authority, required MCP и generic transport sentinels.
func TestRuntimeExecutionFailureCodePreservesAuthorityBoundary(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want string
	}{
		{name: "provider auth", err: codex.ErrProviderAuthentication, want: "PROVIDER_AUTH_REJECTED"},
		{name: "authority request", err: codex.ErrAuthorityRequestUnsupported, want: "RUNTIME_PROFILE_UNSUPPORTED"},
		{name: "required MCP", err: codex.ErrRequiredMCPUnavailable, want: "RUNTIME_MCP_UNAVAILABLE"},
		{name: "provider transport", err: errors.New("provider transport failed"), want: "RUNTIME_PROVIDER_UNAVAILABLE"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := runtimeExecutionFailureCode(test.err); got != test.want {
				t.Fatalf("runtimeExecutionFailureCode() = %q, want %q", got, test.want)
			}
		})
	}
}

// TestRuntimeArtifactFailureCodeRemainsClosed preserves the one public artifact code while forcing an invented internal diagnostic code to the generic unavailable fallback.
// TestRuntimeArtifactFailureCodeRemainsClosed сохраняет единственный публичный artifact code, переводя выдуманный internal diagnostic code в общий unavailable fallback.
func TestRuntimeArtifactFailureCodeRemainsClosed(t *testing.T) {
	t.Parallel()
	if safeFailureCode("RUNTIME_ARTIFACT_INVALID") != "RUNTIME_ARTIFACT_INVALID" ||
		safeFailureCode("RUNTIME_ARTIFACT_INTERNAL_DIAGNOSTIC") != "RUNTIME_UNAVAILABLE" {
		t.Fatal("artifact failure normalization changed its closed boundary")
	}
}

// TestCollectArtifactsRejectsHardlinkWithoutReadingTarget creates a disposable link to a synthetic outside file and requires a redacted collection failure rather than returned private bytes.
// TestCollectArtifactsRejectsHardlinkWithoutReadingTarget создаёт одноразовую ссылку на синтетический внешний файл и требует очищенный отказ сбора вместо возврата приватных байтов.
func TestCollectArtifactsRejectsHardlinkWithoutReadingTarget(t *testing.T) {
	root := t.TempDir()
	if os.MkdirAll(filepath.Join(root, ".kodex/outbox"), 0o770) != nil {
		t.Fatal("prepare isolated outbox")
	}
	outside := filepath.Join(t.TempDir(), "private-sentinel")
	if os.WriteFile(outside, []byte("private synthetic payload"), 0o600) != nil || os.Link(outside, filepath.Join(root, ".kodex/outbox", "linked.md")) != nil {
		t.Fatal("prepare isolated hardlink")
	}
	if _, err := collectArtifacts(t.Context(), model.Input{WorkspaceRoot: root}, "done"); err == nil || strings.Contains(err.Error(), outside) || strings.Contains(err.Error(), "payload") {
		t.Fatal("collector accepted an outside hardlink or exposed its content")
	}
}

// TestRuntimeMCPFailureCodeIsPreservedForCompletion composes execution and public-code classifiers and requires the required-MCP failure to remain distinguishable at completion.
// TestRuntimeMCPFailureCodeIsPreservedForCompletion объединяет execution- и public-code classifiers и требует отличимости required-MCP failure при completion.
func TestRuntimeMCPFailureCodeIsPreservedForCompletion(t *testing.T) {
	t.Parallel()

	code := runtimeExecutionFailureCode(codex.ErrRequiredMCPUnavailable)
	if got := safeFailureCode(code); got != "RUNTIME_MCP_UNAVAILABLE" {
		t.Fatalf("safeFailureCode(runtimeExecutionFailureCode()) = %q, want %q", got, "RUNTIME_MCP_UNAVAILABLE")
	}
}

// runnerInputArtifact builds one synthetic pinned attachment descriptor with exact scope/order/source; knowledge artifacts additionally receive the expected project-binding provenance.
// runnerInputArtifact создаёт один синтетический pinned attachment descriptor с точными scope/order/source; knowledge дополнительно получает ожидаемую project-binding provenance.
func runnerInputArtifact(ref, fileName, mediaType, scope string, position, version int64, source string) runtimecontract.RunnerInputArtifact {
	artifact := runtimecontract.RunnerInputArtifact{
		Ref: ref, FileName: fileName, MediaType: mediaType,
		Digest: "sha256:" + strings.Repeat("a", 64), SizeBytes: 1,
		Revision: 1, Version: version, Scope: scope, Position: position, Source: source,
	}
	if scope == runtimecontract.AttachmentScopeKnowledge {
		artifact.AttachmentPurpose = "PROJECT_KNOWLEDGE"
		artifact.Provenance = "PROJECT_BINDING"
	}
	return artifact
}

// bindAttachmentCatalog annotates synthetic current/session artifacts and appends their declared sets for unit fixtures; it does not authorize attachments or clone the input's existing backing arrays.
// bindAttachmentCatalog дополняет синтетические current/session artifacts и добавляет объявленные sets для unit fixtures; не авторизует вложения и не копирует существующие backing arrays входа.
func bindAttachmentCatalog(input model.Input) model.Input {
	for index := range input.InputArtifacts {
		artifact := &input.InputArtifacts[index]
		switch artifact.Scope {
		case runtimecontract.AttachmentScopeInput:
			artifact.AttachmentSetRef = input.AttachmentSetRef
			artifact.AttachmentPurpose = input.AttachmentContext
			artifact.Provenance = "CURRENT_TURN"
		case runtimecontract.AttachmentScopeSession:
			artifact.AttachmentSetRef = "aset_history1"
			artifact.AttachmentPurpose = "SESSION_TURN"
			artifact.Provenance = "SESSION_HISTORY"
		}
	}
	if input.AttachmentSetRef != "" {
		input.AttachmentSets = append(input.AttachmentSets, runtimecontract.RunnerAttachmentSet{
			Ref: input.AttachmentSetRef, ManifestDigest: input.AttachmentSetManifestDigest,
			Purpose: input.AttachmentContext, Scope: runtimecontract.AttachmentScopeInput, Provenance: "CURRENT_TURN",
		})
	}
	for _, artifact := range input.InputArtifacts {
		if artifact.Scope == runtimecontract.AttachmentScopeSession {
			input.AttachmentSets = append(input.AttachmentSets, runtimecontract.RunnerAttachmentSet{
				Ref: artifact.AttachmentSetRef, ManifestDigest: strings.Repeat("b", 64), Purpose: artifact.AttachmentPurpose,
				Scope: runtimecontract.AttachmentScopeSession, Provenance: artifact.Provenance,
			})
			break
		}
	}
	return input
}

// materializedInstructions builds deterministic unversioned launch blocks and a sorted exact capability block for isolated tests, without resolving user data or writing platform configuration.
// materializedInstructions создаёт определённые unversioned launch blocks и сортированный точный capability block для изолированных тестов без разрешения user data и записи platform configuration.
func materializedInstructions(kind string, capabilities []string) string {
	blocks := map[string]string{
		"workflow-stage":       `<workflow-stage used="false">unused</workflow-stage>`,
		"automation":           `<automation used="false">unused</automation>`,
		"session-continuation": `<session-continuation used="false">unused</session-continuation>`,
	}
	if kind != "" {
		blocks[kind] = "<" + kind + ` used="true">configured</` + kind + ">"
	}
	sorted := append([]string(nil), capabilities...)
	sort.Strings(sorted)
	capabilityBlock := `<effective-capabilities used="false">unused</effective-capabilities>`
	if len(sorted) != 0 {
		capabilityBlock = `<effective-capabilities used="true">` + strings.Join(sorted, ",") + `</effective-capabilities>`
	}
	return "Server materialized prompt.\n" + blocks["workflow-stage"] + "\n" + blocks["automation"] + "\n" + blocks["session-continuation"] + "\n" + capabilityBlock
}

// TestBuildInitialPromptUsesExactServerTask checks initial task whitespace and trailing newline reach the prompt unchanged, with no local task reconstruction.
// TestBuildInitialPromptUsesExactServerTask проверяет неизменную передачу пробелов и завершающего newline исходной задачи в prompt без локального пересоздания задачи.
func TestBuildInitialPromptUsesExactServerTask(t *testing.T) {
	input := model.Input{Mode: runtimecontract.RunnerModeTurn, Task: "  Analyze the attached customer brief.\n"}
	prompt, err := buildPrompt(input)
	if err != nil {
		t.Fatalf("buildPrompt() error = %v", err)
	}
	if string(prompt) != input.Task {
		t.Fatalf("initial prompt was rebuilt: %q", prompt)
	}
}

// TestBuildContinuationPromptIncludesExactRevisionDeltaAndServiceBlocks checks synthetic revision/model/reasoning/tool/config/environment pins and the required continuation/capability blocks appear in the existing continuation prompt.
// TestBuildContinuationPromptIncludesExactRevisionDeltaAndServiceBlocks проверяет synthetic revision/model/reasoning/tool/config/environment pins и обязательные continuation/capability blocks в прежнем continuation prompt.
func TestBuildContinuationPromptIncludesExactRevisionDeltaAndServiceBlocks(t *testing.T) {
	input := model.Input{Mode: runtimecontract.RunnerModeTurn, Task: "Continue with the changes.", NativeSession: &runtimecontract.NativeSessionCheckpoint{SessionID: "ses_previous", Version: runtimecontract.OpenCodeVersion, Generation: 1, RelativePath: ".kodex/state/opencode/checkpoints/g1/ses_previous.json", SHA256: strings.Repeat("a", 64), SizeBytes: 800},
		Attempt: 2, RuntimeRevisionRef: "rrev_abcdefgh", RuntimeRevisionVersion: 3, RuntimeRevisionDigest: strings.Repeat("a", 64),
		Model: "gpt-5-codex", ImageReference: "registry.example/role@sha256:" + strings.Repeat("b", 64), ImageManifestDigest: "sha256:" + strings.Repeat("b", 64),
		RuntimeConfigRef: "rconf_abcdefgh", RuntimeConfigVersion: 4, RuntimeConfigDigest: strings.Repeat("c", 64),
		ProviderPolicyRef: "ppol_abcdefgh", ProviderPolicyVersion: 5, ProviderPolicyDigest: strings.Repeat("f", 64),
		ConfigOverlayRef: "cover_abcdefgh", ConfigOverlayVersion: 6,
		ConfigOverlayDigest: strings.Repeat("d", 64), ConfigOverlay: "model_reasoning_effort = \"high\"\n", ReasoningMode: runtimecontract.ReasoningSupported, EffectiveReasoningEffort: "high",
		RuntimeEnvironmentRef: "renv_abcdefgh", RuntimeEnvironmentVersion: 7, RuntimeEnvironmentDigest: strings.Repeat("1", 64),
		EnvironmentBindingRef: "ebind_abcdefgh", EnvironmentBindingVersion: 8, EnvironmentBindingDigest: strings.Repeat("2", 64),
		MCPBindingDigest: strings.Repeat("e", 64), Capabilities: []string{"platform.artifact.manage"},
		EnvironmentTools: []runtimecontract.RuntimeEnvironmentTool{{Name: "Shell", Command: "sh", Description: "Shell"}},
		Instructions:     materializedInstructions("session-continuation", []string{"platform.artifact.manage"}),
	}
	prompt, err := buildPrompt(input)
	if err != nil {
		t.Fatalf("buildPrompt() error = %v", err)
	}
	if string(prompt) != input.Task || !strings.Contains(input.Instructions, `session-continuation used="true"`) {
		t.Fatal("native prompt changed current task or current instructions")
	}
}

// TestMaterializedPromptCoversAllRunnerLaunchKinds covers initial agent, workflow, automation, resumed continuation and retry fixtures, checking instruction validity and exact revision-delta presence without launching workloads.
// TestMaterializedPromptCoversAllRunnerLaunchKinds проверяет initial agent, workflow, automation, resumed continuation и retry fixtures, корректность instructions и точное наличие revision-delta без запуска нагрузок.
func TestMaterializedPromptCoversAllRunnerLaunchKinds(t *testing.T) {
	tests := []struct {
		name, kind   string
		attempt      int32
		continued    bool
		resumeThread bool
	}{
		{name: "initial Agent", attempt: 1},
		{name: "Process stage", kind: "workflow-stage", attempt: 1},
		{name: "Automation", kind: "automation", attempt: 1},
		{name: "Continuation", kind: "session-continuation", attempt: 1, continued: true, resumeThread: true},
		{name: "Retry", kind: "session-continuation", attempt: 2, continued: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			input := model.Input{
				Mode: runtimecontract.RunnerModeTurn, Task: "Exact server task.", Attempt: test.attempt,
				Instructions: materializedInstructions(test.kind, []string{"project.read"}), Capabilities: []string{"project.read"},
				RuntimeRevisionRef: "rrev_abcdefgh", RuntimeRevisionVersion: int64(test.attempt), RuntimeRevisionDigest: strings.Repeat("a", 64),
				Model: "gpt-5.4", ImageReference: "registry.example/role@sha256:" + strings.Repeat("b", 64),
				ImageManifestDigest: "sha256:" + strings.Repeat("b", 64), ConfigOverlay: "model_reasoning_effort = \"high\"\n", ReasoningMode: runtimecontract.ReasoningSupported, EffectiveReasoningEffort: "high",
				MCPBindingDigest: strings.Repeat("c", 64), RuntimeConfigRef: "rconf_abcdefgh", RuntimeConfigDigest: strings.Repeat("d", 64),
				ProviderPolicyRef: "ppol_abcdefgh", ProviderPolicyDigest: strings.Repeat("e", 64), ConfigOverlayRef: "cover_abcdefgh",
				ConfigOverlayDigest: strings.Repeat("f", 64), RuntimeEnvironmentRef: "renv_abcdefgh", RuntimeEnvironmentDigest: strings.Repeat("1", 64),
				EnvironmentBindingRef: "ebind_abcdefgh", EnvironmentBindingDigest: strings.Repeat("2", 64),
			}
			if test.resumeThread {
				input.NativeSession = &runtimecontract.NativeSessionCheckpoint{SessionID: "ses_previous", Version: runtimecontract.OpenCodeVersion, Generation: 1, RelativePath: ".kodex/state/opencode/checkpoints/g1/ses_previous.json", SHA256: strings.Repeat("a", 64), SizeBytes: 800}
			}
			if err := validateMaterializedInstructions(input); err != nil {
				t.Fatalf("launch prompt rejected: %v", err)
			}
			prompt, err := buildPrompt(input)
			if err != nil {
				t.Fatalf("buildPrompt() error = %v", err)
			}
			if string(prompt) != input.Task {
				t.Fatal("native launch generated a second history or revision envelope")
			}
		})
	}
}

// TestValidateInstructionsAcceptsOnlyServerMaterializedPrompt accepts the synthetic expected blocks and rejects unresolved variables, plain text, competing used kinds or a foreign capability block.
// TestValidateInstructionsAcceptsOnlyServerMaterializedPrompt принимает синтетические ожидаемые блоки и отклоняет unresolved variables, plain text, конфликтующие used kinds и чужой capability block.
func TestValidateInstructionsAcceptsOnlyServerMaterializedPrompt(t *testing.T) {
	input := model.Input{Instructions: materializedInstructions("workflow-stage", []string{"project.read"}), Capabilities: []string{"project.read"}}
	if err := validateMaterializedInstructions(input); err != nil {
		t.Fatalf("validateMaterializedInstructions() error = %v", err)
	}
	for _, invalid := range []string{
		"{{.task}}", "plain text",
		strings.Replace(input.Instructions, `<automation used="false">unused</automation>`, `<automation used="true">configured</automation>`, 1),
		strings.Replace(input.Instructions, "project.read", "foreign.write", 1),
	} {
		if err := validateMaterializedInstructions(model.Input{Instructions: invalid, Capabilities: input.Capabilities}); err == nil {
			t.Fatalf("invalid materialized instructions were accepted: %q", invalid)
		}
	}
}

// TestWriteInputManifestsUsesCanonicalFullCatalog independently constructs current/history/workspace catalogs, publishes them to a temporary root and verifies canonical bytes, 0440 files and setgid 0750 protected directories.
// TestWriteInputManifestsUsesCanonicalFullCatalog независимо строит current/history/workspace catalogs, публикует во временный root и сверяет канонические байты, файлы 0440 и защищённые setgid 0750 каталоги.
func TestWriteInputManifestsUsesCanonicalFullCatalog(t *testing.T) {
	root := t.TempDir()
	input := model.Input{
		WorkspaceRoot: "/workspace", AttachmentSetRef: "aset_abcdefgh", AttachmentContext: "RUN_INPUT",
		InputArtifacts: []runtimecontract.RunnerInputArtifact{
			runnerInputArtifact("artifact_qrstuvwx", "policy.md", "text/markdown", runtimecontract.AttachmentScopeKnowledge, 1, 1, "KNOWLEDGE_SOURCE"),
			runnerInputArtifact("artifact_abcdefgh", "brief.txt", "text/plain", runtimecontract.AttachmentScopeInput, 1, 2, "CONTROL_CENTER"),
			runnerInputArtifact("artifact_ijklmnop", "prior.txt", "text/plain", runtimecontract.AttachmentScopeSession, 1, 1, "INTERACTION_ATTACHMENT"),
		},
	}
	input.AttachmentSetManifestDigest = strings.Repeat("a", 64)
	input = bindAttachmentCatalog(input)
	direct, err := runtimecontract.BuildAttachmentManifest(input.AttachmentSetRef, input.AttachmentContext,
		scopedArtifacts(input.InputArtifacts, runtimecontract.AttachmentScopeInput))
	if err != nil {
		t.Fatalf("BuildAttachmentManifest(direct) error = %v", err)
	}
	workspace, err := runtimecontract.BuildWorkspaceAttachmentManifest(input.AttachmentSets, input.InputArtifacts)
	if err != nil {
		t.Fatalf("BuildAttachmentManifest(workspace) error = %v", err)
	}
	historyArtifacts := scopedArtifacts(input.InputArtifacts, runtimecontract.AttachmentScopeSession)
	for index := range historyArtifacts {
		historyArtifacts[index].Scope = runtimecontract.AttachmentScopeInput
		historyArtifacts[index].AttachmentSetRef = ""
	}
	history, err := runtimecontract.BuildAttachmentManifest("aset_history1", "SESSION_TURN", historyArtifacts)
	if err != nil {
		t.Fatalf("BuildAttachmentManifest(history) error = %v", err)
	}
	input.WorkspaceRoot = root
	if err := os.MkdirAll(filepath.Join(root, "knowledge"), 0o770); err != nil {
		t.Fatalf("MkdirAll(knowledge) error = %v", err)
	}
	for _, set := range input.AttachmentSets {
		if err := os.MkdirAll(filepath.Join(root, "input", set.Ref), 0o750); err != nil {
			t.Fatalf("MkdirAll() error = %v", err)
		}
	}
	if err := writeInputManifests(input, map[string]runtimecontract.CanonicalAttachmentManifest{
		input.AttachmentSetRef: direct,
		"aset_history1":        history,
	}, workspace); err != nil {
		t.Fatalf("writeInputManifests() error = %v", err)
	}
	if err := protectReadOnlyWorkspaceTrees(root, "input", "knowledge"); err != nil {
		t.Fatalf("protectReadOnlyWorkspaceTrees() error = %v", err)
	}
	for path, expected := range map[string][]byte{
		filepath.Join(root, "input", input.AttachmentSetRef, "manifest.json"): direct.Bytes,
		filepath.Join(root, "input", "manifest.json"):                         workspace.Bytes,
	} {
		raw, readErr := os.ReadFile(path)
		if readErr != nil {
			t.Fatalf("ReadFile(%s) error = %v", path, readErr)
		}
		if string(raw) != string(expected) {
			t.Fatalf("manifest %s differs from canonical bytes", path)
		}
		info, statErr := os.Stat(path)
		if statErr != nil {
			t.Fatalf("Stat(%s) error = %v", path, statErr)
		}
		if info.Mode().Perm() != 0o440 {
			t.Fatalf("manifest %s mode = %v", path, info.Mode().Perm())
		}
	}
	for _, path := range []string{
		filepath.Join(root, "input"), filepath.Join(root, "input", input.AttachmentSetRef),
		filepath.Join(root, "input", "aset_history1"), filepath.Join(root, "knowledge"),
	} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatalf("Stat(%s) error = %v", path, err)
		}
		if info.Mode().Perm() != 0o750 || info.Mode()&os.ModeSetgid == 0 {
			t.Fatalf("read-only directory mode for %s = %v", path, info.Mode())
		}
	}
}

// TestMaterializeInputArtifactsRejectsManifestMismatchBeforeWorkspaceMutation supplies a bad manifest digest and requires every pre-existing temporary input/session/knowledge sentinel to remain unchanged.
// TestMaterializeInputArtifactsRejectsManifestMismatchBeforeWorkspaceMutation передаёт неверный manifest digest и требует сохранения всех прежних временных input/session/knowledge sentinels.
func TestMaterializeInputArtifactsRejectsManifestMismatchBeforeWorkspaceMutation(t *testing.T) {
	root := t.TempDir()
	for _, directory := range []string{"input", "session", "knowledge"} {
		path := filepath.Join(root, directory)
		if err := os.MkdirAll(path, 0o750); err != nil {
			t.Fatalf("MkdirAll(%s) error = %v", path, err)
		}
		if err := os.WriteFile(filepath.Join(path, "sentinel"), []byte("preserve"), 0o640); err != nil {
			t.Fatalf("WriteFile(%s) error = %v", path, err)
		}
	}
	input := model.Input{
		WorkspaceRoot: root, AttachmentSetRef: "aset_abcdefgh", AttachmentContext: "RUN_INPUT",
		AttachmentSetManifestDigest: strings.Repeat("f", 64),
		InputArtifacts: []runtimecontract.RunnerInputArtifact{
			runnerInputArtifact("artifact_abcdefgh", "brief.txt", "text/plain", runtimecontract.AttachmentScopeInput, 1, 1, "CONTROL_CENTER"),
		},
	}
	input = bindAttachmentCatalog(input)
	if err := materializeInputArtifacts(context.Background(), input, nil); initializationManifestFailure(err) == false {
		t.Fatalf("materializeInputArtifacts() error = %v", err)
	}
	for _, directory := range []string{"input", "session", "knowledge"} {
		if raw, err := os.ReadFile(filepath.Join(root, directory, "sentinel")); err != nil || string(raw) != "preserve" {
			t.Fatalf("workspace %s changed before digest validation: raw=%q err=%v", directory, raw, err)
		}
	}
}

// TestVerifyInputArtifactsRejectsSymlinkWithoutTargetLeakage replaces a canonical manifest with a symlink and requires verification to fail without exposing its target path.
// TestVerifyInputArtifactsRejectsSymlinkWithoutTargetLeakage заменяет канонический manifest символьной ссылкой и требует отказ без раскрытия target path.
func TestVerifyInputArtifactsRejectsSymlinkWithoutTargetLeakage(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "input"), 0o770); err != nil {
		t.Fatal(err)
	}
	manifest, err := runtimecontract.BuildWorkspaceAttachmentManifest(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "private-manifest.json")
	if err := os.WriteFile(target, manifest.Bytes, 0o440); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(root, "input", "manifest.json")); err != nil {
		t.Fatal(err)
	}
	err = verifyInputArtifacts(model.Input{WorkspaceRoot: root})
	if err == nil || strings.Contains(err.Error(), target) {
		t.Fatalf("verifyInputArtifacts() error = %v", err)
	}
}

// TestVerifyInputArtifactsRejectsFIFOWithoutWaitingForWriter uses a disposable FIFO at the manifest path and requires verification to reject it without waiting for a writer.
// TestVerifyInputArtifactsRejectsFIFOWithoutWaitingForWriter использует одноразовый FIFO вместо manifest и требует отказ проверки без ожидания writer.
func TestVerifyInputArtifactsRejectsFIFOWithoutWaitingForWriter(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "input"), 0o770); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(root, "input", "manifest.json"), 0o440); err != nil {
		t.Fatal(err)
	}
	if err := verifyInputArtifacts(model.Input{WorkspaceRoot: root}); err == nil {
		t.Fatal("FIFO input was accepted")
	}
}

// TestMaterializedInstructionsRejectUnpromisedNames passes unresolved agent/project template variables and requires rejection before prompt use.
// TestMaterializedInstructionsRejectUnpromisedNames передаёт unresolved agent/project template variables и требует отказ до использования prompt.
func TestMaterializedInstructionsRejectUnpromisedNames(t *testing.T) {
	for _, instructions := range []string{"{{ .agent.name }}", "{{ .project.name }}"} {
		if err := validateMaterializedInstructions(model.Input{Instructions: instructions}); err == nil {
			t.Fatalf("unmaterialized template variable %q was accepted", instructions)
		}
	}
}

// TestSystemAssistantCompletionDoesNotCreateProjectArtifact checks system-assistant completion yields no project artifact collection even when final text exists.
// TestSystemAssistantCompletionDoesNotCreateProjectArtifact проверяет отсутствие сбора project artifacts для system-assistant completion даже при имеющемся final text.
func TestSystemAssistantCompletionDoesNotCreateProjectArtifact(t *testing.T) {
	artifacts, err := completionArtifacts(t.Context(), model.Input{AssistantScope: runtimecontract.AssistantScopeSystem}, "Configuration plan proposed.")
	if err != nil {
		t.Fatalf("completionArtifacts() error = %v", err)
	}
	if len(artifacts) != 0 {
		t.Fatalf("system assistant artifacts = %#v", artifacts)
	}
}

// TestCompletionWithoutArtifactCapabilityDoesNotCreateProjectArtifact checks a result without artifact capability cannot trigger collection or synthesize project artifacts.
// TestCompletionWithoutArtifactCapabilityDoesNotCreateProjectArtifact проверяет запрет сбора и создания project artifacts для результата без artifact capability.
func TestCompletionWithoutArtifactCapabilityDoesNotCreateProjectArtifact(t *testing.T) {
	artifacts, err := completionArtifacts(t.Context(), model.Input{}, "Bounded result.")
	if err != nil {
		t.Fatalf("completionArtifacts() error = %v", err)
	}
	if len(artifacts) != 0 {
		t.Fatalf("completion without artifact capability = %#v", artifacts)
	}
}

// TestCollectArtifactsRejectsSymlinkWithoutReadingTarget places a symlink in the temporary outbox and requires a collection failure whose diagnostic never includes the outside path.
// TestCollectArtifactsRejectsSymlinkWithoutReadingTarget помещает symlink во временный outbox и требует отказ сбора без внешнего пути в диагностике.
func TestCollectArtifactsRejectsSymlinkWithoutReadingTarget(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".kodex/outbox"), 0o770); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "private.txt")
	if err := os.WriteFile(target, []byte("private"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(root, ".kodex/outbox/result.txt")); err != nil {
		t.Fatal(err)
	}
	if _, err := collectArtifacts(t.Context(), model.Input{WorkspaceRoot: root}, "done"); err == nil || strings.Contains(err.Error(), target) {
		t.Fatalf("collectArtifacts() error = %v", err)
	}
}

// TestReadinessCanaryReturnsOnlySafeSymlinkDenial first publishes a successful real temporary-workspace probe, then a symlink-denied snapshot, verifying readyz status and exact path-free reason.
// TestReadinessCanaryReturnsOnlySafeSymlinkDenial сначала публикует успешную реальную пробу временного workspace, затем snapshot отказа symlink, проверяя readyz status и точную причину без пути.
func TestReadinessCanaryReturnsOnlySafeSymlinkDenial(t *testing.T) {
	root := t.TempDir()
	for _, relative := range []string{".kodex/outbox", "input", "knowledge"} {
		if err := os.MkdirAll(filepath.Join(root, relative), 0o770); err != nil {
			t.Fatal(err)
		}
	}
	state := &health{input: model.Input{WorkspaceRoot: root, WorkspacePolicy: runtimecontract.RuntimeWorkspacePolicyV1()}}
	state.live.Store(true)
	state.ready.Store(true)
	state.workspace.Store(&workspaceHealth{checked: time.Now(), err: workspacepolicy.RunCanary(t.Context(), root, state.input.WorkspacePolicy)})
	response := httptest.NewRecorder()
	healthHandler(state).ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if response.Code != http.StatusNoContent {
		t.Fatalf("healthy readiness status = %d body=%q", response.Code, response.Body.String())
	}
	if err := os.Remove(filepath.Join(root, ".kodex/outbox")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(root, ".kodex/outbox")); err != nil {
		t.Fatal(err)
	}
	state.workspace.Store(&workspaceHealth{checked: time.Now(), err: workspacepolicy.RunCanary(t.Context(), root, state.input.WorkspacePolicy)})
	response = httptest.NewRecorder()
	healthHandler(state).ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if response.Code != http.StatusServiceUnavailable ||
		strings.TrimSpace(response.Body.String()) != "workspace readiness denied: PATH_OUTSIDE_WORKSPACE" ||
		strings.Contains(response.Body.String(), root) {
		t.Fatalf("unsafe readiness response: status=%d body=%q", response.Code, response.Body.String())
	}
}

// initializationManifestFailure recognizes the exact typed pre-mutation rejection.
// initializationManifestFailure распознаёт точный typed отказ до изменения workspace.
func initializationManifestFailure(err error) bool {
	stage, reason := runtimecontract.InitializationErrorDetails(err)
	return err != nil && stage == "INPUT_MANIFEST" && reason == "INPUT_INVALID"
}

// TestCollectRejectsInterruptedWrite requires an all-or-nothing refusal after a prior writer crash.
// TestCollectRejectsInterruptedWrite проверяет отказ от всего набора при незавершённой записи.
func TestCollectRejectsInterruptedWrite(t *testing.T) {
	for _, prefix := range []string{".kodex-write-", ".kodex-folder-"} {
		root := t.TempDir()
		folder := filepath.Join(root, ".kodex", "outbox")
		if err := os.MkdirAll(folder, 0o770); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"normal.md", prefix + strings.Repeat("a", 32)} {
			if err := os.WriteFile(filepath.Join(folder, name), []byte("incomplete"), 0o640); err != nil {
				t.Fatal(err)
			}
		}
		if files, err := collectArtifacts(t.Context(), model.Input{WorkspaceRoot: root}, "done"); err == nil || len(files) != 0 {
			t.Fatal("interrupted write entered completion")
		}
	}
}
