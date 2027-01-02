package platform

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/jackc/pgx/v5"
)

// coordinatorRetryLimit bounds both explicit and automatic retries of one workflow.
// coordinatorRetryLimit совместно ограничивает явные и автоматические повторы одного процесса.
const coordinatorRetryLimit = 2

// queryCoordinatorDecision pins the last failed continuation to its immutable lease, turn and provider.
// queryCoordinatorDecision связывает последнее неудачное продолжение с его арендой, ходом и провайдером.
//
//go:embed sql/coordinator_retry__decision.sql
var queryCoordinatorDecision string

// queryCoordinatorRecord preserves the original classification and optional backoff for this lease.
// queryCoordinatorRecord сохраняет классификацию и возможную задержку для исходной аренды.
//
//go:embed sql/coordinator_retry__record.sql
var queryCoordinatorRecord string

// queryCoordinatorLock serializes competing decisions on the initiator's exact root and node.
// queryCoordinatorLock упорядочивает решения по точным корню и узлу инициатора.
//
//go:embed sql/coordinator_retry__lock.sql
var queryCoordinatorLock string

// queryCoordinatorReopen resumes the failed root and its process node together.
// queryCoordinatorReopen возобновляет неудачный запуск и его корневой узел вместе.
//
//go:embed sql/coordinator_retry__reopen.sql
var queryCoordinatorReopen string

// queryCoordinatorRelease relinquishes a proven unused writer only without managed workspace storage.
// queryCoordinatorRelease освобождает доказанно неиспользованное право записи только без управляемой рабочей области.
//
//go:embed sql/coordinator_retry__release.sql
var queryCoordinatorRelease string

// coordinatorDecision carries owner-resolved pins, never exposing the previous turn's task on the read path.
// coordinatorDecision содержит привязки владельца, исключая задачу предыдущего хода из ответа на чтение.
type coordinatorDecision struct {
	value.RunNodeRetry
	rootID, projectID, projectRef, sessionID, actorID, nodeID, agentID, agentRef string
	displayName, role, task, summary                                             string
	attempt, retries                                                             int
	turnNumber                                                                   int64
	eligible, unused                                                             bool
}

// authorizeCoordinatorRetry also checks current launch authority before any idempotent replay.
// authorizeCoordinatorRetry проверяет также актуальное право запуска до возврата сохранённой квитанции.
func (r *Repository) authorizeCoordinatorRetry(ctx context.Context, tx pgx.Tx, s scope, run, node string) error {
	if !strings.HasPrefix(run, "run_") || !strings.HasPrefix(node, "nod_") || len(run) > 128 || len(node) > 128 {
		return errs.ErrInvalid
	}
	_, target, err := r.resolveCommandTarget(ctx, tx, s, "run.view", "RUN", run, "")
	if err != nil {
		return err
	}
	if s.authorityProjectID != "" && s.authorityProjectID != target.projectID {
		return errs.ErrNotFound
	}
	for _, permission := range []string{"run.view", "run.retry"} {
		if err = r.requireAccess(ctx, tx, s, permission, target); err != nil {
			return errs.ErrNotFound
		}
	}
	return r.authorizeRetryTarget(ctx, tx, s, command.Command{Kind: command.RetryRun, Payload: command.RunCommandInput{RunRef: run}})
}

// coordinatorRetryDecision rejects any other outstanding work and shares the same eligibility query for reads and actions.
// coordinatorRetryDecision исключает другую незавершённую работу и одинаково проверяет условия чтения и команды.
func coordinatorRetryDecision(ctx context.Context, tx pgx.Tx, s scope, run, node, leaseID string) (coordinatorDecision, error) {
	d := coordinatorDecision{RunNodeRetry: value.RunNodeRetry{RunRef: run, NodeRef: node}}
	err := tx.QueryRow(ctx, queryCoordinatorDecision, pgx.StrictNamedArgs{"organization_id": s.organizationID, "run_ref": run, "node_ref": node, "actor_id": s.actorID, "capture": leaseID != "", "lease_id": leaseID}).Scan(
		&d.rootID, &d.projectID, &d.projectRef, &d.sessionID, &d.actorID, &d.nodeID, &d.agentID, &d.agentRef, &d.attempt, &d.displayName, &d.role, &d.task, &d.turnNumber, &d.summary, &d.NodeVersion, &d.FailurePhase, &d.EffectState, &d.RetryDisposition, &d.retries, &d.eligible, &d.unused)
	if errors.Is(err, pgx.ErrNoRows) {
		return d, errs.ErrNotFound
	}
	if err != nil {
		return d, errs.ErrUnavailable
	}
	if d.eligible && d.retries < coordinatorRetryLimit {
		var active, planned int
		if tx.QueryRow(ctx, queryRuntimeCompleteexecutionSelectRunNodesRootRunIdType, d.rootID).Scan(&active, &planned) != nil {
			return d, errs.ErrUnavailable
		}
		_, expired, err := readRuntimeExecutionDeadline(ctx, tx, s.organizationID, d.rootID)
		if err != nil {
			return d, err
		}
		d.eligible = active == 0 && planned == 0 && !expired
	} else {
		d.eligible = false
	}
	if d.eligible && leaseID == "" && d.RetryDisposition == "REVIEW_REQUIRED" {
		admission, err := readSessionAdmission(ctx, tx, s.organizationID, d.sessionID, "")
		if err != nil {
			return d, err
		}
		d.Allowed = admission.check() == nil
	}
	return d, nil
}

// GetRunNodeRetry reads current access, session blockers and node version in one snapshot.
// GetRunNodeRetry читает действующие права, блокировки сессии и версию узла в одном снимке.
func (r *Repository) GetRunNodeRetry(ctx context.Context, p value.Principal, run, node string) (value.RunNodeRetry, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	s, tx, err := r.beginScopedSnapshotRead(ctx, p)
	if err != nil {
		return value.RunNodeRetry{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err = r.authorizeCoordinatorRetry(ctx, tx, s, run, node); err != nil {
		return value.RunNodeRetry{}, err
	}
	d, err := coordinatorRetryDecision(ctx, tx, s, run, node, "")
	if err != nil {
		return value.RunNodeRetry{}, err
	}
	if tx.Commit(ctx) != nil {
		return value.RunNodeRetry{}, errs.ErrUnavailable
	}
	return d.RunNodeRetry, nil
}

// retryRunNode checks the failed node's version after locking the root. Replaying a receipt never reaches this method.
// retryRunNode сверяет версию неудачного узла после блокировки корня. Чтение квитанции не вызывает этот метод.
func (r *Repository) retryRunNode(ctx context.Context, tx pgx.Tx, s scope, input command.Command) (commandOutcome, error) {
	p, ok := input.Payload.(command.RunNodeRetryInput)
	if !ok || !p.EffectsReviewed || input.Mutation.ExpectedVersion == nil {
		return commandOutcome{}, errs.ErrInvalid
	}
	var locked string
	err := tx.QueryRow(ctx, queryCoordinatorLock, pgx.StrictNamedArgs{"organization_id": s.organizationID, "actor_id": s.actorID, "run_ref": p.RunRef, "node_ref": p.NodeRef}).Scan(&locked)
	if errors.Is(err, pgx.ErrNoRows) {
		return commandOutcome{}, errs.ErrNotFound
	}
	if err != nil {
		return commandOutcome{}, serializableTransactionError(err, errs.ErrConflict)
	}
	d, err := coordinatorRetryDecision(ctx, tx, s, p.RunRef, p.NodeRef, "")
	if err != nil {
		return commandOutcome{}, err
	}
	if d.NodeVersion != *input.Mutation.ExpectedVersion {
		return commandOutcome{}, errs.ErrVersionMismatch
	}
	if d.rootID != locked || !d.Allowed {
		return commandOutcome{}, errs.ErrConflict
	}
	event, err := r.queueCoordinatorRetry(ctx, tx, s, d, true)
	if err != nil {
		return commandOutcome{}, err
	}
	run, graph, err := r.readRunGraphTx(ctx, tx, s, d.RunRef)
	if err != nil {
		return commandOutcome{}, err
	}
	return commandOutcome{result: command.Result{Run: &run, Graph: &graph, Event: &event}, projectID: d.projectID, projectRef: d.projectRef, resourceKind: "RUN_NODE", resourceRef: d.NodeRef, summary: "i18n:CALLBACK_CONTINUATION_QUEUED"}, nil
}

// queueCoordinatorRetry creates a distinct turn and one retry edge, preserving all prior nodes and immutable revisions.
// queueCoordinatorRetry создаёт отдельный ход и одно ребро повтора, сохраняя прежние узлы и неизменяемые ревизии.
func (r *Repository) queueCoordinatorRetry(ctx context.Context, tx pgx.Tx, s scope, d coordinatorDecision, manual bool) (entity.RunEvent, error) {
	number, err := lockRuntimeContinuationSession(ctx, tx, s.organizationID, d.rootID, d.sessionID)
	if err != nil {
		return entity.RunEvent{}, err
	}
	if number != d.turnNumber+1 {
		return entity.RunEvent{}, errs.ErrConflict
	}
	if manual {
		if err = checkLockedContinuationSession(ctx, tx, s.organizationID, d.sessionID); err != nil {
			return entity.RunEvent{}, err
		}
		tag, err := tx.Exec(ctx, queryCoordinatorReopen, pgx.StrictNamedArgs{"organization_id": s.organizationID, "root_id": d.rootID})
		if err != nil {
			return entity.RunEvent{}, errs.ErrUnavailable
		}
		if tag.RowsAffected() != 1 {
			return entity.RunEvent{}, errs.ErrConflict
		}
	}
	turnID, err := insertRuntimeContinuationTurn(ctx, tx, s.organizationID, d.rootID, d.sessionID, d.agentRef, number, d.task)
	if err != nil {
		return entity.RunEvent{}, err
	}
	nodeRef, err := newRef("nod")
	if err != nil {
		return entity.RunEvent{}, errs.ErrUnavailable
	}
	edgeRef, err := newRef("edg")
	if err != nil {
		return entity.RunEvent{}, errs.ErrUnavailable
	}
	var id string
	if err = tx.QueryRow(ctx, queryRuntimeCallbackInsertContinuationNode, pgx.StrictNamedArgs{
		"node_ref": nodeRef, "organization_id": s.organizationID, "root_run_id": d.rootID, "parent_run_id": d.rootID,
		"parent_node_id": d.nodeID, "display_name": d.displayName, "role": d.role, "agent_id": d.agentID, "turn_id": turnID,
		"workflow_step_key": fmt.Sprintf("workflow.coordinator.continue.%d", d.attempt+1), "human_gate_after": false,
		"attempt": d.attempt + 1, "input_summary": d.summary}).Scan(&id); err != nil {
		return entity.RunEvent{}, errs.ErrUnavailable
	}
	if _, err = tx.Exec(ctx, queryLegacyReworkInsertRetry, pgx.StrictNamedArgs{"edge_ref": edgeRef, "organization_id": s.organizationID, "root_run_id": d.rootID, "prior_node_id": d.nodeID, "node_id": id}); err != nil {
		return entity.RunEvent{}, errs.ErrUnavailable
	}
	return r.emitRunEvent(ctx, tx, s, d.projectID, d.rootID, nodeRef, "TURN_QUEUED", nodeRef, edgeRef, "", "", "i18n:CALLBACK_CONTINUATION_QUEUED", "RUNNING", "QUEUED")
}

// validFailureEvidence accepts legacy envelopes conservatively and only recognizes pre-dispatch failures without a single model effect.
// validFailureEvidence консервативно принимает прежние сообщения и выделяет только сбои до отправки без единого действия модели.
func validFailureEvidence(p command.CompleteExecutionInput) bool {
	if p.FailurePhase == "" && p.EffectState == "" && p.RetryDisposition == "" {
		return true
	}
	if p.Success {
		return false
	}
	if p.FailurePhase == "UNKNOWN" && p.EffectState == "UNKNOWN" && p.RetryDisposition == "REVIEW_REQUIRED" {
		return true
	}
	return p.FailurePhase == "BEFORE_TURN_SUBMISSION" && p.EffectState == "NONE" && p.RetryDisposition == "AUTO_SAFE" &&
		p.Generation == 1 && p.SafeErrorCode == "RUNTIME_UNAVAILABLE" && p.ResultSummary == "i18n:RUNTIME_MATERIALIZATION_FAILED" &&
		len(p.Artifacts) == 0 && p.NativeSession == nil && p.Usage == (entity.TokenUsage{}) && p.PublicationRefusal == ""
}

// captureCoordinatorFailure records the failed attempt before closing the root. Automatic retry needs independent owner evidence
// of an unused lease, the initiator's current authority and a free budget. Other failures follow normal terminal handling.
// captureCoordinatorFailure фиксирует попытку до закрытия корня. Автоповтор требует независимой проверки неиспользованной
// аренды, действующих прав инициатора и запаса попыток. Остальные сбои завершаются штатно.
func (r *Repository) captureCoordinatorFailure(ctx context.Context, tx pgx.Tx, s scope, lease map[string]any, p command.CompleteExecutionInput) (*coordinatorDecision, error) {
	leaseID := stringMap(lease, "leaseID")
	d, err := coordinatorRetryDecision(ctx, tx, s, stringMap(lease, "runRef"), stringMap(lease, "nodeRef"), leaseID)
	if errors.Is(err, errs.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	d.FailurePhase, d.EffectState, d.RetryDisposition = "UNKNOWN", "UNKNOWN", "BLOCKED"
	delay := 0
	if p.RetryDisposition == "AUTO_SAFE" && d.unused {
		d.FailurePhase, d.EffectState = "BEFORE_TURN_SUBMISSION", "NONE"
		if d.eligible {
			actor, err := r.secretDraftOwnerScope(ctx, tx, s, d.actorID)
			if err == nil {
				err = r.authorizeCoordinatorRetry(ctx, tx, actor, d.RunRef, d.NodeRef)
			}
			if errors.Is(err, errs.ErrUnavailable) {
				return nil, err
			}
			if err == nil {
				d.RetryDisposition = "AUTO_SAFE"
				delay = 5 << d.retries
			}
		}
	} else if d.eligible && p.SafeErrorCode == "PROVIDER_UNAVAILABLE" {
		d.RetryDisposition = "REVIEW_REQUIRED"
	}
	if _, err = tx.Exec(ctx, queryCoordinatorRecord, pgx.StrictNamedArgs{"node_id": d.nodeID, "lease_id": leaseID, "phase": d.FailurePhase, "effect": d.EffectState, "disposition": d.RetryDisposition, "delay_seconds": delay}); err != nil {
		return nil, errs.ErrUnavailable
	}
	if d.EffectState == "NONE" {
		var released bool
		if tx.QueryRow(ctx, queryCoordinatorRelease, pgx.StrictNamedArgs{"organization_id": s.organizationID, "session_id": d.sessionID, "lease_id": leaseID}).Scan(&released) != nil || !released {
			return nil, errs.ErrUnavailable
		}
	}
	if delay == 0 {
		return nil, nil
	}
	return &d, nil
}

// queryCoordinatorProof resolves same-run retry lineage from the original failure and both turns.
// queryCoordinatorProof сверяет происхождение повтора внутри запуска по исходному сбою и обоим ходам.
//
//go:embed sql/coordinator_retry__proof.sql
var queryCoordinatorProof string

// attachCoordinatorProofs verifies at most two retry edges without treating either endpoint as a cross-root predecessor.
// attachCoordinatorProofs проверяет максимум два повтора, не добавляя связей с другими корневыми запусками.
func attachCoordinatorProofs(ctx context.Context, tx pgx.Tx, s scope, graph *entity.RunGraph, links map[string]childRetryGraphLink) (map[string]childRetryGraphLink, error) {
	nodes := make(map[string]entity.RunNode, len(graph.Nodes))
	for _, node := range graph.Nodes {
		nodes[node.Ref] = node
	}
	count := 0
	for _, edge := range graph.Edges {
		if edge.Type != "RETRY_OF" || nodes[edge.SourceNodeRef].RunRef != graph.RunRef || nodes[edge.TargetNodeRef].RunRef != graph.RunRef || nodes[edge.SourceNodeRef].Type != "AGENT_EXECUTION" {
			continue
		}
		count++
		var valid bool
		if count > coordinatorRetryLimit || tx.QueryRow(ctx, queryCoordinatorProof, pgx.StrictNamedArgs{"organization_id": s.organizationID, "root_ref": graph.RunRef, "edge_ref": edge.Ref, "source": edge.SourceNodeRef, "target": edge.TargetNodeRef}).Scan(&valid) != nil || !valid {
			return nil, errs.ErrUnavailable
		}
		if links == nil {
			links = map[string]childRetryGraphLink{}
		}
		if _, exists := links[edge.Ref]; exists {
			return nil, errs.ErrUnavailable
		}
		links[edge.Ref] = childRetryGraphLink{PriorRun: graph.RunRef, Run: graph.RunRef, PriorNode: edge.SourceNodeRef, Node: edge.TargetNodeRef}
	}
	return links, nil
}
