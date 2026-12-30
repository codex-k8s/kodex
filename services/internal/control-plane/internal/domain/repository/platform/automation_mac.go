package platform

import (
	"context"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
)

// AutomationVerifier verifies a pinned integration key without exporting key bytes from the secret adapter.
// AutomationVerifier сверяет привязанный ключ интеграции без выдачи его содержимого из адаптера.
type AutomationVerifier interface {
	// VerifyAutomation checks the exact key identity, content and signed envelope.
	// VerifyAutomation сверяет точный идентификатор ключа, его содержимое и подписанные данные.
	VerifyAutomation(context.Context, entity.IntegrationCredentialRevision, []byte, []byte) (bool, error)
}

// AutomationIngress persists one authenticated webhook under the rule's own authority.
// AutomationIngress сохраняет один проверенный вебхук с полномочиями правила.
type AutomationIngress interface {
	// ReceiveAutomationEvent deduplicates a signed delivery before routing its branches.
	// ReceiveAutomationEvent исключает повторы подписанной доставки до выбора веток.
	ReceiveAutomationEvent(context.Context, value.Principal, string, value.AutomationSignature, []byte) (value.AutomationReceipt, error)
}
