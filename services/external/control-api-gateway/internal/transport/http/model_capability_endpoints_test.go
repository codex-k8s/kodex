package httptransport

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/libs/go/controlplaneclient"
	generated "github.com/codex-k8s/kodex/services/external/control-api-gateway/internal/transport/http/generated"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// modelCapabilityFixture builds one synthetic available model with two supported reasoning
// efforts, an allowed default and one eligible account, without consulting a live catalog.
// modelCapabilityFixture собирает синтетическую доступную модель с двумя reasoning effort,
// допустимым default и одним подходящим аккаунтом без чтения живого каталога.
func modelCapabilityFixture() *cp.ModelCapability {
	return &cp.ModelCapability{Id: "fixture-model", ProviderDefinitionKey: "openai-codex", ReasoningEfforts: []string{"low", "medium"}, DefaultReasoningEffort: "medium", Available: true, EligibleProviderAccountRefs: []string{"pacc_fixture01"}}
}

// modelCatalogFixture wraps the synthetic model in a catalog page with a matching lowercase
// digest/mcat_ revision pair and total one; account status is added explicitly by tests that
// require it.
// modelCatalogFixture оборачивает синтетическую модель в страницу каталога с согласованными
// digest/mcat_ revision нижнего регистра и total один; status аккаунта явно добавляют требующие
// его тесты.
func modelCatalogFixture() *cp.ListModelCapabilitiesResponse {
	digest := strings.Repeat("a", 64)
	return &cp.ListModelCapabilitiesResponse{Models: []*cp.ModelCapability{modelCapabilityFixture()}, Total: 1, CatalogDigest: digest, CatalogRevision: "mcat_" + digest}
}

// TestModelCapabilitiesExactTypedRoute checks the exact RPC method, provider/account/search/page
// filters and expected catalog pins, then verifies public effort ordering, provenance and no-store
// response headers.
// TestModelCapabilitiesExactTypedRoute проверяет точный RPC метод, provider/account/search/page
// фильтры и ожидаемые pins каталога, затем публичный порядок effort, provenance и заголовок
// no-store.
func TestModelCapabilitiesExactTypedRoute(t *testing.T) {
	response := modelCatalogFixture()
	response.CatalogStatus = runtimeCatalogStatusFixture()
	response.Total, response.Page = 7, &cp.PageInfo{NextPageToken: "opaque-next"}
	client := &catalogRPCRecorder{response: response}
	w := httptest.NewRecorder()
	catalogTestHandler(client).ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/model-capabilities?providerDefinitionKey=openai-codex&providerAccountRef=pacc_fixture01&query=model&pageSize=2&pageToken=opaque-first&expectedCatalogRevision="+response.CatalogRevision+"&expectedCatalogDigest="+response.CatalogDigest, nil))
	if w.Code != 200 || client.method != cp.PlatformQueryService_ListModelCapabilities_FullMethodName {
		t.Fatalf("unexpected route status %d", w.Code)
	}
	r := client.request.(*cp.ListModelCapabilitiesRequest)
	if r.ExpectedCatalogRevision != response.CatalogRevision || r.ExpectedCatalogDigest != response.CatalogDigest {
		t.Fatal("catalog pin lost")
	}
	if r.ProviderAccountRef != "pacc_fixture01" || r.ProviderDefinitionKey != "openai-codex" || r.Query != "model" || r.Page.PageSize != 2 || r.Page.PageToken != "opaque-first" {
		t.Fatal("model filters or cursor changed")
	}
	var result generated.ModelCapabilityPage
	if json.Unmarshal(w.Body.Bytes(), &result) != nil || result.Total != 7 || result.NextPageToken != "opaque-next" || len(result.Items) != 1 || result.Items[0].DefaultReasoningEffort != "medium" || result.Items[0].ReasoningEfforts[0] != "low" || !result.Items[0].Available || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("model capability readback changed")
	}
	if result.CatalogRevision != response.CatalogRevision || result.CatalogDigest != response.CatalogDigest {
		t.Fatal("catalog provenance lost")
	}
}

// TestModelCapabilitiesRejectMalformedInput proves missing/mismatched catalog pins and invalid
// provider/account/search/page selectors produce HTTP 400 before any owner request.
// TestModelCapabilitiesRejectMalformedInput доказывает HTTP 400 до запроса владельцу при неполных
// либо несовпадающих pins каталога и неверных provider/account/search/page selectors.
func TestModelCapabilitiesRejectMalformedInput(t *testing.T) {
	for _, query := range []string{"expectedCatalogRevision=", "expectedCatalogDigest=", "expectedCatalogRevision=mcat_" + strings.Repeat("a", 64), "expectedCatalogDigest=" + strings.Repeat("a", 64), "expectedCatalogRevision=mcat_" + strings.Repeat("a", 64) + "&expectedCatalogDigest=" + strings.Repeat("b", 64), "pageSize=0", "pageSize=101", "providerDefinitionKey=BAD", "providerAccountRef=prj_foreign01", "providerAccountRef=", "query=" + strings.Repeat("a", 201), "pageToken=" + strings.Repeat("x", 513)} {
		t.Run(query[:min(len(query), 32)], func(t *testing.T) {
			client := &catalogRPCRecorder{}
			w := httptest.NewRecorder()
			catalogTestHandler(client).ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/model-capabilities?"+query, nil))
			if w.Code != 400 || client.method != "" {
				t.Fatal("invalid model filter reached CP")
			}
		})
	}
}

// TestModelCapabilitiesRejectCorruptOwnerResponse mutates model provenance, default effort,
// account/provider identity, counts, cursor, duplicates and readiness fields and requires
// whole-response rejection with HTTP 502.
// TestModelCapabilitiesRejectCorruptOwnerResponse меняет provenance модели, default effort,
// account/provider identity, счётчики, cursor, дубликаты и readiness поля и требует отклонения
// всего ответа с HTTP 502.
func TestModelCapabilitiesRejectCorruptOwnerResponse(t *testing.T) {
	for name, mutate := range map[string]func(*cp.ListModelCapabilitiesResponse){
		"digest missing":    func(r *cp.ListModelCapabilitiesResponse) { r.CatalogDigest = "" },
		"digest malformed":  func(r *cp.ListModelCapabilitiesResponse) { r.CatalogDigest = strings.Repeat("A", 64) },
		"revision mismatch": func(r *cp.ListModelCapabilitiesResponse) { r.CatalogRevision = "mcat_" + strings.Repeat("b", 64) },
		"default":           func(r *cp.ListModelCapabilitiesResponse) { r.Models[0].DefaultReasoningEffort = "unknown" },
		"account": func(r *cp.ListModelCapabilitiesResponse) {
			r.Models[0].EligibleProviderAccountRefs = []string{"pacc_foreign01"}
		},
		"provider": func(r *cp.ListModelCapabilitiesResponse) { r.Models[0].ProviderDefinitionKey = "other" },
		"nil":      func(r *cp.ListModelCapabilitiesResponse) { r.Models[0] = nil },
		"total":    func(r *cp.ListModelCapabilitiesResponse) { r.Total = maximumSafeJSONInteger + 1 },
		"cursor": func(r *cp.ListModelCapabilitiesResponse) {
			r.Page = &cp.PageInfo{NextPageToken: strings.Repeat("x", 513)}
		},
		"duplicate": func(r *cp.ListModelCapabilitiesResponse) { r.Models = append(r.Models, r.Models[0]); r.Total = 2 },
		"readiness": func(r *cp.ListModelCapabilitiesResponse) { r.Models[0].ReadinessBlockers = []string{"BLOCKED"} },
		"efforts":   func(r *cp.ListModelCapabilitiesResponse) { r.Models[0].ReasoningEfforts = []string{"medium", "medium"} },
	} {
		t.Run(name, func(t *testing.T) {
			r := modelCatalogFixture()
			mutate(r)
			client := &catalogRPCRecorder{response: r}
			w := httptest.NewRecorder()
			catalogTestHandler(client).ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/model-capabilities?providerDefinitionKey=openai-codex&providerAccountRef=pacc_fixture01", nil))
			if w.Code != 502 {
				t.Fatalf("corrupt model accepted: %d", w.Code)
			}
		})
	}
}

// TestModelCapabilitiesDeniedAndEmpty checks safe HTTP mappings for owner RPC errors without
// private error details and preserves explicit empty items/zero total for an authorized empty
// catalog.
// TestModelCapabilitiesDeniedAndEmpty проверяет безопасное HTTP отображение ошибок RPC владельца
// без приватной диагностики и явные пустые items/нулевой total для разрешённого пустого каталога.
func TestModelCapabilitiesDeniedAndEmpty(t *testing.T) {
	for code, want := range map[codes.Code]int{codes.InvalidArgument: 400, codes.Aborted: 412, codes.Unauthenticated: 401, codes.PermissionDenied: 403, codes.NotFound: 404, codes.Unavailable: 503} {
		client := &catalogRPCRecorder{failure: status.Error(code, "private upstream detail")}
		w := httptest.NewRecorder()
		catalogTestHandler(client).ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/model-capabilities", nil))
		if w.Code != want || strings.Contains(w.Body.String(), "private upstream detail") {
			t.Fatal("unsafe model error mapping")
		}
	}
	response := modelCatalogFixture()
	response.Models, response.Total = nil, 0
	client := &catalogRPCRecorder{response: response}
	w := httptest.NewRecorder()
	catalogTestHandler(client).ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/model-capabilities", nil))
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"items":[]`) || !strings.Contains(w.Body.String(), `"total":0`) {
		t.Fatal("empty model page lost shape")
	}
}

// TestModelCapabilitiesRejectChangedExpectedSnapshot requires HTTP 502 when a well-formed owner
// catalog differs from the exact revision/digest requested by the client, proving the pin is
// checked after the RPC.
// TestModelCapabilitiesRejectChangedExpectedSnapshot требует HTTP 502 при корректном каталоге
// владельца, отличающемся от точных revision/digest клиента, подтверждая проверку pin после RPC.
func TestModelCapabilitiesRejectChangedExpectedSnapshot(t *testing.T) {
	client := &catalogRPCRecorder{response: modelCatalogFixture()}
	w := httptest.NewRecorder()
	digest := strings.Repeat("b", 64)
	catalogTestHandler(client).ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/model-capabilities?expectedCatalogRevision=mcat_"+digest+"&expectedCatalogDigest="+digest, nil))
	if w.Code != 502 || client.method != cp.PlatformQueryService_ListModelCapabilities_FullMethodName {
		t.Fatalf("changed expected snapshot accepted: %d", w.Code)
	}
}

// TestProviderDefinitionsModelZeroValues keeps unavailable model readiness explicit in
// provider-definition JSON, including false availability and an empty eligible-account array.
// TestProviderDefinitionsModelZeroValues сохраняет явную готовность недоступной модели в JSON
// provider definition, включая false доступности и пустой массив подходящих аккаунтов.
func TestProviderDefinitionsModelZeroValues(t *testing.T) {
	model := modelCapabilityFixture()
	model.Available, model.EligibleProviderAccountRefs = false, nil
	model.ReadinessBlockers = []string{"ELIGIBLE_PROVIDER_ACCOUNT_MISSING"}
	client := &catalogRPCRecorder{response: &cp.ListProviderDefinitionsResponse{Definitions: []*cp.ProviderDefinition{{Key: "openai-codex", Models: []*cp.ModelCapability{model}}}}}
	w := httptest.NewRecorder()
	catalogTestHandler(client).ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/provider-definitions", nil))
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"available":false`) || !strings.Contains(w.Body.String(), `"eligibleProviderAccountRefs":[]`) || !strings.Contains(w.Body.String(), `"models":[`) {
		t.Fatal("provider model readiness lost")
	}
}

// TestProviderDefinitionsModelProbeCapability projects the producer's capability verbatim.
// A key shared by both responses cannot turn an unavailable probe into an available one.
// TestProviderDefinitionsModelProbeCapability передаёт признак владельца без переопределения.
// Одинаковый ключ в обоих ответах не превращает недоступную проверку в доступную.
func TestProviderDefinitionsModelProbeCapability(t *testing.T) {
	for _, available := range []bool{false, true} {
		client := &catalogRPCRecorder{response: &cp.ListProviderDefinitionsResponse{
			Definitions: []*cp.ProviderDefinition{{Key: "opencode-openai", Available: true, ModelProbeAvailable: available}},
		}}
		w := httptest.NewRecorder()
		catalogTestHandler(client).ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/provider-definitions?query=opencode-openai", nil))
		var body generated.ProviderDefinitionPage
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &body) != nil || len(body.Items) != 1 {
			t.Fatalf("provider definition probe response is invalid: HTTP %d", w.Code)
		}
		flag := body.Items[0].ModelProbeAvailable
		if (flag != nil && *flag) != available {
			t.Fatal("gateway changed the provider model probe capability")
		}
	}
}

// TestProviderDefinitionsRegistrationFingerprint verifies optional active fingerprints survive the public projection and malformed upstream fields fail closed.
// TestProviderDefinitionsRegistrationFingerprint проверяет, что необязательный отпечаток действующего профиля проходит публичную проекцию, а неверные поля отклоняются.
func TestProviderDefinitionsRegistrationFingerprint(t *testing.T) {
	fingerprint := strings.Repeat("a", 64)
	for _, test := range []struct {
		name        string
		available   bool
		fingerprint string
		status      int
	}{
		{name: "active matchable profile", available: true, fingerprint: fingerprint, status: http.StatusOK},
		{name: "active profile without registration", available: true, status: http.StatusOK},
		{name: "malformed fingerprint", available: true, fingerprint: strings.Repeat("A", 64), status: http.StatusBadGateway},
		{name: "disabled profile with fingerprint", fingerprint: fingerprint, status: http.StatusBadGateway},
	} {
		t.Run(test.name, func(t *testing.T) {
			client := &catalogRPCRecorder{response: &cp.ListProviderDefinitionsResponse{
				Definitions: []*cp.ProviderDefinition{{Key: "opencode-fixture", Available: test.available, RegistrationSha256: test.fingerprint}},
			}}
			w := httptest.NewRecorder()
			catalogTestHandler(client).ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/provider-definitions?query=opencode-fixture", nil))
			if w.Code != test.status {
				t.Fatalf("provider definition response: got HTTP %d, want %d", w.Code, test.status)
			}
			if w.Code != http.StatusOK {
				if strings.Contains(w.Body.String(), test.fingerprint) {
					t.Fatal("rejected fingerprint was serialized")
				}
				return
			}
			var body generated.ProviderDefinitionPage
			if json.Unmarshal(w.Body.Bytes(), &body) != nil || len(body.Items) != 1 || stringValue(body.Items[0].RegistrationSha256) != test.fingerprint ||
				(body.Items[0].RegistrationSha256 == nil) != (test.fingerprint == "") || w.Header().Get("Cache-Control") != "no-store" {
				t.Fatal("active fingerprint changed or omission was lost")
			}
		})
	}
}

// TestCreateProviderAccountRegistrationFingerprint verifies the gateway forwards the original pin and idempotency key and preserves owner stale-state semantics.
// TestCreateProviderAccountRegistrationFingerprint проверяет передачу исходного отпечатка и ключа идемпотентности и сохранение отказа при устаревшем состоянии.
func TestCreateProviderAccountRegistrationFingerprint(t *testing.T) {
	fingerprint := strings.Repeat("a", 64)
	for _, test := range []struct {
		name    string
		field   string
		pin     string
		status  int
		problem string
	}{
		{name: "bound", field: `,"expectedRegistrationSha256":"` + fingerprint + `"`, pin: fingerprint, status: http.StatusPreconditionFailed, problem: "VERSION_OR_STATE_CONFLICT"},
		{name: "ordinary", status: http.StatusPreconditionFailed, problem: "VERSION_OR_STATE_CONFLICT"},
		{name: "explicit empty", field: `,"expectedRegistrationSha256":""`, status: http.StatusBadRequest, problem: "INVALID_REQUEST"},
		{name: "invalid hex", field: `,"expectedRegistrationSha256":"` + strings.Repeat("g", 64) + `"`, status: http.StatusBadRequest, problem: "INVALID_REQUEST"},
	} {
		t.Run(test.name, func(t *testing.T) {
			client := &catalogRPCRecorder{failure: status.Error(codes.Aborted, "stale fixture state")}
			handler := generated.Handler(&Server{control: &controlplaneclient.Client{Command: cp.NewPlatformCommandServiceClient(client)}})
			request := httptest.NewRequest(http.MethodPost, "/api/v1/provider-accounts", strings.NewReader(`{"definitionKey":"opencode-fixture","name":"Fixture"`+test.field+`}`))
			request.Header.Set("Content-Type", "application/json")
			request.Header.Set("Idempotency-Key", "registration-fixture")
			request.Header.Set("X-CSRF-Token", "fixture-csrf")
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, request)
			if w.Code != test.status || !strings.Contains(w.Body.String(), test.problem) {
				t.Fatalf("provider account response: got HTTP %d, want %d and %s", w.Code, test.status, test.problem)
			}
			if test.status == http.StatusBadRequest {
				if client.request != nil {
					t.Fatal("malformed fingerprint reached the owner")
				}
				return
			}
			forwarded, ok := client.request.(*cp.CreateProviderAccountRequest)
			if !ok || client.method != cp.PlatformCommandService_CreateProviderAccount_FullMethodName || forwarded.GetDefinitionKey() != "opencode-fixture" ||
				forwarded.GetExpectedRegistrationSha256() != test.pin || forwarded.GetMutation().GetIdempotencyKey() != "registration-fixture" {
				t.Fatal("owner request lost the registration binding")
			}
		})
	}
}

// TestProviderDefinitionsLocalMetadata preserves bounded provider claims without manufacturing absent limits.
// TestProviderDefinitionsLocalMetadata сохраняет проверенные характеристики без подстановки отсутствующих лимитов.
func TestProviderDefinitionsLocalMetadata(t *testing.T) {
	model := modelCapabilityFixture()
	model.ProviderDefinitionKey = "opencode-lan"
	window := int32(32768)
	model.ContextWindowTokens = &window
	model.InputModalities = []string{"image", "text"}
	client := &catalogRPCRecorder{response: &cp.ListProviderDefinitionsResponse{
		Definitions: []*cp.ProviderDefinition{{Key: model.ProviderDefinitionKey, Available: true, LocalHttp: true, Models: []*cp.ModelCapability{model}}},
	}}
	w := httptest.NewRecorder()
	catalogTestHandler(client).ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/provider-definitions", nil))
	var page generated.ProviderDefinitionPage
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &page) != nil || len(page.Items) != 1 ||
		page.Items[0].LocalHttp == nil || !*page.Items[0].LocalHttp || page.Items[0].Models == nil || len(*page.Items[0].Models) != 1 {
		t.Fatalf("local metadata missing: HTTP %d", w.Code)
	}
	for _, source := range []string{"definitions", "capabilities"} {
		result := (*page.Items[0].Models)[0]
		if source == "capabilities" {
			var ok bool
			result, ok = modelCapabilityView(model)
			if !ok {
				t.Fatal("valid model rejected")
			}
		}
		if result.ContextWindowTokens == nil || *result.ContextWindowTokens != window || result.MaximumOutputTokens != nil ||
			result.InputModalities == nil || len(*result.InputModalities) != 2 {
			t.Fatalf("model metadata changed in %s", source)
		}
	}
	model.InputModalities = []string{"unsupported"}
	if _, ok := modelCapabilityView(model); ok {
		t.Fatal("unbounded metadata reached the response")
	}
}
