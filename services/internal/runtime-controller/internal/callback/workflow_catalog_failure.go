package callback

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// workflowCatalogRequestMAC binds a normalized selector to one private execution fence.
// The owner compares commitments only after authorizing the lease and never treats them as credentials.
// workflowCatalogRequestMAC связывает нормализованный запрос с закрытой границей исполнения.
// Владелец сравнивает отпечатки только после проверки аренды и не принимает их как полномочия.
func workflowCatalogRequestMAC(input runtimecontract.RunnerInput, args map[string]any) (string, error) {
	if input.LeaseFence == "" {
		return "", errWorkflowReceipt
	}
	// Only an actual owner query can establish a new retry budget. All malformed
	// selectors share one correction, and publication byte slicing is local.
	// Новый лимит определяется фактическим запросом владельцу. Для ошибочных
	// форм есть одно исправление. Нарезка публикации выполняется локально.
	var selector any = "invalid"
	if mode, _, _, ok := workflowCatalogRequestMetadata(args); ok {
		query, _ := args["query"].(string)
		page, _ := args["page_token"].(string)
		// Keep the existing default-page encoding across controller replacement.
		// Сохраняем представление первой страницы при замене контроллера.
		normalized := []any{mode, strings.TrimSpace(query), page, 0, 0}
		if mode == workflowModePublication {
			normalized[4] = maximumAssistantConfigurationPageBytes
		}
		for _, key := range []string{"publication_read", "active_runs_read"} {
			if selected, ok := args[key].(map[string]any); ok {
				pins, err := workflowCatalogReadPins(selected)
				if err != nil {
					return "", errWorkflowReceipt
				}
				normalized = append(normalized, pins.WorkflowRef, pins.PublishedRef, pins.SpecDigest, pins.WorkflowVersion, nil)
			}
		}
		selector = normalized
	}
	mac := hmac.New(sha256.New, []byte(input.LeaseFence))
	if err := json.NewEncoder(mac).Encode([]any{"workflow-catalog-v1", input.LeaseRef, input.LeaseGeneration, selector}); err != nil {
		return "", errWorkflowReceipt
	}
	return hex.EncodeToString(mac.Sum(nil)), nil
}

// workflowReadFailure carries only a closed code and a fixed action. No response bytes or arguments are retained.
// workflowReadFailure содержит только закрытый код и фиксированное действие без ответа удалённой системы и аргументов.
type workflowReadFailure struct{ code, action string }

// workflowReadDiagnostic distinguishes local schema rejection from a remote denial or a damaged response.
// workflowReadDiagnostic отделяет локальную ошибку схемы от отказа владельца или повреждённого ответа.
func workflowReadDiagnostic(args map[string]any, err error) workflowReadFailure {
	if guidance := workflowCatalogInputRecoveryGuidance(err); guidance != "" && validateWorkflowCatalogInput(args) != nil {
		return workflowReadFailure{workflowCatalogInputInvalidCode, guidance}
	}
	switch status.Code(err) {
	case codes.PermissionDenied, codes.NotFound, codes.Unauthenticated:
		return workflowReadFailure{"WORKFLOW_CATALOG_ACCESS_UNAVAILABLE", "Access cannot be confirmed. Ask the operator to check the current session and project permissions."}
	case codes.Aborted:
		if args["publication_read"] != nil || args["active_runs_read"] != nil {
			return workflowReadFailure{"WORKFLOW_CATALOG_PIN_CONFLICT", "The requested publication could not be confirmed. Check the original run in its history. A new publication requires an explicit choice."}
		}
	case codes.InvalidArgument:
		return workflowReadFailure{"WORKFLOW_CATALOG_REQUEST_REJECTED", "The owner rejected the selector or cursor. Check the current schema and page boundaries with the operator."}
	case codes.Unavailable, codes.DeadlineExceeded, codes.ResourceExhausted:
		return workflowReadFailure{"WORKFLOW_CATALOG_READ_UNAVAILABLE", "The read did not complete. Ask the operator to check service availability before a new turn."}
	}
	return workflowReadFailure{toolProjectionUnavailable, "No verified catalog response is available. Ask the operator to check the recorded activity."}
}

// writeWorkflowBlocker returns identical safe guidance in both MCP channels. Only a locally rejected
// selector with confirmed activity recording allows a single corrected request.
// writeWorkflowBlocker передаёт одинаковую безопасную подсказку по обоим каналам MCP. Одно исправление
// разрешено только для локально отклонённого запроса с подтверждённой записью события.
func (server *Server) writeWorkflowBlocker(writer http.ResponseWriter, id json.RawMessage, failure workflowReadFailure) {
	retry := failure.code == workflowCatalogInputInvalidCode
	if !retry {
		failure.action += " Stop catalog retries and report this blocker. Preserve the accepted run and its version; never relaunch automatically."
	}
	detail := map[string]any{"error_code": failure.code, "retryable": retry, "guidance": failure.action}
	encoded, _ := json.Marshal(detail)
	server.writeMCPResult(writer, id, map[string]any{"content": []map[string]string{{"type": "text", "text": string(encoded)}}, "structuredContent": detail, "isError": true})
}
