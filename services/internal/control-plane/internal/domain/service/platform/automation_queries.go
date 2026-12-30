package platform

import (
	"context"
	"encoding/json"
	"github.com/codex-k8s/kodex/libs/go/internalrpcauth"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	port "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/redaction"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/query"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value/automation"
)

// automationReader requires the exact signed project operation even for a dry run.
// automationReader требует точную подписанную операцию в проекте даже при предпросмотре.
func (s *Service) automationReader(ctx context.Context, p value.Principal, op string) (port.AutomationReader, value.Principal, error) {
	if p.Permission != op || p.CallerWorkload != "control-api-gateway" || p.ProjectRef == "" {
		return nil, p, errs.ErrForbidden
	}
	owner, ok := s.repository.(port.AutomationReader)
	if !ok {
		return nil, p, errs.ErrUnavailable
	}
	p, err := s.principal(ctx, p)
	return owner, p, err
}

// ListAutomationRules pages editable rules in one verified project.
// ListAutomationRules выдаёт страницу правил проверенного проекта.
func (s *Service) ListAutomationRules(ctx context.Context, p value.Principal, f query.Filter) ([]entity.AutomationRule, string, error) {
	owner, p, err := s.automationReader(ctx, p, "platform.query.automations.rules.list")
	if err != nil {
		return nil, "", err
	}
	return owner.ListAutomationRules(ctx, p, f)
}

// GetAutomationRule reads the draft together with the live revision.
// GetAutomationRule читает черновик вместе с действующей ревизией.
func (s *Service) GetAutomationRule(ctx context.Context, p value.Principal, f query.Filter) (*entity.AutomationRule, error) {
	owner, p, err := s.automationReader(ctx, p, "platform.query.automations.rules.get")
	if err != nil {
		return nil, err
	}
	return owner.GetAutomationRule(ctx, p, f)
}

// ListAutomationRevisions returns immutable revisions without activating them.
// ListAutomationRevisions возвращает неизменяемые ревизии без их активации.
func (s *Service) ListAutomationRevisions(ctx context.Context, p value.Principal, f query.Filter) ([]entity.AutomationRevision, string, error) {
	owner, p, err := s.automationReader(ctx, p, "platform.query.automations.revisions.list")
	if err != nil {
		return nil, "", err
	}
	return owner.ListAutomationRevisions(ctx, p, f)
}

// ListAutomationEvents reads visible decisions and attempts without exposing the original request.
// ListAutomationEvents читает доступные решения и попытки без выдачи исходного запроса.
func (s *Service) ListAutomationEvents(ctx context.Context, p value.Principal, f query.Filter) ([]entity.AutomationEvent, string, error) {
	owner, p, err := s.automationReader(ctx, p, "platform.query.automations.events.list")
	if err != nil {
		return nil, "", err
	}
	return owner.ListAutomationEvents(ctx, p, f)
}

// ListAutomationReceivers lists project receivers with no credential material.
// ListAutomationReceivers перечисляет получателей проекта без ключей.
func (s *Service) ListAutomationReceivers(ctx context.Context, p value.Principal, f query.Filter) ([]entity.AutomationReceiver, string, error) {
	owner, p, err := s.automationReader(ctx, p, "platform.query.automations.receivers.list")
	if err != nil {
		return nil, "", err
	}
	return owner.ListAutomationReceivers(ctx, p, f)
}

// PreviewAutomationRule evaluates a supplied sample without creating work.
// PreviewAutomationRule вычисляет результат на примере без выдачи работы.
func (s *Service) PreviewAutomationRule(ctx context.Context, p value.Principal, project string, d automation.Definition, sample []byte) ([]automation.Decision, error) {
	owner, p, err := s.automationReader(ctx, p, "platform.query.automations.rules.preview")
	if err != nil {
		return nil, err
	}
	if err = owner.CheckAutomationAccess(ctx, p, project); err != nil {
		return nil, err
	}
	if d.Validate() != nil {
		return nil, errs.ErrInvalid
	}
	// Удаляем распознаваемые секреты до переноса поля под другим именем.
	clean, err := previewProjection(sample)
	if err != nil {
		return nil, err
	}
	return previewAutomationDecisions(d, clean)
}

// previewAutomationDecisions binds each selected projection by key and checks the same numeric
// transport boundary as launch. Outbound webhooks carry JSON directly and keep exact decimals.
// previewAutomationDecisions находит выбранные цели по ключу и сверяет точность так же, как при
// запуске. Исходящие вебхуки передают JSON напрямую и сохраняют исходные десятичные значения.
func previewAutomationDecisions(d automation.Definition, clean []byte) ([]automation.Decision, error) {
	decisions, err := d.Routing.Evaluate(clean)
	if err != nil {
		return nil, errs.ErrInvalid
	}
	local := make(map[string]bool, len(d.Targets))
	for _, target := range d.Targets {
		local[target.Key] = target.Kind == "AGENT" || target.Kind == "WORKFLOW"
	}
	for i, decision := range decisions {
		if decision.Reason == "SELECTED" && local[decision.Key] {
			if _, reason := automation.LaunchInput(decision.Input); reason != "" {
				decisions[i] = automation.Decision{Key: decision.Key, Reason: reason}
				continue
			}
		}
		if len(decision.Input) > 0 {
			decisions[i].Input, err = previewProjection(decision.Input)
			if err != nil {
				return nil, err
			}
		}
	}
	return decisions, nil
}

// previewProjection redacts before and after mapping while preserving decimal precision.
// previewProjection скрывает реквизиты до и после сопоставления, сохраняя точность чисел.
func previewProjection(data []byte) ([]byte, error) {
	var item map[string]any
	if len(data) > 256<<10 || internalrpcauth.DecodeStrictJSON(data, &item) != nil || item == nil {
		return nil, errs.ErrInvalid
	}
	clean, err := json.Marshal(redaction.Project(item))
	if err != nil {
		return nil, errs.ErrInvalid
	}
	return clean, nil
}
