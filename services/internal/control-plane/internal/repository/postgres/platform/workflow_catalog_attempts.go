package platform

import (
	"context"
	_ "embed"
	"maps"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/jackc/pgx/v5"
)

// catalogRequestKey identifies the private per-lease commitment removed from user-visible projections.
// catalogRequestKey обозначает служебный отпечаток в пределах аренды, исключаемый из пользовательских проекций.
const catalogRequestKey = "catalogRequestMAC"

// queryCatalogBlocked inspects the last two admissions or successful reads for one execution and selector.
// queryCatalogBlocked проверяет два последних допуска или успешных чтения одного запроса в текущем исполнении.
//
//go:embed sql/runtime_activity__catalog_blocked.sql
var queryCatalogBlocked string

// checkCatalogAttempt runs under the root lock held by latestRuntimeActivity. Running calls reserve
// capacity before the read, including when a later terminal callback is lost.
// checkCatalogAttempt работает под блокировкой корня из latestRuntimeActivity. Начало вызова занимает
// попытку до чтения, в том числе при последующей потере завершающего сообщения.
func checkCatalogAttempt(ctx context.Context, tx pgx.Tx, current scope, lease map[string]any, call *command.RunToolCallInput, previous *entity.RunEvent) error {
	mac, _ := call.SafeParameters[catalogRequestKey].(string)
	if _, supplied := call.SafeParameters["catalogBlocked"]; supplied || !exactSHA256(mac) {
		return errs.ErrInvalid
	}
	if call.State != "RUNNING" {
		if previous == nil || previous.ToolCall == nil || previous.ToolCall.SafeParameters[catalogRequestKey] != mac {
			return errs.ErrConflict
		}
		if call.State != "FAILED" {
			return nil
		}
	}
	execution, _, err := readRuntimeActivityExecution(ctx, tx, current.organizationID, stringMap(lease, "rootRunID"), stringMap(lease, "nodeRef"))
	if err != nil {
		return err
	}
	var blocked bool
	if err := tx.QueryRow(ctx, queryCatalogBlocked, pgx.StrictNamedArgs{
		"organization_id": current.organizationID, "root_run_id": lease["rootRunID"], "node_ref": execution.NodeRef,
		"turn_ref": execution.TurnRef, "attempt": execution.Attempt, "request_mac": mac,
	}).Scan(&blocked); err != nil {
		return errs.ErrUnavailable
	}
	if blocked && call.State == "RUNNING" {
		return errs.ErrConflict
	}
	if blocked {
		call.SafeParameters = maps.Clone(call.SafeParameters)
		call.SafeParameters["catalogBlocked"] = true
	}
	return nil
}
