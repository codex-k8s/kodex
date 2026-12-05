package httptransport

import (
	"net/http"

	controlplanev1 "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/services/external/control-api-gateway/internal/transport/http/generated"
)

// SetIntegrationOperationApprovals forwards explicit minimum policies to the authorized owner method with OCC and idempotency.
// SetIntegrationOperationApprovals передаёт явные минимальные режимы авторизованному владельцу с проверкой версии и идемпотентностью.
func (server *Server) SetIntegrationOperationApprovals(w http.ResponseWriter, r *http.Request, ref generated.ConnectionRef, params generated.SetIntegrationOperationApprovalsParams) {
	body, mutation, ok := decodeMutationBody[generated.IntegrationOperationApprovalSettings](w, r, params.IdempotencyKey, params.IfMatch)
	if !ok {
		return
	}
	settings, ok := integrationOperationApprovalSettings(w, body)
	if !ok {
		return
	}
	response, err := server.control.Command.SetIntegrationOperationApprovals(r.Context(), &controlplanev1.SetIntegrationOperationApprovalsRequest{
		Mutation: mutation, ConnectionRef: ref, Settings: settings,
	})
	writeRPCResult(w, http.StatusOK, response, err, "connection", "")
}

// integrationOperationApprovalSettings validates a present browser settings object before forwarding it to a typed owner operation.
// integrationOperationApprovalSettings проверяет переданный объект настроек браузера перед типизированной командой владельца.
func integrationOperationApprovalSettings(w http.ResponseWriter, body generated.IntegrationOperationApprovalSettings) (*controlplanev1.IntegrationOperationApprovalSettings, bool) {
	if body.MinimumPolicies == nil || len(body.MinimumPolicies) > 64 {
		writeLocalProblem(w, http.StatusBadRequest, "INVALID_REQUEST", false)
		return nil, false
	}
	settings := &controlplanev1.IntegrationOperationApprovalSettings{
		MinimumPolicies: make([]*controlplanev1.IntegrationOperationApprovalMinimum, 0, len(body.MinimumPolicies)),
	}
	for _, entry := range body.MinimumPolicies {
		minimum, known := controlplanev1.IntegrationApprovalPolicy_value["INTEGRATION_APPROVAL_POLICY_"+string(entry.Minimum)]
		if !known || minimum == 0 {
			writeLocalProblem(w, http.StatusBadRequest, "INVALID_REQUEST", false)
			return nil, false
		}
		settings.MinimumPolicies = append(settings.MinimumPolicies, &controlplanev1.IntegrationOperationApprovalMinimum{
			CapabilityKey: entry.CapabilityKey, Minimum: controlplanev1.IntegrationApprovalPolicy(minimum),
		})
	}
	return settings, true
}
