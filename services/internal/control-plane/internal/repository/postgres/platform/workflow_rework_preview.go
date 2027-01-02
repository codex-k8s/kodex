package platform

import (
	"context"
	"encoding/json"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	workflowservice "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/workflow"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
)

// projectWorkflowReworkPreview whitelists explanatory keys/counters from the immutable owner plan.
// The public preview carries neither node IDs nor evidence/authority copied from model narrative.
// projectWorkflowReworkPreview выбирает explanatory keys/counters immutable owner plan.
// Public preview не содержит node IDs либо evidence/authority из model narrative.
func projectWorkflowReworkPreview(ctx context.Context, runner queryRunner, current scope, gate *entity.OwnerGate, raw []byte) error {
	if gate.ResolutionKind != "" && (gate.ResolutionKind != "SUPERSEDED" || gate.State != "CANCELLED" || gate.Decision != "") {
		return errs.ErrConflict
	}
	gate.ReworkPlan = nil
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var plan workflowUpstreamReworkPlan
	if json.Unmarshal(raw, &plan) != nil || !validWorkflowReworkPlan(&plan) {
		return errs.ErrConflict
	}
	if gate.State == "OPEN" && plan.BlockReason != workflowRepairRequired {
		root, _, err := readOwnerGateWorkflow(ctx, runner, current, gate.Ref)
		if err != nil {
			return err
		}
		if root.Version.ExecutionMode != workflowservice.ServerDAGV1 || root.Version.ReworkPolicy != workflowservice.OwnerApprovedUpstreamV1 {
			return errs.ErrConflict
		}
		anchors, err := readServerWorkflowAnchorsTx(ctx, runner, current, root)
		if err != nil {
			return err
		}
		blocked, err := checkWorkflowReworkEffects(&plan, anchors)
		if err != nil {
			return err
		}
		if blocked {
			plan.BlockReason = workflowRepairRequired
		}
	}
	if gate.State == "OPEN" && plan.BlockReason != "" {
		decisions := make([]string, 0, len(gate.AllowedDecisions))
		for _, decision := range gate.AllowedDecisions {
			if decision == "REJECT" || decision == "CANCEL" {
				decisions = append(decisions, decision)
			}
		}
		gate.AllowedDecisions = decisions
		gate.DecisionConsequences = gateConsequences(decisions, false, false, false)
	}
	preview := &entity.WorkflowReworkPreview{Schema: "kodex.workflow-upstream-rework-preview.v1", SourceStepKey: plan.SourceStepKey, SourceAttempt: plan.SourceAttempt, Authors: []entity.WorkflowReworkStepPreview{}, Rechecks: []entity.WorkflowReworkStepPreview{}, BlockReason: plan.BlockReason}
	for _, target := range plan.Targets {
		next := target.NextAttempt
		if next > 4 {
			next = 0
		}
		preview.Authors = append(preview.Authors, entity.WorkflowReworkStepPreview{StepKey: target.StepKey, PreviousAttempt: target.PreviousAttempt, NextAttempt: next})
	}
	for _, target := range plan.Rechecks {
		next := target.NextAttempt
		if next > 4 {
			next = 0
		}
		preview.Rechecks = append(preview.Rechecks, entity.WorkflowReworkStepPreview{StepKey: target.StepKey, PreviousAttempt: target.PreviousAttempt, NextAttempt: next})
	}
	gate.ReworkPlan = preview
	return nil
}
