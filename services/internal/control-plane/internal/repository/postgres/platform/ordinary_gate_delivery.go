package platform

import (
	"context"
	_ "embed"
	"errors"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/jackc/pgx/v5"
)

// queryOrdinaryGateLockSource serializes the two completion orders on the direct project run.
// queryOrdinaryGateLockSource согласует два порядка завершения под блокировкой прямого запуска проекта.
//
//go:embed sql/ordinary_gate__lock_source.sql
var queryOrdinaryGateLockSource string

// queryOrdinaryGateOutcomes selects only decisions from the completed writer, ordered by immutable invocation reference.
// queryOrdinaryGateOutcomes выбирает решения завершённого исполнителя в порядке неизменных ссылок вызовов.
//
//go:embed sql/ordinary_gate__outcomes.sql
var queryOrdinaryGateOutcomes string

// ordinaryGateDelivery retains an anchor for the existing continuation reader and a single
// digest of all unconsumed results. The sink keeps only the requested page in memory.
// ordinaryGateDelivery сохраняет опору для штатного чтения продолжения и общий хеш
// неполученных результатов. При чтении в памяти остаётся только запрошенная страница.
type ordinaryGateDelivery struct {
	id    string
	first integrationContinuationSnapshot
	count int
}

// lockOrdinaryGateSource accepts a server-resolved node or invocation. Absence preserves
// the independent workflow, assistant, publication and Kubernetes child paths.
// lockOrdinaryGateSource принимает узел или вызов, определённый сервером. Отсутствие
// сохраняет отдельные пути процесса, помощника, публикации и дочерних операций Kubernetes.
func lockOrdinaryGateSource(ctx context.Context, tx pgx.Tx, current scope, nodeID, invocationID, invocationRef string) (string, string, error) {
	var source, anchor string
	err := tx.QueryRow(ctx, queryOrdinaryGateLockSource, pgx.StrictNamedArgs{
		"organization_id": current.organizationID, "node_id": nodeID, "invocation_id": invocationID, "invocation_ref": invocationRef,
	}).Scan(&source, &anchor)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", nil
	}
	if err != nil {
		return "", "", serializableTransactionError(err, errs.ErrUnavailable)
	}
	return source, anchor, nil
}

// joinOrdinaryGateOrigin runs after successful lease and node completion under the root lock.
// The integration path rechecks eligibility and creates at most one continuation edge.
// joinOrdinaryGateOrigin вызывается после успешного завершения аренды и узла под блокировкой запуска.
// Путь интеграции повторно проверяет доступность и создаёт не более одного ребра продолжения.
func (repository *Repository) joinOrdinaryGateOrigin(ctx context.Context, tx pgx.Tx, current scope, lease map[string]any) (bool, error) {
	if stringMap(lease, "runID") != stringMap(lease, "rootRunID") || stringMap(lease, "projectID") == "" {
		return false, nil
	}
	_, invocationID, err := lockOrdinaryGateSource(ctx, tx, current, stringMap(lease, "nodeID"), "", "")
	if err != nil || invocationID == "" {
		return false, err
	}
	_, err = repository.scheduleIntegrationContinuation(ctx, tx, current, invocationID, stringMap(lease, "projectID"))
	if err != nil {
		return false, err
	}
	return gateDeliveryFailed(ctx, tx, current, stringMap(lease, "rootRunID"))
}

// gateDeliveryFailed prevents a later stage of the same transaction from reopening
// a graph closed because its complete result cannot be delivered.
// gateDeliveryFailed исключает повторное открытие графа в той же транзакции,
// если полный набор результатов превысил допустимый размер доставки.
func gateDeliveryFailed(ctx context.Context, tx pgx.Tx, current scope, rootID string) (bool, error) {
	var state string
	if err := tx.QueryRow(ctx, queryRuntimeIntegrationReadRootState, pgx.StrictNamedArgs{"organization_id": current.organizationID, "root_run_id": rootID}).Scan(&state); err != nil {
		return false, serializableTransactionError(err, errs.ErrUnavailable)
	}
	return state == "FAILED", nil
}

// errOrdinaryGatePending distinguishes an empty or still pending batch from invalid owner evidence.
// errOrdinaryGatePending отличает пустой либо незакрытый набор от повреждённого подтверждения владельца.
var errOrdinaryGatePending = errors.New("ordinary gate delivery is not ready")

// ordinaryGateBatch reuses canonical streaming and paging for all settled gate outcomes.
// Missing, pending and consumed rows cannot individually trigger another continuation.
// ordinaryGateBatch применяет штатный формат потока и страниц для всех завершённых решений.
// Отсутствующие, ожидающие и полученные результаты сами не создают продолжения.
func ordinaryGateBatch(ctx context.Context, tx pgx.Tx, current scope, nodeID string, sink *workflowEvidencePageSink) (ordinaryGateDelivery, error) {
	var batch ordinaryGateDelivery
	rows, err := tx.Query(ctx, queryOrdinaryGateOutcomes, pgx.StrictNamedArgs{"organization_id": current.organizationID, "node_id": nodeID})
	if err != nil {
		return batch, serializableTransactionError(err, errs.ErrUnavailable)
	}
	defer rows.Close()
	pending := false
	issued := 0
	count, err := writeWorkflowEvidenceSnapshot(sink, "", func(yield func(workflowEvidenceOutcome) error) error {
		for rows.Next() {
			var item integrationContinuationSnapshot
			var id, operation, inputDigest, gateState string
			var consumed bool
			d := &item.OwnerDecision
			if err := rows.Scan(&id, &item.InvocationRef, &operation, &item.State, &item.ResultSummary, &item.SafeErrorCode, &item.ReceiptRef, &inputDigest, &d.GateRef, &d.GateVersion, &d.Decision, &d.Comment, &gateState, &consumed); err != nil {
				return errs.ErrUnavailable
			}
			if gateState == "OPEN" || contains([]string{"WAITING_APPROVAL", "READY", "RUNNING", "UNKNOWN_OUTCOME"}, item.State) {
				pending = true
				continue
			}
			if (item.State == "SUCCEEDED") != (item.ReceiptRef != "") || !((gateState == "APPROVED" && d.Decision == "APPROVE") || (gateState == "REJECTED" && d.Decision == "REJECT") || (gateState == "CANCELLED" && d.Decision == "CANCEL")) {
				return errs.ErrConflict
			}
			if _, err := integrationContinuationTask(item); err != nil {
				return err
			}
			if consumed {
				continue
			}
			if batch.id == "" {
				batch.id, batch.first = id, item
			}
			if issued >= runtimecontract.MaximumNativeToolCalls {
				return errWorkflowEvidenceDeliveryLimit
			}
			issued++
			if err := yield(workflowEvidenceOutcome{
				InvocationRef: item.InvocationRef, Operation: operation, State: item.State, ResultSummary: item.ResultSummary, SafeErrorCode: item.SafeErrorCode, ReceiptRef: item.ReceiptRef, InputDigest: inputDigest,
				OwnerDecision: map[string]any{"gateRef": d.GateRef, "version": d.GateVersion, "decision": d.Decision, "comment": d.Comment},
			}); err != nil {
				return err
			}
		}
		if rows.Err() != nil {
			return errs.ErrUnavailable
		}
		if pending || batch.id == "" {
			return errOrdinaryGatePending
		}
		return nil
	})
	if errors.Is(err, errOrdinaryGatePending) {
		return ordinaryGateDelivery{}, nil
	}
	batch.count = count
	return batch, err
}

// task keeps the existing single-outcome format and binds larger sets to one paged manifest.
// task сохраняет прежний формат одного результата и связывает несколько результатов с одним манифестом.
func (batch ordinaryGateDelivery) task(sink *workflowEvidencePageSink) (string, error) {
	if batch.count == 1 {
		return integrationContinuationTask(batch.first)
	}
	return ordinaryGateManifest(batch.first, sink.digest(), sink.size, batch.count)
}
