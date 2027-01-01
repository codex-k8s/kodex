package integration

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/http/httptrace"
	"regexp"
	"strconv"
	"sync/atomic"
	"time"
	"unicode/utf8"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/libs/go/integrationpackage"
	"github.com/codex-k8s/kodex/libs/go/internalrpcauth"
	"google.golang.org/protobuf/proto"
)

// workflowDeliveryID permits only a single bounded ASCII token in the signed delivery headers.
// workflowDeliveryID допускает в подписанных заголовках один ограниченный идентификатор ASCII.
var workflowDeliveryID = regexp.MustCompile(`^[a-zA-Z0-9_-]{8,128}$`)

// workflowBearerToken excludes header separators, spaces and control characters from the secondary credential.
// workflowBearerToken исключает разделители заголовков, пробелы и управляющие символы из второго ключа.
var workflowBearerToken = regexp.MustCompile(`^[A-Za-z0-9._~+/-]+=*$`)

const (
	// WorkflowDelivered records a receiver acknowledgement without interpreting its untrusted body.
	// WorkflowDelivered фиксирует подтверждение получателя без разбора недоверенного тела ответа.
	WorkflowDelivered = "DELIVERED"
	// WorkflowUnknown preserves a possible effect after a transport or receiver failure.
	// WorkflowUnknown сохраняет возможность выполненной записи после ошибки сети или получателя.
	WorkflowUnknown = "UNKNOWN"
	// WorkflowNotSent requires proof that no webhook request could have reached the receiver.
	// WorkflowNotSent требует доказательства, что запрос вебхука не мог достичь получателя.
	WorkflowNotSent = "NOT_SENT"
	// workflowBearer enables an independent bearer credential in addition to the required signature.
	// workflowBearer включает независимый ключ bearer в дополнение к обязательной подписи.
	workflowBearer = "HMAC_SHA256_BEARER"
)

// WorkflowDeliveryResult contains only closed outcome metadata, never a response body or a retry instruction.
// WorkflowDeliveryResult содержит только безопасные сведения об исходе без тела ответа и команды повтора.
type WorkflowDeliveryResult struct {
	Outcome           string
	HTTPStatus        int32
	RetryAfterSeconds int32
}

// ValidWorkflowDelivery checks the exact body bytes and owner-issued attempt before consuming a one-use authorization.
// ValidWorkflowDelivery проверяет точные байты тела и назначенную владельцем попытку до расходования однократного допуска.
func ValidWorkflowDelivery(work *cp.WorkflowDeliveryWork, instance string) bool {
	a := work.GetAttempt()
	lease := a.GetLease()
	raw := work.GetBodyJson()
	if !OwnerWireKnown(work) || instance == "" || instance != a.GetWorkloadInstance() ||
		a.GetDeliveryRef() == "" || !workflowDeliveryID.MatchString(a.GetDeliveryId()) || a.GetAttempt() < 1 ||
		a.GetConnectionRef() == "" || a.GetConnectionVersion() < 1 || lease.GetRef() == "" || lease.GetFence() == "" ||
		lease.GetGeneration() < 1 || lease.GetExpiresAt().CheckValid() != nil || len(raw) == 0 || len(raw) > 2<<20 || !utf8.Valid(raw) {
		return false
	}
	sum := sha256.Sum256(raw)
	var body map[string]json.RawMessage
	return hex.EncodeToString(sum[:]) == a.GetBodySha256() && internalrpcauth.DecodeStrictJSON(raw, &body) == nil && body != nil
}

// SendWorkflowDelivery sends the immutable bytes once through the operator-pinned native CONNECT route.
// It never consults redirects, response content or caller-supplied headers when choosing a destination.
// SendWorkflowDelivery однократно отправляет неизменяемые байты через закреплённый оператором маршрут CONNECT.
// При выборе адреса шлюз не использует перенаправления, содержимое ответа и пользовательские заголовки.
func (adapter *Adapter) SendWorkflowDelivery(ctx context.Context, work *cp.WorkflowDeliveryWork, permit *cp.BeginWorkflowDeliveryResponse) WorkflowDeliveryResult {
	refused := WorkflowDeliveryResult{Outcome: WorkflowNotSent}
	if adapter == nil || adapter.credentials == nil || !permit.GetAdmitted() || !OwnerWireKnown(permit) || !proto.Equal(work.GetAttempt(), permit.GetAttempt()) ||
		!ValidWorkflowDelivery(work, permit.GetAttempt().GetWorkloadInstance()) || permit.GetAuthorizedUntil().CheckValid() != nil ||
		integrationpackage.ValidateTelegramPublicOrigin(permit.GetBaseUrl()) != nil || len(permit.GetResourcePath()) > 512 ||
		!integrationpackage.ValidHTTPSResourcePath(permit.GetResourcePath()) || adapter.nativeHTTPClient == nil {
		return refused
	}
	signed := permit.GetSigningCredential()
	bearer := permit.GetBearerCredential()
	if (permit.GetAuthScheme() != "HMAC_SHA256" && permit.GetAuthScheme() != workflowBearer) ||
		(permit.GetAuthScheme() == workflowBearer) != (bearer != nil) || signed == nil ||
		bearer != nil && (bearer.GetSecretRef() == signed.GetSecretRef() || bearer.GetContentSha256() == signed.GetContentSha256() || bearer.GetRef() == signed.GetRef()) {
		return refused
	}
	end := permit.GetAuthorizedUntil().AsTime()
	if expiry := work.GetAttempt().GetLease().GetExpiresAt().AsTime(); expiry.Before(end) {
		end = expiry
	}
	operation, cancel := context.WithDeadline(ctx, end)
	defer cancel()
	req, err := http.NewRequestWithContext(operation, http.MethodPost, permit.GetBaseUrl()+permit.GetResourcePath(), bytes.NewReader(work.GetBodyJson()))
	if err != nil || operation.Err() != nil {
		return refused
	}
	base, ok := adapter.nativeHTTPClient.Transport.(*http.Transport)
	if !ok || base == nil || base.Proxy == nil || base.TLSClientConfig == nil || base.TLSClientConfig.InsecureSkipVerify ||
		base.TLSClientConfig.MinVersion < tls.VersionTLS13 || base.TLSClientConfig.ServerName != "" {
		return refused
	}
	proxy, err := base.Proxy(req)
	if err != nil || proxy == nil || proxy.String() != nativeProxyURL {
		return refused
	}
	signing, err := adapter.readCredential(operation, credentialFromProto(signed))
	defer clear(signing)
	if err != nil || len(signing) < 32 {
		return refused
	}
	if bearer != nil {
		token, err := adapter.readCredential(operation, credentialFromProto(bearer))
		defer clear(token)
		if err != nil || len(token) > 8192 || !workflowBearerToken.Match(token) {
			return refused
		}
		req.Header.Set("Authorization", "Bearer "+string(token))
	}
	if operation.Err() != nil {
		return refused
	}
	id := work.GetAttempt().GetDeliveryId()
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	mac := hmac.New(sha256.New, signing)
	mac.Write([]byte("v1\n" + ts + "\n" + id + "\n" + req.URL.String() + "\n"))
	mac.Write(work.GetBodyJson())
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Kodex-Delivery", id)
	req.Header.Set("Idempotency-Key", id)
	req.Header.Set("X-Kodex-Timestamp", ts)
	req.Header.Set("X-Kodex-Signature", "v1="+hex.EncodeToString(mac.Sum(nil)))
	// Go considers Idempotency-Key replayable. Use one fresh HTTP/1.1 connection and no body rewind.
	// Go допускает повтор при Idempotency-Key. Используем новое соединение HTTP/1.1 без перемотки тела.
	req.GetBody = nil
	transport := base.Clone()
	transport.Proxy = http.ProxyURL(proxy)
	transport.DisableKeepAlives = true
	transport.DisableCompression = true
	transport.MaxResponseHeaderBytes = 32 << 10
	transport.ForceAttemptHTTP2 = false
	transport.TLSClientConfig.NextProtos = []string{"http/1.1"}
	transport.TLSNextProto = nil
	transport.Protocols = new(http.Protocols)
	transport.Protocols.SetHTTP1(true)
	defer transport.CloseIdleConnections()
	var connected atomic.Bool
	trace := &httptrace.ClientTrace{GotConn: func(httptrace.GotConnInfo) { connected.Store(true) }}
	resp, err := transport.RoundTrip(req.WithContext(httptrace.WithClientTrace(operation, trace)))
	if err != nil {
		if !connected.Load() {
			return refused
		}
		return WorkflowDeliveryResult{Outcome: WorkflowUnknown}
	}
	defer resp.Body.Close()
	return workflowResponse(resp)
}

// workflowResponse limits Retry-After to one positive delta and treats ambiguous server failures as uncertain effects.
// workflowResponse ограничивает Retry-After единственной положительной задержкой и сохраняет неопределённость при сбоях сервера.
func workflowResponse(resp *http.Response) WorkflowDeliveryResult {
	// A three-digit status such as 099 may parse but cannot form a valid owner receipt.
	// Трёхзначный статус вроде 099 может пройти разбор, но недопустим в квитанции владельца.
	if resp.StatusCode < 100 || resp.StatusCode > 999 {
		return WorkflowDeliveryResult{Outcome: WorkflowUnknown}
	}
	result := WorkflowDeliveryResult{HTTPStatus: int32(resp.StatusCode)}
	switch {
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		result.Outcome = WorkflowDelivered
	case resp.StatusCode == http.StatusTooManyRequests:
		result.Outcome = "RATE_LIMITED"
	case resp.StatusCode >= 300 && resp.StatusCode < 500 && resp.StatusCode != http.StatusRequestTimeout:
		result.Outcome = "REJECTED"
	default:
		result.Outcome = WorkflowUnknown
	}
	if values := resp.Header.Values("Retry-After"); len(values) == 1 && (resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable) {
		result.RetryAfterSeconds = workflowDelay(values[0], time.Now())
	}
	return result
}

// workflowDelay preserves long Retry-After hints so the owner can disable automatic retries beyond its budget.
// workflowDelay сохраняет длительные задержки Retry-After для запрета автоматических повторов сверх бюджета владельца.
func workflowDelay(value string, now time.Time) int32 {
	if seconds, err := strconv.ParseUint(value, 10, 31); err == nil || errors.Is(err, strconv.ErrRange) {
		return int32(seconds)
	}
	when, err := http.ParseTime(value)
	if err != nil || !when.After(now) {
		return 0
	}
	return int32(min(when.Unix()-now.Unix(), math.MaxInt32))
}
