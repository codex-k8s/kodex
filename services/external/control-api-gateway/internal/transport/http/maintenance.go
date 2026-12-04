package httptransport

import (
	"net/http"

	controlplanev1 "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/services/external/control-api-gateway/internal/transport/http/generated"
)

// maintenanceBodyBytes bounds the request containing one boolean flag.
// maintenanceBodyBytes ограничивает тело запроса с одним логическим флагом.
const maintenanceBodyBytes = 256

// installationMaintenanceReason keeps the upstream admission error recognizable to clients.
// installationMaintenanceReason сохраняет для клиентов определённую причину отказа допуска.
const installationMaintenanceReason = "INSTALLATION_MAINTENANCE"

// SetMaintenanceMode forwards the explicit requested state and required OCC and replay pins.
// SetMaintenanceMode передаёт явный режим вместе с обязательной версией и ключом повтора.
func (server *Server) SetMaintenanceMode(w http.ResponseWriter, r *http.Request, parameters generated.SetMaintenanceModeParams) {
	r.Body = http.MaxBytesReader(w, r.Body, maintenanceBodyBytes)
	body, ok := decodeJSONWithLimit[generated.SetMaintenanceModeJSONRequestBody](w, r, maintenanceBodyBytes)
	if !ok {
		return
	}
	mutation, ok := requireMutation(w, parameters.IdempotencyKey, parameters.IfMatch)
	if !ok {
		return
	}
	if body.Enabled == nil || mutation.ExpectedVersion == nil || parameters.IdempotencyKey == "" {
		writeLocalProblem(w, http.StatusBadRequest, "INVALID_REQUEST", false)
		return
	}
	request := &controlplanev1.SetMaintenanceModeRequest{Mutation: mutation, Enabled: body.Enabled}
	response, err := server.control.Command.SetMaintenanceMode(r.Context(), request)
	writeRPCResult(w, http.StatusOK, response, err, "", "")
}
