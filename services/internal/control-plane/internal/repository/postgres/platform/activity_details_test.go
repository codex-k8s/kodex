package platform

import (
	"testing"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
)

// TestActivityDetailBindings requires current grant and connection versions, removes restricted
// fields from the broadcast and checks rejection of malformed input before the owner write.
// TestActivityDetailBindings требует актуальные версии разрешения и подключения, исключает
// подробности из рассылки и проверяет отказ при неверных данных до записи владельцем.
func TestActivityDetailBindings(t *testing.T) {
	grant := runtimecontract.RunnerIntegrationGrant{Ref: "grant_1", ConnectionRef: "connection_1", DefinitionKey: "openapi-mcp", DefinitionVersion: "1.1.0", GrantVersion: 1, ConnectionVersion: 2, DefinitionDigest: "a97ae93ca78e7c0e1b971b29944e2c2580c5ba93d6dfe5c59beaa3e727132ac6", Risk: "READ", CapabilityKey: "op.52f7ff1b17fb2b34", Operation: "openapi.op.52f7ff1b17fb2b34"}
	details := map[string]any{"url": "https://example.org/page", "grantVersion": "1", "connectionVersion": "2"}
	tool := entity.RunToolCall{Tool: "invoke_integration", GrantRef: grant.Ref, CapabilityRef: grant.CapabilityKey, SafeParameters: map[string]any{"connection_ref": grant.ConnectionRef, "capability_key": grant.CapabilityKey, "searchActivity": details}}
	input := command.RunToolCallInput{CallRef: "tcl_fixture", Tool: tool.Tool, CapabilityRef: tool.CapabilityRef, GrantRef: tool.GrantRef, SafeParameters: tool.SafeParameters, State: "RUNNING", Revision: 1}
	if !validToolCallProjection(input) || !canReadSearchActivity(&tool, []runtimecontract.RunnerIntegrationGrant{grant}) || canReadSearchActivity(&tool, nil) {
		t.Fatal("exact search eligibility failed")
	}
	for i := range 5 {
		changed := grant
		switch i {
		case 0:
			changed.GrantVersion++
		case 1:
			changed.ConnectionVersion++
		case 2:
			changed.ConnectionRef = "other"
		case 3:
			changed.Ref = "other"
		case 4:
			changed.DefinitionDigest = "other"
		}
		if canReadSearchActivity(&tool, []runtimecontract.RunnerIntegrationGrant{changed}) {
			t.Fatal("another binding exposed search details")
		}
	}
	if toolNotification(&tool).SafeParameters["searchActivity"] != nil || tool.SafeParameters["searchActivity"] == nil {
		t.Fatal("notification exposed fields or mutated the stored projection")
	}
	details["url"] = "https://example.org/?token=NEVER"
	if validToolCallProjection(input) || canReadSearchActivity(&tool, []runtimecontract.RunnerIntegrationGrant{grant}) {
		t.Fatal("sensitive URL not rejected")
	}
	input.Tool = runtimecontract.NativeToolKindDynamicTool
	input.GrantRef, input.CapabilityRef = "", ""
	workspace := map[string]any{"path": "work/test.txt"}
	input.SafeParameters = map[string]any{"namespace": "workspace", "argument_count": 1, "argument_shape": "OBJECT", "tool": runtimecontract.WorkspaceToolRead, "codex_item_id": "workspace-fixture", "workspaceActivity": workspace}
	if !validToolCallProjection(input) || toolNotification(&entity.RunToolCall{SafeParameters: input.SafeParameters}).SafeParameters["workspaceActivity"] != nil {
		t.Fatal("workspace detail eligibility failed")
	}
	workspace["text"] = "NEVER"
	if validToolCallProjection(input) {
		t.Fatal("file content accepted")
	}
}
