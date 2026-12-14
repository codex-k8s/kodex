package grpc

import (
	"context"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/query"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// GetRunModelInputs maps an exact diagnostic page without exposing it through the run event RPC.
// GetRunModelInputs преобразует точную страницу диагностики, не выдавая её через RPC событий запуска.
func (server *Server) GetRunModelInputs(ctx context.Context, request *cp.GetRunModelInputsRequest) (*cp.GetRunModelInputsResponse, error) {
	return queryResponse(ctx, cp.PlatformQueryService_GetRunModelInputs_FullMethodName, func(principal value.Principal) (*cp.GetRunModelInputsResponse, error) {
		read, err := server.service.GetRunModelInputs(ctx, principal, query.ModelInputFilter{
			RunRef: request.GetRunRef(), RequestRef: request.GetRequestRef(), PartIndex: request.GetPartIndex(),
			Formed: request.GetFormed(), Offset: request.GetOffset(),
		})
		if err != nil {
			return nil, err
		}
		result := &cp.GetRunModelInputsResponse{HasMore: read.HasMore, Part: read.Part, PartIndex: read.PartIndex,
			Items: castResponseItems(read.Items, modelInputToProto)}
		if read.Selected != nil {
			result.Selected = modelInputToProto(*read.Selected)
		}
		return result, nil
	})
}

// modelInputToProto projects only the identifiers and accounting metadata allowed beside the snapshot.
// modelInputToProto выдаёт только идентификаторы и метаданные, допустимые рядом со снимком.
func modelInputToProto(value entity.ModelInputSnapshot) *cp.ModelInputSnapshot {
	return &cp.ModelInputSnapshot{RequestRef: value.RequestRef, Phase: value.Phase, Kind: value.Kind, Status: value.Status,
		OccurredAt: timestamppb.New(value.OccurredAt), RuntimeRevisionRef: value.RuntimeRevisionRef, SessionRef: value.SessionRef,
		TurnRef: value.TurnRef, Provider: value.Provider, Model: value.Model, PartCount: value.PartCount, TotalBytes: value.TotalBytes, Sha256: value.SHA256}
}
