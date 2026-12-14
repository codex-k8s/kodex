package grpc

import (
	"context"

	controlplanev1 "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// AuthorizeRuntimeWebRead returns only an empty success for a currently authorized GET target.
// AuthorizeRuntimeWebRead возвращает только пустой успех для доступного в данный момент GET.
func (server *Server) AuthorizeRuntimeWebRead(ctx context.Context, request *controlplanev1.AuthorizeRuntimeWebReadRequest) (*controlplanev1.AuthorizeRuntimeWebReadResponse, error) {
	return principalResponse(ctx, controlplanev1.RuntimeWorkService_AuthorizeRuntimeWebRead_FullMethodName, principal, func(actor value.Principal) (*controlplanev1.AuthorizeRuntimeWebReadResponse, error) {
		lease := command.LeaseInput{LeaseRef: request.GetLeaseRef(), Fence: request.GetFence(), Generation: request.GetGeneration()}
		if err := server.service.AuthorizeRuntimeWebRead(ctx, actor, lease, request.GetRuntimeRevisionDigest(), request.GetUrl()); err != nil {
			return nil, err
		}
		return &controlplanev1.AuthorizeRuntimeWebReadResponse{}, nil
	})
}
