package platform

import (
	"context"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// WorkflowDeliveryRepository owns queue, one-use authorization and outcome in three separate transactions.
// WorkflowDeliveryRepository ведёт очередь, разовое разрешение и исход в трёх отдельных транзакциях.
type WorkflowDeliveryRepository interface {
	// ClaimWorkflowDelivery returns at most one bounded body, reserving room for RPC metadata.
	// ClaimWorkflowDelivery выдаёт не более одного ограниченного тела с запасом для метаданных RPC.
	ClaimWorkflowDelivery(context.Context, value.Principal, string) (*entity.WorkflowDeliveryWork, error)
	// BeginWorkflowDelivery rechecks all live bindings before marking the attempt externally visible.
	// BeginWorkflowDelivery проверяет действующие привязки перед отметкой возможной внешней записи.
	BeginWorkflowDelivery(context.Context, value.Principal, value.WorkflowDeliveryAttempt) (*entity.WorkflowDeliveryPermit, error)
	// CompleteWorkflowDelivery atomically records one attempt and determines retry eligibility.
	// CompleteWorkflowDelivery атомарно фиксирует одну попытку и допустимость повтора.
	CompleteWorkflowDelivery(context.Context, value.Principal, value.WorkflowDeliveryAttempt, value.WorkflowDeliveryResult) error
}
