package platform

import (
	"testing"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
)

// TestCoordinatorRetryEvidence rejects inconsistent triples, model usage and inherited lease generations.
// TestCoordinatorRetryEvidence исключает несовместимые тройки, расход модели и повторные поколения аренды.
func TestCoordinatorRetryEvidence(t *testing.T) {
	base := command.CompleteExecutionInput{Generation: 1, SafeErrorCode: "RUNTIME_UNAVAILABLE", ResultSummary: "i18n:RUNTIME_MATERIALIZATION_FAILED", FailurePhase: "BEFORE_TURN_SUBMISSION", EffectState: "NONE", RetryDisposition: "AUTO_SAFE"}
	if !validFailureEvidence(base) {
		t.Fatal("pre-publication proof denied")
	}
	for i, change := range []func(*command.CompleteExecutionInput){
		func(p *command.CompleteExecutionInput) { p.Generation++ },
		func(p *command.CompleteExecutionInput) { p.SafeErrorCode = "PROVIDER_UNAVAILABLE" },
		func(p *command.CompleteExecutionInput) { p.ResultSummary = "i18n:RUNTIME_UNAVAILABLE" },
		func(p *command.CompleteExecutionInput) { p.FailurePhase = "UNKNOWN" },
		func(p *command.CompleteExecutionInput) { p.RetryDisposition = "" },
		func(p *command.CompleteExecutionInput) { p.EffectState = "UNKNOWN" },
		func(p *command.CompleteExecutionInput) { p.Success = true },
		func(p *command.CompleteExecutionInput) { p.Usage.InputTokens = 1; p.Usage.TotalTokens = 1 },
		func(p *command.CompleteExecutionInput) { p.Artifacts = []command.CompletedArtifact{{}} },
		func(p *command.CompleteExecutionInput) { p.PublicationRefusal = "DENIED" },
	} {
		p := base
		change(&p)
		if validFailureEvidence(p) {
			t.Fatalf("invalid proof accepted at index %d", i)
		}
	}
}
