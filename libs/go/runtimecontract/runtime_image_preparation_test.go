package runtimecontract

import (
	"strings"
	"testing"
)

// TestRuntimeImagePreparationCoordinates checks the pre-lease digest and physical receipt against both image pins and the exact prepare attempt.
// TestRuntimeImagePreparationCoordinates проверяет дайджест до аренды и физическую квитанцию по обоим образам и точной попытке подготовки.
func TestRuntimeImagePreparationCoordinates(t *testing.T) {
	roleDigest := "sha256:" + strings.Repeat("a", 64)
	relayDigest := "sha256:" + strings.Repeat("b", 64)
	work := RuntimeImagePreparationWork{
		Profile: RuntimeImagePreparationProfile, TaskRef: "rip_fixture123", TaskAttempt: 1, ExecutionAttempt: 2,
		Scope:      WorkspaceStorageScope{OrganizationRef: "org_fixture123", ProjectRef: "prj_fixture123", SessionRef: "ses_fixture123", AgentRef: "agt_fixture123"},
		RootRunRef: "run_fixture_root", RunRef: "run_fixture_child", NodeRef: "node_fixture123", TurnRef: "turn_fixture123",
		CandidateDigest: strings.Repeat("c", 64), DeadlineUnix: 1_798_000_100,
		RoleImage:                   RuntimeImagePreparationImage{Reference: "registry.example/kodex/roles@" + roleDigest, Digest: roleDigest},
		RelayImage:                  RuntimeImagePreparationImage{Reference: "registry.example/kodex/agent-runner@" + relayDigest, Digest: relayDigest},
		RoleRuntimeContractRevision: WorkspaceStorageRuntimeContractRevision,
		RoleRuntimeContractSHA256:   strings.Repeat("e", 64),
	}
	digest, err := work.Digest()
	if err != nil {
		t.Fatal(err)
	}
	work.InputDigest = digest
	receipt := RuntimeImagePreparationReceipt{
		TaskRef: work.TaskRef, TaskAttempt: work.TaskAttempt, InputDigest: digest,
		PodUID: "40000000-0000-4000-8000-000000000001", NodeUID: "40000000-0000-4000-8000-000000000002",
		NodeName: "worker-2.fixture.invalid", ObservedAtUnix: 1_798_000_090,
		RoleImage: work.RoleImage, RelayImage: work.RelayImage,
	}
	if !receipt.Matches(work) {
		t.Fatal("rejected exact image preparation receipt")
	}
	for name, modify := range map[string]func(*RuntimeImagePreparationWork){
		"candidate":         func(value *RuntimeImagePreparationWork) { value.CandidateDigest = strings.Repeat("d", 64) },
		"execution attempt": func(value *RuntimeImagePreparationWork) { value.ExecutionAttempt++ },
		"task attempt":      func(value *RuntimeImagePreparationWork) { value.TaskAttempt++ },
		"foreign project":   func(value *RuntimeImagePreparationWork) { value.Scope.ProjectRef = "prj_fixture456" },
		"wrong digest":      func(value *RuntimeImagePreparationWork) { value.RoleImage.Digest = relayDigest },
		"changed deadline":  func(value *RuntimeImagePreparationWork) { value.DeadlineUnix++ },
		"workspace volume": func(value *RuntimeImagePreparationWork) {
			value.WorkspacePVCUID = "40000000-0000-4000-8000-000000000003"
		},
	} {
		t.Run(name, func(t *testing.T) {
			changed := work
			modify(&changed)
			if changed.Validate() == nil || receipt.Matches(changed) {
				t.Fatal("accepted altered runtime image prepare attempt")
			}
		})
	}
	for name, modify := range map[string]func(*RuntimeImagePreparationReceipt){
		"late":           func(value *RuntimeImagePreparationReceipt) { value.ObservedAtUnix = work.DeadlineUnix + 1 },
		"invalid node":   func(value *RuntimeImagePreparationReceipt) { value.NodeName = "worker/other" },
		"missing pod":    func(value *RuntimeImagePreparationReceipt) { value.PodUID = "" },
		"missing relay":  func(value *RuntimeImagePreparationReceipt) { value.RelayImage = RuntimeImagePreparationImage{} },
		"other image":    func(value *RuntimeImagePreparationReceipt) { value.RoleImage = value.RelayImage },
		"replayed proof": func(value *RuntimeImagePreparationReceipt) { value.TaskAttempt++ },
	} {
		t.Run(name, func(t *testing.T) {
			changed := receipt
			modify(&changed)
			if changed.Matches(work) {
				t.Fatal("accepted altered runtime image prepare receipt")
			}
		})
	}
}
