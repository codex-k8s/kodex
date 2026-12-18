package httptransport

import (
	"net/http"

	controlplanev1 "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/services/external/control-api-gateway/internal/transport/http/generated"
)

// SetArtifactScanning forwards the typed proposal under an exact version and idempotency key.
// SetArtifactScanning передаёт предложение с ожидаемой версией и ключом идемпотентности.
func (server *Server) SetArtifactScanning(w http.ResponseWriter, r *http.Request, parameters generated.SetArtifactScanningParams) {
	const maximum = 1024
	r.Body = http.MaxBytesReader(w, r.Body, maximum)
	body, ok := decodeJSONWithLimit[generated.SetArtifactScanningJSONRequestBody](w, r, maximum)
	if !ok {
		return
	}
	mutation, ok := requireMutation(w, parameters.IdempotencyKey, parameters.IfMatch)
	if !ok {
		return
	}
	if mutation.ExpectedVersion == nil || parameters.IdempotencyKey == "" ||
		body.MirrorUrl == "" || !body.ArtifactMode.Valid() || body.ScanTimeoutSeconds < 1 || body.ScanTimeoutSeconds > 60 {
		writeLocalProblem(w, http.StatusBadRequest, "INVALID_REQUEST", false)
		return
	}
	response, err := server.control.Command.SetArtifactScanning(r.Context(), &controlplanev1.SetArtifactScanningRequest{
		Mutation: mutation, MirrorUrl: body.MirrorUrl, ArtifactMode: string(body.ArtifactMode), ScanTimeoutSeconds: int32(body.ScanTimeoutSeconds),
	})
	writeRPCResult(w, http.StatusOK, response, err, "settings", "")
}
