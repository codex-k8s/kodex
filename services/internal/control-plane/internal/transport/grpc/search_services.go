package grpc

import (
	"context"
	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// ListSearchServices binds the installation status query to its exact authenticated RPC.
// ListSearchServices привязывает просмотр служб установки к точному проверенному RPC.
func (server *Server) ListSearchServices(ctx context.Context, _ *cp.ListSearchServicesRequest) (*cp.ListSearchServicesResponse, error) {
	return queryResponse(ctx, cp.PlatformQueryService_ListSearchServices_FullMethodName, func(p value.Principal) (*cp.ListSearchServicesResponse, error) {
		items, err := server.service.ListSearchServices(ctx, p)
		if err != nil {
			return nil, err
		}
		return &cp.ListSearchServicesResponse{Items: castResponseItems(items, castSearchService)}, nil
	})
}

// SetSearchService requires an explicit binary target and forwards only the conditional intent.
// SetSearchService требует явную цель и передаёт только версионное намерение.
func (server *Server) SetSearchService(ctx context.Context, req *cp.SetSearchServiceRequest) (*cp.SetSearchServiceResponse, error) {
	return queryResponse(ctx, cp.PlatformCommandService_SetSearchService_FullMethodName, func(p value.Principal) (*cp.SetSearchServiceResponse, error) {
		if req == nil || req.Enabled == nil {
			return nil, errs.ErrInvalid
		}
		item, err := server.service.SetSearchService(ctx, p, mutation(req.Mutation), entity.SearchServiceChange{Service: req.Service, Revision: req.Revision, Enabled: req.GetEnabled()})
		if err != nil {
			return nil, err
		}
		return &cp.SetSearchServiceResponse{Status: castSearchService(item)}, nil
	})
}

// castSearchService projects public state without Kubernetes metadata or secrets.
// castSearchService передаёт состояние без метаданных Kubernetes и секретов.
func castSearchService(s entity.SearchServiceStatus) *cp.SearchServiceStatus {
	return &cp.SearchServiceStatus{Service: s.Service, State: s.State, Revision: s.Revision, Version: s.Version}
}
