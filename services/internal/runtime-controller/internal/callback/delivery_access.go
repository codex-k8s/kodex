package callback

import (
	"context"
	"net/http"

	controlplanev1 "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// authorizeSessionDeliveries resolves a bound model or resume check using the exact current lease.
// authorizeSessionDeliveries проверяет запрос модели или возобновления через текущую точную аренду.
func (server *Server) authorizeSessionDeliveries(writer http.ResponseWriter, request *http.Request, leaseRef string) {
	input, ok := server.authorize(request, leaseRef)
	if !ok || !runtimecontract.HasSessionDeliveryCallbacks(input) {
		http.NotFound(writer, request)
		return
	}
	var access runtimecontract.SessionDeliveryAccessRequest
	if decode(request, &access, 8<<10) != nil || !access.Valid() {
		http.Error(writer, "invalid session delivery authorization", http.StatusBadRequest)
		return
	}
	if access.Purpose == "RESUME" && !input.WorkMessagePump {
		http.Error(writer, "session delivery authorization denied", http.StatusForbidden)
		return
	}
	ctx, cancel := context.WithTimeout(request.Context(), server.config.RequestTimeout)
	defer cancel()
	reply, err := server.control.Runtime.AuthorizeSessionDeliveries(ctx, &controlplanev1.AuthorizeSessionDeliveriesRequest{
		LeaseRef: input.LeaseRef, Fence: input.LeaseFence, Generation: input.LeaseGeneration,
		Purpose: access.Purpose, NativeIds: access.NativeIDs,
	})
	if err == nil && reply != nil {
		writer.WriteHeader(http.StatusNoContent)
		return
	}
	switch status.Code(err) {
	case codes.PermissionDenied, codes.NotFound, codes.FailedPrecondition, codes.Aborted:
		http.Error(writer, "session delivery authorization denied", http.StatusForbidden)
	default:
		http.Error(writer, "session delivery authorization is unavailable", http.StatusServiceUnavailable)
	}
}
