package grpc

import (
	"context"

	controlplanev1 "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// SetArtifactScanning projects an exact method-bound owner update without exposing kube objects.
// SetArtifactScanning передаёт авторизованное изменение без раскрытия объектов Kubernetes.
func (server *Server) SetArtifactScanning(ctx context.Context, request *controlplanev1.SetArtifactScanningRequest) (*controlplanev1.SetArtifactScanningResponse, error) {
	return queryResponse(ctx, controlplanev1.PlatformCommandService_SetArtifactScanning_FullMethodName, func(p value.Principal) (*controlplanev1.SetArtifactScanningResponse, error) {
		settings, err := server.service.UpdateArtifactScanning(ctx, p, mutation(request.GetMutation()), entity.ArtifactScanningSpec{
			MirrorURL: request.GetMirrorUrl(), ArtifactMode: request.GetArtifactMode(), ScanTimeoutSeconds: request.GetScanTimeoutSeconds(),
			FileSizeLimitMib: request.GetFileSizeLimitMib(), DeliverySizeLimitMib: request.GetDeliverySizeLimitMib(),
		})
		if err != nil {
			return nil, err
		}
		return &controlplanev1.SetArtifactScanningResponse{Settings: castArtifactScanning(settings)}, nil
	})
}

// castArtifactScanning returns an unavailable marker if the delegated settings source failed.
// castArtifactScanning возвращает признак недоступности при сбое источника настроек.
func castArtifactScanning(settings entity.ArtifactScanningSettings) *controlplanev1.ArtifactScanningSettings {
	if settings.Version == 0 {
		return &controlplanev1.ArtifactScanningSettings{Unavailable: true}
	}
	return &controlplanev1.ArtifactScanningSettings{
		MirrorUrl: settings.MirrorURL, ArtifactMode: settings.ArtifactMode, ScanTimeoutSeconds: settings.ScanTimeoutSeconds,
		FileSizeLimitMib: settings.FileSizeLimitMib, DeliverySizeLimitMib: settings.DeliverySizeLimitMib,
		Version: settings.Version, ObservedVersion: settings.ObservedVersion, AllowedMirrors: settings.Mirrors,
	}
}
