package grpc

import (
	"context"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// PreviewRunFileRead returns the requested, authorized file slice and repeats the run/event
// coordinates so the gateway can bind the response to the exact request.
// PreviewRunFileRead возвращает разрешённый фрагмент и повторяет ссылки запуска и события,
// чтобы шлюз мог связать ответ с точным запросом.
func (server *Server) PreviewRunFileRead(ctx context.Context, request *cp.PreviewRunFileReadRequest) (*cp.PreviewRunFileReadResponse, error) {
	return queryResponse(ctx, cp.PlatformQueryService_PreviewRunFileRead_FullMethodName, func(principal value.Principal) (*cp.PreviewRunFileReadResponse, error) {
		runRef, eventRef := request.GetRunRef(), request.GetEventRef()
		page, err := server.service.PreviewRunFileRead(ctx, principal, runRef, eventRef)
		if err != nil {
			return nil, err
		}
		return &cp.PreviewRunFileReadResponse{
			RunRef: runRef, EventRef: eventRef, FileName: page.FileName, FileRevision: page.Revision, Text: page.Text,
		}, nil
	})
}
