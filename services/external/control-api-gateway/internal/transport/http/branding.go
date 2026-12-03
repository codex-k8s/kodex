package httptransport

import (
	"encoding/json"
	"net/http"
	"strconv"

	controlplanev1 "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	generated "github.com/codex-k8s/kodex/services/external/control-api-gateway/internal/transport/http/generated"
)

// brandingBodyBytes bounds JSON and base64 overhead before the owner validates the actual image.
// brandingBodyBytes ограничивает объём JSON и накладных расходов base64 до проверки файла владельцем.
const brandingBodyBytes = 360 << 10

// GetBranding publishes the actor-scoped presentation settings without translating names as enum values.
// GetBranding возвращает оформление по области субъекта и сохраняет название без преобразования в enum.
func (server *Server) GetBranding(w http.ResponseWriter, r *http.Request) {
	response, err := server.control.Query.GetBranding(r.Context(), &controlplanev1.GetBrandingRequest{})
	if err != nil {
		writeRPCProblem(w, err)
		return
	}
	branding := response.GetBranding()
	version := branding.GetVersion()
	if version < 1 || version > maximumSafeJSONInteger {
		writeLocalProblem(w, http.StatusBadGateway, "INVALID_UPSTREAM_RESPONSE", false)
		return
	}
	result := generated.Branding{DisplayName: &branding.DisplayName, CanEdit: &branding.CanEdit, Version: version}
	if len(branding.LogoPng) > 0 {
		result.LogoPng = &branding.LogoPng
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("ETag", strconv.Quote(strconv.FormatInt(version, 10)))
	_ = json.NewEncoder(w).Encode(result)
}

// UpdateBranding sends the bounded replacement and required version/idempotency headers to the organization owner.
// UpdateBranding передаёт ограниченное новое оформление, ожидаемую версию и ключ повтора владельцу организации.
func (server *Server) UpdateBranding(w http.ResponseWriter, r *http.Request, parameters generated.UpdateBrandingParams) {
	r.Body = http.MaxBytesReader(w, r.Body, brandingBodyBytes)
	body, ok := decodeJSONWithLimit[generated.UpdateBrandingJSONRequestBody](w, r, brandingBodyBytes)
	if !ok {
		return
	}
	m, ok := requireMutation(w, parameters.IdempotencyKey, parameters.IfMatch)
	if !ok {
		return
	}
	if m.ExpectedVersion == nil || parameters.IdempotencyKey == "" {
		writeLocalProblem(w, http.StatusBadRequest, "INVALID_REQUEST", false)
		return
	}
	request := &controlplanev1.UpdateBrandingRequest{Mutation: m, DisplayName: stringValue(body.DisplayName)}
	if body.LogoImage != nil {
		request.LogoImage = *body.LogoImage
	}
	response, err := server.control.Command.UpdateBranding(r.Context(), request)
	writeRPCResult(w, http.StatusOK, response, err, "", "")
}
