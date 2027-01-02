package httptransport

import (
	"net/http"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/services/external/control-api-gateway/internal/transport/http/generated"
)

// GetRunNodeRetry verifies exact response pins and classification before exposing the current owner decision.
// GetRunNodeRetry сверяет узел и классификацию ответа до выдачи текущего решения владельца.
func (server *Server) GetRunNodeRetry(w http.ResponseWriter, r *http.Request, root generated.RunRef, node generated.OpaqueRef) {
	response, err := server.control.Query.GetRunNodeRetry(r.Context(), &cp.GetRunNodeRetryRequest{RunRef: root, NodeRef: node})
	if err != nil {
		writeRPCProblem(w, err)
		return
	}
	view := generated.RunNodeRetry{RunRef: response.GetRunRef(), NodeRef: response.GetNodeRef(), NodeVersion: response.GetNodeVersion(), Allowed: response.GetAllowed(),
		EffectState: generated.RunNodeRetryEffectState(response.GetEffectState()), FailurePhase: generated.RunNodeRetryFailurePhase(response.GetFailurePhase()), RetryDisposition: generated.RunNodeRetryRetryDisposition(response.GetRetryDisposition())}
	if view.RunRef != root || view.NodeRef != node || view.NodeVersion <= 0 || view.NodeVersion > 1<<53-1 || !view.EffectState.Valid() || !view.FailurePhase.Valid() || !view.RetryDisposition.Valid() || view.Allowed && view.RetryDisposition != "REVIEW_REQUIRED" {
		writeLocalProblem(w, http.StatusBadGateway, "INVALID_UPSTREAM_RESPONSE", false)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, view)
}

// RetryRunNode dispatches only an explicit review of the selected failed node, with its own OCC version.
// RetryRunNode передаёт только явное подтверждение сверки выбранного сбойного узла с его версией.
func (server *Server) RetryRunNode(w http.ResponseWriter, r *http.Request, root generated.RunRef, node generated.OpaqueRef, p generated.RetryRunNodeParams) {
	body, m, ok := decodeMutationBody[generated.RetryRunNodeInput](w, r, p.IdempotencyKey, p.IfMatch)
	if !ok {
		return
	}
	if !body.EffectsReviewed {
		writeLocalProblem(w, http.StatusBadRequest, "INVALID_REQUEST", false)
		return
	}
	response, err := server.control.Command.RetryRunNode(r.Context(), &cp.RetryRunNodeRequest{Mutation: m, RunRef: root, NodeRef: node, EffectsReviewed: true})
	writeRPCResult(w, http.StatusOK, response, err, "", "")
}
