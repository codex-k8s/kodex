package httptransport

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	generated "github.com/codex-k8s/kodex/services/external/control-api-gateway/internal/transport/http/generated"
)

// personalTelegramFixturePath addresses a synthetic project; no actual Telegram credential or subscription is used.
// personalTelegramFixturePath адресует синтетический проект без действующей подписки либо реквизитов Telegram.
const personalTelegramFixturePath = "/api/v1/projects/prj_fixture01/telegram-destination/me"

// TestPersonalTelegramDestinationRejectsAuthorityAndAmbiguousPayload verifies that invalid input never reaches an RPC.
// TestPersonalTelegramDestinationRejectsAuthorityAndAmbiguousPayload проверяет, что некорректный ввод не достигает RPC.
func TestPersonalTelegramDestinationRejectsAuthorityAndAmbiguousPayload(t *testing.T) {
	t.Parallel()
	for _, body := range []string{
		`{}`, `{"chatId":123}`, `{"chatId":"0"}`, `{"chatId":"+1234"}`, `{"chatId":"4503599627370496"}`,
		`{"chatId":"1234","chatId":"4321"}`, `{"chatId":"1234","ChatID":"4321"}`,
		`{"chatId":"1234","botToken":null}`, `{"chatId":"1234","botToken":"not-a-token"}`,
		`{"chatId":"1234","actorRef":"usr_fixture22"}`, `{"chatId":"1234","connectionRef":"int_fixture11"}`,
		`{"chatId":"1234","baseUrl":"https://example.test"}`, `{"chatId":"1234"}{}`, strings.Repeat(" ", 1025),
	} {
		recorder := &catalogRPCRecorder{}
		request := httptest.NewRequest(http.MethodPut, personalTelegramFixturePath, strings.NewReader(body))
		request.Header.Set("Idempotency-Key", "fixture-telegram-destination")
		request.Header.Set("X-CSRF-Token", "synthetic-csrf")
		response := httptest.NewRecorder()
		telegramHTTPHandler(recorder).ServeHTTP(response, request)
		if response.Code != http.StatusBadRequest || recorder.request != nil {
			t.Fatalf("invalid destination proposal reached RPC: status=%d", response.Code)
		}
	}
}

// TestPersonalTelegramDestinationHTTP checks exact typed routing, signed project, OCC, and a no-store response.
// TestPersonalTelegramDestinationHTTP проверяет типизированный маршрут, подписанный проект, OCC и ответ с no-store.
func TestPersonalTelegramDestinationHTTP(t *testing.T) {
	t.Parallel()
	view := &cp.PersonalTelegramDestination{ProjectRef: "prj_fixture01", ConnectionRef: "int_fixture11",
		Version: 3, State: cp.PersonalTelegramDestinationState_PERSONAL_TELEGRAM_DESTINATION_STATE_CHECKING,
		ChatId: "-10012345", CredentialConfigured: true}
	recorder := &catalogRPCRecorder{response: &cp.ConfigurePersonalTelegramDestinationResponse{Destination: view}}
	request := httptest.NewRequest(http.MethodPut, personalTelegramFixturePath, strings.NewReader(`{"chatId":"-10012345"}`))
	request.Header.Set("Idempotency-Key", "fixture-telegram-destination")
	request.Header.Set("X-CSRF-Token", "synthetic-csrf")
	request.Header.Set("If-Match", `"2"`)
	response := httptest.NewRecorder()
	telegramHTTPHandler(recorder).ServeHTTP(response, request)
	input, ok := recorder.request.(*cp.ConfigurePersonalTelegramDestinationRequest)
	if response.Code != http.StatusOK || !ok || input.GetProjectRef() != view.ProjectRef || input.GetChatId() != view.ChatId ||
		input.GetBotToken() != nil || input.GetMutation().GetExpectedVersion() != 2 || response.Header().Get("ETag") != `"3"` ||
		response.Header().Get("Cache-Control") != "no-store" || strings.Contains(response.Body.String(), "botToken") {
		t.Fatalf("invalid personal destination response or mutation: status=%d", response.Code)
	}
	for _, query := range []string{"", "?actorRef=usr_fixture22"} {
		recorder = &catalogRPCRecorder{response: &cp.GetPersonalTelegramDestinationResponse{Destination: view}}
		response = httptest.NewRecorder()
		telegramHTTPHandler(recorder).ServeHTTP(response, httptest.NewRequest(http.MethodGet, personalTelegramFixturePath+query, nil))
		if query == "" {
			var result generated.PersonalTelegramDestinationReadback
			if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &result) != nil ||
				result.Destination == nil || result.Destination.ChatId != view.ChatId || result.Destination.Version != view.Version {
				t.Fatal("configured destination readback lost safe metadata")
			}
		} else if response.Code != http.StatusBadRequest || recorder.request != nil {
			t.Fatal("foreign owner selector was accepted")
		}
	}
	recorder = &catalogRPCRecorder{response: &cp.RevokePersonalTelegramDestinationResponse{
		Destination: &cp.PersonalTelegramDestination{ProjectRef: view.ProjectRef, ConnectionRef: view.ConnectionRef, ChatId: view.ChatId,
			Version: 4, State: cp.PersonalTelegramDestinationState_PERSONAL_TELEGRAM_DESTINATION_STATE_DISABLED},
	}}
	request = httptest.NewRequest(http.MethodDelete, personalTelegramFixturePath, nil)
	request.Header.Set("Idempotency-Key", "fixture-telegram-disable")
	request.Header.Set("X-CSRF-Token", "synthetic-csrf")
	request.Header.Set("If-Match", `"3"`)
	response = httptest.NewRecorder()
	telegramHTTPHandler(recorder).ServeHTTP(response, request)
	revoke, ok := recorder.request.(*cp.RevokePersonalTelegramDestinationRequest)
	if response.Code != http.StatusOK || !ok || revoke.GetProjectRef() != view.ProjectRef ||
		revoke.GetMutation().GetExpectedVersion() != 3 || response.Header().Get("ETag") != `"4"` {
		t.Fatalf("disable lost exact project or version: status=%d", response.Code)
	}
}
