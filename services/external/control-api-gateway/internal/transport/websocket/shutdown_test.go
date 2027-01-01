package websockettransport

import (
	"bufio"
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/nats-io/nats.go"
)

// dialRestartFixture starts at the verified upgrade boundary on a TLS loopback listener. It exercises the real
// hijack, initial resume and session loop without supplying a browser identity or consuming a production ticket.
// dialRestartFixture начинает проверку на границе уже проверенного допуска на локальном TLS-порту. Проверяются
// настоящая смена протокола, восстановление и цикл сеанса без личности браузера и расходования рабочего билета.
func dialRestartFixture(t *testing.T, ctx context.Context, mux *sessionMultiplexer, beforeUpgrade func(context.Context)) *websocket.Conn {
	t.Helper()
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		admission, cancel := context.WithCancel(r.Context())
		defer cancel()
		owner := mux.server.sockets.begin(cancel)
		if owner == nil {
			t.Error("initial admission denied")
			return
		}
		defer mux.server.sockets.release(owner)
		if beforeUpgrade != nil {
			beforeUpgrade(admission)
		}
		expiresAt := mux.expiresAt
		if expiresAt.IsZero() {
			expiresAt = time.Now().Add(time.Minute)
		}
		mux.server.acceptSession(owner, w, r.WithContext(admission), sessionSubprotocol, expiresAt, mux.localize)
	}))
	t.Cleanup(server.Close)
	conn, _, err := websocket.Dial(ctx, "wss"+strings.TrimPrefix(server.URL, "https"), &websocket.DialOptions{
		HTTPClient: server.Client(), Subprotocols: []string{sessionSubprotocol},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.CloseNow() })
	return conn
}

// expectRestartFrame verifies the actual peer status on the wire, rejecting EOF and generic transport loss.
// expectRestartFrame проверяет полученный клиентом код закрытия, отвергая конец потока и обрыв транспорта.
func expectRestartFrame(t *testing.T, ctx context.Context, conn *websocket.Conn) {
	t.Helper()
	_, _, err := conn.Read(ctx)
	if websocket.CloseStatus(err) != websocket.StatusServiceRestart {
		t.Fatalf("expected service restart, got %v", err)
	}
}

// TestSocketShutdownBeforeResume covers both a pending first frame and a concurrent transfer out of HTTP admission.
// TestSocketShutdownBeforeResume проверяет ожидание первого кадра и одновременную передачу соединения из HTTP.
func TestSocketShutdownBeforeResume(t *testing.T) {
	for _, mode := range []string{"reading", "upgrading"} {
		t.Run(mode, func(t *testing.T) {
			mux, _ := platformWakeRaceFixture(t, 7)
			ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
			defer cancel()
			shutdown := make(chan error, 1)
			begin := func() { shutdown <- mux.server.Shutdown(ctx) }
			conn := dialRestartFixture(t, ctx, mux, func(admission context.Context) {
				if mode == "upgrading" {
					go begin()
					select {
					case <-admission.Done():
						// A delayed upgrade must still get a close window within the remaining process budget.
						// Позднее соединение получает время на закрытие в пределах оставшегося бюджета процесса.
						time.Sleep(restartGrace + 20*time.Millisecond)
					case <-ctx.Done():
						t.Error("upgrade admission was not canceled")
					}
				}
			})
			if mode == "reading" {
				go begin()
			}
			expectRestartFrame(t, ctx, conn)
			if err := <-shutdown; err != nil || !mux.server.Joined() {
				t.Fatalf("incomplete socket shutdown: %v", err)
			}
			if err := mux.server.Shutdown(ctx); err != nil {
				t.Fatalf("repeated shutdown failed: %v", err)
			}
			writer := httptest.NewRecorder()
			mux.server.ServeSessionHTTP(writer, httptest.NewRequest(http.MethodGet, "/", nil))
			if writer.Code != http.StatusServiceUnavailable || writer.Header().Get("Retry-After") != "1" {
				t.Fatalf("unexpected late admission response: %d", writer.Code)
			}
		})
	}
}

// TestSocketShutdownWaitsForBootstrap blocks the first owner read while reader and writer are active. Cancellation
// alone is insufficient to release shared clients until the read returns and the entire session exits.
// TestSocketShutdownWaitsForBootstrap блокирует первое чтение владельца при активных чтении и записи WebSocket.
// После отмены общие клиенты нужны вплоть до возврата чтения и полного выхода из сеанса.
func TestSocketShutdownWaitsForBootstrap(t *testing.T) {
	mux, owner := platformWakeRaceFixture(t, 7)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	started, stopped, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
	owner.beforeInvoke = func(request context.Context, _ any) error {
		close(started)
		<-request.Done()
		close(stopped)
		select {
		case <-release:
		case <-ctx.Done():
		}
		return request.Err()
	}
	conn := dialRestartFixture(t, ctx, mux, nil)
	if err := conn.Write(ctx, websocket.MessageText, []byte(restartResume)); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("initial read did not start")
	}
	if got := mux.server.OpenConnections(); got != 1 {
		t.Fatalf("open sockets before restart: %d", got)
	}
	shutdown := make(chan error, 1)
	go func() { shutdown <- mux.server.Shutdown(ctx) }()
	expectRestartFrame(t, ctx, conn)
	select {
	case <-stopped:
	case <-ctx.Done():
		t.Fatal("owner read did not receive cancellation")
	}
	if mux.server.Joined() {
		t.Fatal("blocked bootstrap reported as joined")
	}
	if got := mux.server.OpenConnections(); got != 0 {
		t.Fatalf("closing sockets still counted as open: %d", got)
	}
	limited, stop := context.WithCancel(ctx)
	stop()
	if err := mux.server.Shutdown(limited); !errors.Is(err, context.Canceled) {
		t.Fatalf("interrupted wait returned %v", err)
	}
	close(release)
	if err := <-shutdown; err != nil || !mux.server.Joined() {
		t.Fatalf("owner or session not joined: %v", err)
	}
}

// TestSocketShutdownBoundsSilentPeers keeps multiple clients from reading the close frame. The responsive peer
// must still receive a restart, and transport deadlines must release every other owner within one shared budget.
// TestSocketShutdownBoundsSilentPeers оставляет несколько клиентов без чтения кадра закрытия. Отвечающий клиент
// получает сигнал перезапуска, остальные освобождают обработчики по сроку транспорта в рамках общего бюджета.
func TestSocketShutdownBoundsSilentPeers(t *testing.T) {
	mux, _ := platformWakeRaceFixture(t, 7)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	for range 3 {
		dialRestartFixture(t, ctx, mux, nil)
	}
	responsive := dialRestartFixture(t, ctx, mux, nil)
	bounded, stop := context.WithTimeout(ctx, time.Second)
	defer stop()
	shutdown := make(chan error, 1)
	go func() { shutdown <- mux.server.Shutdown(bounded) }()
	expectRestartFrame(t, bounded, responsive)
	if err := <-shutdown; err != nil || !mux.server.Joined() {
		t.Fatalf("silent peers delayed shutdown: %v", err)
	}
}

// TestSocketShutdownDoesNotLowerCapacity reserves more than 128 already admitted ticket checks. Expiring a wait
// must cancel them all, seal new admission and leave join false until the final handler actually returns.
// TestSocketShutdownDoesNotLowerCapacity регистрирует более 128 допущенных проверок билета. Истечение срока
// отменяет их, запрещает новый допуск и сохраняет незавершённое состояние до выхода последнего обработчика.
func TestSocketShutdownDoesNotLowerCapacity(t *testing.T) {
	server := &Server{}
	admissions := make(map[*socketOwner]context.Context)
	for range 257 {
		ctx, cancel := context.WithCancel(t.Context())
		t.Cleanup(cancel)
		owner := server.sockets.begin(cancel)
		if owner == nil {
			t.Fatal("socket registry reduced configured concurrency")
		}
		admissions[owner] = ctx
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Millisecond)
	defer cancel()
	if err := server.Shutdown(ctx); !errors.Is(err, context.DeadlineExceeded) || server.Joined() {
		t.Fatalf("unexpected shutdown result with active admissions: %v", err)
	}
	if server.sockets.begin(cancel) != nil {
		t.Fatal("shutdown admitted a new ticket check")
	}
	for owner, admission := range admissions {
		if admission.Err() == nil || server.Joined() {
			t.Fatal("cancellation or owner accounting was lost")
		}
		server.sockets.release(owner)
	}
	if !server.Joined() {
		t.Fatal("final release not observed")
	}
}

// restartResume requests the exact fixture cursor, so a ready session needs no additional snapshot reads.
// restartResume запрашивает точный тестовый курсор, поэтому готовый сеанс не требует дополнительных чтений снимка.
const restartResume = `{"type":"SESSION_RESUME","requestRef":"request_fixture01","platformAfterSequence":7,"platformSnapshotRequired":false,"runs":[]}`

// restartBroker connects the real NATS client to a single in-memory peer without external broker access.
// restartBroker подключает настоящий клиент NATS к одному тестовому собеседнику без доступа к внешнему брокеру.
type restartBroker struct{ client net.Conn }

// InProcessConn supplies only the fixture pipe for the single, non-reconnecting client.
// InProcessConn выдаёт только тестовое соединение единственному клиенту без переподключений.
func (broker restartBroker) InProcessConn() (net.Conn, error) { return broker.client, nil }

// TestSocketShutdownDuringSubscription tests both waiting for the broker and an established SESSION_READY stream.
// The fixture only acknowledges PING and never produces events. Both paths must unsubscribe before releasing NATS.
// TestSocketShutdownDuringSubscription проверяет ожидание брокера и уже открытый поток SESSION_READY.
// Тестовый собеседник только подтверждает PING и не создаёт событий. Оба пути обязаны снять подписку до освобождения NATS.
func TestSocketShutdownDuringSubscription(t *testing.T) {
	for _, mode := range []string{"platform", "run", "ready"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			client, peer := net.Pipe()
			defer peer.Close()
			defer client.Close()
			subscribed := make(chan struct{})
			subject := "SUB control_plane.platform."
			if mode == "run" {
				subject = "SUB control_plane.run."
			}
			go func() {
				defer peer.Close()
				if _, err := peer.Write([]byte("INFO {}\r\n")); err != nil {
					return
				}
				scanner := bufio.NewScanner(peer)
				for scanner.Scan() {
					switch line := scanner.Text(); {
					case strings.HasPrefix(line, subject):
						close(subscribed)
					case line == "PING":
						select {
						case <-subscribed:
							if mode != "ready" {
								continue
							}
						default:
						}
						if _, err := peer.Write([]byte("PONG\r\n")); err != nil {
							return
						}
					}
				}
			}()
			bus, err := nats.Connect(nats.DefaultURL, nats.InProcessServer(restartBroker{client: client}), nats.NoReconnect())
			if err != nil {
				t.Fatal(err)
			}
			defer bus.Close()
			mux, owner := platformWakeRaceFixture(t, 7)
			mux.server.nats = bus
			resume := restartResume
			if mode == "run" {
				owner.runSnapshot = completeRunSnapshotFixture()
				resume = strings.Replace(resume, "[]", `[{"runRef":"run_root0001","afterSequence":7}]`, 1)
			}
			conn := dialRestartFixture(t, ctx, mux, nil)
			if err := conn.Write(ctx, websocket.MessageText, []byte(resume)); err != nil {
				t.Fatal(err)
			}
			select {
			case <-subscribed:
			case <-ctx.Done():
				t.Fatal("subscription was not created")
			}
			var expected []string
			if mode != "platform" {
				expected = append(expected, "PLATFORM_READY")
			}
			if mode == "ready" {
				expected = append(expected, "SESSION_READY")
			}
			for _, name := range expected {
				_, frame, err := conn.Read(ctx)
				if err != nil || !strings.Contains(string(frame), `"type":"`+name+`"`) {
					t.Fatalf("expected %s, error: %v", name, err)
				}
			}
			bounded, stop := context.WithTimeout(ctx, time.Second)
			defer stop()
			shutdown := make(chan error, 1)
			go func() { shutdown <- mux.server.Shutdown(bounded) }()
			expectRestartFrame(t, bounded, conn)
			if err := <-shutdown; err != nil || !mux.server.Joined() || bus.NumSubscriptions() != 0 || !bus.IsConnected() {
				t.Fatalf("session did not release its own subscription: %v", err)
			}
		})
	}
}
