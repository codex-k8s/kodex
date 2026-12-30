package platform

import (
	"context"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// RunNodeRetryReader checks present authority and eligibility without reserving the retry.
// RunNodeRetryReader проверяет актуальные права и условия без резервирования повтора.
type RunNodeRetryReader interface {
	// GetRunNodeRetry binds the decision to one node in the specified root.
	// GetRunNodeRetry связывает решение с одним узлом указанного корня.
	GetRunNodeRetry(context.Context, value.Principal, string, string) (value.RunNodeRetry, error)
}
