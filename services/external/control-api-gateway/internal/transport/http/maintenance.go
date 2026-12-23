package httptransport

import (
	"context"
	"net/http"
	"regexp"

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

// RequestInstallationBackup accepts a versioned offer without allowing the browser to supply operator parameters.
// RequestInstallationBackup принимает предложение с версией без передачи операторских параметров из браузера.
func (server *Server) RequestInstallationBackup(w http.ResponseWriter, r *http.Request, parameters generated.RequestInstallationBackupParams) {
	r.Body = http.MaxBytesReader(w, r.Body, maintenanceBodyBytes)
	body, ok := decodeJSONWithLimit[generated.RequestInstallationBackupJSONRequestBody](w, r, maintenanceBodyBytes)
	if !ok {
		return
	}
	mutation, ok := requireMutation(w, parameters.IdempotencyKey, parameters.IfMatch)
	if !ok {
		return
	}
	if mutation.ExpectedVersion == nil || parameters.IdempotencyKey == "" || len(body.TargetSha256) != 64 || (body.Action != "CREATE" && body.Action != "CREATE_AND_TEST" && body.Action != "TEST_LATEST") {
		writeLocalProblem(w, http.StatusBadRequest, "INVALID_REQUEST", false)
		return
	}
	request := &controlplanev1.RequestInstallationBackupRequest{MaintenanceFingerprint: maintenanceWindow(r), Mutation: mutation, Action: string(body.Action), TargetSha256: body.TargetSha256}
	response, err := server.control.Command.RequestInstallationBackup(r.Context(), request)
	writeRPCResult(w, http.StatusAccepted, response, err, "", "")
}

// RequestInstallationAvailability accepts a pinned plan and no caller-selected patch.
// RequestInstallationAvailability принимает отпечаток плана без изменений служб от клиента.
func (server *Server) RequestInstallationAvailability(w http.ResponseWriter, r *http.Request, parameters generated.RequestInstallationAvailabilityParams) {
	r.Body = http.MaxBytesReader(w, r.Body, maintenanceBodyBytes)
	body, ok := decodeJSONWithLimit[generated.RequestInstallationAvailabilityJSONRequestBody](w, r, maintenanceBodyBytes)
	if !ok {
		return
	}
	mutation, ok := requireMutation(w, parameters.IdempotencyKey, parameters.IfMatch)
	if !ok {
		return
	}
	if mutation.ExpectedVersion == nil || parameters.IdempotencyKey == "" || !validManagedDigest(body.PlanSha256) {
		writeLocalProblem(w, http.StatusBadRequest, "INVALID_REQUEST", false)
		return
	}
	request := &controlplanev1.RequestInstallationAvailabilityRequest{MaintenanceFingerprint: maintenanceWindow(r), Mutation: mutation, PlanSha256: body.PlanSha256}
	response, err := server.control.Command.RequestInstallationAvailability(r.Context(), request)
	writeRPCResult(w, http.StatusAccepted, response, err, "", "")
}

// windowKey marks only requests accepted by the isolated listener after route checks.
// windowKey отмечает только запросы выделенного слушателя, прошедшие сверку маршрута.
type windowKey struct{}

// windowPattern accepts one canonical projection. It conveys no authority.
// windowPattern допускает одну каноническую проекцию. Она не предоставляет полномочий.
var windowPattern = regexp.MustCompile("^[0-9a-f]{64}$")

// MaintenanceOnly admits exactly one read and two versioned writes before normal session checks.
// MaintenanceOnly допускает одно чтение и две версионные команды до штатных проверок сеанса.
func MaintenanceOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		stamp := ""
		switch r.Method + " " + r.RequestURI {
		case "GET /api/v1/administration":
		case "POST /api/v1/administration/backups", "POST /api/v1/administration/availability":
			values := r.Header.Values("X-Kodex-Maintenance-Window")
			if len(values) != 1 || !windowPattern.MatchString(values[0]) {
				writeLocalProblem(w, http.StatusForbidden, "FORBIDDEN", false)
				return
			}
			stamp = values[0]
		default:
			http.NotFound(w, r)
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), windowKey{}, stamp)))
	})
}

// maintenanceWindow supplies an additional constraint only for the separate listener.
// maintenanceWindow добавляет ограничение только для отдельного слушателя.
func maintenanceWindow(r *http.Request) string {
	value, _ := r.Context().Value(windowKey{}).(string)
	return value
}
