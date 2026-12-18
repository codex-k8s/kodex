package httptransport

import (
	"encoding/json"
	"io"
	"net/http"

	controlplanev1 "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/libs/go/internalrpcauth"
	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/external/control-api-gateway/internal/transport/http/generated"
)

// SetArtifactScanning forwards the typed proposal under an exact version and idempotency key.
// SetArtifactScanning передаёт предложение с ожидаемой версией и ключом идемпотентности.
func (server *Server) SetArtifactScanning(w http.ResponseWriter, r *http.Request, parameters generated.SetArtifactScanningParams) {
	// maximum bounds the entire proposal including optional limits and mirror URL.
	// maximum ограничивает всё предложение с необязательными пределами и адресом зеркала.
	const maximum = 1024
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maximum))
	var body generated.SetArtifactScanningJSONRequestBody
	var fields map[string]json.RawMessage
	if err != nil || internalrpcauth.DecodeStrictJSON(raw, &body) != nil || json.Unmarshal(raw, &fields) != nil {
		writeLocalProblem(w, http.StatusBadRequest, "INVALID_REQUEST", false)
		return
	}
	for name, value := range fields {
		switch name {
		case "fileSizeLimitMib", "deliverySizeLimitMib", "mirrorUrl", "artifactMode", "scanTimeoutSeconds":
			if string(value) != "null" {
				continue
			}
		}
		writeLocalProblem(w, http.StatusBadRequest, "INVALID_REQUEST", false)
		return
	}
	mutation, ok := requireMutation(w, parameters.IdempotencyKey, parameters.IfMatch)
	if !ok {
		return
	}
	if mutation.ExpectedVersion == nil || parameters.IdempotencyKey == "" ||
		body.MirrorUrl == "" || !body.ArtifactMode.Valid() || body.ScanTimeoutSeconds < 1 || body.ScanTimeoutSeconds > 60 ||
		body.FileSizeLimitMib != nil && (*body.FileSizeLimitMib < 1 || *body.FileSizeLimitMib > maximumArtifactBytes>>20) ||
		body.DeliverySizeLimitMib != nil && (*body.DeliverySizeLimitMib < 1 || *body.DeliverySizeLimitMib > runtimecontract.MaximumSessionDeliveryAttachmentBytes>>20) {
		writeLocalProblem(w, http.StatusBadRequest, "INVALID_REQUEST", false)
		return
	}
	command := &controlplanev1.SetArtifactScanningRequest{
		Mutation: mutation, MirrorUrl: body.MirrorUrl, ArtifactMode: string(body.ArtifactMode), ScanTimeoutSeconds: int32(body.ScanTimeoutSeconds),
	}
	if body.FileSizeLimitMib != nil {
		command.FileSizeLimitMib = *body.FileSizeLimitMib
	}
	if body.DeliverySizeLimitMib != nil {
		command.DeliverySizeLimitMib = *body.DeliverySizeLimitMib
	}
	response, err := server.control.Command.SetArtifactScanning(r.Context(), command)
	writeRPCResult(w, http.StatusOK, response, err, "settings", "")
}
