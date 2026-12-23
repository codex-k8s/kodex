package grpc

import (
	"context"

	controlplanev1 "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
)

// SetMaintenanceMode propagates an explicit maintenance setting and its mutation pins to the installation owner.
// SetMaintenanceMode передаёт явный режим и реквизиты изменения владельцу состояния установки.
func (server *Server) SetMaintenanceMode(ctx context.Context, request *controlplanev1.SetMaintenanceModeRequest) (*controlplanev1.SetMaintenanceModeResponse, error) {
	if request == nil || request.Enabled == nil {
		return nil, transportError(errs.ErrInvalid)
	}
	return executeResponse(ctx, server.service, controlplanev1.PlatformCommandService_SetMaintenanceMode_FullMethodName,
		command.SetMaintenanceMode, request.GetMutation(), command.MaintenanceModeInput{Enabled: request.GetEnabled()},
		func(result command.Result) *controlplanev1.SetMaintenanceModeResponse {
			return &controlplanev1.SetMaintenanceModeResponse{Version: result.MaintenanceVersion}
		})
}

// RequestInstallationBackup returns the receipt version without awaiting archive creation.
// RequestInstallationBackup возвращает версию квитанции до создания архива.
func (server *Server) RequestInstallationBackup(ctx context.Context, request *controlplanev1.RequestInstallationBackupRequest) (*controlplanev1.RequestInstallationBackupResponse, error) {
	if request == nil {
		return nil, transportError(errs.ErrInvalid)
	}
	return executeResponse(ctx, server.service, controlplanev1.PlatformCommandService_RequestInstallationBackup_FullMethodName,
		command.RequestInstallationBackup, request.GetMutation(), command.InstallationBackupInput{MaintenanceFingerprint: request.GetMaintenanceFingerprint(), Action: request.GetAction(), TargetSHA256: request.GetTargetSha256()},
		func(result command.Result) *controlplanev1.RequestInstallationBackupResponse {
			return &controlplanev1.RequestInstallationBackupResponse{Version: result.BackupVersion}
		})
}

// RequestInstallationAvailability returns the committed request version before the operator runs.
// RequestInstallationAvailability возвращает версию зарегистрированной заявки до начала работы оператора.
func (server *Server) RequestInstallationAvailability(ctx context.Context, request *controlplanev1.RequestInstallationAvailabilityRequest) (*controlplanev1.RequestInstallationAvailabilityResponse, error) {
	if request == nil {
		return nil, transportError(errs.ErrInvalid)
	}
	return executeResponse(ctx, server.service, controlplanev1.PlatformCommandService_RequestInstallationAvailability_FullMethodName,
		command.RequestInstallationAvailability, request.GetMutation(), command.InstallationAvailabilityInput{MaintenanceFingerprint: request.GetMaintenanceFingerprint(), PlanSHA256: request.GetPlanSha256()},
		func(result command.Result) *controlplanev1.RequestInstallationAvailabilityResponse {
			return &controlplanev1.RequestInstallationAvailabilityResponse{Version: result.AvailabilityVersion}
		})
}
