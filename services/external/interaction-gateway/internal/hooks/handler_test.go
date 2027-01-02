package hooks

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/libs/go/serviceruntime"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// ownerProbe records only approved RPC parameters and permits injecting bounded response faults.
// ownerProbe фиксирует только разрешённые параметры RPC и позволяет внести ограниченные ошибки ответа.
type ownerProbe struct {
	cp.InteractionWorkServiceClient
	event   *cp.ReceiveAutomationEventRequest
	file    *cp.DownloadAutomationFileRequest
	reply   *cp.DownloadAutomationFileResponse
	failure error
}

// ReceiveAutomationEvent copies the owner input without parsing signed bytes, then models an existing receipt.
// ReceiveAutomationEvent фиксирует вход без разбора подписанных байтов и моделирует существующую квитанцию.
func (o *ownerProbe) ReceiveAutomationEvent(_ context.Context, r *cp.ReceiveAutomationEventRequest, _ ...grpc.CallOption) (*cp.ReceiveAutomationEventResponse, error) {
	o.event = r
	return &cp.ReceiveAutomationEventResponse{EventRef: "event_ref", Duplicate: true}, o.failure
}

// DownloadAutomationFile exposes only the configured fragment and the request used for authorization.
// DownloadAutomationFile возвращает только заданный фрагмент и сохраняет запрос для проверки полномочий.
func (o *ownerProbe) DownloadAutomationFile(_ context.Context, r *cp.DownloadAutomationFileRequest, _ ...grpc.CallOption) (*cp.DownloadAutomationFileResponse, error) {
	o.file = r
	return o.reply, o.failure
}

const (
	// originFixture differs from the internal SNI to catch public URL reconstruction mistakes.
	// originFixture отличается от внутреннего SNI для обнаружения ошибок восстановления публичного URL.
	originFixture = "https://hooks.example.test"
	// eventFixture selects a valid source while leaving project and actor resolution to the owner.
	// eventFixture выбирает допустимый источник, оставляя выбор проекта и субъекта владельцу.
	eventFixture = "/api/v1/hooks/valid_endpoint_ref_12345"
	// fileFixture binds the expected delivery to one synthetic file.
	// fileFixture связывает ожидаемую доставку с одним синтетическим файлом.
	fileFixture = "/api/v1/hooks/files/delivery_1/ref_1234"
	// partFixture requests the maximum legal range without optional whitespace.
	// partFixture запрашивает максимальный допустимый диапазон без необязательных пробелов.
	partFixture = `{"offset":17,"limit":524288}`
)

// framedRequest constructs syntactically valid public framing. The MAC is deliberately opaque to the gateway.
// framedRequest формирует корректные заголовки. Подпись намеренно непрозрачна для шлюза.
func framedRequest(path, body string) *http.Request {
	r := httptest.NewRequest(http.MethodPost, originFixture+path, strings.NewReader(body))
	r.RequestURI = path
	r.Header.Set("Content-Type", jsonType)
	r.Header.Set("X-Kodex-Delivery", "delivery_1")
	r.Header.Set("Idempotency-Key", "delivery_1")
	r.Header.Set("X-Kodex-Timestamp", "1798812345")
	r.Header.Set("X-Kodex-Signature", "v1="+strings.Repeat("ab", 32))
	return r
}

// serveProbe simulates a ready owner transport without an external listener.
// serveProbe моделирует готовый транспорт владельца без внешнего порта.
func serveProbe(owner *ownerProbe, r *http.Request) *httptest.ResponseRecorder {
	ready := serviceruntime.NewReadiness()
	ready.Set(true, "ready")
	w := httptest.NewRecorder()
	handler{owner: owner, origin: originFixture, ready: ready, timeout: time.Second}.ServeHTTP(w, r)
	return w
}

// TestEventFraming preserves the original body and pins identity to the configured origin regardless of client headers.
// TestEventFraming сохраняет исходные байты и закрепляет адрес установки независимо от заголовков клиента.
func TestEventFraming(t *testing.T) {
	body := `{"value": false}` + "\n"
	body += strings.Repeat(" ", maxEvent-len(body))
	r := framedRequest(eventFixture, body)
	r.Header.Set("X-Forwarded-Host", "foreign.example.test")
	r.Header.Set("Authorization", "synthetic")
	o := new(ownerProbe)
	w := serveProbe(o, r)
	sig := o.event.GetSignature()
	if w.Code != 202 || w.Body.String() != `{"eventRef":"event_ref","duplicate":true}`+"\n" || w.Header().Get("Cache-Control") != "no-store" ||
		o.event.GetEndpointRef() != "valid_endpoint_ref_12345" || string(o.event.GetBodyJson()) != body || sig.GetOrigin() != originFixture ||
		sig.GetTimestampSeconds() != 1798812345 || sig.GetDeliveryId() != "delivery_1" || !bytes.Equal(sig.GetSignature(), bytes.Repeat([]byte{0xab}, 32)) {
		t.Fatal("owner framing drift")
	}
}

// TestRejectedFraming verifies that ambiguous, oversized or noncanonical inputs cannot reach the owner.
// TestRejectedFraming проверяет, что неоднозначный, чрезмерный или неканонический ввод не доходит до владельца.
func TestRejectedFraming(t *testing.T) {
	for _, test := range []struct {
		code   int
		change func(*http.Request)
	}{
		{404, func(r *http.Request) { r.TLS = nil }},
		{404, func(r *http.Request) { r.Host = "previous.example.test" }},
		{404, func(r *http.Request) { r.RequestURI += "?a=1" }},
		{404, func(r *http.Request) { r.RequestURI = strings.Replace(r.RequestURI, "ref", "%72ef", 1) }},
		{405, func(r *http.Request) { r.Method = http.MethodGet }},
		{401, func(r *http.Request) { r.Header.Add("Idempotency-Key", "delivery_1") }},
		{401, func(r *http.Request) { r.Header.Set("X-Kodex-Delivery", "delivery_2") }},
		{401, func(r *http.Request) { r.Header.Set("X-Kodex-Timestamp", "01234") }},
		{401, func(r *http.Request) { r.Header.Set("X-Kodex-Signature", "v1="+strings.Repeat("A", 64)) }},
		{415, func(r *http.Request) { r.Header.Set("Content-Encoding", "gzip") }},
		{415, func(r *http.Request) { r.Header.Set("Content-Type", "text/plain") }},
		{413, func(r *http.Request) { r.Body = io.NopCloser(strings.NewReader(strings.Repeat("a", maxEvent+1))) }},
	} {
		r := framedRequest(eventFixture, "{}")
		test.change(r)
		owner := new(ownerProbe)
		if w := serveProbe(owner, r); w.Code != test.code || owner.event != nil || owner.file != nil || w.Body.Len() != 0 {
			t.Fatalf("framing response %d, want %d", w.Code, test.code)
		}
	}
	for _, part := range []string{"", partFixture + " ", `{"limit":1,"offset":0}`, `{"offset":-1,"limit":1}`, `{"offset":1,"limit":524289}`, `{"offset":0,"limit":0}`, `{"offset":0,"offset":0,"limit":1}`} {
		owner := new(ownerProbe)
		if w := serveProbe(owner, framedRequest(fileFixture, part)); w.Code != 400 || owner.file != nil {
			t.Fatal("noncanonical part reached owner")
		}
	}
	owner := new(ownerProbe)
	if w := serveProbe(owner, framedRequest(strings.Replace(fileFixture, "delivery_1", "delivery_2", 1), partFixture)); w.Code != 401 || owner.file != nil {
		t.Fatal("foreign delivery reached owner")
	}
}

// TestDownloadFraming validates complete range delivery and rejects unsafe owner metadata or a partial response.
// TestDownloadFraming проверяет выдачу полного диапазона и отказ при опасных метаданных или неполном ответе.
func TestDownloadFraming(t *testing.T) {
	digest := strings.Repeat("a", 64)
	reply := &cp.DownloadAutomationFileResponse{Content: bytes.Repeat([]byte{1}, maxPart), Size: maxPart + 17, Sha256: digest, MediaType: "text/plain; charset=utf-8"}
	owner := &ownerProbe{reply: reply}
	serve := func() *httptest.ResponseRecorder { return serveProbe(owner, framedRequest(fileFixture, partFixture)) }
	w := serve()
	if w.Code != 200 || !bytes.Equal(w.Body.Bytes(), reply.Content) || w.Header().Get("X-Kodex-File-Size") != "524305" || w.Header().Get("X-Kodex-File-SHA256") != digest ||
		w.Header().Get("X-Kodex-File-Media-Type") != reply.MediaType || owner.file.GetOffset() != 17 || owner.file.GetLimit() != maxPart || owner.file.GetFileRef() != "ref_1234" ||
		owner.file.GetDeliveryId() != owner.file.GetSignature().GetDeliveryId() {
		t.Fatal("range metadata or owner scope changed")
	}
	for _, bad := range []*cp.DownloadAutomationFileResponse{nil, {Content: []byte("x"), Size: 19, MediaType: "text/plain", Sha256: digest},
		{Content: []byte("x"), Size: 18, MediaType: "text/plain\r\nX-Untrusted: yes", Sha256: digest}, {Content: []byte("x"), Size: 18, MediaType: "text/plain", Sha256: "invalid"}} {
		owner.reply = bad
		if w = serve(); w.Code != 502 || w.Body.Len() != 0 || w.Header().Get("X-Kodex-File-Size") != "" {
			t.Fatal("unverified response bytes escaped")
		}
	}
}

// TestOwnerFailures limits both operations to the same status mapping without forwarding sensitive error text.
// TestOwnerFailures ограничивает обе операции одинаковыми статусами без передачи чувствительного текста ошибки.
func TestOwnerFailures(t *testing.T) {
	for code, want := range map[codes.Code]int{codes.Unauthenticated: 401, codes.PermissionDenied: 403, codes.NotFound: 404, codes.AlreadyExists: 409, codes.Aborted: 409, codes.FailedPrecondition: 409, codes.OutOfRange: 416, codes.ResourceExhausted: 429, codes.Unavailable: 503, codes.DeadlineExceeded: 503, codes.Internal: 503, codes.InvalidArgument: 400} {
		for _, path := range []string{eventFixture, fileFixture} {
			w := serveProbe(&ownerProbe{failure: status.Error(code, "synthetic diagnostic")}, framedRequest(path, partFixture))
			if w.Code != want || w.Body.Len() != 0 {
				t.Fatalf("invalid translation of %v", code)
			}
		}
	}
}
