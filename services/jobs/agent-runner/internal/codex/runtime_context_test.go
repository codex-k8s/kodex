package codex

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
)

// TestCurrentRuntimeInputPaths checks the exact file produced by the initializer and prevents
// stale session files, unrelated scopes or an empty turn from becoming current attachments.
// TestCurrentRuntimeInputPaths сверяет реальную рабочую копию после подготовки и исключает
// подстановку файлов другой сессии, других источников или старых входов пустого хода.
func TestCurrentRuntimeInputPaths(t *testing.T) {
	input, _, target := persistentWorkingFixture(t)
	base := managedOutboxInputFixture()
	input.ModelProvider, input.Provider, input.WorkspaceAccess = base.ModelProvider, base.Provider, base.WorkspaceAccess
	input.Capabilities, input.EnvironmentPolicy = base.Capabilities, base.EnvironmentPolicy
	input.LeaseRef, input.LeaseFence, input.LeaseGeneration = base.LeaseRef, base.LeaseFence, base.LeaseGeneration
	input.InputDigest, input.RuntimeRevisionDigest = base.InputDigest, base.RuntimeRevisionDigest
	if err := preparePersistentFixture(t, input); err != nil {
		t.Fatal(err)
	}
	input.InputArtifacts = append(input.InputArtifacts, runtimecontract.RunnerInputArtifact{Scope: runtimecontract.AttachmentScopeSession, FileName: "hidden-history"}, runtimecontract.RunnerInputArtifact{Scope: runtimecontract.AttachmentScopeKnowledge, FileName: "hidden-knowledge"})
	input.Instructions = "hidden-instructions"
	input.Task = "hidden-task"
	raw, err := currentRuntimeFacts(input)
	var view struct {
		Inputs []string `json:"initial_inputs"`
	}
	if err != nil || json.Unmarshal([]byte(raw), &view) != nil || len(view.Inputs) != 1 || strings.Contains(raw, "hidden-") || strings.Contains(raw, input.LeaseFence) {
		t.Fatal("unexpected context contents", err)
	}
	actual := filepath.Join(input.WorkspaceRoot, view.Inputs[0])
	if content, err := os.ReadFile(actual); actual != target || err != nil || string(content) != "bounded task input\n" {
		t.Fatal("manifest missed the materialized input", err)
	}
	input.SessionRef = "ses_other000"
	if raw, err := currentRuntimeFacts(input); err != nil || strings.Contains(raw, "brief.txt") {
		t.Fatal("foreign session exposed an attachment")
	}
	input.SessionRef = input.WorkspaceStorage.Scope.SessionRef
	input.WorkMessagePump = true
	if raw, err := currentRuntimeFacts(input); err != nil || strings.Contains(raw, "brief.txt") {
		t.Fatal("wake reused the initial attachment set")
	}
	input.WorkMessagePump = false
	input.EnvironmentPolicy.Resources.WorkspacePermissions = &runtimecontract.RuntimeWorkspacePermissions{Create: true}
	if raw, err := currentRuntimeFacts(input); err != nil || strings.Contains(raw, "brief.txt") || strings.Contains(raw, "outbox") {
		t.Fatal("restricted context exposed a closed path")
	}
	input.EnvironmentPolicy.Resources.WorkspacePermissions = nil
	input.InputArtifacts[0].AttachmentSetRef = "aset_other000"
	if _, err := currentRuntimeFacts(input); err == nil {
		t.Fatal("foreign set accepted")
	}
	input.InputArtifacts = nil
	input.AttachmentSetRef = ""
	if raw, err := currentRuntimeFacts(input); err != nil || !strings.Contains(raw, `"initial_inputs":[]`) {
		t.Fatal("empty chat received phantom inputs")
	}
}

// TestRuntimeNetworkAndCommands separates reviewed grants, pinned managed GET, the selected
// executor budget and publication. Connection details never become model arguments.
// TestRuntimeNetworkAndCommands разделяет проверенные разрешения, управляемый GET, срок
// команды и публикацию. Сведения о подключении не становятся аргументами модели.
func TestRuntimeNetworkAndCommands(t *testing.T) {
	input := managedOutboxInputFixture()
	input.IntegrationGrants = []runtimecontract.RunnerIntegrationGrant{
		{DefinitionKey: "openapi-mcp", DefinitionVersion: "1.0.0", DefinitionDigest: "c0618006a05e2044c8d041dfe0e2ad42a0a6642b4ba3fa1afef9044b0313c2d5", CapabilityKey: "op.4561657f86a58366", Operation: "openapi.op.4561657f86a58366", Risk: "READ", GrantVersion: 1, ConnectionVersion: 1, ConnectionRef: "hidden-connection"},
		{DefinitionKey: "openapi-mcp", DefinitionVersion: "1.1.0", DefinitionDigest: "a97ae93ca78e7c0e1b971b29944e2c2580c5ba93d6dfe5c59beaa3e727132ac6", CapabilityKey: "op.52f7ff1b17fb2b34", Operation: "openapi.op.52f7ff1b17fb2b34", Risk: "READ", GrantVersion: 1, ConnectionVersion: 1},
	}
	input.IntegrationGrants[1].GrantVersion = 0
	if raw, err := currentRuntimeFacts(input); err != nil || !strings.Contains(raw, input.IntegrationGrants[0].CapabilityKey) || strings.Contains(raw, input.IntegrationGrants[1].CapabilityKey) || strings.Contains(raw, "hidden-") || strings.Contains(raw, "web_mode") || strings.Contains(raw, "timeout_seconds_max") {
		t.Fatal("invalid search-only profile")
	}
	input.IntegrationGrants[1].GrantVersion = 1
	policy := runtimecontract.DefaultRuntimeEnvironmentPolicyWithoutDigests()
	policy.ManagedWorkspace = true
	policy.Network.WebAccess = runtimecontract.RuntimeWebAccess{Mode: runtimecontract.RuntimeWebAccessPublicReadOnly}
	seconds := int64(12)
	policy.Resources.CommandSeconds = &seconds
	var err error
	input.EnvironmentPolicy, err = runtimecontract.NormalizeRuntimeEnvironmentPolicy(policy)
	if err != nil {
		t.Fatal(err)
	}
	input.EnvironmentTools = []runtimecontract.RuntimeEnvironmentTool{{Name: "Bash", Command: "bash"}}
	if raw, err := currentRuntimeFacts(input); err != nil || !strings.Contains(raw, input.IntegrationGrants[1].CapabilityKey) || !strings.Contains(raw, `"timeout_seconds_max":12`) || !strings.Contains(raw, `"web_mode":"PUBLIC_READ_ONLY"`) || !strings.Contains(raw, `"outbox":"/workspace/.kodex/outbox"`) {
		t.Fatal("missing authorized operation", err)
	}
}
