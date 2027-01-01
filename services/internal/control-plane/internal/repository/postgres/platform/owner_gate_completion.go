package platform

import (
	"context"
	_ "embed"
	"encoding/json"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	workflowservice "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/workflow"
	"github.com/jackc/pgx/v5"
)

// queryOwnerGateCompletion reads the pinned plan and exact gate producer without locking or mutating execution.
// queryOwnerGateCompletion читает закреплённый план и точного производителя Gate без блокировки либо изменения исполнения.
//
//go:embed sql/owner_gate__completion.sql
var queryOwnerGateCompletion string

// workflowGateSource ties the projected decision to its producer and parallel decisions.
// workflowGateSource связывает решение с создавшим его узлом и параллельными решениями.
type workflowGateSource struct {
	nodeID             string
	otherOpen, blocked bool
}

// readOwnerGateWorkflow reads the pinned version and active episode for one visible decision.
// readOwnerGateWorkflow читает закреплённую версию и действующий эпизод видимого решения.
func readOwnerGateWorkflow(ctx context.Context, runner queryRunner, current scope, gateRef string) (*serverWorkflowRoot, workflowGateSource, error) {
	var root serverWorkflowRoot
	var source workflowGateSource
	var spec, exception []byte
	if err := runner.QueryRow(ctx, queryOwnerGateCompletion, pgx.StrictNamedArgs{"organization_id": current.organizationID, "gate_ref": gateRef}).Scan(
		&root.ID, &root.State, &spec, &exception, &source.nodeID, &source.otherOpen, &source.blocked,
	); err != nil || json.Unmarshal(spec, &root.Version) != nil {
		return nil, workflowGateSource{}, errs.ErrUnavailable
	}
	root.Exception = exception
	return &root, source, nil
}

// openOwnerGateCompletesRun predicts APPROVE using the same accepted-attempt and pending-work predicates
// as SERVER completion, hypothetically approving only this exact producer's gate. Recovery and external
// effects remain nonterminal; legacy ordinary transitions retain their existing physical-node predicate.
// This read grants no execution authority and never changes receipts, attempts or immutable history.
// openOwnerGateCompletesRun прогнозирует APPROVE по тем же accepted-attempt и pending-work условиям,
// что SERVER completion, гипотетически одобряя только Gate точного производителя. Recovery и внешние
// действия остаются nonterminal; legacy ordinary сохраняет прежнее условие физических узлов.
// Чтение не выдаёт полномочий и не меняет receipts, attempts либо неизменную историю.
func openOwnerGateCompletesRun(ctx context.Context, runner queryRunner, current scope, gateRef string, integration, delivery, legacyCompletes bool) (bool, error) {
	if integration || delivery || !legacyCompletes {
		return false, nil
	}
	root, source, err := readOwnerGateWorkflow(ctx, runner, current, gateRef)
	if err != nil {
		return false, err
	}
	version := root.Version
	if version.ExecutionMode == "" || version.ExecutionMode == "MANAGER_DRIVEN" {
		return legacyCompletes, nil
	}
	if version.ExecutionMode != workflowservice.ServerDAGV1 || !validWorkflowVersion(version) {
		return false, errs.ErrUnavailable
	}
	if !contains([]string{"RUNNING", "WAITING_HUMAN"}, root.State) || string(root.Exception) != "null" || source.otherOpen || source.blocked || source.nodeID == "" {
		return false, nil
	}
	anchors, err := readServerWorkflowAnchorsTx(ctx, runner, current, root)
	if err != nil {
		return false, err
	}
	matched := 0
	for _, step := range version.Steps {
		anchor := anchors[step.Key]
		if len(anchor.Receipts) > 0 {
			receipt := anchor.Receipts[len(anchor.Receipts)-1]
			if receipt.Provenance != nil && receipt.Provenance.NodeID == source.nodeID {
				// Меняется только локальная копия точного Gate. Другой blocker уже исключён owner query.
				anchor.GateApproved, anchor.GateBlocked = true, false
				matched++
			}
		}
		anchors[step.Key] = anchor
	}
	effective := effectiveServerWorkflowResults(root, anchors)
	if len(effective) != len(version.Steps) {
		return false, nil
	}
	if matched != 1 {
		return false, nil
	}
	pending, err := pendingServerWorkflowTx(ctx, runner, current, root.ID, "", 0)
	return !pending && err == nil, err
}
