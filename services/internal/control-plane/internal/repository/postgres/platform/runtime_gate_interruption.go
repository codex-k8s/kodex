package platform

import (
	"context"
	_ "embed"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/jackc/pgx/v5"
)

// queryRuntimeGateInterrupted requires an outstanding write gate belonging to the current fenced execution.
// queryRuntimeGateInterrupted требует незавершённое согласование записи текущего проверенного исполнения.
//
//go:embed sql/runtime_gate__interrupted.sql
var queryRuntimeGateInterrupted string

// runtimeInterruptedSummary is the canonical callback for a stopped model wait. Only a separate STOP receipt proves user cancellation.
// runtimeInterruptedSummary обозначает штатный отчёт о прерывании модели. Только отдельная квитанция STOP подтверждает отмену пользователем.
const runtimeInterruptedSummary = "i18n:RUNTIME_INTERRUPTED"

// interruptedGateCompletion accepts physical termination reports only, without authorizing artifacts or a successful turn.
// Direct sessions keep their pending decision even before the first checkpoint. For provider failures without a checkpoint,
// server workflows retain their specialized recovery path.
// interruptedGateCompletion распознаёт остановку исполнителя без публикации файлов и успешного завершения хода.
// Одиночная сессия сохраняет ожидание решения и до первого снимка. При сбое провайдера без снимка серверный процесс
// сохраняет собственный механизм восстановления.
func interruptedGateCompletion(payload command.CompleteExecutionInput, direct bool) bool {
	if payload.Success || len(payload.Artifacts) != 0 || payload.PublicationRefusal != "" {
		return false
	}
	switch payload.SafeErrorCode {
	case "RUNTIME_TIMEOUT":
		return payload.ResultSummary == runtimeTimeoutSummary
	case "RUNTIME_UNAVAILABLE":
		return contains([]string{runtimeTimeoutSummary, "i18n:RUNTIME_WORKLOAD_EXITED", "i18n:RUNTIME_ENVIRONMENT_EVICTED", "i18n:RUNTIME_TEMP_STORAGE_EXHAUSTED", "i18n:RUNTIME_MEMORY_EXHAUSTED", runtimeInterruptedSummary, "i18n:RUNTIME_UNAVAILABLE"}, payload.ResultSummary)
	case "PROVIDER_UNAVAILABLE":
		return (direct || payload.NativeSession != nil) && payload.ResultSummary == "i18n:RUNTIME_PROVIDER_UNAVAILABLE"
	}
	return false
}

// pauseInterruptedGate ends only the current physical lease under the locked root, records any genuine stopped checkpoint,
// and leaves the gate and effect ledger unchanged. Missing checkpoints remain fenced until the writer is accounted for.
// pauseInterruptedGate под блокировкой корня завершает только текущую физическую аренду и сохраняет полученный снимок остановленного исполнителя.
// Согласование и журнал действий не меняются. Без снимка продолжение заблокировано до выяснения состояния исполнителя.
func (repository *Repository) pauseInterruptedGate(ctx context.Context, tx pgx.Tx, current scope, input command.Command, lease map[string]any, payload command.CompleteExecutionInput, rootState string) (commandOutcome, bool, error) {
	var eligible bool
	if err := tx.QueryRow(ctx, queryRuntimeGateInterrupted, pgx.StrictNamedArgs{
		"organization_id": current.organizationID, "root_run_id": lease["rootRunID"], "lease_id": lease["leaseID"], "node_id": lease["nodeID"],
	}).Scan(&eligible); err != nil {
		return commandOutcome{}, true, serializableTransactionError(err, errs.ErrUnavailable)
	}
	if !eligible {
		return commandOutcome{}, false, nil
	}
	if err := recordExpiredRuntimeCompletion(ctx, tx, current, lease, payload); err != nil {
		return commandOutcome{}, true, err
	}
	expired, err := repository.expireRuntimeClaimLeases(ctx, tx, current, input, payload.LeaseRef)
	if err != nil {
		return commandOutcome{}, true, err
	}
	if !expired {
		return commandOutcome{}, true, errs.ErrConflict
	}
	nodeRef, projectID := stringMap(lease, "nodeRef"), stringMap(lease, "projectID")
	event, err := repository.emitRunEvent(ctx, tx, current, projectID, stringMap(lease, "rootRunID"), nodeRef, "NODE_STATE_CHANGED", nodeRef, "", "", "", runtimeLeaseExpiredSummary, rootState, "QUEUED")
	if err != nil {
		return commandOutcome{}, true, err
	}
	run, graph, err := repository.readRunGraphTx(ctx, tx, current, stringMap(lease, "runRef"))
	if err != nil {
		return commandOutcome{}, true, err
	}
	return commandOutcome{result: command.Result{Run: &run, Graph: &graph, Event: &event}, projectID: projectID, projectRef: stringMap(lease, "projectRef"), resourceKind: "RUN_NODE", resourceRef: nodeRef, summary: runtimeLeaseExpiredSummary, runtimeGraphChanged: true}, true, nil
}
