package websockettransport

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/coder/websocket"
	generated "github.com/codex-k8s/kodex/services/external/control-api-gateway/internal/transport/websocket/generated"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// TestSessionPeerLossStopsInitialRead closes a loopback WebSocket while the first owner cursor read is blocked. Both a peer close and an abrupt transport loss must release the handler without waiting for the owner deadline.
// TestSessionPeerLossStopsInitialRead закрывает локальный WebSocket во время первого заблокированного чтения курсора у владельца. Штатное закрытие и обрыв связи должны освободить обработчик до срока ожидания ответа владельца.
func TestSessionPeerLossStopsInitialRead(t *testing.T) {
	for _, mode := range []string{"close", "abort"} {
		t.Run(mode, func(t *testing.T) {
			mux, owner := platformWakeRaceFixture(t, 7)
			started, stopped := make(chan struct{}), make(chan struct{})
			owner.beforeInvoke = func(ctx context.Context, _ any) error {
				close(started)
				<-ctx.Done()
				return ctx.Err()
			}
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				defer close(stopped)
				conn, err := websocket.Accept(w, r, nil)
				if err != nil {
					t.Error("loopback websocket upgrade failed")
					return
				}
				defer conn.CloseNow()
				mux.server.serveSession(ctx, conn, generated.SessionResumeEnvelope{RequestRef: mux.platformRequestRef}, time.Now().Add(time.Minute), mux.localize)
			}))
			defer server.Close()
			defer cancel()
			conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http"), nil)
			if err != nil {
				t.Fatal(err)
			}
			defer conn.CloseNow()
			select {
			case <-started:
			case <-ctx.Done():
				t.Fatal("initial owner read was not reached")
			}
			if mode == "close" {
				_ = conn.Close(websocket.StatusNormalClosure, "NO_SUBSCRIPTIONS")
			} else {
				_ = conn.CloseNow()
			}
			select {
			case <-stopped:
				if ctx.Err() != nil {
					t.Fatal("handler waited for the external deadline")
				}
			case <-time.After(2 * time.Second):
				t.Fatal("peer loss left the initial owner read blocked")
			}
		})
	}
}

// TestSessionResumeRegistersOnlyReadyRuns exercises the first projection and the final storage reread separately. A failed root gets one problem and no ready cursor while previously accepted roots remain subscribed.
// TestSessionResumeRegistersOnlyReadyRuns отдельно проверяет первую проекцию и заключительное чтение хранилища. При отказе корень получает одну ошибку без курсора готовности, подписки на уже принятые корни сохраняются.
func TestSessionResumeRegistersOnlyReadyRuns(t *testing.T) {
	for _, mode := range []string{"ready", "projection", "reread", "denied"} {
		t.Run(mode, func(t *testing.T) {
			mux, owner := platformWakeRaceFixture(t, 7)
			initial := completeRunSnapshotFixture()
			owner.runSnapshot = completeRunSnapshotFixture()
			sub := &runSubscription{rootRef: initial.Run.Ref, requestRef: mux.platformRequestRef}
			neighbor := &runSubscription{rootRef: "run_neighbor01", requestRef: mux.platformRequestRef, available: true}
			mux.runs[neighbor.rootRef] = neighbor
			switch mode {
			case "projection":
				initial.Runs = nil
			case "reread":
				owner.runSnapshot.Runs = nil
			case "denied":
				owner.beforeInvoke = func(context.Context, any) error { return status.Error(codes.PermissionDenied, "synthetic denial") }
			}
			if !mux.activateRun(sub, initial) {
				t.Fatal("local stream failure stopped the session")
			}
			if mux.runs[neighbor.rootRef] != neighbor {
				t.Fatal("another subscription was changed")
			}
			problems, ready := 0, 0
			for _, frame := range platformWakeRaceFrames(owner) {
				switch v := frame.(type) {
				case generated.StreamProblemEnvelope:
					if v.Code != "RUN_UNAVAILABLE" || v.StreamRef != sub.rootRef || v.RequestRef != sub.requestRef {
						t.Fatal("stream problem lost its identity")
					}
					problems++
				case generated.RunReadyEnvelope:
					ready++
				}
			}
			if mode == "ready" {
				if ready != 1 || problems != 0 || !sub.available || mux.runs[sub.rootRef] != sub {
					t.Fatal("ready root lost its cursor")
				}
			} else if ready != 0 || problems != 1 || sub.available || mux.runs[sub.rootRef] != nil {
				t.Fatal("failed root would invalidate SESSION_READY for all streams")
			}
		})
	}
}

// TestSessionExpiryStopsInitialRead requires the first owner read to end with the browser
// session while the socket writer can still report a terminal expiry to the waiting client.
// TestSessionExpiryStopsInitialRead проверяет отмену первого чтения у владельца в момент
// истечения сеанса и получение клиентом окончательного отказа до закрытия WebSocket.
func TestSessionExpiryStopsInitialRead(t *testing.T) {
	mux, owner := platformWakeRaceFixture(t, 7)
	mux.expiresAt = time.Now().Add(time.Second)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	stopped := make(chan error, 1)
	owner.beforeInvoke = func(request context.Context, _ any) error {
		deadline, ok := request.Deadline()
		if !ok || deadline.After(mux.expiresAt) {
			t.Error("initial owner read can outlive the session")
			stopped <- nil
			return context.DeadlineExceeded
		}
		<-request.Done()
		stopped <- request.Err()
		return request.Err()
	}
	conn := dialRestartFixture(t, ctx, mux, nil)
	if err := conn.Write(ctx, websocket.MessageText, []byte(restartResume)); err != nil {
		t.Fatal(err)
	}
	_, data, err := conn.Read(ctx)
	var problem generated.SessionProblemEnvelope
	if err != nil || json.Unmarshal(data, &problem) != nil || problem.Type != "SESSION_PROBLEM" ||
		problem.Code != "SESSION_EXPIRED" || problem.Status != http.StatusUnauthorized || problem.Retryable ||
		problem.RequestRef != mux.platformRequestRef {
		t.Fatal("expected terminal session expiry before any readiness frame")
	}
	if _, _, err := conn.Read(ctx); websocket.CloseStatus(err) != websocket.StatusPolicyViolation {
		t.Fatal("unexpected session expiry close status")
	}
	select {
	case err := <-stopped:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal("owner read did not end at its deadline")
		}
	default:
		t.Fatal("session closed before owner read returned")
	}
}

// TestSessionGraphReadDeadline drives a blocked graph read to the earlier deadline.
// Only a graph timeout inside a valid session can request an isolated retry of that run.
// TestSessionGraphReadDeadline дожидается ближайшего срока заблокированного чтения графа.
// Повтор подписки на запуск допустим только при тайм-ауте графа внутри действующего сеанса.
func TestSessionGraphReadDeadline(t *testing.T) {
	for _, lifetime := range []time.Duration{time.Minute, time.Second} {
		t.Run(lifetime.String(), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m, owner := platformWakeRaceFixture(t, 7)
				m.expiresAt = time.Now().Add(lifetime)
				ctx, cancel := context.WithDeadline(t.Context(), m.expiresAt)
				defer cancel()
				m.ctx = ctx
				owner.beforeInvoke = func(request context.Context, _ any) error {
					<-request.Done()
					return status.FromContextError(request.Err()).Err()
				}
				var live bool
				rows := snapshotDiagnosticLogs(t, func() {
					live = m.subscribeRun("run_root0001", 7, m.platformRequestRef)
				})
				if len(rows) != 1 || rows[0]["stage"] != runSnapshotReadStage || rows[0]["grpc_code"] != "DeadlineExceeded" ||
					rows[0]["elapsed_ms"] != float64(min(lifetime, 5*time.Second).Milliseconds()) || len(m.runs) != 0 {
					t.Fatal("blocked graph did not stop at the earlier deadline")
				}
				if lifetime == time.Second {
					if live || len(owner.frames) != 0 || rows[0]["parent_state"] != "DEADLINE_EXCEEDED" {
						t.Fatal("expired session requested another graph read")
					}
					return
				}
				if !live || len(owner.frames) != 1 || rows[0]["parent_state"] != "ACTIVE" {
					t.Fatal("graph timeout terminated the active session")
				}
				problem, ok := (<-owner.frames).value.(generated.StreamProblemEnvelope)
				if !ok || problem.Code != "RUN_UNAVAILABLE" || !problem.Retryable || problem.StreamRef != "run_root0001" || problem.Cursor != 7 {
					t.Fatal("graph failure did not preserve the run and its retry cursor")
				}
			})
		})
	}
}
