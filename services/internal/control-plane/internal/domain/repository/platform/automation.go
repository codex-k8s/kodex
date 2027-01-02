package platform

import (
	"context"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/query"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// AutomationReader enforces project permissions before rendering operator data or storing new credentials.
// AutomationReader проверяет проектные права до выдачи данных или сохранения новых ключей.
type AutomationReader interface {
	// ListAutomationRules pages editable rules in one verified project.
	// ListAutomationRules выдаёт страницу правил проверенного проекта.
	ListAutomationRules(context.Context, value.Principal, query.Filter) ([]entity.AutomationRule, string, error)
	// GetAutomationRule reads the draft together with the live revision.
	// GetAutomationRule читает черновик вместе с действующей ревизией.
	GetAutomationRule(context.Context, value.Principal, query.Filter) (*entity.AutomationRule, error)
	// ListAutomationRevisions returns immutable revisions without activating them.
	// ListAutomationRevisions возвращает неизменяемые ревизии без их активации.
	ListAutomationRevisions(context.Context, value.Principal, query.Filter) ([]entity.AutomationRevision, string, error)
	// ListAutomationEvents reads visible decisions and attempts without exposing the original request.
	// ListAutomationEvents читает доступные решения и попытки без выдачи исходного запроса.
	ListAutomationEvents(context.Context, value.Principal, query.Filter) ([]entity.AutomationEvent, string, error)
	// ListAutomationReceivers lists project receivers with no credential material.
	// ListAutomationReceivers перечисляет получателей проекта без ключей.
	ListAutomationReceivers(context.Context, value.Principal, query.Filter) ([]entity.AutomationReceiver, string, error)
	// CheckAutomationAccess validates the bounded preview against the signed project.
	// CheckAutomationAccess сверяет предпросмотр с подписанным проектом.
	CheckAutomationAccess(context.Context, value.Principal, string) error
	// CheckAutomationCredential verifies the existing object before placing write-only credentials.
	// CheckAutomationCredential проверяет текущий объект до размещения закрытых ключей.
	CheckAutomationCredential(context.Context, value.Principal, command.Kind, value.Mutation, command.AutomationInput) error
}
