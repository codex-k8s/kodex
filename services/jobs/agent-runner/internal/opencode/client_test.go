package opencode

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// testClient binds a synthetic local server with disposable test-only authentication.
// testClient связывает локальный synthetic server с одноразовой тестовой авторизацией.
func testClient(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	client, err := NewClient(server.URL, "synthetic", strings.Repeat("q", 32))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)
	return client
}

// TestReadV2FinalClassifiesProviderQuotaFromFailedStream exercises the exact idle record returned by OpenCode after a provider rejects a Responses stream.
// TestReadV2FinalClassifiesProviderQuotaFromFailedStream проверяет запись завершения OpenCode после ошибки в потоке Responses.
func TestReadV2FinalClassifiesProviderQuotaFromFailedStream(t *testing.T) {
	for _, item := range []struct {
		name string
		body string
		want error
	}{
		{"quota", `{"error":{"type":"insufficient_quota","message":"synthetic private detail"}}`, ErrQuotaExceeded},
		{"arbitrary text", `{"error":{"type":"generic_error","message":"insufficient_quota"}}`, ErrUnavailable},
		{"duplicate", `{"error":{"type":"generic_error","type":"insufficient_quota"}}`, ErrUnavailable},
		{"non-json", `insufficient_quota`, ErrUnavailable},
	} {
		t.Run(item.name, func(t *testing.T) {
			client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Query().Get("type") == "idle" {
					fmt.Fprintf(w, `{"data":[{"id":"msg_idle","type":"idle","outcome":"failed","time":{"created":2},"error":{"status":200,"response":{"body":%q}}}]}`, item.body)
					return
				}
				io.WriteString(w, `{"data":{"id":"msg_user","type":"user","time":{"created":1}}}`)
			})
			_, err := client.ReadV2Final(t.Context(), "ses_fixture", "msg_user")
			if !errors.Is(err, item.want) || strings.Contains(err.Error(), "synthetic private detail") {
				t.Fatalf("expected safe classification %v, got %v", item.want, err)
			}
		})
	}
}

// TestClientRejectsExternalAndAmbiguousEndpoints prevents local API auth from reaching another origin.
// TestClientRejectsExternalAndAmbiguousEndpoints не позволяет отправить локальную авторизацию на другой origin.
func TestClientRejectsExternalAndAmbiguousEndpoints(t *testing.T) {
	for _, endpoint := range []string{
		"https://127.0.0.1:12345", "http://localhost:12345", "http://example.invalid:12345",
		"http://127.0.0.1:80", "http://127.0.0.1:012345", "http://127.0.0.1:12345/",
		"http://127.0.0.1:12345?", "http://127.0.0.1:12345#fragment", "http://user@127.0.0.1:12345",
	} {
		if _, err := NewClient(endpoint, "synthetic", strings.Repeat("q", 32)); err == nil {
			t.Fatalf("accepted noncanonical local endpoint %q", endpoint)
		}
	}
}

// TestClientDoesNotFollowRedirectWithLocalCredentials checks the actual transport, not only URL validation.
// TestClientDoesNotFollowRedirectWithLocalCredentials проверяет transport, а не только валидацию URL.
func TestClientDoesNotFollowRedirectWithLocalCredentials(t *testing.T) {
	var leaked atomic.Int64
	foreign := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { leaked.Add(1) }))
	t.Cleanup(foreign.Close)
	client := testClient(t, func(writer http.ResponseWriter, request *http.Request) {
		http.Redirect(writer, request, foreign.URL, http.StatusTemporaryRedirect)
	})
	err := client.OpenV2Session(t.Context(), syntheticV2Session())
	var rejected *APIError
	if !errors.As(err, &rejected) || rejected.Status != http.StatusTemporaryRedirect || leaked.Load() != 0 {
		t.Fatalf("redirect was not closed: %v, foreign calls %d", err, leaked.Load())
	}
}

// TestClientDoesNotReplayUnknownCreate simulates a server that accepts a write and loses its reply.
// TestClientDoesNotReplayUnknownCreate моделирует принятую запись с потерянным ответом.
func TestClientDoesNotReplayUnknownCreate(t *testing.T) {
	var accepted atomic.Int64
	client := testClient(t, func(writer http.ResponseWriter, request *http.Request) {
		accepted.Add(1)
		connection, _, err := writer.(http.Hijacker).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		connection.Close()
	})
	if err := client.OpenV2Session(t.Context(), syntheticV2Session()); !errors.Is(err, ErrUnavailable) || accepted.Load() != 1 {
		t.Fatalf("unknown mutation was replayed: %v, accepts %d", err, accepted.Load())
	}
}

// TestClientClosesDuplicateAndForeignNativeIdentity rejects ambiguous data before a session is used.
// TestClientClosesDuplicateAndForeignNativeIdentity отклоняет неоднозначные данные до использования сессии.
func TestClientClosesDuplicateAndForeignNativeIdentity(t *testing.T) {
	for _, response := range []string{
		`{"data":{"id":"ses_one","id":"ses_two","model":{"id":"fixture","providerID":"synthetic"}}}`,
		`{"data":{"id":"ses_other","model":{"id":"fixture","providerID":"synthetic"}}}`,
		`{"data":{"id":"ses_one"}} {"data":{"id":"ses_other"}}`,
		`{"data":{"id":"ses_one","future":{"x":1,"x":2}}}`,
	} {
		t.Run(response, func(t *testing.T) {
			client := testClient(t, func(writer http.ResponseWriter, request *http.Request) { io.WriteString(writer, response) })
			if err := client.OpenV2Session(t.Context(), syntheticV2Session()); !errors.Is(err, ErrProtocol) {
				t.Fatalf("invalid session identity accepted: %v", err)
			}
		})
	}
	client := testClient(t, func(writer http.ResponseWriter, request *http.Request) {
		io.WriteString(writer, `{"data":{"id":"ses_one","model":{"id":"fixture","providerID":"synthetic"},"future":{"advisory":true}}}`)
	})
	if err := client.OpenV2Session(t.Context(), syntheticV2Session()); err != nil {
		t.Fatal("harmless metadata was rejected", err)
	}
}

// TestClientStreamsBeyondOldLifetimeLimit observes more than4096 events without treating EOF as success.
// TestClientStreamsBeyondOldLifetimeLimit читает более4096 событий, не выдавая EOF за успех.
func TestClientStreamsBeyondOldLifetimeLimit(t *testing.T) {
	client := testClient(t, func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "text/event-stream")
		for index := range 5001 {
			fmt.Fprintf(writer, "data: {\"type\":\"session.text.delta\",\"data\":{\"ordinal\":%d}}\n\n", index)
		}
	})
	count := 0
	err := client.Events(t.Context(), func(event Event) error { count++; return nil })
	if count != 5001 || !errors.Is(err, ErrUnavailable) {
		t.Fatalf("stream was truncated or promoted to completion: %d %v", count, err)
	}
}

// TestClientPropagatesConsumerStop applies backpressure and does not consume the remaining stream.
// TestClientPropagatesConsumerStop применяет backpressure и не поглощает оставшийся поток.
func TestClientPropagatesConsumerStop(t *testing.T) {
	client := testClient(t, func(writer http.ResponseWriter, request *http.Request) {
		io.WriteString(writer, "data: {\"type\":\"session.compaction.ended\",\"data\":{}}\n\n")
	})
	stop := errors.New("synthetic consumer stop")
	if err := client.Events(context.WithoutCancel(t.Context()), func(Event) error { return stop }); !errors.Is(err, stop) {
		t.Fatal(err)
	}
}

// syntheticV2Session is a deterministic session creation input for mock HTTP tests.
// syntheticV2Session задаёт детерминированную сессию для имитации HTTP.
func syntheticV2Session() V2Session {
	session := V2Session{ID: "ses_one", Title: "Synthetic"}
	session.Model.ProviderID, session.Model.ID = "synthetic", "fixture"
	return session
}
