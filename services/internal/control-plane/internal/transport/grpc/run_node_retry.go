package grpc

import (
	"context"

	pb "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// GetRunNodeRetry returns the permitted retry decision without the original failure details.
// GetRunNodeRetry возвращает допустимое решение о повторе без подробностей исходного сбоя.
func (server *Server) GetRunNodeRetry(ctx context.Context, r *pb.GetRunNodeRetryRequest) (*pb.GetRunNodeRetryResponse, error) {
	return queryResponse(ctx, pb.PlatformQueryService_GetRunNodeRetry_FullMethodName, func(p value.Principal) (*pb.GetRunNodeRetryResponse, error) {
		v, err := server.service.GetRunNodeRetry(ctx, p, r.GetRunRef(), r.GetNodeRef())
		if err != nil {
			return nil, err
		}
		return &pb.GetRunNodeRetryResponse{RunRef: v.RunRef, NodeRef: v.NodeRef, NodeVersion: v.NodeVersion, FailurePhase: v.FailurePhase, EffectState: v.EffectState, RetryDisposition: v.RetryDisposition, Allowed: v.Allowed}, nil
	})
}

// RetryRunNode preserves the failed node's version and the explicit confirmation in the owner command.
// RetryRunNode сохраняет версию неудачного узла и явное подтверждение в команде владельца.
func (server *Server) RetryRunNode(ctx context.Context, r *pb.RetryRunNodeRequest) (*pb.RetryRunNodeResponse, error) {
	return executeResponse(ctx, server.service, pb.PlatformCommandService_RetryRunNode_FullMethodName, command.RetryRunNode, r.GetMutation(), command.RunNodeRetryInput{RunRef: r.GetRunRef(), NodeRef: r.GetNodeRef(), EffectsReviewed: r.GetEffectsReviewed()}, func(v command.Result) *pb.RetryRunNodeResponse {
		return &pb.RetryRunNodeResponse{Run: castRun(*v.Run), Graph: castGraph(*v.Graph)}
	})
}
