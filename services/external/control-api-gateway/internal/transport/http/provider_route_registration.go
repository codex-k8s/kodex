package httptransport

import (
	"encoding/hex"
	"io"
	"net/http"
	"regexp"
	"strings"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/external/control-api-gateway/internal/transport/http/generated"
)

const (
	// providerRouteRegistrationBodyBytes keeps raw proposal forwarding within the owner-side limit.
	// providerRouteRegistrationBodyBytes ограничивает передачу заявки пределом владельца.
	providerRouteRegistrationBodyBytes = 65_536

	// providerRouteRegistrationResponseLimit bounds the number of receipts allowed in the list response.
	// providerRouteRegistrationResponseLimit ограничивает число квитанций в ответе списка.
	providerRouteRegistrationResponseLimit = 100
)

// providerRouteRegistrationRef validates an owner-issued registration locator without proving access.
// providerRouteRegistrationRef проверяет форму ссылки заявки владельца без подтверждения доступа.
var providerRouteRegistrationRef = regexp.MustCompile(`^preg_[A-Za-z0-9_-]{24}$`)

// ListProviderRouteRegistrations forwards an application-scoped read and validates the owner's public list.
// ListProviderRouteRegistrations передаёт чтение прикладного контура и проверяет публичный список владельца.
func (server *Server) ListProviderRouteRegistrations(w http.ResponseWriter, r *http.Request) {
	result, err := server.control.Query.ListProviderRouteRegistrations(r.Context(), &cp.ListProviderRouteRegistrationsRequest{})
	if err != nil {
		writeRPCProblem(w, err)
		return
	}
	if result == nil || len(result.GetItems()) > providerRouteRegistrationResponseLimit {
		writeLocalProblem(w, http.StatusBadGateway, "INVALID_UPSTREAM_RESPONSE", false)
		return
	}
	items := make([]generated.ProviderRouteRegistration, 0, len(result.GetItems()))
	seen := make(map[string]bool, len(result.GetItems()))
	for _, receipt := range result.GetItems() {
		item, ok := providerRouteRegistrationView(receipt)
		if !ok || seen[item.Ref] {
			writeLocalProblem(w, http.StatusBadGateway, "INVALID_UPSTREAM_RESPONSE", false)
			return
		}
		seen[item.Ref] = true
		items = append(items, item)
	}
	writeJSON(w, http.StatusOK, struct {
		Items []generated.ProviderRouteRegistration `json:"items"`
	}{Items: items})
}

// SubmitProviderRouteRegistration forwards the bounded original JSON, allowing the owner to reject
// duplicate keys, aliases and operator fields before canonicalizing the proposal.
// SubmitProviderRouteRegistration передаёт ограниченный исходный JSON. Владелец отклоняет
// повторы, неоднозначные ключи и поля оператора до канонизации заявки.
func (server *Server) SubmitProviderRouteRegistration(w http.ResponseWriter, r *http.Request, parameters generated.SubmitProviderRouteRegistrationParams) {
	mutation, ok := requireMutation(w, parameters.IdempotencyKey, "")
	if !ok {
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, providerRouteRegistrationBodyBytes))
	if err != nil || len(raw) == 0 {
		writeLocalProblem(w, http.StatusBadRequest, "INVALID_REQUEST", false)
		return
	}
	result, err := server.control.Command.SubmitProviderRouteRegistration(r.Context(), &cp.SubmitProviderRouteRegistrationRequest{
		Mutation: mutation, Registration: raw,
	})
	writeProviderRouteRegistration(w, http.StatusCreated, result.GetRegistration(), err, "")
}

// CancelProviderRouteRegistration forwards a single conditional cancellation to the owner.
// CancelProviderRouteRegistration передаёт владельцу одну условную отмену заявки.
func (server *Server) CancelProviderRouteRegistration(w http.ResponseWriter, r *http.Request, ref string, parameters generated.CancelProviderRouteRegistrationParams) {
	if !providerRouteRegistrationRef.MatchString(ref) || parameters.IfMatch == "" {
		writeLocalProblem(w, http.StatusBadRequest, "INVALID_REQUEST", false)
		return
	}
	mutation, ok := requireMutation(w, parameters.IdempotencyKey, parameters.IfMatch)
	if !ok {
		return
	}
	result, err := server.control.Command.CancelProviderRouteRegistration(r.Context(), &cp.CancelProviderRouteRegistrationRequest{Ref: ref, Mutation: mutation})
	writeProviderRouteRegistration(w, http.StatusOK, result.GetRegistration(), err, ref)
}

// writeProviderRouteRegistration preserves command errors and rejects mismatched owner receipts.
// writeProviderRouteRegistration сохраняет ошибки команды и отклоняет квитанцию другой заявки.
func writeProviderRouteRegistration(w http.ResponseWriter, statusCode int, receipt *cp.ProviderRouteRegistration, err error, expectedRef string) {
	if err != nil {
		writeRPCProblem(w, err)
		return
	}
	item, ok := providerRouteRegistrationView(receipt)
	if !ok || expectedRef != "" && item.Ref != expectedRef {
		writeLocalProblem(w, http.StatusBadGateway, "INVALID_UPSTREAM_RESPONSE", false)
		return
	}
	writeJSON(w, statusCode, generated.ProviderRouteRegistrationReceipt{Registration: item})
}

// providerRouteRegistrationView verifies the response shape without treating a receipt as route or
// credential authority. It preserves actual versions and timestamps for subsequent owner CAS.
// providerRouteRegistrationView проверяет форму ответа без превращения квитанции в сетевое
// полномочие или допуск к реквизитам. Версия и время остаются фактическими для условных операций.
func providerRouteRegistrationView(receipt *cp.ProviderRouteRegistration) (generated.ProviderRouteRegistration, bool) {
	var result generated.ProviderRouteRegistration
	if receipt == nil || !providerRouteRegistrationRef.MatchString(receipt.Ref) ||
		len(receipt.ProviderId) > 63 || !runtimecontract.ValidDNSLabel(receipt.ProviderId) ||
		receipt.DefinitionKey != (runtimecontract.ModelProviderConfiguration{ProviderID: receipt.ProviderId}).DefinitionKey() ||
		len(receipt.RegistrationSha256) != 64 || strings.ToLower(receipt.RegistrationSha256) != receipt.RegistrationSha256 ||
		receipt.Version < 1 || receipt.Version > 1<<53-1 || receipt.SubmittedAt == nil || receipt.UpdatedAt == nil ||
		receipt.SubmittedAt.CheckValid() != nil || receipt.UpdatedAt.CheckValid() != nil {
		return result, false
	}
	if _, err := hex.DecodeString(receipt.RegistrationSha256); err != nil {
		return result, false
	}
	state := generated.ProviderRouteRegistrationState(receipt.State)
	if !state.Valid() || receipt.UpdatedAt.AsTime().Before(receipt.SubmittedAt.AsTime()) {
		return result, false
	}
	result = generated.ProviderRouteRegistration{
		Ref: receipt.Ref, ProviderId: receipt.ProviderId, DefinitionKey: receipt.DefinitionKey,
		RegistrationSha256: receipt.RegistrationSha256, Version: receipt.Version, State: state,
		SubmittedAt: receipt.SubmittedAt.AsTime(), UpdatedAt: receipt.UpdatedAt.AsTime(),
	}
	if receipt.ProblemCode != "" {
		problem := generated.ProviderRouteRegistrationProblemCode(receipt.ProblemCode)
		if !problem.Valid() || receipt.State != "DECLINED" && receipt.State != "RECONCILIATION_REQUIRED" {
			return generated.ProviderRouteRegistration{}, false
		}
		result.ProblemCode = &problem
	}
	return result, true
}
