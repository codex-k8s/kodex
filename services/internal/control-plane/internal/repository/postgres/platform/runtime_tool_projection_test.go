package platform

import (
	"testing"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
)

// TestExecutionSnapshotProjectionHasNoCapabilityOrForeignSelector checks own-execution reads admit
// no foreign selector, capability, grant or unknown tool alias.
// TestExecutionSnapshotProjectionHasNoCapabilityOrForeignSelector проверяет отсутствие чужого
// селектора, capability, grant и неизвестного псевдонима инструмента при чтении собственного
// исполнения.
func TestExecutionSnapshotProjectionHasNoCapabilityOrForeignSelector(t *testing.T) {
	for _, assistant := range []bool{false, true} {
		if !toolCapabilityMatches(runtimecontract.ExecutionSnapshotTool, "", false, assistant) ||
			toolCapabilityMatches(runtimecontract.ExecutionSnapshotTool, "platform.configuration.read", false, assistant) ||
			toolCapabilityMatches(runtimecontract.ExecutionSnapshotTool, "", true, assistant) {
			t.Fatal("own execution read crossed capability/grant boundary")
		}
	}
	input := command.RunToolCallInput{CallRef: "tcl_fixture123", Tool: runtimecontract.ExecutionSnapshotTool,
		State: "RUNNING", Revision: 1, SafeParameters: map[string]any{}}
	if !validToolCallProjection(input) {
		t.Fatal("closed own read projection rejected")
	}
	terminal := input
	terminal.State, terminal.Revision, terminal.SafeResult = "SUCCEEDED", 2, runtimecontract.ExecutionSnapshotTool+":completed"
	detail := map[string]any{"request": "{}", "response": `{"model":"demo"}`}
	terminal.SafeParameters = map[string]any{runtimecontract.UserActivityKey: detail}
	if !validToolCallProjection(terminal) {
		t.Fatal("own read result rejected")
	}
	detail["request"] = `{"session_ref":"ses_foreign123"}`
	if validToolCallProjection(terminal) {
		t.Fatal("foreign selector accepted in protected history")
	}
	for _, change := range []func(*command.RunToolCallInput){
		func(v *command.RunToolCallInput) { v.SafeParameters = map[string]any{"session_ref": "ses_foreign123"} },
		func(v *command.RunToolCallInput) { v.CapabilityRef = "platform.configuration.read" },
		func(v *command.RunToolCallInput) { v.GrantRef = "grant_foreign123" },
	} {
		value := input
		change(&value)
		if validToolCallProjection(value) {
			t.Fatal("caller selector or new authority accepted")
		}
	}
	if toolCapabilityMatches("get_run_metadata", "", false, false) || toolCapabilityMatches("get_execution_snapshot_unknown", "", false, false) {
		t.Fatal("unknown aliases accepted")
	}
}

// TestNativeToolProjectionDoesNotRequireMCPGrant accepts the closed native-tool set without MCP
// authority and rejects added capability or grant markers.
// TestNativeToolProjectionDoesNotRequireMCPGrant принимает закрытый набор нативных инструментов
// без полномочий MCP и отклоняет добавленные признаки capability либо grant.
func TestNativeToolProjectionDoesNotRequireMCPGrant(t *testing.T) {
	for _, kind := range []string{
		runtimecontract.NativeToolKindShell, runtimecontract.NativeToolKindFileChange,
		runtimecontract.NativeToolKindWebSearch, runtimecontract.NativeToolKindDynamicTool,
		runtimecontract.NativeToolKindImageView, runtimecontract.NativeToolKindImageGeneration,
		runtimecontract.NativeToolKindSleep,
	} {
		if !toolCapabilityMatches(kind, "", false, false) {
			t.Fatalf("native tool kind %s was rejected", kind)
		}
		if toolCapabilityMatches(kind, "platform.configuration.read", false, false) || toolCapabilityMatches(kind, "", true, false) {
			t.Fatalf("native tool kind %s crossed an MCP capability boundary", kind)
		}
	}
}

// TestAssistantConfigurationProjectionRequiresEligibleAssistant binds configuration tool
// projections to their exact capability and eligible assistant without an integration grant.
// TestAssistantConfigurationProjectionRequiresEligibleAssistant связывает проекции инструментов
// настройки с точной capability и допустимым ассистентом без разрешения интеграции.
func TestAssistantConfigurationProjectionRequiresEligibleAssistant(t *testing.T) {
	t.Parallel()
	for tool, capability := range map[string]string{
		"get_configuration_catalog":  "platform.configuration.read",
		"find_platform_resources":    "platform.resources.search",
		"propose_configuration_plan": "platform.configuration.plan",
		"propose_assistant_metadata": "platform.presentation.propose",
	} {
		if !toolCapabilityMatches(tool, capability, false, true) {
			t.Fatalf("eligible configuration assistant projection %s was rejected", tool)
		}
		if toolCapabilityMatches(tool, capability, false, false) ||
			toolCapabilityMatches(tool, "platform.unknown", false, true) ||
			toolCapabilityMatches(tool, capability, true, true) {
			t.Fatalf("configuration assistant projection %s crossed its exact capability boundary", tool)
		}
	}
}

// TestIntegrationCatalogProjectionHasExactReadCapability admits catalog reads for either assistant
// mode with the exact capability while denying grant escalation or invocation substitution.
// TestIntegrationCatalogProjectionHasExactReadCapability разрешает чтение каталога в обоих режимах
// ассистента с точной capability, отклоняя расширение через grant и подмену вызовом интеграции.
func TestIntegrationCatalogProjectionHasExactReadCapability(t *testing.T) {
	t.Parallel()
	if !toolCapabilityMatches("get_integration_catalog", "platform.integration.catalog", false, false) ||
		!toolCapabilityMatches("get_integration_catalog", "platform.integration.catalog", false, true) {
		t.Fatal("integration catalog projection was rejected")
	}
	if toolCapabilityMatches("get_integration_catalog", "", false, true) ||
		toolCapabilityMatches("get_integration_catalog", "platform.integration.catalog", true, true) ||
		toolCapabilityMatches("invoke_integration", "platform.integration.catalog", false, true) {
		t.Fatal("integration catalog projection crossed the invocation boundary")
	}
}

// TestManagedMCPToolProjectionRequiresExactCapabilityAndGrant checks each managed Context7 alias
// requires its exact capability and grant, preserving the separate generic integration path and
// rejecting arbitrary aliases.
// TestManagedMCPToolProjectionRequiresExactCapabilityAndGrant проверяет требование точной
// capability и grant для каждого управляемого псевдонима Context7, сохраняя отдельный общий путь
// интеграции и отклоняя произвольные псевдонимы.
func TestManagedMCPToolProjectionRequiresExactCapabilityAndGrant(t *testing.T) {
	t.Parallel()
	for tool, capability := range map[string]string{
		runtimecontract.Context7ResolveTool: runtimecontract.Context7ResolveCapability,
		runtimecontract.Context7QueryTool:   runtimecontract.Context7QueryCapability,
	} {
		t.Run(tool, func(t *testing.T) {
			for _, assistant := range []bool{false, true} {
				if !toolCapabilityMatches(tool, capability, true, assistant) {
					t.Fatal("exact managed MCP grant projection was rejected")
				}
				for _, wrongCapability := range []string{"", "platform.configuration.read", "context7.unknown", runtimecontract.Context7ResolveCapability, runtimecontract.Context7QueryCapability} {
					if wrongCapability != capability && toolCapabilityMatches(tool, wrongCapability, true, assistant) {
						t.Fatal("managed MCP alias crossed its exact capability boundary")
					}
				}
				if toolCapabilityMatches(tool, capability, false, assistant) {
					t.Fatal("managed MCP alias was accepted without a grant")
				}
			}
		})
	}
	if !toolCapabilityMatches("invoke_integration", "context7.library.resolve", true, false) ||
		toolCapabilityMatches("invoke_integration", "", true, true) ||
		toolCapabilityMatches("context7_arbitrary_alias", runtimecontract.Context7ResolveCapability, true, true) {
		t.Fatal("generic integration or closed alias boundary changed")
	}
}
