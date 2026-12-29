package gateway

import (
	"net/http"
	"net/url"
	"strings"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/external/egress-gateway/internal/connect"
)

// localModelEndpoint reads the HTTP authority exclusively from an approved catalog route.
// The client only sees the internal TLS name and never supplies an upstream address or port.
// localModelEndpoint берёт адрес HTTP исключительно из разрешённого маршрута каталога.
// Клиент видит только внутреннее TLS-имя и не задаёт адрес или порт внешнего сервера.
func localModelEndpoint(route *runtimecontract.ModelProviderRoute) *url.URL {
	if route == nil || !runtimecontract.IsLocalModelProviderURL(route.BaseURL) {
		return nil
	}
	endpoint, _ := url.Parse(route.BaseURL)
	return endpoint
}

// localModelRequestAllowed binds one TLS request to the exact API path, method and credential header.
// User web grants, encoded paths, query strings, upgrades and trailers cannot extend the route.
// localModelRequestAllowed сверяет метод, точный путь API и заголовок ключа одного TLS-запроса.
// Разрешения на веб-доступ, кодированные пути, параметры, смена протокола и трейлеры не расширяют маршрут.
func localModelRequestAllowed(request *http.Request, target connect.Target, access runtimecontract.RuntimeProxyAccess, endpoint *url.URL) bool {
	route := access.ModelProvider
	if target.Port != 443 || target.Hostname != route.ProxyHostname() ||
		request.Host != target.Hostname && request.Host != target.Hostname+":443" ||
		request.URL.RawPath != "" || request.RequestURI != request.URL.Path || request.URL.RequestURI() != request.RequestURI ||
		!access.ProviderAllowsRequest(endpoint.Hostname(), request.URL.Path, request.Method) ||
		hasWebSocketUpgrade(request.Header) || len(request.Trailer) != 0 || request.Header.Get("Expect") != "" ||
		headerToken(request.Header, "Connection", "Authorization") || headerToken(request.Header, "Connection", "X-Api-Key") ||
		request.Method == http.MethodGet && (request.ContentLength != 0 || len(request.TransferEncoding) != 0) {
		return false
	}
	if route.API == runtimecontract.ModelAPIMessages {
		return len(request.Header.Values("Authorization")) == 0 &&
			len(request.Header.Values("X-Api-Key")) == 1 && request.Header.Get("X-Api-Key") != ""
	}
	token, ok := strings.CutPrefix(request.Header.Get("Authorization"), "Bearer ")
	return ok && token != "" && len(request.Header.Values("Authorization")) == 1 &&
		len(request.Header.Values("X-Api-Key")) == 0
}

// prepareLocalModelRequest replaces the internal TLS authority and forwards only model protocol headers.
// It prevents cookies, proxy credentials and routing overrides from reaching the local HTTP server.
// prepareLocalModelRequest заменяет внутреннее TLS-имя и передаёт только заголовки протокола модели.
// Закрывает передачу cookies, реквизитов прокси и заголовков смены адреса на локальный сервер HTTP.
func prepareLocalModelRequest(upstream *http.Request, endpoint *url.URL) {
	upstream.URL.Scheme, upstream.URL.Host, upstream.Host = endpoint.Scheme, endpoint.Host, endpoint.Host
	headers := make(http.Header)
	for _, name := range []string{"Authorization", "X-Api-Key", "Anthropic-Version", "Anthropic-Beta", "Accept"} {
		if value := upstream.Header.Get(name); value != "" {
			headers.Set(name, value)
		}
	}
	if upstream.Method == http.MethodPost {
		headers.Set("Content-Type", "application/json")
	}
	upstream.Header = headers
}

// sanitizeLocalModelResponse removes untrusted status text, cookies, redirect hints and reflected errors.
// Successful model data retains its original streaming body and framing.
// sanitizeLocalModelResponse удаляет недоверенный текст статуса, cookies, указания перенаправления и тела ошибок.
// Успешный ответ модели сохраняет исходное потоковое тело и способ передачи.
func sanitizeLocalModelResponse(response *http.Response) {
	response.Status = http.StatusText(response.StatusCode)
	headers := make(http.Header)
	headers.Set("Cache-Control", "no-store")
	if response.StatusCode >= 400 {
		_ = response.Body.Close()
		response.Body = http.NoBody
		response.ContentLength = 0
		response.TransferEncoding = nil
	} else {
		for _, name := range []string{"Content-Type", "Content-Encoding"} {
			if value := response.Header.Get(name); value != "" {
				headers.Set(name, value)
			}
		}
	}
	response.Header, response.Trailer = headers, nil
}
