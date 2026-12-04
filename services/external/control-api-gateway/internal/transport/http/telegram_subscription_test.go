package httptransport

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/libs/go/controlplaneclient"
	"github.com/codex-k8s/kodex/services/external/control-api-gateway/internal/transport/http/generated"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// telegramHTTPFixture supplies only safe subscription metadata with explicit false and zero fields.
// telegramHTTPFixture предоставляет лишь безопасные metadata подписки с явными false и zero полями.
func telegramHTTPFixture() *cp.TelegramSubscription {
	return &cp.TelegramSubscription{Ref: "tgs_fixture01", ProjectRef: "prj_fixture01", ConnectionRef: "int_fixture01", Version: 2,
		Enabled: true, State: "ACTIVE", EventTypes: []string{"FINISHED", "FAILED", "HUMAN_GATE"}, ScopeDigest: strings.Repeat("a", 64),
		BotId: 12345678, ChatDisplay: "…1234", TopicDisplay: "NONE", ExpiresAt: timestamppb.New(time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC)),
		MaxEffects: 100, UsedEffects: 0, UpdatedAt: timestamppb.New(time.Date(2026, 11, 14, 12, 0, 0, 0, time.UTC)), CanManage: true}
}

// telegramHTTPHandler binds actual generated routes to generated owner clients; the recorder replaces transport only, not DTO mapping.
// telegramHTTPHandler связывает реальные generated routes с generated owner clients; recorder заменяет лишь transport, не DTO mapping.
func telegramHTTPHandler(recorder *catalogRPCRecorder) http.Handler {
	return generated.Handler(&Server{control: &controlplaneclient.Client{Command: cp.NewPlatformCommandServiceClient(recorder), Query: cp.NewPlatformQueryServiceClient(recorder)}})
}

// TestTelegramConfigureHTTPRejectsAmbiguousAndAuthorityInput proves invalid bodies never reach owner RPC, including missing booleans, duplicate keys and private destination selectors.
// TestTelegramConfigureHTTPRejectsAmbiguousAndAuthorityInput доказывает отказ неверным телам до owner RPC, включая отсутствующий boolean, duplicate keys и private destination selectors.
func TestTelegramConfigureHTTPRejectsAmbiguousAndAuthorityInput(t *testing.T) {
	t.Parallel()
	const valid = `{"enabled":true,"connectionRef":"int_fixture01","eventTypes":["FINISHED"],"durationSeconds":86400,"maxEffects":100}`
	bodies := []string{`{}`, `{"enabled":null}`, `{"enabled":"false"}`, `{"enabled":false,"connectionRef":"int_fixture01"}`,
		`{"enabled":false,"enabled":true}`, `{"Enabled":false}`, `{"enabled":false,"actorRef":"usr_fixture01"}`,
		strings.Replace(valid, `"FINISHED"`, `"FINISHED","FINISHED"`, 1), strings.Replace(valid, `86400`, `604801`, 1),
		strings.Replace(valid, `"maxEffects":100`, `"maxEffects":0`, 1), strings.Replace(valid, `"enabled":true`, `"enabled":true,"botId":12`, 1),
		strings.Replace(valid, `86400`, `0`, 1), strings.Replace(valid, `86400`, `null`, 1),
		strings.Replace(valid, `"maxEffects":100`, `"maxEffects":null`, 1), strings.Replace(valid, `"maxEffects":100`, `"maxEffects":1.5`, 1),
		strings.Replace(valid, `"enabled":true`, `"enabled":true,"audience":"PERSONAL"`, 1),
		valid + `{}`, strings.Repeat(" ", 4097)}
	for _, body := range bodies {
		recorder := &catalogRPCRecorder{}
		request := httptest.NewRequest(http.MethodPut, "/api/v1/projects/prj_fixture01/telegram-subscription", strings.NewReader(body))
		request.Header.Set("Idempotency-Key", "telegram-http-fixture")
		request.Header.Set("X-CSRF-Token", "synthetic-csrf")
		writer := httptest.NewRecorder()
		telegramHTTPHandler(recorder).ServeHTTP(writer, request)
		if writer.Code != http.StatusBadRequest || recorder.request != nil {
			t.Fatalf("invalid subscription proposal reached RPC: status=%d", writer.Code)
		}
	}
}

// TestTelegramConfigureOptionalLimitsAndAudience covers independent omission of each bound and the verified scope readback.
// TestTelegramConfigureOptionalLimitsAndAudience проверяет независимые пропуски каждого ограничения и возврат проверенной аудитории.
func TestTelegramConfigureOptionalLimitsAndAudience(t *testing.T) {
	t.Parallel()
	const path = "/api/v1/projects/prj_fixture01/telegram-subscription"
	for _, scenario := range []struct {
		name, query, limits string
		duration, maximum   int32
		personal            bool
	}{
		{"default unlimited", "", "", 0, 0, false},
		{"explicit project expiry only", "?audience=PROJECT", `,"durationSeconds":60`, 60, 0, false},
		{"personal count only", "?audience=PERSONAL", `,"maxEffects":100`, 0, 100, true},
		{"personal both limits", "?audience=PERSONAL", `,"durationSeconds":60,"maxEffects":100`, 60, 100, true},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			subscription := telegramHTTPFixture()
			subscription.Personal = scenario.personal
			subscription.MaxEffects = scenario.maximum
			if scenario.duration == 0 {
				subscription.ExpiresAt = nil
			}
			recorder := &catalogRPCRecorder{response: &cp.ConfigureTelegramSubscriptionResponse{Subscription: subscription}}
			body := `{"enabled":true,"connectionRef":"int_fixture01","eventTypes":["FINISHED"]` + scenario.limits + "}"
			request := httptest.NewRequest(http.MethodPut, path+scenario.query, strings.NewReader(body))
			request.Header.Set("Idempotency-Key", "telegram-http-fixture")
			request.Header.Set("X-CSRF-Token", "synthetic-csrf")
			response := httptest.NewRecorder()
			telegramHTTPHandler(recorder).ServeHTTP(response, request)
			input, ok := recorder.request.(*cp.ConfigureTelegramSubscriptionRequest)
			if response.Code != http.StatusOK || !ok || input.GetPersonal() != scenario.personal ||
				input.GetDurationSeconds() != scenario.duration || input.GetMaxEffects() != scenario.maximum {
				t.Fatalf("scope or limit mapping failed: %d", response.Code)
			}
			var data generated.TelegramSubscription
			if err := json.Unmarshal(response.Body.Bytes(), &data); err != nil {
				t.Fatal(err)
			}
			audience := generated.TelegramSubscriptionAudiencePROJECT
			if scenario.personal {
				audience = generated.TelegramSubscriptionAudiencePERSONAL
			}
			if data.Audience == nil || *data.Audience != audience ||
				(data.ExpiresAt != nil) != (scenario.duration != 0) || (data.MaxEffects != nil) != (scenario.maximum != 0) || data.UsedEffects != 0 {
				t.Fatal("public receipt lost scope or optional limit presence")
			}
		})
	}
}

// TestTelegramConfigureHTTPPinsOwnerCommandAndPublicReceipt checks first-create optional OCC, exact update OCC and complete no-store projections without private owner fields.
// TestTelegramConfigureHTTPPinsOwnerCommandAndPublicReceipt проверяет optional OCC первого create, exact OCC update и полную no-store projection без private owner fields.
func TestTelegramConfigureHTTPPinsOwnerCommandAndPublicReceipt(t *testing.T) {
	t.Parallel()
	for _, version := range []string{"", `"1"`} {
		recorder := &catalogRPCRecorder{response: &cp.ConfigureTelegramSubscriptionResponse{Subscription: telegramHTTPFixture()}}
		request := httptest.NewRequest(http.MethodPut, "/api/v1/projects/prj_fixture01/telegram-subscription", strings.NewReader(`{"enabled":true,"connectionRef":"int_fixture01","eventTypes":["FINISHED","FAILED","HUMAN_GATE"],"durationSeconds":86400,"maxEffects":100}`))
		request.Header.Set("Idempotency-Key", "telegram-http-fixture")
		request.Header.Set("X-CSRF-Token", "synthetic-csrf")
		if version != "" {
			request.Header.Set("If-Match", version)
		}
		writer := httptest.NewRecorder()
		telegramHTTPHandler(recorder).ServeHTTP(writer, request)
		input, ok := recorder.request.(*cp.ConfigureTelegramSubscriptionRequest)
		if writer.Code != http.StatusOK || !ok || recorder.method != cp.PlatformCommandService_ConfigureTelegramSubscription_FullMethodName ||
			input.ProjectRef != "prj_fixture01" || input.ConnectionRef != "int_fixture01" || input.GetMutation().GetIdempotencyKey() != "telegram-http-fixture" ||
			input.DurationSeconds != 86400 || input.MaxEffects != 100 || version != "" && input.GetMutation().GetExpectedVersion() != 1 || version == "" && input.GetMutation().GetExpectedVersion() != 0 {
			t.Fatalf("subscription owner mapping failed: status=%d", writer.Code)
		}
		var body map[string]any
		if json.Unmarshal(writer.Body.Bytes(), &body) != nil || body["usedEffects"] != float64(0) || body["canManage"] != true || body["projectRef"] != "prj_fixture01" ||
			writer.Header().Get("Cache-Control") != "no-store" || writer.Header().Get("ETag") != `"2"` {
			t.Fatal("subscription public receipt lost required metadata")
		}
		for _, field := range []string{"credentialRevision", "snapshot", "grantId", "botToken", "chatId", "approvedBy"} {
			if strings.Contains(writer.Body.String(), field) {
				t.Fatal("subscription exposed private owner metadata")
			}
		}
	}
}

// TestTelegramHTTPRejectsPartialForeignAndUnboundedReadback verifies absence remains explicit and malformed current authority projections cannot become successful reads.
// TestTelegramHTTPRejectsPartialForeignAndUnboundedReadback проверяет явное отсутствие и отказ неверным current authority projections вместо успешного чтения.
func TestTelegramHTTPRejectsPartialForeignAndUnboundedReadback(t *testing.T) {
	t.Parallel()
	const path = "/api/v1/projects/prj_fixture01/telegram-subscription"
	for _, mutate := range []func(*cp.TelegramSubscription){
		func(value *cp.TelegramSubscription) { value.ProjectRef = "prj_foreign01" },
		func(value *cp.TelegramSubscription) { value.ScopeDigest = "" },
		func(value *cp.TelegramSubscription) { value.CanManage = false },
		func(value *cp.TelegramSubscription) { value.State = "UNKNOWN" },
		func(value *cp.TelegramSubscription) { value.ChatDisplay = "-10012345678" },
		func(value *cp.TelegramSubscription) { value.Personal = true },
		func(value *cp.TelegramSubscription) { value.State, value.ExpiresAt = "EXPIRED", nil },
		func(value *cp.TelegramSubscription) { value.State, value.MaxEffects = "EXHAUSTED", 0 },
	} {
		value := telegramHTTPFixture()
		mutate(value)
		recorder := &catalogRPCRecorder{response: &cp.GetTelegramSubscriptionResponse{Subscription: value, CanManage: true}}
		writer := httptest.NewRecorder()
		telegramHTTPHandler(recorder).ServeHTTP(writer, httptest.NewRequest(http.MethodGet, path, nil))
		if writer.Code != http.StatusBadGateway {
			t.Fatalf("malformed subscription accepted: %d", writer.Code)
		}
	}
	recorder := &catalogRPCRecorder{response: &cp.GetTelegramSubscriptionResponse{CanManage: false}}
	writer := httptest.NewRecorder()
	telegramHTTPHandler(recorder).ServeHTTP(writer, httptest.NewRequest(http.MethodGet, path, nil))
	if writer.Code != http.StatusOK || !strings.Contains(writer.Body.String(), `"canManage":false`) || strings.Contains(writer.Body.String(), `subscription`) {
		t.Fatal("unconfigured state was fabricated or lost")
	}
	for _, suffix := range []string{"?subjectRef=usr_foreign01", "?projectRef=prj_foreign01", "?audience=personal", "?audience=", "?audience=PERSONAL&audience=PROJECT", "?audience=PERSONAL&%zz"} {
		recorder := &catalogRPCRecorder{}
		writer := httptest.NewRecorder()
		telegramHTTPHandler(recorder).ServeHTTP(writer, httptest.NewRequest(http.MethodGet, path+suffix, nil))
		if writer.Code != http.StatusBadRequest || recorder.request != nil {
			t.Fatal("authority selector reached owner RPC")
		}
	}
}

// TestTelegramProjectLaunchChoices keeps the legacy shared list separate from the optional personal reference.
// TestTelegramProjectLaunchChoices проверяет отдельную выдачу прежнего общего списка и необязательной личной ссылки.
func TestTelegramProjectLaunchChoices(t *testing.T) {
	t.Parallel()
	const path = "/api/v1/projects/prj_fixture01/telegram-subscription"
	shared := &cp.RunNotificationChannel{Ref: "tgs_shared01", Kind: "TELEGRAM"}
	personal := &cp.RunNotificationChannel{Ref: "tgs_personal01", Kind: "TELEGRAM"}
	for _, row := range []struct {
		response *cp.GetTelegramSubscriptionResponse
		status   int
	}{
		{&cp.GetTelegramSubscriptionResponse{LaunchSelectionSupported: true, LaunchChannels: []*cp.RunNotificationChannel{shared}}, http.StatusOK},
		{&cp.GetTelegramSubscriptionResponse{LaunchSelectionSupported: true, LaunchChannels: []*cp.RunNotificationChannel{shared}, PersonalLaunchSelectionSupported: true, PersonalLaunchChannel: personal}, http.StatusOK},
		{&cp.GetTelegramSubscriptionResponse{LaunchSelectionSupported: true, LaunchChannels: []*cp.RunNotificationChannel{shared}, PersonalLaunchSelectionSupported: true, PersonalLaunchChannel: shared}, http.StatusBadGateway},
		{&cp.GetTelegramSubscriptionResponse{LaunchSelectionSupported: true, PersonalLaunchChannel: personal}, http.StatusBadGateway},
		{&cp.GetTelegramSubscriptionResponse{PersonalLaunchSelectionSupported: true, PersonalLaunchChannel: personal}, http.StatusBadGateway},
	} {
		recorder := &catalogRPCRecorder{response: row.response}
		writer := httptest.NewRecorder()
		telegramHTTPHandler(recorder).ServeHTTP(writer, httptest.NewRequest(http.MethodGet, path, nil))
		if writer.Code != row.status {
			t.Fatalf("unexpected choice projection status: %d", writer.Code)
		}
		if writer.Code != http.StatusOK {
			continue
		}
		var result generated.TelegramSubscriptionReadback
		if err := json.Unmarshal(writer.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		if result.LaunchChannels == nil || len(*result.LaunchChannels) != 1 || string((*result.LaunchChannels)[0].Ref) != shared.GetRef() {
			t.Fatal("legacy launch projection changed")
		}
		if row.response.GetPersonalLaunchSelectionSupported() {
			if result.PersonalLaunchSelectionSupported == nil || !*result.PersonalLaunchSelectionSupported ||
				result.PersonalLaunchChannel == nil || string(result.PersonalLaunchChannel.Ref) != personal.GetRef() {
				t.Fatal("personal choice was lost")
			}
		} else if result.PersonalLaunchSelectionSupported != nil || result.PersonalLaunchChannel != nil {
			t.Fatal("gateway invented personal selection support")
		}
	}
}

// TestTelegramPersonalReadAndHistoryPinsAudience checks that PERSONAL does not fall back to project data or launch choices.
// TestTelegramPersonalReadAndHistoryPinsAudience проверяет, что PERSONAL не получает проектные данные или варианты запуска.
func TestTelegramPersonalReadAndHistoryPinsAudience(t *testing.T) {
	t.Parallel()
	const path = "/api/v1/projects/prj_fixture01/telegram-subscription?audience=PERSONAL"
	subscription := telegramHTTPFixture()
	subscription.Personal = true
	subscription.ExpiresAt, subscription.MaxEffects, subscription.UsedEffects = nil, 0, 10001
	recorder := &catalogRPCRecorder{response: &cp.GetTelegramSubscriptionResponse{Personal: true, CanManage: true, Subscription: subscription}}
	writer := httptest.NewRecorder()
	telegramHTTPHandler(recorder).ServeHTTP(writer, httptest.NewRequest(http.MethodGet, path, nil))
	request, ok := recorder.request.(*cp.GetTelegramSubscriptionRequest)
	if writer.Code != http.StatusOK || !ok || !request.GetPersonal() || request.GetProjectRef() != "prj_fixture01" {
		t.Fatalf("PERSONAL request lost exact audience: %d", writer.Code)
	}
	var result generated.TelegramSubscriptionReadback
	if err := json.Unmarshal(writer.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.Audience == nil || *result.Audience != generated.TelegramSubscriptionAudiencePERSONAL || result.LaunchChannels != nil ||
		result.Subscription == nil || result.Subscription.UsedEffects != 10001 || result.Subscription.ExpiresAt != nil || result.Subscription.MaxEffects != nil {
		t.Fatal("personal unlimited row or its scope was not preserved")
	}
	for _, wrong := range []*cp.GetTelegramSubscriptionResponse{
		{CanManage: true},
		{Personal: true, LaunchSelectionSupported: true},
		{Personal: true, LaunchChannels: []*cp.RunNotificationChannel{{Ref: "tgs_fixture01", Kind: "TELEGRAM"}}},
		{Personal: true, PersonalLaunchSelectionSupported: true},
	} {
		recorder = &catalogRPCRecorder{response: wrong}
		writer = httptest.NewRecorder()
		telegramHTTPHandler(recorder).ServeHTTP(writer, httptest.NewRequest(http.MethodGet, path, nil))
		if writer.Code != http.StatusBadGateway {
			t.Fatalf("wrong personal scope or launch channels accepted: %d", writer.Code)
		}
	}

	const history = "/api/v1/projects/prj_fixture01/interaction-deliveries?audience=PERSONAL&pageSize=2&pageToken=cursor"
	recorder = &catalogRPCRecorder{response: &cp.ListInteractionDeliveriesResponse{Personal: true, Page: &cp.PageInfo{NextPageToken: "next"}}}
	writer = httptest.NewRecorder()
	telegramHTTPHandler(recorder).ServeHTTP(writer, httptest.NewRequest(http.MethodGet, history, nil))
	historyRequest, ok := recorder.request.(*cp.ListInteractionDeliveriesRequest)
	if writer.Code != http.StatusOK || !ok || !historyRequest.GetPersonal() || historyRequest.GetPage().GetPageSize() != 2 ||
		historyRequest.GetPage().GetPageToken() != "cursor" || !strings.Contains(writer.Body.String(), `"audience":"PERSONAL"`) {
		t.Fatalf("personal history and cursor lost exact scope: %d", writer.Code)
	}
	recorder = &catalogRPCRecorder{response: &cp.ListInteractionDeliveriesResponse{}}
	writer = httptest.NewRecorder()
	telegramHTTPHandler(recorder).ServeHTTP(writer, httptest.NewRequest(http.MethodGet, history, nil))
	if writer.Code != http.StatusBadGateway {
		t.Fatal("project history accepted for a personal request")
	}
}

// TestTelegramPersonalDisableRejectsMismatchedReceipt checks explicit disable and the scope of its preserved readback.
// TestTelegramPersonalDisableRejectsMismatchedReceipt проверяет явное отключение и аудиторию его квитанции.
func TestTelegramPersonalDisableRejectsMismatchedReceipt(t *testing.T) {
	t.Parallel()
	const path = "/api/v1/projects/prj_fixture01/telegram-subscription?audience=PERSONAL"
	for _, ownerPersonal := range []bool{false, true} {
		item := telegramHTTPFixture()
		item.Personal, item.Enabled, item.State = ownerPersonal, false, "DISABLED"
		recorder := &catalogRPCRecorder{response: &cp.ConfigureTelegramSubscriptionResponse{Subscription: item}}
		request := httptest.NewRequest(http.MethodPut, path, strings.NewReader(`{"enabled":false}`))
		request.Header.Set("Idempotency-Key", "telegram-http-fixture")
		request.Header.Set("X-CSRF-Token", "synthetic-csrf")
		request.Header.Set("If-Match", `"1"`)
		writer := httptest.NewRecorder()
		telegramHTTPHandler(recorder).ServeHTTP(writer, request)
		input, ok := recorder.request.(*cp.ConfigureTelegramSubscriptionRequest)
		if !ok || !input.GetPersonal() || input.GetEnabled() || input.GetMutation().GetExpectedVersion() != 1 {
			t.Fatal("personal disable lost exact audience or version")
		}
		expected := http.StatusBadGateway
		if ownerPersonal {
			expected = http.StatusOK
		}
		if writer.Code != expected {
			t.Fatalf("unexpected personal disable response: %d", writer.Code)
		}
	}
}
