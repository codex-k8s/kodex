package platform

import (
	"context"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/query"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// TelegramSubscriptionConfigure proposes an audience and limits. Zero duration or effects omits that limit, and the owner resolves personal identity and destination.
// TelegramSubscriptionConfigure задаёт область и пределы. Нулевая длительность либо число отправок пропускает этот предел, а владелец определяет пользователя и получателя.
type TelegramSubscriptionConfigure struct {
	ProjectRef, ConnectionRef   string
	Enabled                     bool
	Personal                    bool `json:",omitempty"`
	EventTypes                  []string
	DurationSeconds, MaxEffects int32
}

// TelegramLaunchChannels contains the safe references visible to the requesting project member.
// TelegramLaunchChannels содержит безопасные ссылки, доступные текущему участнику проекта.
type TelegramLaunchChannels struct {
	SharedRef, PersonalRef string
}

// InteractionDeliveryBeginInput identifies already claimed owner work and its immutable input, never a caller-chosen destination or body.
// InteractionDeliveryBeginInput именует уже арендованную owner работу и immutable input, но не выбранные caller destination либо body.
type InteractionDeliveryBeginInput struct {
	DeliveryRef, LeaseRef, Fence, InputDigest string
	Generation                                int64
	MattermostNotification                    *entity.MattermostNotificationObservation
}

// TelegramSubscriptionOwner keeps project subscription commands and status reads separate from generic grants or arbitrary transitions.
// TelegramSubscriptionOwner отделяет команды проектной подписки и чтение статуса от generic grants либо произвольных transitions.
type TelegramSubscriptionOwner interface {
	// ConfigureTelegramSubscription commits exact project configuration and its internal grant after current authority, receipt and OCC checks; it does not approve a Human Gate.
	// ConfigureTelegramSubscription фиксирует exact project configuration и internal grant после текущих authority, receipt и OCC checks, не одобряя Human Gate.
	ConfigureTelegramSubscription(context.Context, value.Principal, value.Mutation, TelegramSubscriptionConfigure) (entity.TelegramSubscription, error)
	// GetTelegramSubscription reads eligible shared configuration or the authenticated actor's own configuration. Absence differs from denied access.
	// GetTelegramSubscription читает доступную общую либо собственную настройку пользователя. Отсутствие отличается от отказа в доступе.
	GetTelegramSubscription(context.Context, value.Principal, string, ...bool) (*entity.TelegramSubscription, bool, error)
	// TelegramLaunchChannels reads the shared and actor-owned channels without disclosing configuration.
	// TelegramLaunchChannels читает ссылки на общий и собственный каналы без раскрытия конфигурации.
	TelegramLaunchChannels(context.Context, value.Principal, string) (TelegramLaunchChannels, error)
	// ListInteractionDeliveries applies the same project/run eligibility on every bounded page and excludes private transport metadata.
	// ListInteractionDeliveries применяет одинаковую project/run eligibility каждой ограниченной страницы и исключает private transport metadata.
	ListInteractionDeliveries(context.Context, value.Principal, query.Filter) ([]entity.InteractionDeliveryView, string, error)
	// BeginInteractionDelivery linearizes one send permission under the full current subscription, grant, root and lease tuple; replay cannot authorize another send.
	// BeginInteractionDelivery фиксирует одно send permission под полной текущей связкой subscription, grant, root и lease; replay не разрешает ещё один send.
	BeginInteractionDelivery(context.Context, value.Principal, InteractionDeliveryBeginInput) (entity.InteractionDeliveryBegin, error)
}
