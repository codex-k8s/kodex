package platform

import (
	"context"
	_ "embed"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	workflowservice "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/workflow"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/jackc/pgx/v5"
)

// queryWorkflowDispatchCompletion resolves the final physical producer from completed lease pins.
// queryWorkflowDispatchCompletion разрешает завершающего исполнителя по pins завершённого lease.
//
//go:embed sql/workflow_dispatch__completion.sql
var queryWorkflowDispatchCompletion string

// queryWorkflowDispatchPending fences acceptance while physical or external work is unresolved.
// queryWorkflowDispatchPending запрещает приёмку при незавершённой физической или внешней работе.
//
//go:embed sql/workflow_dispatch__pending.sql
var queryWorkflowDispatchPending string

// queryWorkflowDispatchException persists a business rejection before any recovery is scheduled.
// queryWorkflowDispatchException сохраняет бизнес-отказ до назначения восстановления.
//
//go:embed sql/workflow_dispatch__exception.sql
var queryWorkflowDispatchException string

// queryWorkflowDispatchFinishTurn closes the root intent without inventing a coordinator execution.
// queryWorkflowDispatchFinishTurn закрывает root intent без выдуманного исполнения координатора.
//
//go:embed sql/workflow_dispatch__finish_turn.sql
var queryWorkflowDispatchFinishTurn string

// pendingServerWorkflowTx reads a same-attempt barrier or the whole root when origin is empty.
// It never cancels an effect to make a successful completion appear ready for acceptance.
// The read-only runner also supports consequence projection without creating a completion transaction.
// pendingServerWorkflowTx читает барьер одной попытки либо всего root при пустом origin.
// Проверка не отменяет внешнее действие ради видимости готовности успешного completion к приёмке.
// Read-only runner обслуживает также прогноз последствий без создания completion-транзакции.
func pendingServerWorkflowTx(ctx context.Context, tx queryRunner, current scope, rootID, originID string, attempt int32) (bool, error) {
	var pending bool
	if tx.QueryRow(ctx, queryWorkflowDispatchPending, pgx.StrictNamedArgs{"organization_id": current.organizationID, "root_run_id": rootID, "origin_node_id": originID, "business_attempt": attempt}).Scan(&pending) != nil {
		return false, errs.ErrUnavailable
	}
	return pending, nil
}

// completeServerWorkflowTx replaces only the server profile's legacy callback/terminal path after
// capture and usage persistence. An accepted journal, never model success, enables downstream dispatch.
// completeServerWorkflowTx заменяет legacy callback/terminal только серверного профиля после capture
// и usage. Зависимости запускает принятый журнал, а не успешное завершение модели.
func (repository *Repository) completeServerWorkflowTx(ctx context.Context, tx pgx.Tx, current scope, lease map[string]any, payload command.CompleteExecutionInput, artifactRefs []string) (commandOutcome, bool, error) {
	root, err := readServerWorkflowRootTx(ctx, tx, current, stringMap(lease, "rootRunID"))
	if err != nil || root == nil {
		return commandOutcome{}, false, err
	}
	if !workflowservice.NativeReviewEvidence(root.Version.ResultEvidenceProfile) {
		outcome, err := repository.completeServerWorkflowRootTx(ctx, tx, current, root, lease, payload, artifactRefs)
		return outcome, true, err
	}
	var outcome commandOutcome
	err = withWorkflowEvidenceGenericPlan(ctx, tx, func() error {
		var cause error
		outcome, cause = repository.completeServerWorkflowRootTx(ctx, tx, current, root, lease, payload, artifactRefs)
		return cause
	})
	return outcome, true, err
}

// completeServerWorkflowRootTx retains the complete owner transition under the
// caller's transaction. Its native proof readers and SQL journal guard share
// generic planning only in the explicit evidence profile; all predicates, locks,
// events, budgets and authorization results remain freshly evaluated.
// completeServerWorkflowRootTx сохраняет полный owner transition в транзакции
// вызывающего. Native readers и SQL journal guard используют generic planning
// лишь в явном evidence profile; predicates, locks, события, бюджеты и результаты
// авторизации каждый раз проверяются заново.
func (repository *Repository) completeServerWorkflowRootTx(ctx context.Context, tx pgx.Tx, current scope, root *serverWorkflowRoot, lease map[string]any, payload command.CompleteExecutionInput, artifactRefs []string) (commandOutcome, error) {
	managerHandled, err := repository.completeWorkflowExceptionManagerTx(ctx, tx, current, root, lease, payload)
	if err != nil {
		return commandOutcome{}, err
	}
	if !managerHandled && contains([]string{"RUNNING", "WAITING_HUMAN"}, root.State) {
		var key, originID string
		var attempt int32
		if tx.QueryRow(ctx, queryWorkflowDispatchCompletion, pgx.StrictNamedArgs{"organization_id": current.organizationID, "root_run_id": root.ID, "node_id": stringMap(lease, "nodeID"), "runtime_revision_id": stringMap(lease, "runtimeRevisionID"), "lease_id": stringMap(lease, "leaseID")}).Scan(&key, &attempt, &originID) != nil {
			return commandOutcome{}, errs.ErrConflict
		}
		pending, err := pendingServerWorkflowTx(ctx, tx, current, root.ID, originID, attempt)
		if err != nil {
			return commandOutcome{}, err
		}
		if payload.Success && !pending && workflowservice.NativeReviewEvidence(root.Version.ResultEvidenceProfile) {
			pending, err = repository.joinWorkflowEvidenceTx(ctx, tx, current, lease)
			if err != nil {
				return commandOutcome{}, err
			}
		}
		captureBlocked := false
		if !pending {
			if payload.Success {
				for _, step := range root.Version.Steps {
					if step.Key != key {
						continue
					}
					pending, err = repository.joinWorkflowGitTx(ctx, tx, current, lease, step, root.Version.ResultEvidenceProfile, payload.ResultSummary)
					if err != nil {
						return commandOutcome{}, err
					}
					if pending {
						break
					}
					continued := false
					blocked, err := workflowConfigurationAttemptTx(ctx, tx, func(child pgx.Tx) error {
						var cause error
						continued, cause = repository.continueWorkflowCaptureTx(ctx, child, current, root, lease, step, payload.ResultSummary)
						return cause
					})
					if err != nil {
						return commandOutcome{}, err
					}
					captureBlocked, pending = blocked, continued && !blocked
				}
			}
		}
		// Pending effects defer acceptance of a success. A terminal failure must still be
		// recorded so the owner can recover once those effects are reconciled.
		// Незавершённые эффекты откладывают приёмку успеха. Конечный отказ сохраняется
		// сразу, чтобы владелец мог восстановить этап после сверки эффектов.
		if !pending || !payload.Success {
			evaluation := rejectedWorkflowEvaluation("CAPTURE_CONTINUATION_UNAVAILABLE")
			reason := evaluation.Reason
			if !captureBlocked {
				var cause error
				evaluation, cause = repository.evaluateWorkflowStepResultDetailedForProfileTx(ctx, tx, current, lease, payload, root.Version.ReworkPolicy == workflowservice.OwnerApprovedUpstreamV1, root.Version.ResultEvidenceProfile)
				reason = evaluation.Reason
				if cause != nil {
					return commandOutcome{}, cause
				}
			}
			if _, err := appendWorkflowAttemptEvidenceTx(ctx, tx, current, lease, reason == "", reason, evaluation.Results, evaluation.ReviewEvidence, evaluation.Rework); err != nil {
				return commandOutcome{}, err
			}
			if reason != "" {
				exception := serverWorkflowException{StepKey: key, Attempt: attempt, Reason: reason, OriginNodeID: originID, FinalNodeID: stringMap(lease, "nodeID")}
				if len(evaluation.Rework) > 0 {
					anchors, readErr := readServerWorkflowAnchorsTx(ctx, tx, current, root)
					if readErr != nil {
						return commandOutcome{}, readErr
					}
					plan, planErr := buildWorkflowUpstreamPlan(root, anchors, key, attempt, evaluation.Rework, false)
					if planErr != nil {
						return commandOutcome{}, planErr
					}
					exception.Kind, exception.ReworkPlan = workflowUpstreamReworkKind, plan
				}
				if err := repository.ensureWorkflowExceptionTx(ctx, tx, current, root, exception); err != nil {
					return commandOutcome{}, err
				}
			} else {
				for _, step := range root.Version.Steps {
					if step.Key == key && step.HumanGateAfter {
						if err := repository.openServerWorkflowResultGateTx(ctx, tx, current, root, lease, step); err != nil {
							return commandOutcome{}, err
						}
					}
				}
				if err := repository.dispatchServerWorkflowTx(ctx, tx, current, root.ID); err != nil {
					return commandOutcome{}, err
				}
				if err := repository.finishAcceptedServerWorkflowTx(ctx, tx, current, root.ID); err != nil {
					return commandOutcome{}, err
				}
			}
		}
	}
	event, err := repository.emitRunEvent(ctx, tx, current, root.ProjectID, root.ID, stringMap(lease, "nodeRef"), "TURN_COMPLETED", stringMap(lease, "nodeRef"), "", "", "", nonEmptyResult(payload), "", "")
	if err != nil {
		return commandOutcome{}, err
	}
	run, graph, err := repository.readRunGraphTx(ctx, tx, current, stringMap(lease, "runRef"))
	if err != nil {
		return commandOutcome{}, err
	}
	return commandOutcome{result: command.Result{Run: &run, Graph: &graph, Event: &event, CreatedRefs: artifactRefs}, projectID: root.ProjectID, projectRef: root.ProjectRef, resourceKind: "RUN_NODE", resourceRef: stringMap(lease, "nodeRef"), summary: "i18n:RUNTIME_EXECUTION_COMPLETED", runtimeGraphChanged: true}, nil
}

// openServerWorkflowResultGateTx opens the published gate only after its accepted receipt exists.
// openServerWorkflowResultGateTx открывает опубликованный gate только после принятой квитанции.
func (repository *Repository) openServerWorkflowResultGateTx(ctx context.Context, tx pgx.Tx, current scope, root *serverWorkflowRoot, lease map[string]any, step entity.WorkflowStep) error {
	gateNodeRef, err := newRef("nod")
	if err != nil {
		return err
	}
	var gateNodeID string
	if tx.QueryRow(ctx, queryRuntimeCompleteexecutionInsertRunNodesRefRootRunIdParentNodeId, gateNodeRef, current.organizationID, root.ID, lease["runID"], lease["nodeID"]).Scan(&gateNodeID) != nil {
		return errs.ErrUnavailable
	}
	edgeRef, err := newRef("edg")
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, queryRuntimeCompleteexecutionInsertRunEdgesRefRootRunIdTargetNodeId, edgeRef, current.organizationID, root.ID, lease["nodeID"], gateNodeID); err != nil {
		return errs.ErrUnavailable
	}
	gateRef, err := newRef("gat")
	if err != nil {
		return err
	}
	var gateID string
	if tx.QueryRow(ctx, queryRuntimeCompleteexecutionInsertOwnerGatesRefProjectIdNodeId, pgx.StrictNamedArgs{"gate_ref": gateRef, "organization_id": current.organizationID, "project_id": root.ProjectID, "root_run_id": root.ID, "node_id": gateNodeID, "context_summary": "i18n:WORKFLOW_RESULT_ACCEPTED", "allowed_decisions": step.GateDecisions, "approval_timeout_seconds": step.ApprovalTimeoutSeconds}).Scan(&gateID) != nil {
		return errs.ErrUnavailable
	}
	if err := repository.enqueueGateInteractionDeliveries(ctx, tx, current, root.ProjectID, root.ID, gateID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, queryRuntimeCompleteexecutionUpdateRunsStateVersionUpdatedAt, root.ID); err != nil {
		return errs.ErrUnavailable
	}
	_, err = repository.emitRunEvent(ctx, tx, current, root.ProjectID, root.ID, gateRef, "OWNER_GATE_OPENED", gateNodeRef, edgeRef, gateRef, "", "i18n:OWNER_DECISION_REQUIRED", "WAITING_HUMAN", "WAITING")
	return err
}

// finishAcceptedServerWorkflowTx requires every latest accepted journal, all published gates and
// no remaining physical/external work before atomically completing the root, schedule and intent.
// finishAcceptedServerWorkflowTx требует последние принятые записи, все опубликованные gates и
// отсутствие незавершённой работы до атомарного завершения root, расписания и intent.
func (repository *Repository) finishAcceptedServerWorkflowTx(ctx context.Context, tx pgx.Tx, current scope, rootID string) error {
	root, err := readServerWorkflowRootTx(ctx, tx, current, rootID)
	if err != nil || root == nil {
		return err
	}
	if !contains([]string{"RUNNING", "WAITING_HUMAN"}, root.State) || string(root.Exception) != "null" {
		return nil
	}
	anchors, err := readServerWorkflowAnchorsTx(ctx, tx, current, root)
	if err != nil {
		return err
	}
	effective := effectiveServerWorkflowResults(root, anchors)
	for _, step := range root.Version.Steps {
		if _, accepted := effective[step.Key]; !accepted {
			return nil
		}
	}
	pending, err := pendingServerWorkflowTx(ctx, tx, current, root.ID, "", 0)
	if err != nil {
		return err
	}
	if pending {
		return nil
	}
	var open int64
	if tx.QueryRow(ctx, queryCommandsResolvegateCountOpenGates, pgx.StrictNamedArgs{"organization_id": current.organizationID, "root_run_id": root.ID}).Scan(&open) != nil {
		return errs.ErrUnavailable
	}
	if open > 0 {
		return nil
	}
	if _, err := tx.Exec(ctx, queryWorkflowDispatchFinishTurn, pgx.StrictNamedArgs{"organization_id": current.organizationID, "root_run_id": root.ID, "state": "COMPLETED"}); err != nil {
		return errs.ErrUnavailable
	}
	if _, err := tx.Exec(ctx, queryCommandsResolvegateCompleteRootRun, root.ID); err != nil {
		return errs.ErrUnavailable
	}
	var nodeRef string
	if tx.QueryRow(ctx, queryCommandsResolvegateUpdateRootNodeState, root.ID, "SUCCEEDED").Scan(&nodeRef) != nil {
		return errs.ErrUnavailable
	}
	if err := repository.closeScheduleOccurrencesForRun(ctx, tx, current, root.ID, "SUCCEEDED"); err != nil {
		return err
	}
	if _, err := repository.emitRunEvent(ctx, tx, current, root.ProjectID, root.ID, root.Ref, "RUN_STATE_CHANGED", nodeRef, "", "", "", "i18n:ROOT_PROCESS_COMPLETED", "SUCCEEDED", "SUCCEEDED"); err != nil {
		return err
	}
	return repository.enqueueTerminalInteractionDeliveries(ctx, tx, current, root.ProjectID, root.ID)
}
