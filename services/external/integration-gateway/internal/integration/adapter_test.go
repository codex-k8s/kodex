package integration

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/libs/go/credentialfs"
	emailapi "github.com/codex-k8s/kodex/libs/go/emailbridgeapi"
	"github.com/codex-k8s/kodex/libs/go/integrationpackage"
	"github.com/codex-k8s/kodex/services/external/integration-gateway/internal/integrationfixture"
)

// TestNewUsesOnlyExactProviderEndpoints accepts the production proxy/synthetic settings and rejects substituted endpoints without invoking a provider operation.
// RU: TestNewUsesOnlyExactProviderEndpoints принимает production proxy/synthetic настройки и отклоняет подменённые адреса без выполнения provider-операции.
func TestNewUsesOnlyExactProviderEndpoints(t *testing.T) {
	t.Parallel()
	adapter, err := New(Config{
		CredentialDirectory: t.TempDir(),
		ProxyURL:            "http://egress-gateway.kodex-system.svc.cluster.local:8080",
		OpenAPIProxyURL:     "http://egress-gateway-openapi.kodex-system.svc.cluster.local:8083",
		SyntheticBaseURL:    "http://integration-synthetic.kodex-system.svc.cluster.local:8080",
		Timeout:             10 * time.Second,
	})
	if err != nil || adapter == nil {
		t.Fatalf("New() error = %v", err)
	}
	for _, invalid := range []Config{
		{CredentialDirectory: t.TempDir(), ProxyURL: "http://other:8080", OpenAPIProxyURL: "http://egress-gateway-openapi.kodex-system.svc.cluster.local:8083", SyntheticBaseURL: "http://integration-synthetic.kodex-system.svc.cluster.local:8080", Timeout: 10 * time.Second},
		{CredentialDirectory: t.TempDir(), ProxyURL: "http://egress-gateway.kodex-system.svc.cluster.local:8080", OpenAPIProxyURL: "http://other:8083", SyntheticBaseURL: "http://integration-synthetic.kodex-system.svc.cluster.local:8080", Timeout: 10 * time.Second},
		{CredentialDirectory: t.TempDir(), ProxyURL: "http://egress-gateway.kodex-system.svc.cluster.local:8080", OpenAPIProxyURL: "http://egress-gateway-openapi.kodex-system.svc.cluster.local:8083", SyntheticBaseURL: "http://forged.kodex-system.svc.cluster.local:8080", Timeout: 10 * time.Second},
	} {
		if _, err := New(invalid); err == nil {
			t.Fatal("New() accepted alternate provider endpoint")
		}
	}
}

// TestSyntheticHTTPJournalWriteIsIdempotentAndReadable checks two explicit same-effect writes produce one journal entry and read-only recovery adds no POST.
// RU: TestSyntheticHTTPJournalWriteIsIdempotentAndReadable проверяет одну запись журнала после двух явных вызовов с одним effect и отсутствие POST при read-only восстановлении.
// A local synthetic server also exercises read, update and delete with sequence pins; it does not prove remote-provider exactly-once behavior.
// RU: Локальный synthetic-сервер также проверяет чтение, изменение и удаление с номерами версий; это не доказательство exactly-once внешнего провайдера.
func TestSyntheticHTTPJournalWriteIsIdempotentAndReadable(t *testing.T) {
	t.Parallel()
	fixture := integrationfixture.NewHandler(integrationfixture.NewStore())
	fixture.SetReady(true)
	writeCalls := 0
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Method == http.MethodPost {
			writeCalls++
		}
		fixture.ServeHTTP(writer, request)
	}))
	defer server.Close()

	adapter := testAdapter(t)
	adapter.syntheticBaseURL = mustParseURL(t, server.URL)
	adapter.syntheticClient = server.Client()
	write := invocationRequest(t, adapter.definitions["synthetic"], "synthetic.journal.write", map[string]any{"value": "first"}, nil)
	first, err := adapter.Execute(t.Context(), write)
	if err != nil {
		t.Fatal(err)
	}
	second, err := adapter.Execute(t.Context(), write)
	if err != nil {
		t.Fatal(err)
	}
	if first.Summary != second.Summary || first.Receipt != second.Receipt {
		t.Fatalf("duplicate synthetic effect was not deduplicated: %#v %#v", first, second)
	}
	recovered, err := adapter.Recover(t.Context(), write)
	if err != nil || recovered.Summary != first.Summary || recovered.Receipt != first.Receipt || writeCalls != 2 {
		t.Fatalf("read-only recovery changed effect: recovered=%#v err=%v writeCalls=%d", recovered, err, writeCalls)
	}
	read := invocationRequest(t, adapter.definitions["synthetic"], "synthetic.journal.read", map[string]any{}, nil)
	result, err := adapter.Execute(t.Context(), read)
	if err != nil || !strings.Contains(result.Summary, `"count":1`) {
		t.Fatalf("synthetic read = %#v, %v", result, err)
	}
	for index, input := range []map[string]any{
		{"action": "UPDATE", "expected_sequence": 1, "value": "second"},
		{"action": "DELETE", "expected_sequence": 2},
	} {
		request := invocationRequest(t, adapter.definitions["synthetic"], "synthetic.journal.write", input, nil)
		request.EffectKey += strings.Repeat("a", index+1)
		if _, err := adapter.Execute(t.Context(), request); err != nil {
			t.Fatalf("synthetic CRUD: %v", err)
		}
	}
}

// TestGitHubMetadataCreateRetryAndUpdateStayInsideRepository confines a local GitHub fixture to the selected repository and expected fake bearer token.
// RU: TestGitHubMetadataCreateRetryAndUpdateStayInsideRepository ограничивает локальную GitHub-оснастку выбранным репозиторием и ожидаемым фиктивным bearer token.
// It verifies metadata projection, marker-based reuse across two explicit creates and one issue update without contacting GitHub.
// RU: Тест проверяет проекцию метаданных, повторное использование по маркеру при двух явных созданиях и одно изменение issue без обращения к GitHub.
func TestGitHubMetadataCreateRetryAndUpdateStayInsideRepository(t *testing.T) {
	t.Parallel()
	var mutex sync.Mutex
	var storedBody string
	createCalls, updateCalls := 0, 0
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Header.Get("Authorization") != "Bearer test-token" || !strings.HasPrefix(request.URL.Path, "/repos/acme/repo") {
			http.Error(writer, "forbidden", http.StatusForbidden)
			return
		}
		writer.Header().Set("Content-Type", "application/json")
		mutex.Lock()
		defer mutex.Unlock()
		switch {
		case request.Method == http.MethodGet && request.URL.Path == "/repos/acme/repo":
			_, _ = writer.Write([]byte(`{"id":42,"name":"repo","full_name":"acme/repo","private":true,"archived":false,"default_branch":"main","visibility":"private"}`))
		case request.Method == http.MethodGet && request.URL.Path == "/repos/acme/repo/issues":
			if storedBody == "" {
				_, _ = writer.Write([]byte(`[]`))
			} else {
				_ = json.NewEncoder(writer).Encode([]map[string]any{{"id": 77, "number": 3, "title": "created", "body": storedBody, "state": "open", "repository_url": "http://" + request.Host + "/repos/acme/repo"}})
			}
		case request.Method == http.MethodPost && request.URL.Path == "/repos/acme/repo/issues":
			var input struct {
				Body string `json:"body"`
			}
			_ = json.NewDecoder(request.Body).Decode(&input)
			storedBody = input.Body
			createCalls++
			_ = json.NewEncoder(writer).Encode(map[string]any{"id": 77, "number": 3, "title": "created", "state": "open", "body": storedBody, "repository_url": "http://" + request.Host + "/repos/acme/repo"})
		case request.Method == http.MethodPatch && request.URL.Path == "/repos/acme/repo/issues/3":
			updateCalls++
			_, _ = writer.Write([]byte(`{"id":77,"number":3,"title":"updated","state":"closed"}`))
		case request.Method == http.MethodGet && request.URL.Path == "/repos/acme/repo/issues/3":
			_, _ = writer.Write([]byte(`{"id":77,"number":3,"title":"created","state":"open"}`))
		default:
			http.NotFound(writer, request)
		}
	}))
	defer server.Close()

	adapter := testAdapter(t)
	adapter.githubHTTPClient = server.Client()
	adapter.githubBaseURL = mustParseURL(t, server.URL+"/")
	credential := testCredential(t, adapter, "test-token")
	metadata := invocationRequest(t, adapter.definitions["github"], "github.repository.metadata.read", map[string]any{}, credential)
	if result, err := adapter.Execute(t.Context(), metadata); err != nil || !strings.Contains(result.Summary, "acme/repo") {
		t.Fatalf("metadata result = %#v, %v", result, err)
	}
	create := invocationRequest(t, adapter.definitions["github"], "github.issue.create", map[string]any{"title": "created", "body": "body"}, credential)
	first, err := adapter.Execute(t.Context(), create)
	if err != nil {
		t.Fatal(err)
	}
	second, err := adapter.Execute(t.Context(), create)
	if err != nil {
		t.Fatal(err)
	}
	if first.Receipt.ProviderEffectRef != "github-issue:3" || second.Receipt.ProviderEffectRef != first.Receipt.ProviderEffectRef || createCalls != 1 {
		t.Fatalf("GitHub create retry was not reconciled: %#v %#v createCalls=%d", first, second, createCalls)
	}
	update := invocationRequest(t, adapter.definitions["github"], "github.issue.update", map[string]any{"issue_number": 3, "title": "updated", "state": "closed"}, credential)
	if _, err := adapter.Execute(t.Context(), update); err != nil || updateCalls != 1 {
		t.Fatalf("GitHub update failed: %v, calls=%d", err, updateCalls)
	}
}

// TestCredentialRevisionDigestMismatchFailsClosed rejects a mismatched projected digest immediately as nontransient instead of treating it as projection lag.
// RU: TestCredentialRevisionDigestMismatchFailsClosed сразу отклоняет неверный хеш проекции как постоянную ошибку, а не задержку появления credential.
func TestCredentialRevisionDigestMismatchFailsClosed(t *testing.T) {
	t.Parallel()
	adapter := testAdapter(t)
	credential := testCredential(t, adapter, "test-token")
	credential.ContentSHA256 = strings.Repeat("0", 64)
	if _, _, err := adapter.githubClient(t.Context(), credential); err == nil {
		t.Fatal("githubClient() accepted credential content digest mismatch")
	} else {
		var safe *SafeError
		if !errors.As(err, &safe) || safe.Transient {
			t.Fatalf("digest mismatch was classified as transient: %v", err)
		}
	}
}

// TestMissingProjectedCredentialIsTransientOnlyUntilReadDeadline uses a short context to verify a missing mounted key yields only the safe transient credential error.
// RU: TestMissingProjectedCredentialIsTransientOnlyUntilReadDeadline коротким контекстом проверяет безопасную временную credential-ошибку при отсутствии смонтированного ключа.
func TestMissingProjectedCredentialIsTransientOnlyUntilReadDeadline(t *testing.T) {
	t.Parallel()
	adapter := testAdapter(t)
	credential := &CredentialRevision{
		Ref: "icr_projected", Revision: 1,
		SecretRef: "kodex-system/kodex-integration-credentials#not-yet-projected",
		SecretUID: "3f18ba8c-8829-4c7f-8350-b8ed65f80d41", SecretResourceVersion: "18",
		ContentSHA256: strings.Repeat("a", 64),
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Millisecond)
	defer cancel()
	_, err := adapter.readCredential(ctx, credential)
	var safe *SafeError
	if !errors.As(err, &safe) || safe.Code != "INTEGRATION_CREDENTIAL_UNAVAILABLE" || !safe.Transient {
		t.Fatalf("projection lag was not isolated from invalid credential: %v", err)
	}
}

// TestCredentialReadWaitsForProjectedSecretKey asynchronously creates a temporary fake projection and requires the credential reader to wait for matching content.
// RU: TestCredentialReadWaitsForProjectedSecretKey асинхронно создаёт временную фиктивную проекцию и требует ожидания совпадающего содержимого credential.
// It builds and cleans up an SDK client but performs no provider request or Kubernetes Secret mutation.
// RU: Тест создаёт и очищает SDK-клиент, но не выполняет provider-запрос и не меняет Kubernetes Secret.
func TestCredentialReadWaitsForProjectedSecretKey(t *testing.T) {
	t.Parallel()
	adapter := testAdapter(t)
	root := t.TempDir()
	store, err := credentialfs.New(root)
	if err != nil {
		t.Fatal(err)
	}
	adapter.credentials = store
	value := []byte("projected-token")
	digest := sha256.Sum256(value)
	credential := &CredentialRevision{
		Ref: "icr_projected", Revision: 1,
		SecretRef: "kodex-system/kodex-integration-credentials#projected-token",
		SecretUID: "3f18ba8c-8829-4c7f-8350-b8ed65f80d41", SecretResourceVersion: "18",
		ContentSHA256: hex.EncodeToString(digest[:]),
	}
	writeResult := make(chan error, 1)
	go func() {
		time.Sleep(25 * time.Millisecond)
		writeResult <- os.WriteFile(filepath.Join(root, "projected-token"), value, 0o440)
	}()
	_, cleanup, err := adapter.githubClient(t.Context(), credential)
	if err != nil {
		t.Fatalf("githubClient() did not wait for projected credential: %v", err)
	}
	cleanup()
	if err := <-writeResult; err != nil {
		t.Fatalf("write projected credential: %v", err)
	}
}

// TestHealthProjectionPendingIsReadTestOnly permits projection-pending only for GitHub/Context7 health probes, never normal READ/WRITE calls or invalid credentials.
// RU: TestHealthProjectionPendingIsReadTestOnly допускает projection-pending только для GitHub/Context7 health-проверок, но не обычных READ/WRITE вызовов и неверных credentials.
// Unrelated auth or provider errors must retain their identity rather than being disguised as a retryable projection delay.
// RU: Другие auth/provider ошибки обязаны сохраняться, а не маскироваться под повторяемую задержку проекции.
func TestHealthProjectionPendingIsReadTestOnly(t *testing.T) {
	t.Parallel()
	for _, key := range []string{"github", "context7"} {
		t.Run(key, func(t *testing.T) {
			adapter := testAdapter(t)
			definition := adapter.definitions[key]
			health, ok := definition.CapabilityByOperation(definition.Spec.HealthCheck.Operation)
			if !ok {
				t.Fatal("health capability missing")
			}
			credential := &CredentialRevision{Ref: "icr_projected", Revision: 1,
				SecretRef: exactCredentialSecretPrefix + "not-yet-projected",
				SecretUID: "3f18ba8c-8829-4c7f-8350-b8ed65f80d41", SecretResourceVersion: "18", ContentSHA256: strings.Repeat("a", 64)}
			input := map[string]any{}
			if key == "context7" {
				input = map[string]any{"library_name": "fixture", "query": "fixture"}
			}
			request := invocationRequest(t, definition, health.Key, input, credential)
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Millisecond)
			defer cancel()
			_, err := adapter.Test(ctx, request)
			var safe *SafeError
			if !errors.As(err, &safe) || safe.Code != credentialProjectionPendingCode {
				t.Fatalf("health projection lag was not pending: %v", err)
			}
			// Обычный READ invocation не получает test-only код retry.
			_, err = adapter.Execute(ctx, request)
			if !errors.As(err, &safe) || safe.Code != "INTEGRATION_CREDENTIAL_UNAVAILABLE" {
				t.Fatalf("ordinary invocation became health retry: %v", err)
			}
			credential.ContentSHA256 = "invalid"
			_, err = adapter.Test(t.Context(), request)
			if !errors.As(err, &safe) || safe.Code != "INTEGRATION_CREDENTIAL_UNAVAILABLE" || safe.Transient {
				t.Fatalf("invalid metadata became pending: %v", err)
			}
		})
	}
	adapter := testAdapter(t)
	credential := testCredential(t, adapter, "test-token")
	credential.ContentSHA256 = strings.Repeat("0", 64)
	request := invocationRequest(t, adapter.definitions["github"], "github.repository.metadata.read", map[string]any{}, credential)
	var safe *SafeError
	if _, err := adapter.Test(t.Context(), request); !errors.As(err, &safe) || safe.Code != "INTEGRATION_CREDENTIAL_UNAVAILABLE" || safe.Transient {
		t.Fatalf("health digest mismatch became pending: %v", err)
	}
	credential.SecretRef = exactCredentialSecretPrefix + "missing"
	write := invocationRequest(t, adapter.definitions["github"], "github.issue.create", map[string]any{"title": "fixture", "body": "fixture"}, credential)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Millisecond)
	defer cancel()
	if _, err := adapter.Execute(ctx, write); !errors.As(err, &safe) || safe.Code != "INTEGRATION_CREDENTIAL_UNAVAILABLE" {
		t.Fatalf("WRITE received health retry code: %v", err)
	}
	for _, err := range []error{&SafeError{Code: "INTEGRATION_AUTH_REJECTED"}, &SafeError{Code: "INTEGRATION_UNAVAILABLE", Transient: true}} {
		if healthCredentialError(err) != err {
			t.Fatal("unrelated provider failure became projection pending")
		}
	}
}

// TestOutcomeExposesOnlySafeCode checks that raw provider text never escapes outcome codes or closed unknown-stage labels.
// RU: TestOutcomeExposesOnlySafeCode проверяет, что сырой provider-текст не попадает во внешние коды и закрытые метки этапа неопределённости.
func TestOutcomeExposesOnlySafeCode(t *testing.T) {
	t.Parallel()
	success, code := Outcome(errors.New("raw provider response"))
	if success || code != "INTEGRATION_UNAVAILABLE" {
		t.Fatalf("Outcome() = %v, %q", success, code)
	}
	for _, stage := range []string{"transport", "response_body", "provider_status", "response_validation", "receipt_validation"} {
		err := &UnknownOutcomeError{stage: stage}
		success, code = Outcome(err)
		if success || code != "INTEGRATION_OUTCOME_UNKNOWN" || UnknownOutcomeStage(err) != stage {
			t.Fatal("unknown outcome lost the closed diagnostic stage")
		}
	}
	if UnknownOutcomeStage(&UnknownOutcomeError{stage: "raw provider response"}) != "unclassified" ||
		UnknownOutcomeStage(errors.New("raw provider response")) != "not_unknown" {
		t.Fatal("untrusted diagnostic stage escaped into logs")
	}
}

// TestObservedProviderHTTPStatus preserves classification through wrapping and excludes invented or successful HTTP observations.
// TestObservedProviderHTTPStatus сохраняет классификацию через обёртку и исключает выдуманные либо успешные HTTP-наблюдения.
func TestObservedProviderHTTPStatus(t *testing.T) {
	t.Parallel()
	for _, code := range []int{302, 400, 401, 403, 404, 409, 422, 429, 500, 503} {
		err := statusError(code)
		_, before := Outcome(err)
		wrapped := fmt.Errorf("private provider diagnostics must not escape: %w", err)
		_, after := Outcome(wrapped)
		if ObservedProviderHTTPStatus(wrapped) != code || before != after || IsUnknownOutcome(wrapped) {
			t.Fatal("numeric observation changed classification or was lost through wrapping")
		}
	}
	for _, err := range []error{nil, errors.New("private transport detail"), &UnknownOutcomeError{}, &SafeError{Code: "INTEGRATION_REQUEST_REJECTED"}, &SafeError{Code: "INTEGRATION_AUTH_REJECTED", AuthenticationHTTPStatus: 401},
		&SafeError{Code: "INTEGRATION_AUTH_REJECTED", ProviderHTTPStatus: -1}, &SafeError{Code: "INTEGRATION_AUTH_REJECTED", ProviderHTTPStatus: 200},
		&SafeError{Code: "INTEGRATION_AUTH_REJECTED", ProviderHTTPStatus: 600}} {
		if ObservedProviderHTTPStatus(err) != 0 {
			t.Fatal("invented provider response status")
		}
	}
}

// TestEmailTypedMailboxAndEffect inspects synthetic managed-email health/send requests for exact mailbox, execution header, fence and effect binding.
// RU: TestEmailTypedMailboxAndEffect проверяет фиктивные managed-email health/send запросы на точные mailbox, execution header, fence и effect-привязку.
// Its fake transport verifies safe projections and package risk/policy metadata, not actual SMTP delivery or server-owned HumanGate authorization.
// RU: Фиктивный transport проверяет безопасные проекции и risk/policy метаданные пакета, а не SMTP-доставку либо серверную авторизацию HumanGate.
func TestEmailTypedMailboxAndEffect(t *testing.T) {
	t.Parallel()
	adapter := testAdapter(t)
	var credential *CredentialRevision
	requests := 0
	adapter.emailHTTPClient = &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		requests++
		if request.URL.String() != emailOrigin+"/v1/mailbox-operations" || request.Header.Get("Authorization") != "Bearer fixture-fence" || request.Method != http.MethodPost {
			t.Fatal("unexpected provider request")
		}
		if _, err := emailapi.ParseExecutionHeader(request.Header.Get(emailapi.ExecutionHeader)); err != nil {
			t.Fatal("missing execution binding")
		}
		status, body := http.StatusOK, `{"status":"ready"}`
		var command map[string]any
		if err := json.NewDecoder(request.Body).Decode(&command); err != nil || command["mailbox_id"] != "mailbox" {
			t.Fatalf("invalid mailbox command: %v", err)
		}
		if command["operation"] == "send" {
			if command["effect_key"] == nil || command["effect_key"] == "" {
				t.Fatal("email send does not carry the effect key")
			}
			body = `{"message_id":"msg-1","status":"accepted"}`
		}
		return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}

	health := invocationRequest(t, adapter.definitions["email"], "email.delivery.health.read", map[string]any{}, credential)
	if result, err := adapter.Execute(t.Context(), health); err != nil || result.Summary != `{"result_json":"{\"status\":\"ready\"}","status":"ready"}` || requests != 1 {
		t.Fatalf("email health = %#v, %v, requests=%d", result, err, requests)
	}
	send := invocationRequest(t, adapter.definitions["email"], "email.message.send", map[string]any{
		"to": "recipient@example.test", "subject": "Hello", "body_text": "Body",
	}, credential)
	result, err := adapter.Execute(t.Context(), send)
	if err != nil || !strings.Contains(result.Summary, `"message_id":"msg-1"`) || strings.Contains(result.Summary, "provider_debug") {
		t.Fatalf("email send = %#v, %v", result, err)
	}
	if send.Risk != "SENSITIVE" || send.ApprovalPolicy != "HUMAN_EACH_EFFECT" {
		t.Fatalf("email send policy = %s/%s", send.Risk, send.ApprovalPolicy)
	}
}

// TestEmailReceiptReadByEffectKey verifies one fake readback request preserves the original effect and mailbox while projecting an unknown receipt unchanged.
// RU: TestEmailReceiptReadByEffectKey проверяет сохранение исходных effect и mailbox в одном фиктивном readback и неизменную проекцию квитанции unknown.
func TestEmailReceiptReadByEffectKey(t *testing.T) {
	t.Parallel()
	adapter := testAdapter(t)
	var credential *CredentialRevision
	calls := 0
	adapter.emailHTTPClient = &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		calls++
		var command map[string]any
		if err := json.NewDecoder(request.Body).Decode(&command); err != nil || command["operation"] != "receipt" || command["effect_key"] != "original-effect" || command["mailbox_id"] != "mailbox" {
			t.Fatal("receipt command binding mismatch")
		}
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"message_id":"msg-unknown","status":"unknown"}`))}, nil
	})}
	invocation := invocationRequest(t, adapter.definitions["email"], "email.message.status.read", map[string]any{"effect_key": "original-effect"}, credential)
	result, err := adapter.Execute(t.Context(), invocation)
	var summary map[string]any
	if err != nil || json.Unmarshal([]byte(result.Summary), &summary) != nil || summary["message_id"] != "msg-unknown" || summary["status"] != "unknown" || summary["result_json"] != `{"message_id":"msg-unknown","status":"unknown"}` || calls != 1 {
		t.Fatalf("receipt read failed: %v", err)
	}
}

// TestGitLabMetadataUsesExactProjectScope requires a GET to the configured host and exactly escaped group/project path before accepting projected metadata.
// RU: TestGitLabMetadataUsesExactProjectScope требует GET настроенному хосту и точно экранированному пути group/project до принятия проекции метаданных.
func TestGitLabMetadataUsesExactProjectScope(t *testing.T) {
	t.Parallel()
	adapter := legacyGitLabTestAdapter(t)
	credential := testCredential(t, adapter, "gitlab-token")
	adapter.providerHTTPClient = &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		if request.Method != http.MethodGet || request.URL.Host != "gitlab.example.test" ||
			request.URL.EscapedPath() != "/api/v4/projects/group%2Fproject" {
			t.Fatalf("unexpected GitLab request: %s %s", request.Method, request.URL)
		}
		body := `{"id":7,"path_with_namespace":"group/project","default_branch":"main","visibility":"private","archived":false}`
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	invocation := invocationRequest(t, adapter.definitions["gitlab"], "gitlab.project.metadata.read", map[string]any{}, credential)
	result, err := adapter.Execute(t.Context(), invocation)
	if err != nil || !strings.Contains(result.Summary, `"path_with_namespace":"group/project"`) {
		t.Fatalf("GitLab metadata = %#v, %v", result, err)
	}
}

// testDefinitions caches shipped-package loading and its error across parallel unit fixtures; it does not fetch definitions or modify installed configuration.
// RU: testDefinitions кеширует загрузку поставляемых пакетов и её ошибку для параллельных unit-оснасток, не загружая определения по сети и не меняя установленную конфигурацию.
var testDefinitions = sync.OnceValues(integrationpackage.LoadShipped)

// testAdapter constructs an adapter with temporary credential storage and shipped definitions; callers replace provider clients or URLs with their fixture transports.
// RU: testAdapter создаёт адаптер с временным credential-хранилищем и поставляемыми определениями; вызывающие заменяют provider-клиенты либо URL transport-оснасткой.
func testAdapter(t *testing.T) *Adapter {
	t.Helper()
	root := t.TempDir()
	store, err := credentialfs.New(root)
	if err != nil {
		t.Fatal(err)
	}
	definitions, err := testDefinitions()
	if err != nil {
		t.Fatal(err)
	}
	return &Adapter{
		credentials: store, definitions: definitions, timeout: 10 * time.Second,
		githubHTTPClient: &http.Client{Timeout: 10 * time.Second}, githubBaseURL: mustURL(githubAPIBaseURL),
		providerHTTPClient: &http.Client{Timeout: 10 * time.Second},
		openAPIHTTPClient:  &http.Client{Timeout: 10 * time.Second},
		syntheticClient:    &http.Client{Timeout: 10 * time.Second}, syntheticBaseURL: mustURL("http://" + syntheticServiceHost + ":8080"),
	}
}

// invocationFixtureDefinition resolves the fixed historical repository fixture once when requested; it changes no adapter registry, current authorization or request-local validation.
// RU: invocationFixtureDefinition разрешает закреплённое историческое определение оснастки, не меняя registry адаптера, текущие полномочия либо проверку каждого запроса.
func invocationFixtureDefinition(t *testing.T, definition integrationpackage.Package, capabilityKey string) integrationpackage.Package {
	t.Helper()
	if definition.Metadata.Key == "github" && definition.Metadata.Version == "6.8.0" && capabilityKey != "github.identity.read" && capabilityKey != "github.repository.list" {
		previous, ok := integrationpackage.ResolveShippedRevision(definition, "6.4.0", "bd6d504e4fc1d19d5c083f8585115c04ec75852b7879ad19ed54dc41cbe9a1da")
		if !ok {
			t.Fatal("historical repository protocol unavailable")
		}
		definition = previous
	}
	return definition
}

// invocationRequest derives canonical input/scope digests and provider-specific public settings from a shipped capability for isolated adapter tests.
// RU: invocationRequest выводит канонические input/scope хеши и публичные provider-настройки из поставляемой capability для изолированных тестов адаптера.
// Its grant, lease and execution identifiers are synthetic test data, not owner-issued authorization or a substitute for an approved live invocation.
// RU: Grant, lease и execution идентификаторы — синтетические тестовые данные, а не owner-авторизация либо замена одобренного живого вызова.
func invocationRequest(t *testing.T, definition integrationpackage.Package, capabilityKey string, input map[string]any, credential *CredentialRevision) Request {
	t.Helper()
	return pinnedInvocationRequest(t, invocationFixtureDefinition(t, definition, capabilityKey), capabilityKey, input, credential)
}

// pinnedInvocationRequest keeps the supplied package version, including current resource selectors.
// pinnedInvocationRequest сохраняет переданную версию пакета и её обязательные селекторы ресурсов.
func pinnedInvocationRequest(t *testing.T, definition integrationpackage.Package, capabilityKey string, input map[string]any, credential *CredentialRevision) Request {
	t.Helper()
	capability, ok := definition.Capability(capabilityKey)
	if !ok {
		t.Fatal("capability is missing")
	}
	configuration := map[string]string{"journal": "main"}
	if definition.Metadata.Key == "github" {
		configuration = map[string]string{"owner": "acme", "repository": "repo"}
		if capability.ResourceScope.Kind == "GITHUB_SCOPE" {
			configuration = map[string]string{"scope_kind": "ALL_ACCESSIBLE"}
		}
	}
	switch definition.Metadata.Key {
	case "gitlab":
		configuration = map[string]string{"base_url": "https://gitlab.example.test", "project_path": "group/project"}
		if capability.ResourceScope.Kind == "GITLAB_SCOPE" {
			configuration["scope_kind"] = "PROJECT"
			for _, field := range capability.InputFields {
				if field.Key == "project_path" {
					copy := make(map[string]any, len(input)+2)
					for key, value := range input {
						copy[key] = value
					}
					copy["project_path"], copy["project_id"] = "group/project", 1
					input = copy
					break
				}
			}
		}
	case "jira":
		configuration = map[string]string{"base_url": "https://jira.example.test", "auth_scheme": "BEARER", "project_key": "OPS", "issue_type": "Task"}
	case "confluence":
		configuration = map[string]string{"base_url": "https://confluence.example.test", "auth_scheme": "BEARER", "space_id": "42"}
	case "email":
		configuration = map[string]string{"base_url": emailOrigin, "from_address": "sender@example.test", "mailbox_id": "mailbox"}
	case "https-json":
		configuration = map[string]string{"base_url": "https://api.example.test", "resource_path": "/v1/status"}
	case "openapi-mcp":
		configuration = map[string]string{"base_url": "https://api.example.test"}
	case "context7":
		configuration = map[string]string{"base_url": "https://mcp.context7.com"}
	}
	scope, err := capability.ResourceScopeValues(configuration)
	if err != nil {
		t.Fatal(err)
	}
	encodedScope, _ := json.Marshal(scope)
	scopeDigest := sha256.Sum256(encodedScope)
	encodedInput, _ := json.Marshal(input)
	canonicalInput, err := capability.ValidateInput(encodedInput)
	if err != nil {
		t.Fatal(err)
	}
	inputDigest := sha256.Sum256(canonicalInput)
	configurationAny := make(map[string]any, len(configuration))
	for key, value := range configuration {
		configurationAny[key] = value
	}
	invocation := "inv_fixture01"
	definitionPackage, err := json.Marshal(definition)
	if err != nil {
		t.Fatal(err)
	}
	return Request{
		DefinitionPackage: definitionPackage,
		EmailExecution:    &emailapi.ExecutionBinding{InvocationRef: &invocation, Lease: emailapi.ExecutionLease{Ref: "lease_fixture01", Fence: "fixture-fence", Generation: 1, ExpiresAt: time.Now().Add(time.Minute)}},
		DefinitionKey:     definition.Metadata.Key, DefinitionVersion: definition.Metadata.Version,
		DefinitionDigest: definition.Digest, ConnectionRef: "int_test", CapabilityKey: capability.Key,
		GrantRef: "igr_fixture01", GrantVersion: 1,
		Operation: capability.Operation, Risk: capability.Risk, ApprovalPolicy: capability.ApprovalPolicy,
		ResourceKind: capability.ResourceScope.Kind, ResourceScope: scope,
		ResourceScopeDigest: hex.EncodeToString(scopeDigest[:]), EffectKey: "eff_0123456789abcdef0123456789abcdef",
		InputDigest: hex.EncodeToString(inputDigest[:]), Configuration: configurationAny, Input: input, Credential: credential,
	}
}

// testCredential replaces the fixture's credential store with a temporary fake token file and returns matching digest and syntactically valid revision metadata.
// RU: testCredential заменяет credential-хранилище оснастки временным файлом фиктивного токена и возвращает совпадающий хеш с синтаксически верными метаданными ревизии.
func testCredential(t *testing.T, adapter *Adapter, value string) *CredentialRevision {
	t.Helper()
	root := t.TempDir()
	store, err := credentialfs.New(root)
	if err != nil {
		t.Fatal(err)
	}
	adapter.credentials = store
	if err := os.WriteFile(filepath.Join(root, "github-token"), []byte(value), 0o440); err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256([]byte(value))
	return &CredentialRevision{
		Ref: "icr_test", Revision: 1,
		SecretRef: "kodex-system/kodex-integration-credentials#github-token",
		SecretUID: "3f18ba8c-8829-4c7f-8350-b8ed65f80d41", SecretResourceVersion: "17",
		ContentSHA256: hex.EncodeToString(digest[:]),
	}
}

// mustParseURL fails the test on URL syntax errors; unlike production destination validation, it intentionally permits local fixture addresses.
// RU: mustParseURL завершает тест при синтаксической ошибке URL; в отличие от production-проверки назначений он намеренно допускает локальные адреса оснастки.
func mustParseURL(t *testing.T, raw string) *url.URL {
	t.Helper()
	parsed, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return parsed
}

// roundTripFunc turns a unit-owned request callback into an HTTP transport for inspecting commands without opening a network connection.
// RU: roundTripFunc превращает callback теста в HTTP transport для проверки команд без открытия сетевого соединения.
type roundTripFunc func(*http.Request) (*http.Response, error)

// RoundTrip delegates the exact request to the fixture callback and returns its synthetic response or failure unchanged.
// RU: RoundTrip передаёт точный запрос callback оснастки и возвращает его синтетический ответ либо ошибку без изменений.
func (function roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return function(request)
}
