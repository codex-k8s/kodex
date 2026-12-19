package platform

import (
	"strings"
	"testing"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
)

// TestPromptStructuredVariablesUseCanonicalWorkspacePathsAndExactRuntime checks synthetic
// INPUT/SESSION/KNOWLEDGE categorization, canonical input paths, workflow mirroring and selected
// runtime environment/tool fields. It exercises map construction without materializing files or
// starting a runtime.
// TestPromptStructuredVariablesUseCanonicalWorkspacePathsAndExactRuntime проверяет распределение
// синтетических INPUT/SESSION/KNOWLEDGE, канонические пути input, копирование в workflow и
// выбранные поля окружения и инструментов. Проверяет сборку карт без материализации файлов и
// запуска runtime.
func TestPromptStructuredVariablesUseCanonicalWorkspacePathsAndExactRuntime(t *testing.T) {
	artifacts := []map[string]any{
		promptArtifactFixture("artifact_abcdefgh", "input.txt", runtimecontract.AttachmentScopeInput, "aset_abcdefgh", 1),
		promptArtifactFixture("artifact_ijklmnop", "prior.txt", runtimecontract.AttachmentScopeSession, "aset_ijklmnop", 1),
		promptArtifactFixture("artifact_qrstuvwx", "knowledge.md", runtimecontract.AttachmentScopeKnowledge, "", 1),
	}
	variables, err := promptStructuredVariables(artifacts,
		[]runtimecontract.RuntimeEnvironmentTool{{Name: "gh", Command: "gh", Description: "GitHub CLI"}},
		runtimecontract.RuntimeEnvironmentImage{Reference: "registry.example/runtime@sha256:example", Digest: "sha256:example"},
		"renv_example", "aset_abcdefgh", "wfl_example")
	if err != nil {
		t.Fatalf("build prompt variables: %v", err)
	}
	input := variables["input"].(map[string]any)
	if input["files_count"] != 1 || input["files_dir"] != "/workspace/input/aset_abcdefgh/files" ||
		input["manifest_path"] != "/workspace/input/aset_abcdefgh/manifest.json" {
		t.Fatalf("input scope = %#v", input)
	}
	file := input["files"].([]any)[0].(map[string]any)
	if path := file["path"].(string); !strings.HasPrefix(path, "/workspace/input/aset_abcdefgh/files/0001-") {
		t.Fatalf("input path = %q", path)
	}
	if variables["session"].(map[string]any)["files_count"] != 2 ||
		variables["run"].(map[string]any)["files_count"] != 3 ||
		variables["workflow"].(map[string]any)["files_count"] != 3 ||
		variables["project"].(map[string]any)["files_count"] != 1 {
		t.Fatalf("file scopes = %#v", variables)
	}
	runtimeEnvironment := variables["runtime"].(map[string]any)["environment"].(map[string]any)
	if runtimeEnvironment["ref"] != "renv_example" || len(runtimeEnvironment["tools"].([]any)) != 1 {
		t.Fatalf("runtime environment = %#v", runtimeEnvironment)
	}
}

// TestPromptStructuredVariablesRejectInvalidArtifact passes a traversal-like synthetic filename
// and requires prompt variable construction to fail. It verifies descriptor rejection, not
// filesystem isolation or a complete malicious-path corpus.
// TestPromptStructuredVariablesRejectInvalidArtifact передаёт синтетическое имя с переходом к
// родительскому каталогу и требует ошибки сборки переменных. Проверяет отказ дескриптора, но не
// изоляцию файловой системы и не полный набор вредоносных путей.
func TestPromptStructuredVariablesRejectInvalidArtifact(t *testing.T) {
	artifact := promptArtifactFixture("artifact_abcdefgh", "../secret", runtimecontract.AttachmentScopeInput, "aset_abcdefgh", 1)
	if _, err := promptStructuredVariables([]map[string]any{artifact}, nil, runtimecontract.RuntimeEnvironmentImage{}, "renv_example", "aset_abcdefgh", ""); err == nil {
		t.Fatal("invalid artifact path was accepted")
	}
}

// TestPromptWorkspaceSeparatesEditableInputFromReadonlyProvenance checks canonical workspace
// navigation, original read-only/digest descriptors and working-copy paths only for INPUT. It also
// asserts selected guidance boundary phrases; those text assertions do not prove runtime
// permission enforcement or actual file immutability.
// TestPromptWorkspaceSeparatesEditableInputFromReadonlyProvenance проверяет каноническую навигацию
// workspace, признаки read-only и дайджесты оригиналов и пути рабочих копий только для INPUT.
// Также проверяет выбранные фразы ограничений в инструкции; проверки текста не доказывают
// runtime-контроль прав и реальную неизменяемость файлов.
func TestPromptWorkspaceSeparatesEditableInputFromReadonlyProvenance(t *testing.T) {
	items := []map[string]any{
		promptArtifactFixture("artifact_abcdefgh", "edit.txt", runtimecontract.AttachmentScopeInput, "aset_abcdefgh", 1),
		promptArtifactFixture("artifact_ijklmnop", "prior.txt", runtimecontract.AttachmentScopeSession, "aset_ijklmnop", 1),
		promptArtifactFixture("artifact_qrstuvwx", "knowledge.md", runtimecontract.AttachmentScopeKnowledge, "", 1),
	}
	variables, err := promptStructuredVariables(items, nil, runtimecontract.RuntimeEnvironmentImage{}, "", "aset_abcdefgh", "")
	if err != nil {
		t.Fatal(err)
	}
	input := variables["input"].(map[string]any)
	workspace := input["workspace"].(map[string]any)
	if workspace["guide_path"] != "/workspace/work/WORKSPACE.md" || workspace["readonly_context_directory"] != "/workspace/context" {
		t.Fatal("workspace navigation map lost guide or read-only context")
	}
	if workspace["working_directory"] != "/workspace/work" || workspace["editable_input_directory"] != "/workspace/work/input/aset_abcdefgh/files" || workspace["original_input_directory"] != input["files_dir"] || workspace["original_input_manifest"] != input["manifest_path"] {
		t.Fatal("workspace descriptor lost canonical isolated paths")
	}
	for _, file := range variables["run"].(map[string]any)["files"].([]any) {
		descriptor := file.(map[string]any)
		if descriptor["original_read_only"] != true || descriptor["sha256"] != strings.Repeat("a", 64) {
			t.Fatal("original provenance changed")
		}
		if descriptor["name"] == "edit.txt" {
			if descriptor["working_copy_path"] != "/workspace/work"+strings.TrimPrefix(descriptor["path"].(string), "/workspace") {
				t.Fatal("editable input path is not derived from canonical original")
			}
		} else if _, exists := descriptor["working_copy_path"]; exists {
			t.Fatal("context or knowledge falsely advertised as editable input")
		}
	}
	if _, found := workspace["guidance"]; found {
		t.Fatal("workspace should carry only paths")
	}
}

// TestPromptWorkspaceExistsWithoutArtifactPublicationCapability requires an empty artifact set to
// retain canonical workspace, input and guide descriptors without inventing a checkout. It
// exercises pure variable construction and does not configure or verify a capability system.
// TestPromptWorkspaceExistsWithoutArtifactPublicationCapability требует сохранения канонических
// дескрипторов workspace, input и руководства при пустом наборе артефактов без выдуманного
// checkout. Проверяет чистую сборку переменных, не настраивает и не проверяет систему
// capabilities.
func TestPromptWorkspaceExistsWithoutArtifactPublicationCapability(t *testing.T) {
	variables, err := promptStructuredVariables(nil, nil, runtimecontract.RuntimeEnvironmentImage{}, "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	input := variables["input"].(map[string]any)
	workspace := input["workspace"].(map[string]any)
	if input["files_count"] != 0 || workspace["working_directory"] != runtimecontract.RuntimeWorkspaceWorkingRoot || workspace["editable_input_directory"] != "/workspace/work/input" || workspace["guide_path"] != "/workspace/work/WORKSPACE.md" {
		t.Fatal("empty workspace depended on artifacts or invented a checkout")
	}
}

// promptArtifactFixture returns a fresh synthetic JSON-shaped artifact map with float64 numeric
// fields, a fixed nonsecret digest and supplied identity/scope/path inputs. It supplies test
// metadata, not an uploaded artifact or authority proof.
// promptArtifactFixture возвращает новую синтетическую карту артефакта формы JSON с числовыми
// полями float64, фиксированным несекретным дайджестом и переданными идентичностью, областью и
// путевыми данными. Даёт тестовые метаданные, а не загруженный артефакт или доказательство
// полномочий.
func promptArtifactFixture(ref, name, scope, setRef string, position int64) map[string]any {
	return map[string]any{
		"ref": ref, "fileName": name, "mediaType": "text/plain", "sizeBytes": float64(1),
		"digest": strings.Repeat("a", 64), "revision": float64(1), "version": float64(1),
		"source": "CONTROL_CENTER", "scope": scope, "position": float64(position),
		"attachmentSetRef": setRef, "attachmentPurpose": "RUN_INPUT", "provenance": "CURRENT_TURN",
	}
}
