package httptransport

import (
	"encoding/json"
	"net/http"
	"regexp"
	"strconv"
	"time"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/services/external/control-api-gateway/internal/transport/http/generated"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

// providerModelOfferReference checks the single owner-issued prefix and bounds the browser locator.
// providerModelOfferReference проверяет префикс владельца и ограничивает браузерный локатор.
var providerModelOfferReference = regexp.MustCompile(`^moffer_[A-Za-z0-9_-]{1,80}$`)

// ListProviderModelOffers forwards the exact account filter and retains the owner-computed edit decision.
// ListProviderModelOffers передаёт точный аккаунт и сохраняет вычисленное владельцем решение о редактировании.
func (server *Server) ListProviderModelOffers(w http.ResponseWriter, r *http.Request, ref generated.ProviderAccountRef) {
	result, err := server.control.Query.ListProviderModelOffers(r.Context(), &cp.ListProviderModelOffersRequest{AccountRef: ref})
	if err != nil {
		writeRPCProblem(w, err)
		return
	}
	if result == nil || len(result.Items) > 128 {
		writeLocalProblem(w, http.StatusBadGateway, "INVALID_UPSTREAM_RESPONSE", false)
		return
	}
	seen := make(map[string]bool, len(result.Items))
	for _, offer := range result.Items {
		if !validProviderModelOfferResponse(offer, ref) || seen[offer.Ref] {
			writeLocalProblem(w, http.StatusBadGateway, "INVALID_UPSTREAM_RESPONSE", false)
			return
		}
		seen[offer.Ref] = true
	}
	writeProviderModelOfferJSON(w, http.StatusOK, result)
}

// CreateProviderModelOffer preserves the exact idempotency key and receives the persisted offer from its owner.
// CreateProviderModelOffer сохраняет точный ключ идемпотентности и получает сохранённое предложение у владельца.
func (server *Server) CreateProviderModelOffer(w http.ResponseWriter, r *http.Request, ref generated.ProviderAccountRef, parameters generated.CreateProviderModelOfferParams) {
	body, ok := decodeJSONWithLimit[generated.CreateProviderModelOfferJSONRequestBody](w, r, 32<<10)
	if !ok {
		return
	}
	mutation, ok := requireMutation(w, parameters.IdempotencyKey, "")
	if !ok {
		return
	}
	spec, ok := decodeProviderModelOfferSpec(w, body.Spec)
	if !ok {
		return
	}
	result, err := server.control.Command.CreateProviderModelOffer(r.Context(), &cp.CreateProviderModelOfferRequest{
		AccountRef: ref, Mutation: mutation, ModelId: body.ModelId, Plan: body.Plan, Spec: spec,
		CatalogProviderId: stringValue(body.CatalogProviderId), CatalogDigest: stringValue(body.CatalogDigest),
	})
	writeProviderModelOffer(w, http.StatusCreated, result.GetOffer(), err, ref, "")
}

// UpdateProviderModelOffer forwards If-Match and authorizes no account lifecycle or route changes.
// UpdateProviderModelOffer передаёт If-Match и не предоставляет прав на маршрут или жизненный цикл аккаунта.
func (server *Server) UpdateProviderModelOffer(w http.ResponseWriter, r *http.Request, ref generated.ProviderAccountRef, offerRef string, parameters generated.UpdateProviderModelOfferParams) {
	body, ok := decodeJSONWithLimit[generated.UpdateProviderModelOfferJSONRequestBody](w, r, 32<<10)
	if !ok {
		return
	}
	mutation, ok := requireMutation(w, parameters.IdempotencyKey, parameters.IfMatch)
	if !ok {
		return
	}
	if mutation.ExpectedVersion == nil || !providerModelOfferReference.MatchString(offerRef) {
		writeLocalProblem(w, http.StatusBadRequest, "INVALID_REQUEST", false)
		return
	}
	spec, ok := decodeProviderModelOfferSpec(w, body.Spec)
	if !ok {
		return
	}
	result, err := server.control.Command.UpdateProviderModelOffer(r.Context(), &cp.UpdateProviderModelOfferRequest{
		AccountRef: ref, Mutation: mutation, OfferRef: offerRef, Spec: spec, Archived: body.Archived,
	})
	writeProviderModelOffer(w, http.StatusOK, result.GetOffer(), err, ref, offerRef)
}

// decodeProviderModelOfferSpec maps the closed generated JSON shape while retaining unknown token limits.
// decodeProviderModelOfferSpec преобразует закрытую сгенерированную форму и сохраняет неизвестные лимиты.
func decodeProviderModelOfferSpec(w http.ResponseWriter, input generated.ProviderModelOfferSpec) (*cp.ProviderModelOfferSpec, bool) {
	raw, err := json.Marshal(input)
	result := &cp.ProviderModelOfferSpec{}
	if err != nil || protojson.Unmarshal(raw, result) != nil {
		writeLocalProblem(w, http.StatusBadRequest, "INVALID_REQUEST", false)
		return nil, false
	}
	return result, true
}

// validProviderModelOfferResponse checks exact identity and bounded pricing terms before writing a public snapshot.
// validProviderModelOfferResponse сверяет точную идентичность и ограниченные ставки до выдачи публичного снимка.
func validProviderModelOfferResponse(offer *cp.ProviderModelOffer, account string) bool {
	if offer == nil || offer.AccountRef != account || !providerModelOfferReference.MatchString(offer.Ref) || offer.Version < 1 ||
		!boundedModelText(offer.ProviderDefinitionKey, 96) || !boundedModelText(offer.ModelId, 256) || !boundedModelText(offer.Plan, 64) ||
		(offer.CatalogProviderId == "") != (offer.CatalogDigest == "") || offer.CatalogDigest != "" && !validManagedDigest(offer.CatalogDigest) ||
		offer.Spec == nil || !boundedModelText(offer.Spec.Title, 160) || len(offer.Spec.Tariffs) > 64 {
		return false
	}
	if _, err := time.Parse(time.RFC3339Nano, offer.CreatedAt); err != nil {
		return false
	}
	for _, tariff := range offer.Spec.Tariffs {
		if !validModelDiscoveryTariff(tariff) {
			return false
		}
	}
	return true
}

// writeProviderModelOffer returns the owner receipt with a revision-specific ETag.
// writeProviderModelOffer возвращает квитанцию владельца с ETag конкретной редакции.
func writeProviderModelOffer(w http.ResponseWriter, statusCode int, offer *cp.ProviderModelOffer, err error, accountRef, offerRef string) {
	if err != nil {
		writeRPCProblem(w, err)
		return
	}
	if !validProviderModelOfferResponse(offer, accountRef) || offerRef != "" && offer.Ref != offerRef {
		writeLocalProblem(w, http.StatusBadGateway, "INVALID_UPSTREAM_RESPONSE", false)
		return
	}
	w.Header().Set("ETag", strconv.Quote(strconv.FormatInt(int64(offer.Version), 10)))
	writeProviderModelOfferJSON(w, statusCode, offer)
}

// writeProviderModelOfferJSON emits explicit empty arrays and false values but preserves unknown optional numbers.
// writeProviderModelOfferJSON сохраняет явные пустые массивы и false, а необязательные числа могут остаться неизвестными.
func writeProviderModelOfferJSON(w http.ResponseWriter, statusCode int, message proto.Message) {
	raw, err := (protojson.MarshalOptions{EmitUnpopulated: true}).Marshal(message)
	if err != nil {
		writeLocalProblem(w, http.StatusBadGateway, "INVALID_UPSTREAM_RESPONSE", false)
		return
	}
	writeJSON(w, statusCode, json.RawMessage(raw))
}
