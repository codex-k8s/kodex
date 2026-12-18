package httptransport

import (
	"encoding/json"
	"io"
	"net/http"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/libs/go/internalrpcauth"
	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/external/control-api-gateway/internal/transport/http/generated"
)

// SetFileLimits submits a complete installation policy without reading or changing the optional antivirus configuration.
// SetFileLimits передаёт оба предела установки без чтения и изменения необязательной конфигурации антивируса.
func (server *Server) SetFileLimits(w http.ResponseWriter, r *http.Request, parameters generated.SetFileLimitsParams) {
	mutation, ok := requireMutation(w, parameters.IdempotencyKey, parameters.IfMatch)
	if !ok {
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1024))
	var body generated.SetFileLimitsJSONRequestBody
	var fields map[string]json.RawMessage
	if err != nil || internalrpcauth.DecodeStrictJSON(raw, &body) != nil || json.Unmarshal(raw, &fields) != nil ||
		len(fields) != 2 || fields["fileSizeLimitMib"] == nil || fields["deliverySizeLimitMib"] == nil ||
		mutation.ExpectedVersion == nil || parameters.IdempotencyKey == "" ||
		body.FileSizeLimitMib < 1 || body.FileSizeLimitMib > maximumArtifactBytes>>20 ||
		body.DeliverySizeLimitMib < 1 || body.DeliverySizeLimitMib > runtimecontract.MaximumSessionDeliveryAttachmentBytes>>20 {
		writeLocalProblem(w, http.StatusBadRequest, "INVALID_REQUEST", false)
		return
	}
	response, err := server.control.Command.SetArtifactScanning(r.Context(), &cp.SetArtifactScanningRequest{
		Mutation: mutation, FileLimits: &cp.SetFileLimitsRequest{FileSizeLimitMib: body.FileSizeLimitMib, DeliverySizeLimitMib: body.DeliverySizeLimitMib},
	})
	writeRPCResult(w, http.StatusOK, response, err, "fileLimits", "")
}
