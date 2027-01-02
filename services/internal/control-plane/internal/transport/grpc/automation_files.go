package grpc

import (
	"context"
	"errors"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	pb "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// DownloadAutomationFile resolves the signed workload context and returns a single verified fragment.
// DownloadAutomationFile разрешает подписанный контекст сервиса и возвращает один проверенный фрагмент.
func (server *Server) DownloadAutomationFile(ctx context.Context, request *pb.DownloadAutomationFileRequest) (*pb.DownloadAutomationFileResponse, error) {
	p, err := principal(ctx, pb.InteractionWorkService_DownloadAutomationFile_FullMethodName)
	if err != nil {
		return nil, err
	}
	out, err := server.service.DownloadAutomationFile(ctx, p, value.AutomationFileRequest{DeliveryID: request.GetDeliveryId(), FileRef: request.GetFileRef(), Offset: request.GetOffset(), Limit: request.GetLimit(), Signature: readAutomationSignature(request.GetSignature())})
	if errors.Is(err, errs.ErrAutomationFileRange) {
		return nil, status.Error(codes.OutOfRange, errs.ErrAutomationFileRange.Error())
	}
	if err != nil {
		return nil, transportError(err)
	}
	return &pb.DownloadAutomationFileResponse{Content: out.Content, Size: out.Size, Sha256: out.SHA256, MediaType: out.MediaType}, nil
}
