package httptransport

import (
	"net/http"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/services/external/control-api-gateway/internal/transport/http/generated"
)

// ListSearchServices returns the owner's current installation snapshot without caching.
// ListSearchServices возвращает актуальное состояние служб установки без кеширования.
func (server *Server) ListSearchServices(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	result, err := server.control.Query.ListSearchServices(r.Context(), &cp.ListSearchServicesRequest{})
	writeReadRPCResult(w, result, err, "", "")
}

// SetSearchService forwards a bounded conditional command, never accepting a manifest or endpoint.
// SetSearchService передаёт ограниченную версионную команду без манифеста или адреса сервера.
func (server *Server) SetSearchService(w http.ResponseWriter, r *http.Request, params generated.SetSearchServiceParams) {
	const maximum = 1024
	r.Body = http.MaxBytesReader(w, r.Body, maximum)
	body, ok := decodeJSONWithLimit[generated.SetSearchServiceJSONRequestBody](w, r, maximum)
	if !ok {
		return
	}
	m, ok := requireMutation(w, params.IdempotencyKey, params.IfMatch)
	if !ok {
		return
	}
	if m.ExpectedVersion == nil || len(params.IdempotencyKey) < 8 || len(params.IdempotencyKey) > 128 || body.Enabled == nil || !body.Service.Valid() || len(body.Revision) != 64 {
		writeLocalProblem(w, http.StatusBadRequest, "INVALID_REQUEST", false)
		return
	}
	result, err := server.control.Command.SetSearchService(r.Context(), &cp.SetSearchServiceRequest{Mutation: m, Service: string(body.Service), Enabled: body.Enabled, Revision: body.Revision})
	writeRPCResult(w, http.StatusOK, result, err, "status", "")
}
