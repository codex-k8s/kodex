package grpc

import (
	"context"

	controlplanev1 "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// GetBranding projects the presentation settings for the authenticated actor's organization.
// GetBranding возвращает оформление организации проверенного субъекта.
func (server *Server) GetBranding(ctx context.Context, _ *controlplanev1.GetBrandingRequest) (*controlplanev1.GetBrandingResponse, error) {
	return queryResponse(ctx, controlplanev1.PlatformQueryService_GetBranding_FullMethodName, func(p value.Principal) (*controlplanev1.GetBrandingResponse, error) {
		branding, err := server.service.GetBranding(ctx, p)
		if err != nil {
			return nil, err
		}
		return &controlplanev1.GetBrandingResponse{Branding: &controlplanev1.Branding{
			DisplayName: branding.DisplayName, LogoPng: branding.LogoPNG, Version: branding.Version, CanEdit: branding.CanEdit,
		}}, nil
	})
}

// UpdateBranding forwards the browser mutation pins to the dedicated owner command and returns the committed or replayed version.
// UpdateBranding передаёт версию и ключ повтора специализированной команде владельца и возвращает сохранённую либо повторно прочитанную версию.
func (server *Server) UpdateBranding(ctx context.Context, request *controlplanev1.UpdateBrandingRequest) (*controlplanev1.UpdateBrandingResponse, error) {
	payload := command.BrandingInput{DisplayName: request.GetDisplayName(), LogoImage: request.GetLogoImage()}
	return executeResponse(ctx, server.service, controlplanev1.PlatformCommandService_UpdateBranding_FullMethodName,
		command.UpdateBranding, request.GetMutation(), payload, func(result command.Result) *controlplanev1.UpdateBrandingResponse {
			return &controlplanev1.UpdateBrandingResponse{Version: result.BrandingVersion}
		})
}
