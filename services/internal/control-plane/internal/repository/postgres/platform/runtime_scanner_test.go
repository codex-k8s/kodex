package platform

import (
	"testing"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
)

// TestRuntimeScannerBoundaries verifies the closed text-only exception against effective authority.
// Even an unknown filtered key or an extra network route requires a fresh scanner.
// TestRuntimeScannerBoundaries проверяет текстовый режим по фактическим полномочиям.
// Незнакомая отфильтрованная возможность или лишний сетевой маршрут требуют готового сканера.
func TestRuntimeScannerBoundaries(t *testing.T) {
	policy, err := projectWorkspaceDefaults()
	if err != nil {
		t.Fatal(err)
	}
	file := []string{runtimecontract.ArtifactCapability}
	review := []string{runtimecontract.TextReviewCapability}
	unknown := []string{"future.transfer"}
	for _, tc := range []struct {
		name                 string
		requested, effective []string
		tools                int
		grants               []map[string]string
		required             bool
	}{
		{"text", review, review, 0, nil, false},
		{"workspace without effective file grant", file, nil, 0, nil, false},
		{"file and shell", file, file, 0, nil, true},
		{"environment tool", nil, nil, 1, nil, true},
		{"integration", nil, nil, 0, []map[string]string{{"capabilityKey": "external.call"}}, true},
		{"unknown requested", unknown, nil, 0, nil, true},
		{"unknown effective", nil, unknown, 0, nil, true},
	} {
		if actual := runtimeNeedsScanner(policy, tc.tools, tc.requested, tc.effective, tc.grants); actual != tc.required {
			t.Errorf("%s: scanner required=%t", tc.name, actual)
		}
	}
	policy.Network.Egress = append(policy.Network.Egress, runtimecontract.RuntimeNetworkEgress{Destination: "FUTURE"})
	if !runtimeNeedsScanner(policy, 0, nil, nil, nil) {
		t.Error("unknown egress permitted")
	}
	for _, tool := range []string{runtimecontract.NativeToolKindShell, runtimecontract.NativeToolKindFileChange, runtimecontract.NativeToolKindWebSearch, runtimecontract.PublicWebReadTool, "invoke_integration", "future"} {
		if !runtimeToolNeedsScanner(tool) {
			t.Errorf("tool requires scanner: %s", tool)
		}
	}
	for _, tool := range []string{runtimecontract.TextReviewTool, runtimecontract.ExecutionSnapshotTool, runtimecontract.NativeToolKindSleep} {
		if runtimeToolNeedsScanner(tool) {
			t.Errorf("text tool unexpectedly blocked: %s", tool)
		}
	}
}
