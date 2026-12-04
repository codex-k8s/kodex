package grpc

import (
	"context"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
)

// castPersonalTelegramDestination returns only the self-service view; the protected credential
// descriptor and bot identity are deliberately outside the wire shape.
// castPersonalTelegramDestination возвращает только собственную настройку. Закрытый дескриптор
// реквизитов и ID бота не входят в возвращаемую форму.
func castPersonalTelegramDestination(row entity.PersonalTelegramDestination) (*cp.PersonalTelegramDestination, error) {
	state, known := cp.PersonalTelegramDestinationState_value["PERSONAL_TELEGRAM_DESTINATION_STATE_"+row.State]
	if !known || state == 0 || row.ProjectRef == "" || row.ConnectionRef == "" || row.Version < 1 || row.ChatID == "" {
		return nil, transportError(errs.ErrUnavailable)
	}
	return &cp.PersonalTelegramDestination{ProjectRef: row.ProjectRef, ConnectionRef: row.ConnectionRef, Version: row.Version,
		State: cp.PersonalTelegramDestinationState(state), ChatId: row.ChatID, CredentialConfigured: row.CredentialConfigured}, nil
}

// GetPersonalTelegramDestination returns a checked user's current destination or an empty result for a new setup.
// GetPersonalTelegramDestination возвращает текущую настройку пользователя или пустой результат перед первой настройкой.
func (server *Server) GetPersonalTelegramDestination(ctx context.Context, request *cp.GetPersonalTelegramDestinationRequest) (*cp.GetPersonalTelegramDestinationResponse, error) {
	p, err := principal(ctx, cp.PlatformQueryService_GetPersonalTelegramDestination_FullMethodName)
	if err != nil {
		return nil, err
	}
	row, err := server.service.GetPersonalTelegramDestination(ctx, p, request.GetProjectRef())
	if err != nil {
		return nil, transportError(err)
	}
	response := &cp.GetPersonalTelegramDestinationResponse{}
	if row != nil {
		response.Destination, err = castPersonalTelegramDestination(*row)
		if err != nil {
			return nil, err
		}
	}
	return response, nil
}

// ConfigurePersonalTelegramDestination sends the exact verified principal and optional secret bytes
// to the dedicated owner, returning a safe receipt and clearing the decoded buffer after use.
// ConfigurePersonalTelegramDestination передаёт точного пользователя и секрет отдельному владельцу,
// возвращает безопасную квитанцию и очищает декодированный буфер после использования.
func (server *Server) ConfigurePersonalTelegramDestination(ctx context.Context, request *cp.ConfigurePersonalTelegramDestinationRequest) (*cp.ConfigurePersonalTelegramDestinationResponse, error) {
	credential := request.GetBotToken()
	defer clear(credential)
	p, err := principal(ctx, cp.PlatformCommandService_ConfigurePersonalTelegramDestination_FullMethodName)
	if err != nil {
		return nil, err
	}
	result, err := server.service.ConfigurePersonalTelegramDestination(ctx, p, mutation(request.GetMutation()), request.GetProjectRef(), request.GetChatId(), credential)
	if err != nil {
		return nil, transportError(err)
	}
	row, err := castPersonalTelegramDestination(result)
	if err != nil {
		return nil, err
	}
	return &cp.ConfigurePersonalTelegramDestinationResponse{Destination: row}, nil
}

// RevokePersonalTelegramDestination disables the checked user's exact current version without selecting another subject.
// RevokePersonalTelegramDestination отключает точную текущую версию проверенного пользователя без выбора другого субъекта.
func (server *Server) RevokePersonalTelegramDestination(ctx context.Context, request *cp.RevokePersonalTelegramDestinationRequest) (*cp.RevokePersonalTelegramDestinationResponse, error) {
	p, err := principal(ctx, cp.PlatformCommandService_RevokePersonalTelegramDestination_FullMethodName)
	if err != nil {
		return nil, err
	}
	result, err := server.service.RevokePersonalTelegramDestination(ctx, p, mutation(request.GetMutation()), request.GetProjectRef())
	if err != nil {
		return nil, transportError(err)
	}
	row, err := castPersonalTelegramDestination(result)
	if err != nil {
		return nil, err
	}
	return &cp.RevokePersonalTelegramDestinationResponse{Destination: row}, nil
}
