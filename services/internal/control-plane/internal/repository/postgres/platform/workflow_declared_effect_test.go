package platform

import (
	"errors"
	"testing"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
)

// TestWorkflowDeclaredJournalEffect pins one human-approved write per step and keeps changed input distinguishable on recovery.
// TestWorkflowDeclaredJournalEffect закрепляет одну согласованную запись на этап и различает изменённый ввод при восстановлении.
func TestWorkflowDeclaredJournalEffect(t *testing.T) {
	const write = "synthetic.journal.write"
	const policy = "HUMAN_EACH_EFFECT"
	step := entity.WorkflowStep{RequiredCapabilityKeys: []string{write}}
	scope := []byte(`{"journal":"test"}`)
	first := []byte(`{"action":"CREATE","value":"one"}`)
	changed := []byte(`{"action":"CREATE","value":"two"}`)
	key, err := workflowDeclaredEffectSlot(step, "synthetic", write, policy, scope, first)
	if err != nil || key == "" {
		t.Fatal("declared journal slot unavailable", err)
	}
	other, err := workflowDeclaredEffectSlot(step, "synthetic", write, policy, scope, changed)
	if err != nil || other != key {
		t.Fatal("changed input allowed a second slot")
	}
	left, err := workflowEffectSemanticDigest(key, write, "scope", first)
	if err != nil {
		t.Fatal(err)
	}
	right, err := workflowEffectSemanticDigest(other, write, "scope", changed)
	if err != nil || left == right {
		t.Fatal("mutation lost its input binding")
	}
	for _, tc := range []struct {
		step                entity.WorkflowStep
		operation, approval string
	}{{entity.WorkflowStep{}, write, policy}, {step, write, "HUMAN_SCOPED"}, {step, write, "NONE"}, {step, "synthetic.journal.read", policy}} {
		if slot, err := workflowDeclaredEffectSlot(tc.step, "synthetic", tc.operation, tc.approval, scope, first); slot != "" || !errors.Is(err, errs.ErrForbidden) {
			t.Fatal("undeclared or unapproved journal mutation accepted")
		}
	}
	if slot, err := workflowDeclaredEffectSlot(step, "other", write, policy, scope, first); slot != "" || err != nil {
		t.Fatal("unexpected package selected the journal slot")
	}
}
