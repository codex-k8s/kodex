package platform

import (
	"context"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// MattermostSubscriptionConfigure selects a specialized action for the project's shared or actor-owned notification subscription.
// MattermostSubscriptionConfigure выбирает специальное действие над общей или собственной подпиской проекта.
type MattermostSubscriptionConfigure struct {
	ProjectRef, Action, ConnectionRef, RecipientUserID string
	Personal                                           bool
	EventTypes                                         []string
}

// MattermostSubscriptionOwner isolates notification consent from ordinary Mattermost grants and effects.
// MattermostSubscriptionOwner отделяет согласие на уведомления от обычных разрешений и эффектов Mattermost.
type MattermostSubscriptionOwner interface {
	// ConfigureMattermostSubscription stores one checked change or test intent under the owner receipt contract.
	// ConfigureMattermostSubscription сохраняет одно проверенное изменение либо намерение тестовой отправки по контракту владельца.
	ConfigureMattermostSubscription(context.Context, value.Principal, value.Mutation, MattermostSubscriptionConfigure) (entity.MattermostSubscription, error)
	// GetMattermostSubscription returns only the current subject's personal subscription, or the project's shared one.
	// GetMattermostSubscription возвращает только собственную подписку текущего субъекта либо общую подписку проекта.
	GetMattermostSubscription(context.Context, value.Principal, string, bool) (*entity.MattermostSubscription, bool, error)
}
