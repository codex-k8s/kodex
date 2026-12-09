package codex

import (
	"bytes"
	"context"
	"crypto/subtle"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/codex-k8s/kodex/libs/go/internalrpcauth"
	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/jobs/agent-runner/internal/model"
)

// modelFileAccess records a live owner readback for the provider's current lease.
// modelFileAccess хранит результат проверки владельца в пределах текущей аренды.
type modelFileAccess struct {
	mu        sync.Mutex
	allowed   map[string]bool
	anyDenied bool
}

// authorize forwards only exact native IDs over the provider's existing authority socket.
// authorize передаёт точные native ID через действующий сокет полномочий провайдера.
func (access *modelFileAccess) authorize(writer http.ResponseWriter, request *http.Request, input model.Input, localToken string, client *http.Client) {
	if request.Method != http.MethodPost || request.URL.RawQuery != "" || request.URL.RawPath != "" || request.URL.ForceQuery ||
		subtle.ConstantTimeCompare([]byte(request.Header.Get("Authorization")), []byte("Bearer "+localToken)) != 1 {
		http.NotFound(writer, request)
		return
	}
	var check runtimecontract.SessionDeliveryAccessRequest
	body, err := io.ReadAll(io.LimitReader(request.Body, 8<<10+1))
	if err != nil || len(body) > 8<<10 || internalrpcauth.DecodeStrictJSON(body, &check) != nil || !check.Valid() {
		http.Error(writer, "invalid model file authorization request", http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(request.Context(), 3*time.Second)
	defer cancel()
	outbound, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://kodex-mcp-authority/v1/executions/"+input.LeaseRef+"/delivery-access", bytes.NewReader(body))
	if err != nil {
		http.Error(writer, "model file authorization is unavailable", http.StatusServiceUnavailable)
		return
	}
	outbound.Header.Set("Authorization", "Bearer "+localToken)
	outbound.Header.Set("Content-Type", "application/json")
	response, err := client.Do(outbound)
	if err != nil {
		access.note(check, http.StatusServiceUnavailable)
		http.Error(writer, "model file authorization is unavailable", http.StatusServiceUnavailable)
		return
	}
	defer response.Body.Close()
	access.note(check, response.StatusCode)
	switch response.StatusCode {
	case http.StatusNoContent, http.StatusForbidden:
		writer.WriteHeader(response.StatusCode)
	default:
		http.Error(writer, "model file authorization is unavailable", http.StatusServiceUnavailable)
	}
}

// note binds original delivery to its first settled policy decision. A denied batch does not
// prove which individual file-bearing intent failed, and an unavailable owner proves no denial.
// note связывает доставку с первой подтверждённой проверкой. Общий отказ не доказывает конкретного адресата.
func (access *modelFileAccess) note(check runtimecontract.SessionDeliveryAccessRequest, status int) {
	if check.Purpose != "MODEL" {
		return
	}
	access.mu.Lock()
	defer access.mu.Unlock()
	access.anyDenied = access.anyDenied || status != http.StatusNoContent
	if status != http.StatusNoContent && (status != http.StatusForbidden || len(check.NativeIDs) != 1) {
		return
	}
	for _, id := range check.NativeIDs {
		if _, exists := access.allowed[id]; !exists && len(access.allowed) < 1024 {
			access.allowed[id] = status == http.StatusNoContent
		}
	}
}

// confirm avoids a successful receipt when native history moved a file before owner readback.
// confirm удерживает квитанцию доставки файла до проверки владельца.
func (access *modelFileAccess) confirm(receipt runtimecontract.SessionDeliveryReceipt, intent runtimecontract.SessionDeliveryIntent) runtimecontract.SessionDeliveryReceipt {
	if receipt.State != "DELIVERED" || len(intent.Attachments) == 0 {
		return receipt
	}
	access.mu.Lock()
	defer access.mu.Unlock()
	allowed, known := access.allowed[receipt.NativeID]
	if !known {
		receipt.State = "ADMITTED"
	} else if !allowed {
		receipt.State, receipt.Reason = "FAILED", "ATTACHMENT_ACCESS_DENIED"
	}
	return receipt
}

// rejected distinguishes a file boundary failure from unrelated provider authentication.
// rejected отличает отказ файловой границы от отказа авторизации провайдера.
func (access *modelFileAccess) rejected() bool {
	access.mu.Lock()
	defer access.mu.Unlock()
	return access.anyDenied
}
