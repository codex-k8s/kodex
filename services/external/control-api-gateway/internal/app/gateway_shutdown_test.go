package app

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	websockettransport "github.com/codex-k8s/kodex/services/external/control-api-gateway/internal/transport/websocket"
)

// TestGatewayShutdownPreservesPublicRequest uses the production TLS listener workers and an actual loopback request.
// Stopping admission must give it time to complete while the independent socket registry closes.
// TestGatewayShutdownPreservesPublicRequest проверяет рабочие циклы TLS на настоящем локальном запросе.
// Закрытие допуска должно дать запросу завершиться при независимой остановке реестра сокетов.
func TestGatewayShutdownPreservesPublicRequest(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	lifecycle, stop := context.WithCancel(ctx)
	defer stop()
	requests, cancelRequests := servingContext(lifecycle)
	defer cancelRequests()
	started := make(chan context.Context, 1)
	release := make(chan struct{})
	handlers := &publicHandlers{next: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started <- r.Context()
		select {
		case <-release:
			w.WriteHeader(http.StatusNoContent)
		case <-r.Context().Done():
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	})}
	fixture := httptest.NewTLSServer(http.NotFoundHandler())
	defer fixture.Close()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{
		Handler: handlers, BaseContext: func(net.Listener) context.Context { return requests },
		TLSConfig: &tls.Config{MinVersion: tls.VersionTLS13, Certificates: fixture.TLS.Certificates},
	}
	defer server.Close()
	sockets := &websockettransport.Server{}
	sealed := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		joined, err := runGatewayWorkers(lifecycle, ctx, 2*time.Second, handlers, func() { close(sealed) }, sockets,
			httpWorker(server, listener), httpDrainWorker(server, 2*time.Second))
		if !joined {
			t.Error("completed request did not join")
		}
		done <- err
	}()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+listener.Addr().String(), nil)
	if err != nil {
		t.Fatal(err)
	}
	response := make(chan int, 1)
	go func() {
		result, err := fixture.Client().Do(request)
		if err != nil {
			response <- 0
			return
		}
		result.Body.Close()
		response <- result.StatusCode
	}()
	var active context.Context
	select {
	case active = <-started:
	case <-ctx.Done():
		t.Fatal("public request did not start")
	}
	stop()
	select {
	case <-sealed:
	case <-ctx.Done():
		t.Fatal("gateway did not stop admission")
	}
	if active.Err() != nil {
		t.Fatal("gateway aborted an admitted request")
	}
	late := httptest.NewRecorder()
	handlers.ServeHTTP(late, httptest.NewRequest(http.MethodGet, "/", nil))
	if late.Code != http.StatusServiceUnavailable || late.Header().Get("Retry-After") != "1" {
		t.Fatalf("unexpected late request response: %d", late.Code)
	}
	close(release)
	if status := <-response; status != http.StatusNoContent {
		t.Fatalf("request status = %d", status)
	}
	select {
	case err := <-done:
		if err != nil || !sockets.Joined() {
			t.Fatalf("gateway shutdown failed: %v", err)
		}
	case <-ctx.Done():
		t.Fatal("gateway did not finish")
	}
}

// TestGatewayShutdownOnWorkerFailure checks sibling cancellation and socket join even without a process signal.
// TestGatewayShutdownOnWorkerFailure проверяет отмену остальных циклов и завершение сокетов без сигнала процесса.
func TestGatewayShutdownOnWorkerFailure(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	failure := errors.New("listener failed")
	sockets := &websockettransport.Server{}
	sealed := false
	joined, err := runGatewayWorkers(ctx, ctx, time.Second, &publicHandlers{}, func() { sealed = true }, sockets,
		func(context.Context) error { return failure },
		func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() })
	if !errors.Is(err, failure) || !joined || !sealed || !sockets.Joined() || ctx.Err() != nil {
		t.Fatalf("worker failure did not trigger a complete shutdown: %v", err)
	}
}

// unjoinedSockets simulates an owner that acknowledged cancellation but has not finished cleanup.
// unjoinedSockets имитирует подтверждение отмены сокетов до завершения очистки владельца.
type unjoinedSockets struct{}

// Shutdown returns immediately to demonstrate that a successful callback cannot substitute for owner join.
// Shutdown возвращает успех мгновенно, чтобы отличить успешный вызов от завершения владельца.
func (unjoinedSockets) Shutdown(context.Context) error { return nil }

// Joined withholds the only valid permission to release shared dependencies.
// Joined не подтверждает завершение, необходимое для освобождения общих зависимостей.
func (unjoinedSockets) Joined() bool { return false }

// TestGatewayShutdownRetainsDependencies requires positive completion of handlers, background workers and sockets
// independently. A timed-out wait must return to the caller even when cleanup ignores cancellation.
// TestGatewayShutdownRetainsDependencies проверяет отдельное подтверждение выхода обработчиков, рабочих циклов и сокетов.
// Ожидание ограничено сроком даже в случае, когда очистка игнорирует отмену.
func TestGatewayShutdownRetainsDependencies(t *testing.T) {
	for _, blocked := range []string{"handler", "worker", "socket"} {
		t.Run(blocked, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			lifecycle, stop := context.WithCancel(ctx)
			defer stop()
			release := make(chan struct{})
			defer close(release)
			started := make(chan struct{})
			handlers := &publicHandlers{next: http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
				close(started)
				<-release
			})}
			if blocked == "handler" {
				go handlers.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
				select {
				case <-started:
				case <-ctx.Done():
					t.Fatal("handler did not start")
				}
			}
			var sockets realtimeShutdown = &websockettransport.Server{}
			if blocked == "socket" {
				sockets = unjoinedSockets{}
			}
			stop()
			joined, err := runGatewayWorkers(lifecycle, ctx, 50*time.Millisecond, handlers, func() {}, sockets,
				func(ctx context.Context) error {
					if blocked == "worker" {
						<-release
					}
					return ctx.Err()
				})
			if joined || err == nil || ctx.Err() != nil {
				t.Fatalf("expected a bounded failure with clients retained: %v", err)
			}
			if blocked != "socket" && !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("unexpected wait error: %v", err)
			}
		})
	}
}
