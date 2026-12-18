package platform

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	workflowservice "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/workflow"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/jackc/pgx/v5"
)

// queryPromptWorkflowExecutionContext embeds exact tenant/node workflow-root lineage, published
// version pins, current planned/materialized steps and latest non-integration result gates. It
// detects invalid continuation/retry origins and computes advisory readiness from current-root
// dependencies; it does not grant execution or file access.
// queryPromptWorkflowExecutionContext встраивает exact tenant/node workflow-root lineage,
// published version pins, current planned/materialized steps и latest non-integration result
// gates. Обнаруживает invalid continuation/retry origins и вычисляет advisory readiness по
// current-root dependencies; execution либо file access не выдаёт.
//
//go:embed sql/prompt_workflow_execution_context.sql
var queryPromptWorkflowExecutionContext string

// workflowExecutionGuidanceRevision pins the interpretation of newly materialized server-owned
// workflow execution guidance. Changing this revision is not a migration of historical snapshots
// or authority to retry a prior root.
// workflowExecutionGuidanceRevision фиксирует интерпретацию новой server-owned workflow execution
// guidance. Изменение revision не мигрирует historical snapshots и не выдаёт authority повторить
// прежний root.
const workflowExecutionGuidanceRevision = "workflow-execution-guidance-v2"

// workflowExecutionPromptStep carries advisory step and exact gate outcome without approval authority.
// workflowExecutionPromptStep передаёт рекомендательное состояние шага и точный исход Gate без полномочий согласования.
type workflowExecutionPromptStep struct {
	StepKey, NodeRef, State, MaterializationState      string
	Ready                                              bool
	ResultGateRef, ResultGateState, ResultGateDecision string
	ResultGateResolutionKind                           string `json:",omitempty"`
}

// workflowExecutionPromptContext contains public advisory state, never private authorization pins.
// workflowExecutionPromptContext содержит публичное состояние без приватных authorization pins.
type workflowExecutionPromptContext struct {
	ExecutionMode                                                              string `json:",omitempty"`
	Revision                                                                   string
	Mode                                                                       string
	RootRunRef, RunRef, NodeRef, SessionRef, TurnRef, AgentRef                 string
	WorkflowRef, WorkflowRevisionRef, WorkflowRevisionDigest, WorkflowStageKey string
	WorkflowVersion                                                            int64
	RootAttempt, NodeAttempt                                                   int32
	RetryOfRunRef                                                              string
	Steps                                                                      []workflowExecutionPromptStep
}

// hydrateWorkflowExecutionPromptTx reads fresh owner state and canonical server acceptance predicates.
// Только новое owner чтение текущего node/root. Session history и RETRY_OF
// показывают происхождение, но не переносят завершённость или права на файлы.
func (repository *Repository) hydrateWorkflowExecutionPromptTx(ctx context.Context, tx pgx.Tx, current scope, nodeRef string, snapshot *entity.PromptMaterializationSnapshot) error {
	if snapshot.ContextPin.WorkflowRef == "" {
		return nil
	}
	var execution workflowExecutionPromptContext
	var continued, lineageValid bool
	var steps []byte
	var rootID string
	err := tx.QueryRow(ctx, queryPromptWorkflowExecutionContext, pgx.StrictNamedArgs{
		"organization_id": current.organizationID, "node_ref": nodeRef,
	}).Scan(&execution.RootRunRef, &execution.RunRef, &execution.NodeRef, &execution.SessionRef, &execution.TurnRef, &execution.AgentRef,
		&execution.WorkflowRef, &execution.WorkflowRevisionRef, &execution.WorkflowVersion, &execution.WorkflowRevisionDigest, &execution.WorkflowStageKey, &execution.RootAttempt, &execution.NodeAttempt,
		&execution.RetryOfRunRef, &continued, &lineageValid, &steps, &execution.ExecutionMode, &rootID)
	if errors.Is(err, pgx.ErrNoRows) {
		return errs.ErrConflict
	}
	if err != nil {
		return errs.ErrUnavailable
	}
	if json.Unmarshal(steps, &execution.Steps) != nil || !lineageValid {
		return errs.ErrConflict
	}
	if execution.ExecutionMode == workflowservice.ServerDAGV1 {
		root, err := readServerWorkflowRootTx(ctx, tx, current, rootID)
		if err != nil {
			return err
		}
		if root == nil {
			return errs.ErrConflict
		}
		anchors, err := readServerWorkflowAnchorsTx(ctx, tx, current, root)
		if err != nil {
			return err
		}
		published := make(map[string]entity.WorkflowStep, len(root.Version.Steps))
		for _, step := range root.Version.Steps {
			published[step.Key] = step
		}
		effective := effectiveServerWorkflowResults(root, anchors)
		for index := range execution.Steps {
			projection := &execution.Steps[index]
			step, known := published[projection.StepKey]
			if !known {
				return errs.ErrConflict
			}
			anchor := anchors[step.Key]
			projection.Ready = anchor.State == "PLANNED" && anchor.AssignedAttempt == 0
			for _, key := range step.DependsOn {
				_, accepted := effective[key]
				projection.Ready = projection.Ready && accepted
			}
		}
	}
	return applyWorkflowExecutionPrompt(snapshot, execution, continued)
}

// applyWorkflowExecutionPrompt validates execution pins and selects profile-specific instructions.
// applyWorkflowExecutionPrompt проверяет pins исполнения и выбирает инструкции данного профиля.
func applyWorkflowExecutionPrompt(snapshot *entity.PromptMaterializationSnapshot, execution workflowExecutionPromptContext, continued bool) error {
	for _, ref := range []string{execution.RootRunRef, execution.RunRef, execution.NodeRef, execution.SessionRef, execution.TurnRef, execution.AgentRef, execution.WorkflowRef, execution.WorkflowRevisionRef} {
		if !workflowLaunchRefPattern.MatchString(ref) {
			return errs.ErrConflict
		}
	}
	if execution.RetryOfRunRef != "" && !workflowLaunchRefPattern.MatchString(execution.RetryOfRunRef) {
		return errs.ErrConflict
	}
	digest, digestErr := hex.DecodeString(execution.WorkflowRevisionDigest)
	if execution.RootRunRef == "" || execution.RootAttempt < 1 || execution.NodeAttempt < 1 || execution.RunRef != snapshot.RunRef ||
		execution.SessionRef != snapshot.SessionRef || execution.NodeRef == "" || execution.NodeRef != snapshot.Variables["node.ref"] ||
		execution.TurnRef == "" || execution.TurnRef != snapshot.Variables["turn.ref"] || execution.AgentRef != snapshot.ContextPin.AgentRef ||
		execution.WorkflowRef != snapshot.ContextPin.WorkflowRef || execution.WorkflowRevisionRef != snapshot.ContextPin.WorkflowRevisionRef ||
		execution.WorkflowVersion != snapshot.ContextPin.WorkflowVersion || execution.WorkflowStageKey != snapshot.ContextPin.WorkflowStageKey ||
		digestErr != nil || len(digest) != 32 || execution.RetryOfRunRef == execution.RootRunRef ||
		(execution.RetryOfRunRef != "" && execution.RootAttempt < 2) || len(execution.Steps) == 0 || len(execution.Steps) > 128 {
		return errs.ErrConflict
	}
	execution.Revision, execution.Mode = workflowExecutionGuidanceRevision, "CURRENT_ROOT_STAGE"
	if execution.ExecutionMode == workflowservice.ServerDAGV1 {
		execution.Revision, execution.Mode = "server-dag-guidance-v2", "SERVER_ASSIGNED_STAGE"
		if _, exception := workflowExceptionStepNumber(execution.WorkflowStageKey); exception {
			if continued || execution.RunRef == execution.RootRunRef {
				return errs.ErrConflict
			}
			execution.Mode = "SERVER_EXCEPTION_ANALYSIS"
		} else if strings.HasPrefix(execution.WorkflowStageKey, "workflow.coordinator.") {
			return errs.ErrConflict
		} else if continued {
			execution.Mode = "SERVER_STAGE_CONTINUATION"
		}
	} else if execution.ExecutionMode != "" {
		return errs.ErrConflict
	} else if execution.WorkflowStageKey == "workflow.coordinator.initial" {
		if continued || execution.RunRef != execution.RootRunRef {
			return errs.ErrConflict
		}
		execution.Mode = "INITIAL_ROOT"
	} else if continued {
		execution.Mode = "SAME_ROOT_CONTINUATION"
	} else if strings.HasPrefix(execution.WorkflowStageKey, "workflow.coordinator.continue.") {
		return errs.ErrConflict
	}
	seen := make(map[string]bool, len(execution.Steps))
	for _, step := range execution.Steps {
		if !validWorkflowPromptResultGate(step) || (step.ResultGateResolutionKind != "" && execution.ExecutionMode != workflowservice.ServerDAGV1) {
			return errs.ErrConflict
		}
		if step.StepKey == "" || !workflowLaunchRefPattern.MatchString(step.NodeRef) || seen[step.StepKey] ||
			!contains([]string{"PLANNED", "QUEUED", "RUNNING", "WAITING", "SUCCEEDED", "FAILED", "CANCELLED", "SKIPPED"}, step.State) ||
			!contains([]string{"PLANNED", "MATERIALIZED"}, step.MaterializationState) ||
			(step.Ready && (step.State != "PLANNED" || step.MaterializationState != "PLANNED")) {
			return errs.ErrConflict
		}
		seen[step.StepKey] = true
	}
	raw, err := json.Marshal(execution)
	if err != nil || len(raw) > 32<<10 {
		return errs.ErrConflict
	}
	// Новый snapshot получает то же JSON-представление typed publication, что
	// durable readback. Содержимое сохраняется полностью; старые snapshots
	// не перематериализуются и compiled service template не меняется.
	structuredJSON, err := json.Marshal(snapshot.StructuredVariables)
	var structured map[string]any
	decoder := json.NewDecoder(bytes.NewReader(structuredJSON))
	decoder.UseNumber()
	if err != nil || decoder.Decode(&structured) != nil {
		return errs.ErrConflict
	}
	snapshot.StructuredVariables = structured
	if snapshot.SemanticValues == nil {
		snapshot.SemanticValues = make(map[string]string)
	}
	snapshot.SemanticValues["CONSTRAINTS"] = string(raw)
	return nil
}

// validWorkflowPromptResultGate distinguishes exact human decisions from supersession without inventing approval.
// validWorkflowPromptResultGate отличает точные решения человека от замены устаревшего Gate, не выдумывая согласование.
func validWorkflowPromptResultGate(step workflowExecutionPromptStep) bool {
	if step.ResultGateRef == "" {
		return step.ResultGateState == "" && step.ResultGateDecision == "" && step.ResultGateResolutionKind == ""
	}
	if !workflowLaunchRefPattern.MatchString(step.ResultGateRef) {
		return false
	}
	if step.ResultGateResolutionKind != "" {
		return step.ResultGateResolutionKind == "SUPERSEDED" && step.ResultGateState == "CANCELLED" && step.ResultGateDecision == ""
	}
	want := map[string]string{"OPEN": "", "APPROVED": "APPROVE", "REJECTED": "REJECT", "CHANGES_REQUESTED": "REQUEST_CHANGES", "CANCELLED": "CANCEL"}
	decision, ok := want[step.ResultGateState]
	return ok && decision == step.ResultGateDecision
}
