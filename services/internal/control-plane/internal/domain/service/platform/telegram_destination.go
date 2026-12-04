package platform

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"

	"github.com/codex-k8s/kodex/libs/go/integrationpackage"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	port "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// personalTelegramOwner resolves the checked transport identity and requires the dedicated
// repository interface for the user's own destination.
// personalTelegramOwner разрешает проверенную транспортную идентичность и требует отдельный
// интерфейс репозитория для собственного адреса пользователя.
func (service *Service) personalTelegramOwner(ctx context.Context, principal value.Principal) (port.PersonalTelegramDestinationOwner, value.Principal, error) {
	owner, ok := service.repository.(port.PersonalTelegramDestinationOwner)
	if !ok {
		return nil, value.Principal{}, errs.ErrUnavailable
	}
	resolved, err := service.principal(ctx, principal)
	return owner, resolved, err
}

// GetPersonalTelegramDestination reads only the caller's effective destination for a project.
// GetPersonalTelegramDestination читает только действующий адрес самого пользователя в проекте.
func (service *Service) GetPersonalTelegramDestination(ctx context.Context, principal value.Principal, projectRef string) (*entity.PersonalTelegramDestination, error) {
	if projectRef == "" {
		return nil, errs.ErrInvalid
	}
	owner, resolved, err := service.personalTelegramOwner(ctx, principal)
	if err != nil {
		return nil, err
	}
	return owner.GetPersonalTelegramDestination(ctx, resolved, projectRef)
}

// ConfigurePersonalTelegramDestination authorizes the project before storing any token and
// submits only the canonical chat and protected-store receipt to the owner transaction.
// ConfigurePersonalTelegramDestination проверяет доступ к проекту до хранения токена и передаёт
// транзакции только канонический чат и квитанцию закрытого хранилища.
func (service *Service) ConfigurePersonalTelegramDestination(ctx context.Context, principal value.Principal, mutation value.Mutation, projectRef, chatID string, botToken []byte) (entity.PersonalTelegramDestination, error) {
	if projectRef == "" || !validPersonalTelegramDestinationMutation(mutation) {
		return entity.PersonalTelegramDestination{}, errs.ErrInvalid
	}
	owner, resolved, err := service.personalTelegramOwner(ctx, principal)
	if err != nil {
		return entity.PersonalTelegramDestination{}, err
	}
	change := port.PersonalTelegramDestinationChange{ProjectRef: projectRef, ChatID: chatID}
	if botToken != nil {
		change.BotID, err = integrationpackage.ParseTelegramBotTokenID(string(botToken))
		if err != nil {
			return entity.PersonalTelegramDestination{}, errs.ErrInvalid
		}
	}
	validationBotID := change.BotID
	if botToken == nil {
		validationBotID = 1
	}
	if _, err := integrationpackage.ParseTelegramConfiguration(map[string]string{
		"base_url": integrationpackage.TelegramAPIOrigin,
		"bot_id":   strconv.FormatInt(validationBotID, 10),
		"chat_id":  chatID,
		"topic":    integrationpackage.TelegramNoTopic,
	}); err != nil {
		return entity.PersonalTelegramDestination{}, errs.ErrInvalid
	}
	if botToken != nil {
		tokenDigest := sha256.Sum256(botToken)
		change.CredentialSHA256 = hex.EncodeToString(tokenDigest[:])
		replayed, err := owner.CheckPersonalTelegramCredentialWrite(ctx, resolved, mutation, change)
		if err != nil {
			return entity.PersonalTelegramDestination{}, err
		}
		if replayed != nil {
			return *replayed, nil
		}
		if service.credentialMaterializer == nil {
			return entity.PersonalTelegramDestination{}, errs.ErrUnavailable
		}
		identity := strings.Join([]string{resolved.AuthorityTenant, resolved.ActorID, projectRef, mutation.IdempotencyKey}, "\x00")
		digest := sha256.Sum256([]byte(identity))
		change.MaterializationRef = "integration-" + hex.EncodeToString(digest[:16])
		credential := append([]byte(nil), botToken...)
		defer clear(credential)
		stored, err := service.credentialMaterializer.Materialize(ctx, change.MaterializationRef, credential)
		if err != nil {
			if errors.Is(err, ErrCredentialMaterializationConflict) {
				return entity.PersonalTelegramDestination{}, errs.ErrIdempotencyReuse
			}
			return entity.PersonalTelegramDestination{}, errs.ErrUnavailable
		}
		change.Credential = &entity.IntegrationCredentialRevision{
			SecretRef: stored.SecretRef, SecretUID: stored.SecretUID,
			SecretResourceVersion: stored.SecretResourceVersion, ContentSHA256: stored.ContentSHA256,
		}
	}
	return owner.ConfigurePersonalTelegramDestination(ctx, resolved, mutation, change)
}

// RevokePersonalTelegramDestination requires an explicit current version before disabling the
// caller's own notification destination.
// RevokePersonalTelegramDestination требует текущую версию при отключении собственного
// адреса уведомлений.
func (service *Service) RevokePersonalTelegramDestination(ctx context.Context, principal value.Principal, mutation value.Mutation, projectRef string) (entity.PersonalTelegramDestination, error) {
	if projectRef == "" || mutation.ExpectedVersion == nil || !validPersonalTelegramDestinationMutation(mutation) {
		return entity.PersonalTelegramDestination{}, errs.ErrInvalid
	}
	owner, resolved, err := service.personalTelegramOwner(ctx, principal)
	if err != nil {
		return entity.PersonalTelegramDestination{}, err
	}
	return owner.RevokePersonalTelegramDestination(ctx, resolved, mutation, projectRef)
}

// validPersonalTelegramDestinationMutation bounds retry and version inputs before credential work.
// validPersonalTelegramDestinationMutation проверяет границы ключа повтора и версии до работы с токеном.
func validPersonalTelegramDestinationMutation(mutation value.Mutation) bool {
	return len(mutation.IdempotencyKey) >= 8 && len(mutation.IdempotencyKey) <= 128 &&
		(mutation.ExpectedVersion == nil || *mutation.ExpectedVersion > 0)
}
