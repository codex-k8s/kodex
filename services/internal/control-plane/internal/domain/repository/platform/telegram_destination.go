package platform

import (
	"context"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// PersonalTelegramDestinationChange supplies canonical provider coordinates and, for a replacement
// token, the protected store receipt. The repository derives the connection and owner itself.
// PersonalTelegramDestinationChange передаёт канонические координаты и квитанцию закрытого
// хранилища при замене токена. Подключение и владельца назначает репозиторий.
type PersonalTelegramDestinationChange struct {
	ProjectRef, ChatID, MaterializationRef string
	BotID                                  int64
	// CredentialSHA256 identifies the proposed replacement independently of protected-store resource versions.
	// CredentialSHA256 связывает замену с содержимым реквизитов независимо от версии закрытого хранилища.
	CredentialSHA256 string
	Credential       *entity.IntegrationCredentialRevision
}

// PersonalTelegramDestinationOwner binds the read, configure and revoke operations to one active
// user's exact project. It never accepts a caller-selected subject or connection for these operations.
// PersonalTelegramDestinationOwner связывает чтение, настройку и отзыв с проектом активного
// пользователя. Чужого субъекта или ссылку на подключение нельзя выбрать параметром.
type PersonalTelegramDestinationOwner interface {
	// GetPersonalTelegramDestination checks verified project membership and reads only the caller's
	// current binding. An absent binding returns nil after eligibility succeeds.
	// GetPersonalTelegramDestination проверяет доступ к проекту и читает только текущую собственную
	// привязку. Для доступного проекта отсутствие настройки возвращается как nil.
	GetPersonalTelegramDestination(context.Context, value.Principal, string) (*entity.PersonalTelegramDestination, error)

	// CheckPersonalTelegramCredentialWrite authorizes the exact current version or returns a previously
	// committed receipt before an external protected-store write.
	// CheckPersonalTelegramCredentialWrite проверяет точную версию либо возвращает прежнюю квитанцию
	// до записи в закрытое хранилище.
	CheckPersonalTelegramCredentialWrite(context.Context, value.Principal, value.Mutation, PersonalTelegramDestinationChange) (*entity.PersonalTelegramDestination, error)

	// ConfigurePersonalTelegramDestination commits the exact credential and configuration version
	// with a read-only verification attempt and an idempotency receipt.
	// ConfigurePersonalTelegramDestination фиксирует точную версию реквизитов и настройки
	// вместе с попыткой проверки чтением и квитанцией идемпотентности.
	ConfigurePersonalTelegramDestination(context.Context, value.Principal, value.Mutation, PersonalTelegramDestinationChange) (entity.PersonalTelegramDestination, error)

	// RevokePersonalTelegramDestination closes future verification and sends on the caller's current
	// version while retaining history and the terminal state for readback.
	// RevokePersonalTelegramDestination прекращает будущие проверки и отправки по текущей версии
	// пользователя, сохраняя историю и итоговое состояние для чтения.
	RevokePersonalTelegramDestination(context.Context, value.Principal, value.Mutation, string) (entity.PersonalTelegramDestination, error)
}
