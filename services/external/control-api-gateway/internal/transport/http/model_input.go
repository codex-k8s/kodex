package httptransport

import (
	nethttp "net/http"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/services/external/control-api-gateway/internal/transport/http/generated"
)

// GetRunModelInputs forwards one protected diagnostic read with cache storage disabled on every response path.
// GetRunModelInputs передаёт одно защищённое чтение с запретом кеширования на каждом пути ответа.
func (server *Server) GetRunModelInputs(w nethttp.ResponseWriter, r *nethttp.Request, ref generated.RunRef, p generated.GetRunModelInputsParams) {
	w.Header().Set("Cache-Control", "no-store")
	request := &cp.GetRunModelInputsRequest{RunRef: ref, Formed: boolValue(p.Formed)}
	if p.RequestRef != nil {
		request.RequestRef = *p.RequestRef
	}
	if p.PartIndex != nil {
		request.PartIndex = *p.PartIndex
	}
	if p.Offset != nil {
		request.Offset = *p.Offset
	}
	response, err := server.control.Query.GetRunModelInputs(r.Context(), request)
	if err != nil {
		writeRPCProblem(w, err)
		return
	}
	value, err := messageMap(response)
	if err != nil {
		writeLocalProblem(w, nethttp.StatusInternalServerError, "INTERNAL", false)
		return
	}
	if _, ok := value["items"]; !ok || value["items"] == nil {
		value["items"] = []any{}
	}
	value["hasMore"] = response.GetHasMore()
	if response.Selected != nil {
		value["partIndex"] = response.GetPartIndex()
	}
	w.Header().Set("Content-Type", "application/json")
	_ = jsonEncoder(w).Encode(value)
}
