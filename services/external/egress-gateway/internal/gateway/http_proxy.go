package gateway

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"io"
	"log"
	"mime"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/textproto"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/codex-k8s/kodex/libs/go/dnsresolver"
	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/external/egress-gateway/internal/connect"
	"github.com/codex-k8s/kodex/services/external/egress-gateway/internal/policy"
)

// publicWebReaderIdentity identifies automated public reads to publishers without exposing tenant, runtime or user data.
// publicWebReaderIdentity обозначает автоматическое чтение для издателей без раскрытия организации, запуска и пользователя.
const publicWebReaderIdentity = "KodexBot/0.1 (+https://github.com/codex-k8s/kodex)"

// errProxyHeaderTooLarge terminates a request before an oversized header is parsed further.
// errProxyHeaderTooLarge прекращает разбор запроса при превышении лимита заголовка.
var errProxyHeaderTooLarge = errors.New("runtime proxy request header is too large")

// runtimeProxyProviderDiscoveryLog defines closed diagnostic fields for approved discovery routes.
// runtimeProxyProviderDiscoveryLog задаёт закрытые поля диагностики разрешённых маршрутов discovery.
const runtimeProxyProviderDiscoveryLog = "Runtime proxy provider discovery: route=%s event=%s outcome=%s status_class=%s failure=%s"

// runtimeProxyProviderDiscoveryShapeLog records only bounded metadata and a schema class, never account values.
// runtimeProxyProviderDiscoveryShapeLog записывает лишь ограниченные метаданные и класс схемы без значений аккаунтов.
const runtimeProxyProviderDiscoveryShapeLog = "Runtime proxy provider discovery: route=ACCOUNTS_CHECK event=RESPONSE_SHAPE content_encoding=%s content_type=%s schema=%s"

// maximumDiscoveryBodyBytes caps diagnostic capture without limiting bytes forwarded to the client.
// maximumDiscoveryBodyBytes ограничивает диагностический захват, не ограничивая пересылаемое клиенту тело.
const maximumDiscoveryBodyBytes = 1 << 20

// discoveryBodyCapture retains at most one byte past the limit so overflow remains distinguishable.
// discoveryBodyCapture хранит не более одного байта сверх лимита, чтобы распознавать превышение.
type discoveryBodyCapture struct{ body []byte }

// Write records only a bounded prefix while reporting the complete write to preserve streaming.
// Write сохраняет только ограниченный префикс, подтверждая всю запись ради непрерывной передачи.
func (capture *discoveryBodyCapture) Write(body []byte) (int, error) {
	remaining := maximumDiscoveryBodyBytes + 1 - len(capture.body)
	if remaining > 0 {
		capture.body = append(capture.body, body[:min(len(body), remaining)]...)
	}
	return len(body), nil
}

// clear zeroes retained response bytes before releasing the diagnostic buffer.
// clear обнуляет сохранённые байты ответа перед освобождением диагностического буфера.
func (capture *discoveryBodyCapture) clear() {
	clear(capture.body)
	capture.body = nil
}

// providerDiscoveryEncoding maps only known content encodings to closed diagnostic labels.
// providerDiscoveryEncoding отображает лишь известные кодировки тела в закрытые диагностические метки.
func providerDiscoveryEncoding(response *http.Response) string {
	if response.Uncompressed {
		return "IDENTITY"
	}
	if len(response.Header.Values("Content-Encoding")) > 1 {
		return "UNKNOWN"
	}
	switch strings.ToLower(strings.TrimSpace(response.Header.Get("Content-Encoding"))) {
	case "", "identity":
		return "IDENTITY"
	case "gzip":
		return "GZIP"
	case "br":
		return "BR"
	case "zstd":
		return "ZSTD"
	case "deflate":
		return "DEFLATE"
	default:
		return "UNKNOWN"
	}
}

// providerDiscoveryContentType classifies one valid media type without retaining private parameters.
// providerDiscoveryContentType классифицирует один корректный media type без сохранения закрытых параметров.
func providerDiscoveryContentType(response *http.Response) string {
	if len(response.Header.Values("Content-Type")) != 1 {
		return "UNKNOWN"
	}
	mediaType, _, err := mime.ParseMediaType(response.Header.Get("Content-Type"))
	if err != nil {
		return "UNKNOWN"
	}
	switch {
	case mediaType == "application/json" || strings.HasSuffix(mediaType, "+json"):
		return "JSON"
	case mediaType == "text/html":
		return "HTML"
	case mediaType == "text/plain":
		return "TEXT"
	default:
		return "UNKNOWN"
	}
}

// providerDiscoveryRoute names only exact authorized provider GET paths for closed diagnostics.
// providerDiscoveryRoute именует в закрытой диагностике только точные разрешённые GET-пути провайдера.
// It never logs host, URL/query, headers, body, or request identity.
// Функция не записывает host, URL/query, заголовки, тело или identity запроса.
func providerDiscoveryRoute(request *http.Request, target connect.Target, access runtimecontract.RuntimeProxyAccess) string {
	if !access.ProviderAccess || target.Hostname != "chatgpt.com" || target.Port != 443 || request == nil || request.URL == nil || request.URL.RawPath != "" || request.Method != http.MethodGet {
		return ""
	}
	switch request.URL.Path {
	case "/backend-api/wham/accounts/check":
		return "ACCOUNTS_CHECK"
	case "/backend-api/wham/config/bundle":
		return "CONFIG_BUNDLE"
	default:
		return ""
	}
}

// proxyUpstreamFailure marks a closed DNS or literal-dial error without exposing an endpoint.
// proxyUpstreamFailure обозначает закрытую ошибку DNS или IP-соединения без раскрытия точки.
type proxyUpstreamFailure string

const (
	// proxyUpstreamDNSFailure identifies failed DNS validation before any upstream dial.
	// proxyUpstreamDNSFailure обозначает ошибку проверки DNS до соединения с upstream.
	proxyUpstreamDNSFailure proxyUpstreamFailure = "DNS"
	// proxyUpstreamDialFailure identifies failed connection attempts to validated literal addresses.
	// proxyUpstreamDialFailure обозначает неудачные соединения с проверенными точными адресами.
	proxyUpstreamDialFailure proxyUpstreamFailure = "DIAL"
)

// Error returns a fixed message so wrapped failures cannot reveal private upstream details.
// Error возвращает постоянный текст, чтобы обёртки не раскрывали детали upstream.
func (failure proxyUpstreamFailure) Error() string { return "runtime proxy upstream connection failed" }

// providerDiscoveryFailure maps transport and TLS failures to a finite diagnostic vocabulary.
// providerDiscoveryFailure сводит транспортные и TLS-сбои к конечному набору диагностических меток.
func providerDiscoveryFailure(err error, tlsFailed bool) string {
	var upstreamFailure proxyUpstreamFailure
	if errors.As(err, &upstreamFailure) {
		switch upstreamFailure {
		case proxyUpstreamDNSFailure, proxyUpstreamDialFailure:
			return string(upstreamFailure)
		}
	}
	if errors.Is(err, context.Canceled) {
		return "CANCELLED"
	}
	if errors.Is(err, context.DeadlineExceeded) || isTimeout(err) {
		return "TIMEOUT"
	}
	if tlsFailed {
		return "TLS"
	}
	return "UNKNOWN"
}

// providerDiscoveryStatusClass reports only a bounded HTTP status family.
// providerDiscoveryStatusClass сообщает лишь ограниченный класс HTTP-статуса.
func providerDiscoveryStatusClass(status int) string {
	switch {
	case status >= 100 && status < 200:
		return "1XX"
	case status >= 200 && status < 300:
		return "2XX"
	case status >= 300 && status < 400:
		return "3XX"
	case status >= 400 && status < 500:
		return "4XX"
	case status >= 500 && status < 600:
		return "5XX"
	default:
		return "UNKNOWN"
	}
}

// providerDiscoveryBodyFailure distinguishes cancellation, timeout, and other body I/O failures.
// providerDiscoveryBodyFailure различает отмену, срок ожидания и прочие ошибки чтения тела.
func providerDiscoveryBodyFailure(err error) string {
	if errors.Is(err, context.Canceled) {
		return "CANCELLED"
	}
	if errors.Is(err, context.DeadlineExceeded) || isTimeout(err) {
		return "TIMEOUT"
	}
	return "IO"
}

// modelPOSTUpstreamOutcome reports TLS failures from the observed handshake, including TLS timeouts.
// A caller cancellation retains its own classification.
// modelPOSTUpstreamOutcome выделяет ошибки наблюдаемого TLS-рукопожатия, включая истечение его срока.
// Отмена вызывающей стороны сохраняет свой класс.
func modelPOSTUpstreamOutcome(err error, tlsFailed bool) string {
	if tlsFailed && !errors.Is(err, context.Canceled) {
		return "upstream_tls"
	}
	return "upstream_" + strings.ToLower(providerDiscoveryFailure(err, false))
}

// proxyResponseNeedsChunked selects HTTP/1.1 chunking only when an eligible response body has unknown length.
// proxyResponseNeedsChunked выбирает HTTP/1.1 chunked лишь для допустимого тела неизвестной длины.
func proxyResponseNeedsChunked(response *http.Response, method string) bool {
	return response.ContentLength < 0 && response.Body != nil && response.Body != http.NoBody && method != http.MethodHead &&
		response.StatusCode >= 200 && response.StatusCode != http.StatusNoContent &&
		response.StatusCode != http.StatusResetContent && response.StatusCode != http.StatusNotModified
}

// proxyTLS terminates authenticated CONNECT TLS, validates SNI and one HTTP request, then proxies through pinned DNS.
// proxyTLS завершает TLS аутентифицированного CONNECT, проверяет SNI и один HTTP-запрос, затем проксирует через закреплённый DNS.
func (server *Server) proxyTLS(client net.Conn, reader *bufio.Reader, target connect.Target, access runtimecontract.RuntimeProxyAccess, limits policy.Limits) {
	if reader.Buffered() != 0 || server.interceptCA == nil {
		server.metrics.Connection("rejected", "proxy", "malformed")
		return
	}
	certificate, err := server.interceptCA.certificateFor(target.Hostname)
	if err != nil {
		server.metrics.Connection("failed", "proxy", "certificate")
		return
	}
	connection := tls.Server(client, &tls.Config{
		MinVersion:   tls.VersionTLS12,
		Certificates: []tls.Certificate{certificate},
		NextProtos:   []string{"http/1.1"},
	})
	if err := connection.SetDeadline(time.Now().Add(duration(limits.ClientHelloTimeoutMilliseconds))); err != nil || connection.Handshake() != nil {
		server.metrics.Connection("rejected", "proxy", "tls")
		return
	}
	state := connection.ConnectionState()
	if !strings.EqualFold(strings.TrimSuffix(state.ServerName, "."), target.Hostname) {
		server.metrics.Connection("rejected", "proxy", "sni")
		return
	}
	_ = connection.SetDeadline(time.Time{})
	if !server.markEstablished(client) {
		server.metrics.Connection("rejected", "proxy", "not_ready")
		return
	}
	if server.draining.Load() || connection.SetReadDeadline(time.Now().Add(duration(limits.IdleTimeoutMilliseconds))) != nil {
		return
	}
	requests := bufio.NewReaderSize(&boundedProxyHeaderReader{source: connection, maximum: limits.MaximumHeaderBytes}, limits.MaximumHeaderBytes)
	request, err := http.ReadRequest(requests)
	if err != nil {
		if !errors.Is(err, io.EOF) && !isTimeout(err) {
			server.metrics.Connection("rejected", "proxy", "request")
		}
		return
	}
	route := providerDiscoveryRoute(request, target, access)
	responsesDiagnostic := newProviderResponsesDiagnostic(request, target, access)
	if !proxyRequestAllowed(request, target, access) || access.WebRead != nil && requests.Buffered() != 0 {
		responsesDiagnostic.policy(false, providerResponsesPolicyFailure(request, target, access))
		if route != "" {
			log.Printf(runtimeProxyProviderDiscoveryLog, route, "POLICY", "DENIED", "NONE", "NONE")
		}
		if access.WebRead == nil {
			_ = request.Body.Close()
		}
		writeProxyError(connection, http.StatusForbidden, limits)
		server.metrics.Connection("rejected", "proxy", "policy")
		return
	}
	websocket := hasWebSocketUpgrade(request.Header)
	local := localModelEndpoint(access.ModelProvider)
	modelPOST := server.authenticated && access.WebRead == nil && !websocket && request.Method == http.MethodPost && request.URL.RawPath == "" &&
		(local != nil || access.ProviderAllowsRequest(target.Hostname, request.URL.Path, request.Method))
	upstream := upstreamRequest(request, target)
	if local != nil {
		prepareLocalModelRequest(upstream, local)
	}
	parent := server.context
	if modelPOST {
		parent = server.modelBodies
	}
	upstreamContext, cancelUpstream := context.WithCancelCause(parent)
	defer cancelUpstream(nil)
	var stopAdmissionCancel func() bool
	if modelPOST {
		// Stop the request on lifecycle cancellation until the provider accepts it.
		// До подтверждения запроса провайдером отмена процесса прерывает запрос.
		stopAdmissionCancel = context.AfterFunc(server.context, func() {
			cancelUpstream(context.Cause(server.context))
		})
		defer stopAdmissionCancel()
	}
	if access.WebRead != nil {
		// The inner CONNECT remains TLS/443 even for a signed HTTP origin. Rebuild
		// the request headers here so no proxy, provider or client metadata reaches it.
		// Внутренний CONNECT сохраняет TLS/443 даже для подписанного HTTP-адреса.
		// Собираем заголовки заново, чтобы исключить передачу данных прокси, провайдера и клиента.
		endpoint, ok := access.WebRead.TargetAt(time.Now())
		if !ok {
			writeProxyError(connection, http.StatusForbidden, limits)
			return
		}
		upstream.URL.Scheme = endpoint.Scheme
		if endpoint.Scheme == "http" {
			target.Port = 80
		}
		upstream.Header = make(http.Header)
		upstream.Header.Set("Accept", request.Header.Get("Accept"))
		if request.Header.Get("Accept-Encoding") == "identity" {
			upstream.Header.Set("Accept-Encoding", "identity")
		}
		upstream.Header.Set("User-Agent", publicWebReaderIdentity)
		readContext, cancelRead := context.WithDeadline(upstreamContext, time.UnixMilli(access.WebRead.ExpiresAtUnixMilli))
		defer cancelRead()
		upstreamContext = readContext
	}
	upstream = upstream.WithContext(upstreamContext)
	var tlsFailed atomic.Bool
	if route != "" {
		log.Printf(runtimeProxyProviderDiscoveryLog, route, "POLICY", "ALLOWED", "NONE", "NONE")
	}
	responsesDiagnostic.policy(true, "NONE")
	if modelPOST || route != "" || responsesDiagnostic.enabled() {
		upstream = upstream.WithContext(httptrace.WithClientTrace(upstream.Context(), &httptrace.ClientTrace{
			TLSHandshakeDone: func(_ tls.ConnectionState, err error) { tlsFailed.Store(err != nil) },
		}))
	}
	transport := server.proxyTransportForAccess(target, limits, access)
	if modelPOST {
		// A verified model may process the prompt before it sends headers. Keep the
		// CONNECT and discovery deadlines separate from this bounded idle wait.
		// Проверенная модель может обработать запрос до отправки заголовков.
		// Ожидание ограничено сроком простоя и не меняет сроки CONNECT и чтения каталога.
		transport.ResponseHeaderTimeout = duration(limits.IdleTimeoutMilliseconds)
	}
	// RFC 6455 Upgrade требует HTTP/1.1, а не HTTP/2 extended CONNECT.
	transport.ForceAttemptHTTP2 = !websocket && local == nil
	transport.DisableKeepAlives = local != nil
	defer transport.CloseIdleConnections()
	if websocket {
		upstream.Header.Set("Connection", "Upgrade")
		upstream.Header.Set("Upgrade", "websocket")
	}
	if server.draining.Load() || server.context.Err() != nil {
		return
	}
	response, roundTripErr := transport.RoundTrip(upstream)
	if roundTripErr != nil {
		if modelPOST {
			server.metrics.ModelPOST(modelPOSTUpstreamOutcome(roundTripErr, tlsFailed.Load()), "NONE")
		}
		responsesDiagnostic.upstream(0, roundTripErr, tlsFailed.Load())
		if route != "" {
			log.Printf(runtimeProxyProviderDiscoveryLog, route, "UPSTREAM", "FAILED", "NONE", providerDiscoveryFailure(roundTripErr, tlsFailed.Load()))
		}
		_ = request.Body.Close()
		writeProxyError(connection, http.StatusBadGateway, limits)
		server.metrics.Connection("failed", "proxy", "upstream")
		return
	}
	if modelPOST {
		if response.StatusCode >= 200 && response.StatusCode < 300 && server.context.Err() == nil {
			stopAdmissionCancel()
		}
		server.metrics.ModelPOSTHTTPError(response.StatusCode)
	}
	responsesDiagnostic.upstream(response.StatusCode, nil, false)
	if route != "" {
		log.Printf(runtimeProxyProviderDiscoveryLog, route, "UPSTREAM", "RESPONSE", providerDiscoveryStatusClass(response.StatusCode), "NONE")
	}
	if local != nil && (response.StatusCode < 200 || response.StatusCode >= 300 && response.StatusCode < 400 || response.StatusCode >= 600) {
		if modelPOST {
			server.metrics.ModelPOST("proxy_protocol", providerDiscoveryStatusClass(response.StatusCode))
		}
		_ = response.Body.Close()
		writeProxyError(connection, http.StatusBadGateway, limits)
		server.metrics.Connection("rejected", "proxy", "policy")
		return
	}
	if local != nil {
		sanitizeLocalModelResponse(response)
	}
	if response.StatusCode == http.StatusSwitchingProtocols {
		if !websocket || !validWebSocketResponse(response, request) {
			if modelPOST {
				server.metrics.ModelPOST("proxy_protocol", providerDiscoveryStatusClass(response.StatusCode))
			}
			responsesDiagnostic.upgrade("REJECTED", response.StatusCode)
			_ = response.Body.Close()
			writeProxyError(connection, http.StatusBadGateway, limits)
			server.metrics.Connection("rejected", "proxy", "policy")
			return
		}
		server.forwardWebSocket(connection, requests, response, limits, responsesDiagnostic)
		return
	}
	if websocket {
		responsesDiagnostic.upgrade("REJECTED", response.StatusCode)
	}
	stripHopByHop(response.Header)
	// Downstream TLS допускает только HTTP/1.1, независимо от upstream ALPN.
	response.Proto, response.ProtoMajor, response.ProtoMinor = "HTTP/1.1", 1, 1
	if proxyResponseNeedsChunked(response, request.Method) {
		response.TransferEncoding = []string{"chunked"}
	}
	response.Header.Set("Connection", "close")
	response.Close = true
	var capture *discoveryBodyCapture
	if route == "ACCOUNTS_CHECK" {
		capture = &discoveryBodyCapture{body: make([]byte, 0, maximumDiscoveryBodyBytes+1)}
		defer capture.clear()
		response.Body = struct {
			io.Reader
			io.Closer
		}{io.TeeReader(response.Body, capture), response.Body}
	}
	writeErr := writeProxyHTTPResponse(connection, response, limits, upstreamContext, cancelUpstream)
	if writeErr != nil {
		if modelPOST {
			server.metrics.ModelPOST("proxy_"+strings.ToLower(providerDiscoveryBodyFailure(writeErr)), providerDiscoveryStatusClass(response.StatusCode))
		}
		responsesDiagnostic.body(response.StatusCode, writeErr)
		if capture != nil {
			capture.clear()
		}
		if route != "" {
			log.Printf(runtimeProxyProviderDiscoveryLog, route, "UPSTREAM_BODY", "FAILED", providerDiscoveryStatusClass(response.StatusCode), providerDiscoveryBodyFailure(writeErr))
		}
		_ = response.Body.Close()
		server.metrics.Connection("failed", "proxy", "io")
		return
	}
	var encoding, contentType, shape string
	if capture != nil {
		encoding, contentType = providerDiscoveryEncoding(response), providerDiscoveryContentType(response)
		shape = "ENCODED_NOT_CHECKED"
		if len(capture.body) > maximumDiscoveryBodyBytes {
			shape = "BOUND_EXCEEDED"
		} else if encoding == "IDENTITY" {
			shape = classifyAccountsCheckShape(capture.body)
		}
		capture.clear()
	}
	_ = response.Body.Close()
	if modelPOST {
		server.metrics.ModelPOST("forwarded", providerDiscoveryStatusClass(response.StatusCode))
	}
	responsesDiagnostic.body(response.StatusCode, nil)
	if route != "" {
		log.Printf(runtimeProxyProviderDiscoveryLog, route, "UPSTREAM_BODY", "COMPLETED", providerDiscoveryStatusClass(response.StatusCode), "NONE")
	}
	if capture != nil {
		log.Printf(runtimeProxyProviderDiscoveryShapeLog, encoding, contentType, shape)
	}
	server.metrics.Connection("completed", "proxy", "none")
}

// boundedProxyHeaderReader counts header bytes only until the first CRLFCRLF request boundary.
// boundedProxyHeaderReader считает байты заголовка лишь до первого разделителя CRLFCRLF.
type boundedProxyHeaderReader struct {
	source   io.Reader
	maximum  int
	consumed int
	matched  int
}

// Read rejects an over-budget header without imposing the same bound on the request body.
// Read отклоняет заголовок сверх лимита, не распространяя этот лимит на тело запроса.
func (reader *boundedProxyHeaderReader) Read(buffer []byte) (int, error) {
	read, err := reader.source.Read(buffer)
	for index, value := range buffer[:read] {
		reader.consumed++
		switch reader.matched {
		case 0, 2:
			if value == '\r' {
				reader.matched++
			} else {
				reader.matched = 0
			}
		case 1, 3:
			if value == '\n' {
				reader.matched++
			} else {
				reader.matched = 0
			}
		}
		if reader.matched == 4 {
			return read, err
		}
		if reader.consumed > reader.maximum {
			return index + 1, errProxyHeaderTooLarge
		}
	}
	return read, err
}

// proxyRequestAllowed is the authoritative request predicate for exact provider paths or scoped user web access.
// proxyRequestAllowed — авторитетный предикат запроса для точных путей провайдера или ограниченного web-доступа.
func proxyRequestAllowed(request *http.Request, target connect.Target, access runtimecontract.RuntimeProxyAccess) bool {
	if request == nil || request.Method == http.MethodConnect || request.URL == nil || request.URL.IsAbs() || request.RequestURI == "" {
		return false
	}
	if endpoint := localModelEndpoint(access.ModelProvider); endpoint != nil {
		return access.WebRead == nil && localModelRequestAllowed(request, target, access, endpoint)
	}
	if access.WebRead != nil {
		return exactWebReadRequestAllowed(request, target, *access.WebRead)
	}
	host := request.Host
	if host == "" {
		host = request.URL.Host
	}
	if parsedHost, parsedPort, err := net.SplitHostPort(host); err == nil {
		if parsedPort != "443" {
			return false
		}
		host = parsedHost
	}
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if host != target.Hostname {
		return false
	}
	if hasWebSocketUpgrade(request.Header) {
		return request.URL.RawPath == "" && access.ProviderAccess && access.ModelProvider == nil && runtimecontract.RuntimeProviderAllowsWebSocket(host, request.URL.Path, request.Method) && validWebSocketRequest(request)
	}
	if request.URL.RawPath == "" && access.ProviderAllowsRequest(host, request.URL.Path, request.Method) {
		return true
	}
	return runtimecontract.RuntimeWebAccessAllowsRequest(access.WebAccess, host, request.Method) && runtimecontract.RuntimeProxyWebPathAllowed(request.URL)
}

// exactWebReadRequestAllowed applies the short signed target scope after TLS and before DNS or upstream I/O.
// exactWebReadRequestAllowed применяет короткий подписанный допуск после TLS и до DNS или обращения к upstream.
func exactWebReadRequestAllowed(request *http.Request, target connect.Target, grant runtimecontract.RuntimeWebReadGrant) bool {
	endpoint, ok := grant.TargetAt(time.Now())
	if !ok || target.Port != 443 || target.Hostname != endpoint.Hostname() ||
		!strings.EqualFold(request.Host, endpoint.Host) && !strings.EqualFold(request.Host, endpoint.Host+":443") ||
		request.Method != http.MethodGet || request.RequestURI != endpoint.RequestURI() ||
		request.URL.RequestURI() != request.RequestURI || !runtimecontract.RuntimeProxyWebPathAllowed(request.URL) ||
		request.ContentLength != 0 || request.Body != nil && request.Body != http.NoBody ||
		len(request.TransferEncoding) != 0 || len(request.Trailer) != 0 {
		return false
	}
	for key, values := range request.Header {
		switch strings.ToLower(key) {
		case "authorization", "cookie", "cookie2", "proxy-authorization", "upgrade", "expect", "trailer", "transfer-encoding":
			return false
		case "connection":
			for _, value := range values {
				for _, token := range strings.Split(value, ",") {
					if strings.EqualFold(strings.TrimSpace(token), "upgrade") {
						return false
					}
				}
			}
		}
	}
	return true
}

// upstreamRequest clones an allowed request for exact HTTPS target routing and removes proxy credentials.
// upstreamRequest копирует разрешённый запрос для точной HTTPS-цели и удаляет реквизиты прокси.
func upstreamRequest(request *http.Request, target connect.Target) *http.Request {
	result := request.Clone(request.Context())
	result.RequestURI = ""
	result.URL.Scheme = "https"
	result.URL.Host = target.Hostname
	result.Host = target.Hostname
	result.Header = request.Header.Clone()
	stripHopByHop(result.Header)
	result.Header.Del("Proxy-Authorization")
	result.Header.Del("Proxy-Connection")
	return result
}

// stripHopByHop removes fixed hop-by-hop fields and those nominated by Connection before forwarding.
// stripHopByHop удаляет фиксированные и перечисленные в Connection переходные заголовки перед пересылкой.
func stripHopByHop(header http.Header) {
	for _, value := range header.Values("Connection") {
		for _, name := range strings.Split(value, ",") {
			header.Del(textproto.CanonicalMIMEHeaderKey(strings.TrimSpace(name)))
		}
	}
	for _, name := range []string{"Connection", "Keep-Alive", "Proxy-Authenticate", "Proxy-Authorization", "Proxy-Connection", "TE", "Trailer", "Transfer-Encoding", "Upgrade"} {
		header.Del(name)
	}
}

// proxyTransport resolves and validates fresh DNS, dials only literals, and verifies upstream TLS for the exact host.
// proxyTransport проверяет свежий DNS, соединяется только по IP и проверяет upstream TLS для точного хоста.
func (server *Server) proxyTransport(target connect.Target, limits policy.Limits) *http.Transport {
	return server.proxyTransportForAccess(target, limits, runtimecontract.RuntimeProxyAccess{})
}

// proxyTransportForAccess permits configured literal routing only with the matching signed provider grant.
// proxyTransportForAccess допускает configured literal routing только с matching signed provider grant.
func (server *Server) proxyTransportForAccess(target connect.Target, limits policy.Limits, access runtimecontract.RuntimeProxyAccess) *http.Transport {
	return &http.Transport{
		Proxy: nil,
		DialContext: func(ctx context.Context, _, address string) (net.Conn, error) {
			if endpoint := localModelEndpoint(access.ModelProvider); endpoint != nil {
				route := access.ModelProvider
				port, err := strconv.ParseUint(endpoint.Port(), 10, 16)
				if err != nil || !access.ProviderAccess || access.WebRead != nil || route.Validate() != nil ||
					target.Port != 443 || target.Hostname != route.ProxyHostname() || address != endpoint.Host {
					return nil, proxyUpstreamDialFailure
				}
				connection, err := server.dialPinnedPort(ctx, route.AddressCIDRs, uint16(port), duration(limits.DialTimeoutMilliseconds))
				if err != nil {
					return nil, proxyUpstreamDialFailure
				}
				return connection, nil
			}
			if access.ModelProvider != nil {
				if !access.ProviderAccess || !access.ModelProvider.AllowsHost(target.Hostname) || target.Port != 443 {
					return nil, proxyUpstreamDialFailure
				}
				connection, err := server.dialModelProvider(ctx, *access.ModelProvider, duration(limits.DialTimeoutMilliseconds))
				if err != nil {
					return nil, proxyUpstreamDialFailure
				}
				return connection, nil
			}
			snapshot, err := server.resolver.Resolve(ctx, target.Hostname)
			if err != nil || dnsresolver.ValidateAddresses(snapshot.Addresses) != nil || !time.Now().Before(snapshot.ExpiresAt) {
				return nil, proxyUpstreamDNSFailure
			}
			connection, err := server.dial(snapshot, target.Port, duration(limits.DialTimeoutMilliseconds))
			if err != nil {
				return nil, proxyUpstreamDialFailure
			}
			return connection, nil
		},
		TLSClientConfig:       &tls.Config{MinVersion: tls.VersionTLS12, ServerName: target.Hostname, RootCAs: server.upstreamRoots},
		ForceAttemptHTTP2:     true,
		ResponseHeaderTimeout: duration(limits.HeaderTimeoutMilliseconds),
		IdleConnTimeout:       duration(limits.IdleTimeoutMilliseconds),
		MaxIdleConns:          2,
		MaxIdleConnsPerHost:   2,
	}
}

// writeProxyError sends a bounded, non-cacheable HTTP error without forwarding upstream details.
// writeProxyError отправляет ограниченную некэшируемую HTTP-ошибку без деталей upstream.
func writeProxyError(connection net.Conn, status int, limits policy.Limits) {
	_ = connection.SetWriteDeadline(time.Now().Add(duration(limits.WriteTimeoutMilliseconds)))
	response := &http.Response{StatusCode: status, Status: http.StatusText(status), ProtoMajor: 1, ProtoMinor: 1,
		Header: http.Header{"Content-Type": []string{"text/plain; charset=utf-8"}, "Cache-Control": []string{"no-store"}, "Connection": []string{"close"}},
		Body:   io.NopCloser(strings.NewReader(http.StatusText(status) + "\n")), Close: true}
	response.ContentLength = int64(len(http.StatusText(status)) + 1)
	_ = response.Write(connection)
}

// isTimeout recognizes a wrapped network timeout for closed failure classification.
// isTimeout распознаёт обёрнутый сетевой timeout для закрытой классификации ошибки.
func isTimeout(err error) bool {
	var networkError net.Error
	return errors.As(err, &networkError) && networkError.Timeout()
}
