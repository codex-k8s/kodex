package entity

import (
	"time"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// WorkflowDeliveryWork carries the exact selected bytes, without credentials or endpoint control.
// WorkflowDeliveryWork передаёт точные отобранные байты без ключей и управления адресом.
type WorkflowDeliveryWork struct {
	Attempt value.WorkflowDeliveryAttempt
	Body    []byte
}

// WorkflowDeliveryPermit is a one-use right to contact a fixed receiver with a pinned signing key.
// WorkflowDeliveryPermit разрешает однократное обращение к закреплённому получателю с заданной версией ключа.
type WorkflowDeliveryPermit struct {
	Until                    time.Time
	Origin, Path, AuthScheme string
	Signing                  IntegrationCredentialRevision
	Bearer                   *IntegrationCredentialRevision
}
