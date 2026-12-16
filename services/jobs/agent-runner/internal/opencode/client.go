// Package opencode implements the pinned upstream HTTP boundary, not an agent loop or an authority source.
// Package opencode реализует закреплённую HTTP-границу upstream, а не агентный цикл или источник полномочий.
package opencode

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/codex-k8s/kodex/libs/go/internalrpcauth"
)

const (
	// maximumResponseBytes bounds one paginated response, never the lifetime transcript.
	// maximumResponseBytes ограничивает один постраничный ответ, а не всю историю сессии.
	maximumResponseBytes = 16 << 20
	// maximumEventBytes bounds one event while a caller-owned context bounds stream lifetime.
	// maximumEventBytes ограничивает одно событие; срок потока задаёт контекст вызывающего.
	maximumEventBytes = 1 << 20
)

var (
	// ErrProtocol rejects malformed native data without exposing its content or credentials.
	// ErrProtocol отклоняет неверные native-данные без раскрытия содержимого или credentials.
	ErrProtocol = errors.New("OpenCode API protocol is invalid")
	// ErrUnavailable preserves an uncertain transport outcome without permitting write replay.
	// ErrUnavailable сохраняет неопределённый исход транспорта, не разрешая повтор записи.
	ErrUnavailable = errors.New("OpenCode API is unavailable; reconcile before repeating a write")
	// ErrAuthentication classifies an upstream credential rejection without retaining its raw body.
	// ErrAuthentication обозначает upstream credential rejection без сохранения raw body.
	ErrAuthentication = errors.New("OpenCode model provider authentication was rejected")
	// ErrQuotaExceeded identifies an explicit provider quota failure without exposing the provider body.
	// ErrQuotaExceeded обозначает явное исчерпание квоты провайдера без раскрытия его ответа.
	ErrQuotaExceeded = errors.New("OpenCode model provider quota was exceeded")
	// nativeSessionPattern accepts only bounded upstream session identifiers, never paths or URLs.
	// nativeSessionPattern принимает ограниченные upstream session ID, а не пути или URL.
	nativeSessionPattern = regexp.MustCompile(`^ses_[A-Za-z0-9]{1,100}$`)
	// nativeMessagePattern accepts the upstream message alphabet without deriving execution authority.
	// nativeMessagePattern принимает алфавит upstream message ID, не выводя из него полномочия.
	nativeMessagePattern = regexp.MustCompile(`^msg_[A-Za-z0-9]{1,100}$`)
)

// APIError exposes only the native HTTP status; response bodies are private and are never errors.
// APIError раскрывает только HTTP-статус upstream; приватное тело ответа в ошибку не попадает.
type APIError struct{ Status int }

// Error returns fixed diagnostic text; callers inspect Status without parsing provider text.
// Error возвращает фиксированный текст; вызывающий проверяет Status без разбора текста провайдера.
func (failure *APIError) Error() string { return "OpenCode API request rejected" }

// Client talks only to one private loopback server. Its methods do not authorize a Kodex session.
// Client обращается к одному private loopback server; его методы не авторизуют сессию Kodex.
type Client struct {
	// ImageInput is pinned from the verified model profile before the first turn or delivery.
	// ImageInput задаётся проверенным профилем модели до первого хода или доставки.
	ImageInput bool
	origin     string
	username   string
	password   string
	http       *http.Client
}

// Event is an upstream observation. Neither an event type nor its text grants tool authority.
// Event содержит наблюдение upstream; ни type, ни текст события не дают полномочий инструментам.
type Event struct {
	Type string          `json:"type"`
	Data json.RawMessage `json:"data"`
}

// NewClient closes redirects, environment proxies and non-loopback endpoints before retaining local auth.
// NewClient закрывает redirects, environment proxy и внешние endpoints до сохранения локальной авторизации.
func NewClient(origin, username, password string) (*Client, error) {
	endpoint, err := url.Parse(origin)
	if err != nil || endpoint.Scheme != "http" || endpoint.Hostname() != "127.0.0.1" ||
		endpoint.User != nil || endpoint.Path != "" || endpoint.RawPath != "" || endpoint.RawQuery != "" ||
		endpoint.ForceQuery || endpoint.Fragment != "" || username == "" || strings.ContainsAny(username, ":\r\n") ||
		len(username) > 128 || len(password) < 24 || len(password) > 256 || strings.ContainsAny(password, "\r\n") {
		return nil, ErrProtocol
	}
	port, err := strconv.Atoi(endpoint.Port())
	if err != nil || port < 1024 || port > 65535 || endpoint.Host != net.JoinHostPort("127.0.0.1", strconv.Itoa(port)) {
		return nil, ErrProtocol
	}
	transport := &http.Transport{
		DialContext:  (&net.Dialer{Timeout: 2 * time.Second}).DialContext,
		MaxIdleConns: 4, MaxIdleConnsPerHost: 4, MaxConnsPerHost: 4, IdleConnTimeout: 30 * time.Second,
	}
	return &Client{origin: origin, username: username, password: password, http: &http.Client{
		Transport:     transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}, nil
}

// Close releases idle connections; process/writer join remains the owning runtime's responsibility.
// Close освобождает idle connections; ожидание process/writer остаётся обязанностью владельца runtime.
func (client *Client) Close() { client.http.CloseIdleConnections() }

// Events applies bounded per-frame decoding and synchronous backpressure without a lifetime event ceiling.
// Events ограничивает каждый frame и применяет backpressure без предела количества событий за всю сессию.
func (client *Client) Events(ctx context.Context, consume func(Event) error) error {
	return client.events(ctx, consume, nil)
}

// events acknowledges the established SSE response before a caller submits the new native message.
// events подтверждает установленный SSE response до отправки нового native-сообщения вызывающим.
func (client *Client) events(ctx context.Context, consume func(Event) error, ready chan<- struct{}) error {
	if consume == nil {
		return ErrProtocol
	}
	response, err := client.request(ctx, http.MethodGet, "/api/event", nil)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if ready != nil {
		close(ready)
	}
	scanner := bufio.NewScanner(response.Body)
	scanner.Buffer(make([]byte, 4096), maximumEventBytes)
	var frame bytes.Buffer
	for scanner.Scan() {
		line := scanner.Text()
		if line == "" {
			if frame.Len() != 0 {
				var event Event
				if decodeNativeJSON(frame.Bytes(), &event) != nil || event.Type == "" {
					return ErrProtocol
				}
				if err := consume(event); err != nil {
					return err
				}
				frame.Reset()
			}
			continue
		}
		if value, ok := strings.CutPrefix(line, "data:"); ok {
			if frame.Len()+len(value)+1 > maximumEventBytes {
				return ErrProtocol
			}
			frame.WriteString(strings.TrimPrefix(value, " "))
			frame.WriteByte('\n')
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return ErrUnavailable
}

// call decodes one duplicate-free native response and never includes raw errors in diagnostics.
// call разбирает один native-ответ без дубликатов и не включает сырые ошибки в диагностику.
func (client *Client) call(ctx context.Context, method, path string, input, output any) error {
	_, err := client.callHeaders(ctx, method, path, input, output)
	return err
}

// callHeaders decodes one bounded native response while retaining metadata required by native pagination.
// callHeaders разбирает один bounded native response и сохраняет metadata для native pagination.
func (client *Client) callHeaders(ctx context.Context, method, path string, input, output any) (http.Header, error) {
	response, err := client.request(ctx, method, path, input)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(response.Body, maximumResponseBytes+1))
	if err != nil || len(raw) > maximumResponseBytes || decodeNativeJSON(raw, output) != nil {
		return nil, ErrProtocol
	}
	return response.Header.Clone(), nil
}

// request performs exactly one local HTTP action; network failure never causes automatic mutation replay.
// request выполняет ровно одно локальное HTTP-действие; сбой сети не вызывает автоматический повтор записи.
func (client *Client) request(ctx context.Context, method, path string, input any) (*http.Response, error) {
	var body []byte
	var err error
	if input != nil {
		body, err = json.Marshal(input)
		if err != nil || len(body) > maximumResponseBytes {
			return nil, ErrProtocol
		}
	}
	request, err := http.NewRequestWithContext(ctx, method, client.origin+path, bytes.NewReader(body))
	if err != nil {
		return nil, ErrProtocol
	}
	request.SetBasicAuth(client.username, client.password)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json, text/event-stream")
	response, err := client.http.Do(request)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, ErrUnavailable
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		response.Body.Close()
		return nil, &APIError{Status: response.StatusCode}
	}
	return response, nil
}

// decodeNativeJSON reuses the shared duplicate/depth guard while accepting harmless upstream metadata.
// decodeNativeJSON использует общий guard дубликатов/глубины, допуская безвредные upstream metadata.
func decodeNativeJSON(raw []byte, target any) error {
	var shape any
	if !utf8.Valid(raw) || internalrpcauth.DecodeStrictJSON(raw, &shape) != nil || json.Unmarshal(raw, target) != nil {
		return ErrProtocol
	}
	return nil
}
