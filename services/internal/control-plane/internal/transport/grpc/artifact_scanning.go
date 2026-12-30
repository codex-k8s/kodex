package grpc

import (
	"context"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"

	controlplanev1 "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// SetArtifactScanning projects an exact method-bound owner update without exposing kube objects.
// SetArtifactScanning передаёт авторизованное изменение без раскрытия объектов Kubernetes.
func (server *Server) SetArtifactScanning(ctx context.Context, request *controlplanev1.SetArtifactScanningRequest) (*controlplanev1.SetArtifactScanningResponse, error) {
	return queryResponse(ctx, controlplanev1.PlatformCommandService_SetArtifactScanning_FullMethodName, func(p value.Principal) (*controlplanev1.SetArtifactScanningResponse, error) {
		if proposed := request.GetFileLimits(); proposed != nil {
			if request.GetMirrorUrl() != "" || request.GetArtifactMode() != "" || request.GetScanTimeoutSeconds() != 0 {
				return nil, errs.ErrInvalid
			}
			limits, err := server.service.SetFileLimits(ctx, p, mutation(request.GetMutation()), entity.FileLimits{
				FileSizeLimitMib: proposed.GetFileSizeLimitMib(),
			})
			if err != nil {
				return nil, err
			}
			return &controlplanev1.SetArtifactScanningResponse{FileLimits: castFileLimits(limits)}, nil
		}
		settings, err := server.service.UpdateArtifactScanning(ctx, p, mutation(request.GetMutation()), entity.ArtifactScanningSpec{
			MirrorURL: request.GetMirrorUrl(), ArtifactMode: request.GetArtifactMode(), ScanTimeoutSeconds: request.GetScanTimeoutSeconds(),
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
		Version: settings.Version, ObservedVersion: settings.ObservedVersion, AllowedMirrors: settings.Mirrors,
		ScannerStatus:     settings.Scanner.ScannerStatus,
		SignatureVersion:  settings.Scanner.SignatureVersion,
		SignatureTime:     settings.Scanner.SignatureTime,
		UpdaterStatus:     settings.Scanner.UpdaterStatus,
		UpdateAttempt:     settings.Scanner.UpdateAttempt,
		UpdateSuccess:     settings.Scanner.UpdateSuccess,
		UpdateNext:        settings.Scanner.UpdateNext,
		DownloadedVersion: settings.Scanner.DownloadedVersion,
	}
}

// castFileLimits exposes the exact persisted limits and the version required by the next update.
// castFileLimits передаёт сохранённые пределы и версию для следующего изменения.
func castFileLimits(limits entity.FileLimits) *controlplanev1.FileLimits {
	return &controlplanev1.FileLimits{FileSizeLimitMib: limits.FileSizeLimitMib, Version: limits.Version}
}
