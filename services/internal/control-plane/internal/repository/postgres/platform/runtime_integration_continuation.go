package platform

import (
	"encoding/json"
	"strings"
	"unicode/utf8"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
)

// integrationContinuationDecision preserves the exact resolved owner-gate projection selected
// inside the continuation transaction; these values describe a decision and grant no new authority.
// integrationContinuationDecision сохраняет точную проекцию разрешённого owner gate из транзакции
// продолжения; эти значения описывают решение и не выдают новых полномочий.
type integrationContinuationDecision struct {
	GateRef     string `json:"gate_ref"`
	GateVersion int64  `json:"gate_version"`
	Decision    string `json:"decision"`
	Comment     string `json:"comment"`
}

// integrationContinuationSnapshot keeps owner feedback separate from the untrusted provider
// summary so one immutable task can deliver the decision without changing the invocation read API.
// integrationContinuationSnapshot отделяет замечание владельца от недоверенного результата
// провайдера, чтобы неизменная задача передала решение без изменения API чтения invocation.
type integrationContinuationSnapshot struct {
	InvocationRef string                          `json:"invocation_ref"`
	ReceiptRef    string                          `json:"receipt_ref,omitempty"`
	State         string                          `json:"state"`
	ResultSummary string                          `json:"result_summary,omitempty"`
	SafeErrorCode string                          `json:"safe_error_code,omitempty"`
	OwnerDecision integrationContinuationDecision `json:"owner_decision"`
}

// integrationContinuationTask binds terminal invocation state to the matching owner decision,
// preserves the stored comment verbatim and uses a bounded manifest for an oversized result.
// Invalid pins or oversized feedback fail closed. No action is started by this projection.
// integrationContinuationTask связывает terminal invocation с соответствующим решением владельца,
// сохраняет комментарий без усечения и передаёт слишком большой результат через bounded manifest.
// Повреждённые привязки и слишком большое замечание отклоняются. Проекция не запускает действие.
func integrationContinuationTask(snapshot integrationContinuationSnapshot) (string, error) {
	decision := snapshot.OwnerDecision
	if !workflowLaunchRefPattern.MatchString(snapshot.InvocationRef) || !workflowLaunchRefPattern.MatchString(decision.GateRef) ||
		decision.GateVersion < 1 || (snapshot.ReceiptRef != "" && (snapshot.State != "SUCCEEDED" || len(snapshot.ReceiptRef) < 12 || !strings.HasPrefix(snapshot.ReceiptRef, "erc_") || !workflowLaunchRefPattern.MatchString(snapshot.ReceiptRef))) || !utf8.ValidString(decision.Comment) || strings.ContainsRune(decision.Comment, 0) {
		return "", errs.ErrConflict
	}
	switch decision.Decision {
	case "APPROVE":
		if snapshot.State != "SUCCEEDED" && snapshot.State != "FAILED" && snapshot.State != "CANCELLED" {
			return "", errs.ErrConflict
		}
	case "REJECT":
		if snapshot.State != "REJECTED" {
			return "", errs.ErrConflict
		}
	case "CANCEL":
		if snapshot.State != "CANCELLED" {
			return "", errs.ErrConflict
		}
	default:
		return "", errs.ErrConflict
	}
	raw, err := json.Marshal(snapshot)
	if err != nil {
		return "", errs.ErrConflict
	}
	task := "kodex.integration-outcome.v1\n\n" + string(raw)
	if runtimecontract.ValidAssistantTurnContent(task) {
		return task, nil
	}
	return integrationContinuationManifestTask(snapshot, raw)
}
