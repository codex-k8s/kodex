package platform

import (
	"context"

	"github.com/codex-k8s/kodex/libs/go/integrationpackage"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	port "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// ConfigureMattermostSubscription validates the closed proposal and delegates permission, OCC, and consent to its owner transaction.
// ConfigureMattermostSubscription проверяет закрытый ввод и передаёт полномочия, OCC и согласие транзакции владельца.
func (service *Service) ConfigureMattermostSubscription(ctx context.Context, principal value.Principal, mutation value.Mutation, input port.MattermostSubscriptionConfigure) (entity.MattermostSubscription, error) {
	owner, ok := service.repository.(port.MattermostSubscriptionOwner)
	if !ok {
		return entity.MattermostSubscription{}, errs.ErrUnavailable
	}
	resolved, err := service.principal(ctx, principal)
	if err != nil {
		return entity.MattermostSubscription{}, err
	}
	if input.ProjectRef == "" || len(mutation.IdempotencyKey) < 8 || len(mutation.IdempotencyKey) > 128 ||
		(mutation.ExpectedVersion != nil && *mutation.ExpectedVersion < 1) {
		return entity.MattermostSubscription{}, errs.ErrInvalid
	}
	switch input.Action {
	case "SAVE":
		if input.ConnectionRef == "" || input.Personal != (input.RecipientUserID != "") ||
			(input.Personal && !integrationpackage.MattermostUserOrChannelID.MatchString(input.RecipientUserID)) ||
			len(input.EventTypes) < 1 || len(input.EventTypes) > 3 {
			return entity.MattermostSubscription{}, errs.ErrInvalid
		}
		input.EventTypes, err = integrationpackage.NormalizeTelegramEvents(input.EventTypes)
		if err != nil {
			return entity.MattermostSubscription{}, errs.ErrInvalid
		}
	case "TEST", "DISABLE":
		if mutation.ExpectedVersion == nil || input.ConnectionRef != "" || input.RecipientUserID != "" || len(input.EventTypes) != 0 {
			return entity.MattermostSubscription{}, errs.ErrInvalid
		}
	default:
		return entity.MattermostSubscription{}, errs.ErrInvalid
	}
	return owner.ConfigureMattermostSubscription(ctx, resolved, mutation, input)
}

// GetMattermostSubscription reads sanitized current-owner settings without changing consent or issuing an attempt.
// GetMattermostSubscription читает очищенные настройки текущего владельца без изменения согласия или постановки попытки.
func (service *Service) GetMattermostSubscription(ctx context.Context, principal value.Principal, projectRef string, personal bool) (*entity.MattermostSubscription, bool, error) {
	owner, ok := service.repository.(port.MattermostSubscriptionOwner)
	if !ok {
		return nil, false, errs.ErrUnavailable
	}
	resolved, err := service.principal(ctx, principal)
	if err != nil {
		return nil, false, err
	}
	if projectRef == "" {
		return nil, false, errs.ErrInvalid
	}
	return owner.GetMattermostSubscription(ctx, resolved, projectRef, personal)
}
