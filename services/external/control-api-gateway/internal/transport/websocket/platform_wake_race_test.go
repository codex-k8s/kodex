package websockettransport

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/coder/websocket"
	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	generated "github.com/codex-k8s/kodex/services/external/control-api-gateway/internal/transport/websocket/generated"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

// platformWakeRaceRecorder decorates assistant fixtures with a configurable authoritative-cursor response, call hook and optional full run response. Its synthetic counters are not a durable event store or live broker.
// platformWakeRaceRecorder дополняет оснастку помощника настраиваемым ответом авторитетного курсора, callback и необязательным полным ответом запуска. Тестовые счётчики не являются event store или настоящим брокером.
type platformWakeRaceRecorder struct {
	assistantSnapshotSizeRecorder
	current      int64
	organization string
	cursorError  error
	cursorReads  int
	beforeInvoke func(context.Context, any) error
	runSnapshot  *cp.GetRunGraphResponse
}

// Invoke applies the optional read hook, supplies configured cursor/run data or errors, then delegates other response types to the assistant-size fixture without opening a connection.
// Invoke применяет необязательный callback чтения, выдаёт настроенные курсор, запуск или ошибки и передаёт остальные типы оснастке размеров помощника без соединения.
func (c *platformWakeRaceRecorder) Invoke(ctx context.Context, method string, request, response any, options ...grpc.CallOption) error {
	if c.beforeInvoke != nil {
		if err := c.beforeInvoke(ctx, response); err != nil {
			return err
		}
	}
	if out, ok := response.(*cp.GetPlatformEventCursorResponse); ok {
		c.cursorReads++
		if c.cursorError != nil {
			return c.cursorError
		}
		out.OrganizationRef, out.CurrentSequence = c.organization, c.current
		return nil
	}
	if out, ok := response.(*cp.GetRunGraphResponse); ok && c.runSnapshot != nil {
		proto.Merge(out, c.runSnapshot)
		return nil
	}
	return c.assistantSnapshotSizeRecorder.Invoke(ctx, method, request, response, options...)
}

// platformWakeRaceFixture constructs a fake owner query/assistant client, exact synthetic organization/project, cursor seven and bounded wake/outbound queues; it does not initialize a real subscription.
// platformWakeRaceFixture создаёт тестовые query/assistant clients, точные организацию и проект, курсор семь и ограниченные очереди событий и кадров без настоящей подписки.
func platformWakeRaceFixture(t *testing.T, current int64) (*sessionMultiplexer, *platformWakeRaceRecorder) {
	t.Helper()
	c := &platformWakeRaceRecorder{current: current, organization: "org_fixture01"}
	c.frames = make(chan outboundFrame, 32)
	server := &Server{query: cp.NewPlatformQueryServiceClient(c), assistant: cp.NewSystemAssistantServiceClient(c)}
	return &sessionMultiplexer{server: server, ctx: t.Context(), platformRequestRef: "request_fixture01",
		organizationRef: c.organization, projectRef: "prj_fixture01", platformCursor: 7, platformAvailable: true,
		platformSignals: make(chan platformSignal, 128), outbound: c.frames, overflow: make(chan struct{}, 1),
		localize: func(code string) string { return code }, runs: map[string]*runSubscription{}}, c
}

// platformWakeRaceSignal serializes and decodes a synthetic SYSTEM_ASSISTANT_CHANGED envelope with the actual bounded parser, failing setup if rejected; this tests wire shape, not sender authentication.
// platformWakeRaceSignal сериализует и разбирает тестовый SYSTEM_ASSISTANT_CHANGED настоящим ограниченным parser, завершая подготовку ошибкой при отказе; проверяется формат, а не аутентификация отправителя.
func platformWakeRaceSignal(t *testing.T, sequence int64) platformSignal {
	t.Helper()
	// The queue receives only a fixture signal that passed the actual closed decoder.
	// Очередь получает только тестовый сигнал, прошедший настоящий закрытый decoder.
	envelope := platformBusEnvelope{EventID: "d561fbb0-02c0-4be7-af7c-5998925632bd",
		EventName: "SYSTEM_ASSISTANT_CHANGED", EventVersion: 1, OrganizationRef: "org_fixture01",
		ProjectRef: "prj_fixture01", AggregateRef: "agt_fixture01", AggregateVersion: 1,
		Sequence: sequence, CorrelationRef: "corr_fixture01", OccurredAt: time.Date(2026, 10, 8, 0, 0, 0, 0, time.UTC)}
	envelope.Data.Kind, envelope.Data.SafeSummary = "SYSTEM_ASSISTANT", "fixture"
	payload, err := json.Marshal(envelope)
	if err != nil {
		t.Fatal("marshal platform wake fixture failed")
	}
	signal, valid := decodePlatformSignal(payload, "org_fixture01")
	if !valid {
		t.Fatal("canonical platform wake fixture was rejected")
	}
	return signal
}

// platformWakeRaceFrames drains currently buffered fixture frame values in FIFO order without waiting for future writes or representing real socket delivery.
// platformWakeRaceFrames извлекает текущие тестовые кадры из буфера в FIFO-порядке без ожидания будущих записей и без доказательства доставки сокетом.
func platformWakeRaceFrames(c *platformWakeRaceRecorder) []any {
	var values []any
	for len(c.frames) > 0 {
		values = append(values, (<-c.frames).value)
	}
	return values
}

// TestOrganizationCursorResumeFailure checks the actual TLS WebSocket response and close code
// when the first organization read fails before any cached cursor can be accepted.
// TestOrganizationCursorResumeFailure проверяет ответ WebSocket через TLS и код закрытия
// при ошибке первого чтения организации до приёма сохранённой позиции.
func TestOrganizationCursorResumeFailure(t *testing.T) {
	for _, code := range []codes.Code{codes.PermissionDenied, codes.Unavailable, codes.DeadlineExceeded} {
		t.Run(code.String(), func(t *testing.T) {
			m, owner := platformWakeRaceFixture(t, 7)
			owner.cursorError = status.Error(code, "synthetic organization cursor failure")
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			conn := dialRestartFixture(t, ctx, m, nil)
			if err := conn.Write(ctx, websocket.MessageText, []byte(restartResume)); err != nil {
				t.Fatal(err)
			}
			_, data, err := conn.Read(ctx)
			var problem generated.SessionProblemEnvelope
			if err != nil || json.Unmarshal(data, &problem) != nil || problem.Type != "SESSION_PROBLEM" || problem.RequestRef != m.platformRequestRef {
				t.Fatal("missing initial session problem")
			}
			closeCode := websocket.StatusTryAgainLater
			if code == codes.PermissionDenied {
				closeCode = websocket.StatusPolicyViolation
				if problem.Code != "SESSION_EXPIRED" || problem.Status != http.StatusUnauthorized || problem.Retryable {
					t.Fatal("organization denial retained the authenticated view")
				}
			} else if problem.Code != "PLATFORM_UNAVAILABLE" || problem.Status != http.StatusServiceUnavailable || !problem.Retryable {
				t.Fatal("transient failure revoked the session")
			}
			if _, _, err := conn.Read(ctx); websocket.CloseStatus(err) != closeCode {
				t.Fatal("unexpected session close status")
			}
		})
	}
}

// TestOrganizationCursorRevocation stops live sessions on the exact organization denial, with or without
// a membership wake. The queued and delayed cases must not expose a projection or advance the cursor.
// TestOrganizationCursorRevocation проверяет закрытие действующего сеанса при отказе организации
// с сигналом членства и без него. Очередь и поздний сигнал не должны раскрыть данные или продвинуть курсор.
func TestOrganizationCursorRevocation(t *testing.T) {
	for _, mode := range []string{"membership", "heartbeat", "queued", "delayed"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m, owner := heartbeatRunBatchFixture(t)
				m.requestRef = m.platformRequestRef
				denial := status.Error(codes.PermissionDenied, "synthetic organization denial")
				owner.cursorError = denial
				reads := 1
				var live bool
				switch mode {
				case "membership":
					live = m.dispatchPlatformSignal(platformSignal{Sequence: 8, Kind: "PLATFORM_MEMBERSHIP", EventName: "PLATFORM_MEMBERSHIP_CHANGED"})
				case "queued":
					m.enqueuePlatformSignal(platformWakeRaceSignal(t, 8))
					live = m.synchronizePlatform()
				case "delayed":
					reads = 2
					owner.current, owner.cursorError = 8, nil
					owner.beforeInvoke = func(_ context.Context, response any) error {
						if _, ok := response.(*cp.GetPlatformEventCursorResponse); ok && owner.cursorReads == 1 {
							owner.cursorError = denial
						}
						return nil
					}
					time.AfterFunc(200*time.Millisecond, func() {
						m.enqueuePlatformSignal(queuedCatalogWake("RUN", 8))
					})
					live = m.heartbeat(time.Now())
				default:
					live = m.heartbeat(time.Now())
				}
				if live || m.platformAvailable || m.platformCursor != 7 || owner.cursorReads != reads ||
					len(owner.frames) != 1 || owner.runReads != 0 || owner.catalogReads != 0 || len(owner.requests) != 0 {
					t.Fatal("organization denial did not stop the session before resource reads")
				}
				frame := <-owner.frames
				problem, ok := frame.value.(generated.SessionProblemEnvelope)
				if !ok || problem.Type != "SESSION_PROBLEM" || problem.Status != http.StatusUnauthorized ||
					problem.Code != "SESSION_EXPIRED" || problem.Retryable || problem.RequestRef != m.requestRef ||
					frame.closeCode != websocket.StatusPolicyViolation {
					t.Fatal("organization denial did not invalidate the browser session")
				}
			})
		})
	}
}

// TestHeartbeatDelayedRunWake reproduces a committed RUN change reaching the gateway 200 ms
// after its cursor. Only an unchanged second owner read and fresh catalog may produce the delta.
// TestHeartbeatDelayedRunWake воспроизводит приход сигнала RUN через 200 мс после фиксации
// курсора. Для дельты нужны повторная сверка той же позиции и новое чтение каталога у владельца.
func TestHeartbeatDelayedRunWake(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, c := heartbeatRunBatchFixture(t)
		c.current = 8
		clear(m.runs)
		start := time.Now()
		time.AfterFunc(200*time.Millisecond, func() {
			m.enqueuePlatformSignal(queuedCatalogWake("RUN", 8))
		})
		if !m.heartbeat(start) {
			t.Fatal("delayed run wake closed the session")
		}
		frames := platformWakeRaceFrames(&c.platformWakeRaceRecorder)
		if len(frames) != 2 {
			t.Fatalf("delayed wake frames=%d", len(frames))
		}
		if m.platformCursor != 8 || c.catalogReads != 1 || c.cursorReads != 2 || time.Since(start) != 200*time.Millisecond {
			t.Fatalf("delayed wake: first=%T frames=%d cursor=%d reads=%d catalogs=%d elapsed=%v", frames[0], len(frames), m.platformCursor, c.cursorReads, c.catalogReads, time.Since(start))
		}
		if delta, ok := frames[0].(generated.PlatformSnapshotEnvelope); !ok || delta.Cursor != 8 || delta.Kind != "RUN" || delta.Mode != "DELTA" {
			t.Fatal("missing protected run projection")
		}
		if heartbeat, ok := frames[1].(generated.StreamHeartbeatEnvelope); !ok || heartbeat.Cursor != 8 {
			t.Fatal("heartbeat did not confirm the applied delta")
		}
	})
}

// TestHeartbeatDelayedWakeBoundaries requires a second, monotone owner read before using a wake.
// TestHeartbeatDelayedWakeBoundaries требует повторного чтения у владельца без отката курсора до использования сигнала.
func TestHeartbeatDelayedWakeBoundaries(t *testing.T) {
	for _, scenario := range []string{"lost", "membership", "advanced", "rollback", "other_organization", "timeout", "unavailable", "catalog_denied", "future", "other_project"} {
		t.Run(scenario, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m, c := heartbeatRunBatchFixture(t)
				c.current = 8
				clear(m.runs)
				signal := queuedCatalogWake("RUN", 8)
				switch scenario {
				case "other_project":
					signal.ProjectRef = "prj_other0001"
				case "membership":
					signal = queuedCatalogWake("MEMBERSHIP", 8)
				case "future":
					signal.Sequence = 9
				}
				c.beforeInvoke = func(ctx context.Context, response any) error {
					if _, ok := response.(*cp.GetPlatformEventCursorResponse); ok && c.cursorReads == 1 {
						if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > heartbeatWakeTimeout {
							t.Fatal("unbounded cursor recheck")
						}
						switch scenario {
						case "advanced":
							c.current = 9
						case "rollback":
							c.current = 7
						case "other_organization":
							c.organization = "org_other0001"
						case "timeout":
							<-ctx.Done()
						case "unavailable":
							c.cursorError = status.Error(codes.Unavailable, "synthetic cursor outage")
						case "catalog_denied":
							c.denyCatalog = true
						}
					}
					return nil
				}
				start := time.Now()
				wait := 200 * time.Millisecond
				if scenario == "lost" {
					wait = 300 * time.Millisecond
				} else {
					time.AfterFunc(wait, func() { m.enqueuePlatformSignal(signal) })
				}
				if scenario == "timeout" {
					wait += heartbeatWakeTimeout
				}
				if !m.heartbeat(start) || c.cursorReads != 2 || time.Since(start) != wait {
					t.Fatalf("cursor recheck: reads=%d elapsed=%v", c.cursorReads, time.Since(start))
				}
				frames := platformWakeRaceFrames(&c.platformWakeRaceRecorder)
				if len(frames) == 0 || c.runReads != 0 || (scenario != "catalog_denied" && c.catalogReads != 0) {
					t.Fatal("unexpected data read or missing recovery frame")
				}
				switch scenario {
				case "rollback", "other_organization", "timeout", "unavailable", "future":
					problem, ok := frames[0].(generated.StreamProblemEnvelope)
					if !ok || problem.Code != "PLATFORM_UNAVAILABLE" || len(frames) != 1 || m.platformAvailable || m.platformCursor != 7 {
						t.Fatal("failed owner check admitted state or advanced the cursor")
					}
					return
				case "catalog_denied", "other_project":
					cursor, ok := frames[0].(generated.PlatformCursorEnvelope)
					if !ok || cursor.Cursor != 8 || cursor.ProjectRef != nil || (scenario == "catalog_denied" && c.catalogReads != 1) {
						t.Fatal("ineligible run did not use a freshly checked, opaque cursor")
					}
				default:
					resync, ok := frames[0].(generated.PlatformResyncEnvelope)
					if !ok || resync.Cursor != c.current || resync.Reason != "AUTHORITATIVE_READ_REQUIRED" {
						t.Fatal("lost, ambiguous or authority wake did not trigger recovery")
					}
				}
				if len(frames) != 2 || m.platformCursor != c.current {
					t.Fatal("unexpected projection after wake recovery")
				}
				if heartbeat, ok := frames[1].(generated.StreamHeartbeatEnvelope); !ok || heartbeat.Cursor != c.current {
					t.Fatal("unconfirmed heartbeat position")
				}
			})
		})
	}
}

// TestHeartbeatDelayedRunRevoked closes both catalog and registered-root reads on a global delayed wake.
// TestHeartbeatDelayedRunRevoked проверяет отказ каталога и уже открытого запуска при запоздалом общем сигнале.
func TestHeartbeatDelayedRunRevoked(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, c := heartbeatRunBatchFixture(t)
		c.current = 8
		c.beforeInvoke = func(_ context.Context, response any) error {
			switch response.(type) {
			case *cp.GetPlatformEventCursorResponse:
				if c.cursorReads == 1 {
					c.denyCatalog = true
				}
			case *cp.GetRunGraphResponse:
				return status.Error(codes.PermissionDenied, "synthetic root denial")
			}
			return nil
		}
		time.AfterFunc(200*time.Millisecond, func() {
			m.enqueuePlatformSignal(platformSignal{Sequence: 8, Kind: "RUN", EventName: "RUN_CHANGED"})
		})
		if !m.heartbeat(time.Now()) || c.cursorReads != 2 || c.catalogReads != 1 || c.runReads != 1 || c.eventReads != 0 || m.runs["run_root0001"].available {
			t.Fatal("revoked run did not require a fresh authorized snapshot")
		}
		frames := platformWakeRaceFrames(&c.platformWakeRaceRecorder)
		if len(frames) != 3 {
			t.Fatal("unexpected frames for revoked run")
		}
		cursor, cursorOK := frames[0].(generated.PlatformCursorEnvelope)
		denial, denied := frames[1].(generated.StreamProblemEnvelope)
		heartbeat, alive := frames[2].(generated.StreamHeartbeatEnvelope)
		if !cursorOK || cursor.Cursor != 8 || cursor.ProjectRef != nil || !denied || denial.Code != "RUN_UNAVAILABLE" || !alive || heartbeat.StreamKind != "PLATFORM" {
			t.Fatal("revocation exposed a projection or kept the run alive")
		}
	})
}

// TestHeartbeatWakeWaitStopsWithSession forbids owner work or projection after cancellation, expiry or overload during the wait.
// TestHeartbeatWakeWaitStopsWithSession запрещает чтение и проекцию после отмены, истечения сеанса либо перегрузки во время ожидания.
func TestHeartbeatWakeWaitStopsWithSession(t *testing.T) {
	for _, scenario := range []string{"cancel", "expiry", "overflow"} {
		t.Run(scenario, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m, c := heartbeatRunBatchFixture(t)
				c.current = 8
				start := time.Now()
				ctx, cancel := context.WithCancel(m.ctx)
				m.ctx = ctx
				defer cancel()
				switch scenario {
				case "expiry":
					m.expiresAt = start.Add(100 * time.Millisecond)
				case "cancel":
					time.AfterFunc(100*time.Millisecond, cancel)
				case "overflow":
					time.AfterFunc(100*time.Millisecond, m.signalOverflow)
				}
				if m.heartbeat(start) || c.cursorReads != 1 || m.platformCursor != 7 || c.catalogReads != 0 || c.runReads != 0 {
					t.Fatal("closed session performed a read or advanced")
				}
				frames := platformWakeRaceFrames(&c.platformWakeRaceRecorder)
				if scenario == "cancel" {
					if len(frames) != 0 {
						t.Fatal("canceled session leaked data")
					}
					return
				}
				if len(frames) != 1 {
					t.Fatal("missing terminal frame")
				}
				problem, ok := frames[0].(generated.SessionProblemEnvelope)
				if !ok || (scenario == "expiry" && problem.Code != "SESSION_EXPIRED") || (scenario == "overflow" && problem.Code != "BACKPRESSURE_EXCEEDED") {
					t.Fatal("missing session termination reason")
				}
			})
		})
	}
}

// TestInstallationMaintenanceWakeUsesCursorOnly checks the installation boundary and projects one committed wake without reading or sending platform records.
// TestInstallationMaintenanceWakeUsesCursorOnly проверяет границу установки и проецирует один сохранённый сигнал без чтения и передачи записей платформы.
func TestInstallationMaintenanceWakeUsesCursorOnly(t *testing.T) {
	m, client := platformWakeRaceFixture(t, 8)
	envelope := platformBusEnvelope{
		EventID:   "d561fbb0-02c0-4be7-af7c-5998925632bd",
		EventName: string(generated.PlatformEventNameInstallationMaintenanceChanged), EventVersion: 1,
		OccurredAt: time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC), CorrelationRef: "corr_fixture01",
		OrganizationRef: client.organization, AggregateRef: client.organization, AggregateVersion: 2, Sequence: 8,
	}
	envelope.Data.Kind = installationMaintenanceSignalKind
	for name, alter := range map[string]func(*platformBusEnvelope){
		"project": func(wake *platformBusEnvelope) { wake.ProjectRef = "prj_fixture01" },
		"anchor":  func(wake *platformBusEnvelope) { wake.AggregateRef = "org_other0001" },
		"state":   func(wake *platformBusEnvelope) { wake.Data.State = "CLOSED" },
	} {
		t.Run(name, func(t *testing.T) {
			invalid := envelope
			alter(&invalid)
			data, err := json.Marshal(invalid)
			if err != nil {
				t.Fatal(err)
			}
			if _, valid := decodePlatformSignal(data, client.organization); valid {
				t.Fatal("invalid installation maintenance wake was accepted")
			}
		})
	}
	data, err := json.Marshal(envelope)
	if err != nil {
		t.Fatal(err)
	}
	signal, ok := decodePlatformSignal(data, client.organization)
	if !ok || !m.applyPlatformSignal(signal) || !m.applyPlatformSignal(signal) {
		t.Fatal("installation maintenance wake did not advance the cursor")
	}
	frames := platformWakeRaceFrames(client)
	if len(frames) != 1 || client.cursorReads != 0 || len(client.requests) != 0 || m.platformCursor != 8 {
		t.Fatalf("expected one cursor-only frame without catalog reads: cursor=%d frames=%d", m.platformCursor, len(frames))
	}
	frame, ok := frames[0].(generated.PlatformCursorEnvelope)
	if !ok || frame.EventName != generated.PlatformEventNameInstallationMaintenanceChanged ||
		frame.Kind != generated.PlatformResourceKindRun || frame.ProjectRef != nil || frame.Cursor != 8 {
		t.Fatalf("unexpected installation maintenance browser frame: %#v", frames[0])
	}
}

// assertPlatformWakeRaceDelta checks exact fixture cursor, mode, project, kind/event and conversation-section presence on one typed delta, failing on a different frame shape.
// assertPlatformWakeRaceDelta сверяет точные тестовые курсор, режим, проект, вид, событие и наличие раздела диалогов одного delta, отклоняя другой формат кадра.
func assertPlatformWakeRaceDelta(t *testing.T, value any, sequence int64) {
	t.Helper()
	delta, ok := value.(generated.PlatformSnapshotEnvelope)
	if !ok || delta.Cursor != sequence || delta.Mode != generated.PlatformSnapshotModeDelta ||
		delta.ProjectRef == nil || *delta.ProjectRef != "prj_fixture01" || delta.Kind != "SYSTEM_ASSISTANT" ||
		delta.EventName == nil || *delta.EventName != "SYSTEM_ASSISTANT_CHANGED" || delta.Snapshot.Conversations == nil {
		t.Fatal("queued owner wake did not produce its exact scoped delta")
	}
}

// TestPlatformHeartbeatProcessesAlreadyQueuedOwnerWakesBeforeGapCheck selects heartbeat with two contiguous wakes already queued, requiring both deltas before one owner cursor read and no false resync.
// TestPlatformHeartbeatProcessesAlreadyQueuedOwnerWakesBeforeGapCheck вызывает heartbeat с двумя готовыми непрерывными событиями и требует оба delta до единственного чтения курсора владельца без ложного resync.
func TestPlatformHeartbeatProcessesAlreadyQueuedOwnerWakesBeforeGapCheck(t *testing.T) {
	m, c := platformWakeRaceFixture(t, 9)
	m.platformSignals <- platformWakeRaceSignal(t, 8)
	m.platformSignals <- platformWakeRaceSignal(t, 9)
	// Select the heartbeat deterministically while both wakes are already ready for the event loop.
	// Детерминированно выбираем heartbeat, пока оба wake уже готовы циклу событий.
	if !m.heartbeat(time.Unix(1, 0)) {
		t.Fatal("heartbeat failed")
	}
	frames := platformWakeRaceFrames(c)
	for _, frame := range frames {
		if resync, ok := frame.(generated.PlatformResyncEnvelope); ok {
			t.Fatalf("queued contiguous owner wakes caused false resync: cursor=%d queued=%d reason=%s", resync.Cursor, len(m.platformSignals), resync.Reason)
		}
	}
	if len(frames) != 3 || len(m.platformSignals) != 0 || c.cursorReads != 1 || m.platformCursor != 9 {
		t.Fatal("heartbeat did not consume only the bounded queued prefix before one owner cursor read")
	}
	assertPlatformWakeRaceDelta(t, frames[0], 8)
	assertPlatformWakeRaceDelta(t, frames[1], 9)
	if heartbeat, ok := frames[2].(generated.StreamHeartbeatEnvelope); !ok || heartbeat.Cursor != 9 {
		t.Fatal("heartbeat lost the authoritative cursor after queued deltas")
	}
}

// TestPlatformHeartbeatWakeRaceControls covers wake-first order, missing/noncontiguous signals and invalid owner/rollback/unavailable cursor responses, preserving exact resync or closed failure instead of invented deltas.
// TestPlatformHeartbeatWakeRaceControls проверяет порядок событий перед heartbeat, отсутствие и разрыв сигналов, неверного владельца, откат и недоступность курсора, сохраняя точные resync или закрытый отказ без выдуманных delta.
func TestPlatformHeartbeatWakeRaceControls(t *testing.T) {
	t.Run("wake-selected-before-heartbeat", func(t *testing.T) {
		m, c := platformWakeRaceFixture(t, 9)
		for _, sequence := range []int64{8, 9} {
			m.platformSignals <- platformWakeRaceSignal(t, sequence)
		}
		for len(m.platformSignals) > 0 {
			if !m.applyPlatformSignal(<-m.platformSignals) {
				t.Fatal("decoded queued wake failed")
			}
		}
		if !m.heartbeat(time.Unix(1, 0)) {
			t.Fatal("heartbeat failed")
		}
		frames := platformWakeRaceFrames(c)
		if len(frames) != 3 || c.cursorReads != 1 || len(c.requests) != 2 || m.platformCursor != 9 {
			t.Fatal("wake-first ordering repeated reads or lost the exact cursor")
		}
		assertPlatformWakeRaceDelta(t, frames[0], 8)
		assertPlatformWakeRaceDelta(t, frames[1], 9)
		if _, ok := frames[2].(generated.StreamHeartbeatEnvelope); !ok {
			t.Fatal("wake-first heartbeat unexpectedly required resync")
		}
	})
	t.Run("undelivered-or-lost-wake-remains-resync", func(t *testing.T) {
		m, c := platformWakeRaceFixture(t, 9)
		if !m.heartbeat(time.Unix(1, 0)) {
			t.Fatal("heartbeat failed")
		}
		frames := platformWakeRaceFrames(c)
		if len(frames) != 2 {
			t.Fatal("missing owner wake silently delayed authoritative recovery")
		}
		resync, ok := frames[0].(generated.PlatformResyncEnvelope)
		if !ok || resync.Cursor != 9 || resync.Reason != "AUTHORITATIVE_READ_REQUIRED" || c.cursorReads != 1 {
			t.Fatal("real gap did not preserve its closed resync reason")
		}
	})
	t.Run("noncontiguous-queued-wake-remains-resync", func(t *testing.T) {
		m, c := platformWakeRaceFixture(t, 9)
		if !m.applyPlatformSignal(platformWakeRaceSignal(t, 9)) {
			t.Fatal("gap recovery failed")
		}
		frames := platformWakeRaceFrames(c)
		if len(frames) != 1 {
			t.Fatal("noncontiguous signal invented an incremental delta")
		}
		if resync, ok := frames[0].(generated.PlatformResyncEnvelope); !ok || resync.Cursor != 9 {
			t.Fatal("noncontiguous signal did not require authoritative recovery")
		}
	})
	for _, condition := range []string{"foreign-owner", "cursor-rollback", "owner-read-unavailable"} {
		t.Run(condition, func(t *testing.T) {
			m, c := platformWakeRaceFixture(t, 7)
			switch condition {
			case "foreign-owner":
				c.organization = "org_foreign01"
			case "cursor-rollback":
				c.current = 6
			case "owner-read-unavailable":
				c.cursorError = status.Error(codes.Unavailable, "synthetic owner outage")
			}
			if !m.heartbeat(time.Unix(1, 0)) {
				t.Fatal("closed stream problem could not be queued")
			}
			frames := platformWakeRaceFrames(c)
			if len(frames) != 1 || m.platformAvailable || m.platformCursor != 7 || len(c.requests) != 0 || c.cursorReads != 1 {
				t.Fatal("invalid owner cursor advanced state or projected owner data")
			}
			if problem, ok := frames[0].(generated.StreamProblemEnvelope); !ok || problem.Code != "PLATFORM_UNAVAILABLE" || problem.Cursor != 7 {
				t.Fatal("invalid owner cursor lost its closed failure")
			}
		})
	}
}

// TestPlatformHeartbeatWakeDrainBudget caps the initial drain prefix at four and prevents newly arriving signals from extending it, preserving remaining FIFO backlog and exact applied cursor.
// TestPlatformHeartbeatWakeDrainBudget ограничивает исходный префикс четырьмя и запрещает новым событиям его продлевать, сохраняя FIFO-хвост и точный применённый курсор.
func TestPlatformHeartbeatWakeDrainBudget(t *testing.T) {
	t.Run("four-wakes-only-then-contiguous-backlog-catchup", func(t *testing.T) {
		m, c := platformWakeRaceFixture(t, 12)
		for sequence := int64(8); sequence <= 12; sequence++ {
			m.platformSignals <- platformWakeRaceSignal(t, sequence)
		}
		if !m.heartbeat(time.Unix(1, 0)) {
			t.Fatal("bounded heartbeat failed")
		}
		frames := platformWakeRaceFrames(c)
		if len(frames) != 5 || len(m.platformSignals) != 1 || len(c.requests) != 4 || c.cursorReads != 1 || m.platformCursor != 11 {
			t.Fatal("drain exceeded four wakes or waited for the remaining queue")
		}
		for index := 0; index < 4; index++ {
			assertPlatformWakeRaceDelta(t, frames[index], int64(8+index))
		}
		if heartbeat, ok := frames[4].(generated.StreamHeartbeatEnvelope); !ok || heartbeat.Cursor != 11 {
			t.Fatal("contiguous queued backlog caused resync or advanced the applied cursor")
		}
		if !m.applyPlatformSignal(<-m.platformSignals) || len(c.frames) != 1 || len(c.requests) != 5 || m.platformCursor != 12 {
			t.Fatal("remaining queued wake lost its protected snapshot and cursor")
		}
		assertPlatformWakeRaceDelta(t, (<-c.frames).value, 12)
	})
	t.Run("new-arrival-does-not-extend-initial-prefix", func(t *testing.T) {
		m, c := platformWakeRaceFixture(t, 10)
		m.platformSignals <- platformWakeRaceSignal(t, 8)
		injected := false
		c.beforeInvoke = func(_ context.Context, response any) error {
			if _, ok := response.(*cp.GetSystemAssistantResponse); ok && !injected {
				injected = true
				m.platformSignals <- platformWakeRaceSignal(t, 9)
				m.platformSignals <- platformWakeRaceSignal(t, 10)
			}
			return nil
		}
		available, ok := m.drainHeartbeatWakes()
		if !available || !ok || m.platformCursor != 8 || len(m.platformSignals) != 2 || len(c.requests) != 1 || c.cursorReads != 0 {
			t.Fatal("new arrivals extended the captured drain prefix")
		}
		frames := platformWakeRaceFrames(c)
		if len(frames) != 1 {
			t.Fatal("drain fabricated a heartbeat or cursor read")
		}
		assertPlatformWakeRaceDelta(t, frames[0], 8)
	})
}

// TestPlatformHeartbeatContiguousBacklog tests five, nine and 128 queued wakes, retaining a four-item heartbeat prefix and then catching up through fresh owner reads without a false gap or unapplied cursor.
// TestPlatformHeartbeatContiguousBacklog проверяет очередь из пяти, девяти и 128 событий, сохраняя префикс heartbeat из четырёх и догоняя свежими чтениями без ложного разрыва или неприменённого курсора.
func TestPlatformHeartbeatContiguousBacklog(t *testing.T) {
	for _, count := range []int{5, 9, 128} {
		t.Run(fmt.Sprintf("queued-%d", count), func(t *testing.T) {
			current := int64(7 + count)
			m, c := platformWakeRaceFixture(t, current)
			for sequence := int64(8); sequence <= current; sequence++ {
				m.enqueuePlatformSignal(platformWakeRaceSignal(t, sequence))
			}
			if !m.heartbeat(time.Unix(1, 0)) || m.platformCursor != 11 || c.cursorReads != 1 || len(c.requests) != 4 || len(m.platformSignals) != count-4 {
				t.Fatal("bounded heartbeat changed cursor, queue or owner reads")
			}
			frames := platformWakeRaceFrames(c)
			if len(frames) != 5 {
				t.Fatal("contiguous backlog produced an extra resync frame")
			}
			for index := 0; index < 4; index++ {
				assertPlatformWakeRaceDelta(t, frames[index], int64(8+index))
			}
			if heartbeat, ok := frames[4].(generated.StreamHeartbeatEnvelope); !ok || heartbeat.Cursor != 11 {
				t.Fatal("heartbeat advertised an unapplied cursor")
			}
			for sequence := int64(12); sequence <= current; sequence++ {
				signal := <-m.platformSignals
				if signal.Sequence != sequence || !m.applyPlatformSignal(signal) {
					t.Fatal("backlog lost its FIFO order or owner projection")
				}
				assertPlatformWakeRaceDelta(t, (<-c.frames).value, sequence)
			}
			if m.platformCursor != current || len(c.requests) != count || !m.heartbeat(time.Unix(2, 0)) {
				t.Fatal("catchup did not complete through protected reads")
			}
		})
	}
}

// TestPlatformHeartbeatBacklogRecoveryControls distinguishes duplicate/covered backlog from missing/reordered gaps, preserves owner cursor rejection over queued signals and rechecks eligibility before publishing a queued projection.
// TestPlatformHeartbeatBacklogRecoveryControls отличает дубликаты и покрытый хвост от отсутствующих или переставленных событий, сохраняет отказ владельца курсора поверх очереди и повторно проверяет допуск до публикации проекции.
func TestPlatformHeartbeatBacklogRecoveryControls(t *testing.T) {
	for _, test := range []struct {
		name    string
		current int64
		tail    []int64
		resync  bool
	}{
		{"duplicate-and-contiguous", 12, []int64{11, 12}, false},
		{"valid-future-wake-after-current", 12, []int64{12, 13}, false},
		{"missing-authoritative-tail", 13, []int64{12}, true},
		{"gap-in-backlog", 13, []int64{13}, true},
		{"reordered-backlog", 13, []int64{13, 12}, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			m, c := platformWakeRaceFixture(t, test.current)
			for _, sequence := range append([]int64{8, 9, 10, 11}, test.tail...) {
				m.enqueuePlatformSignal(platformWakeRaceSignal(t, sequence))
			}
			if !m.heartbeat(time.Unix(1, 0)) || c.cursorReads != 1 || len(c.requests) != 4 || len(m.platformSignals) != len(test.tail) {
				t.Fatal("backlog recovery bypassed bounded owner reads or consumed queued metadata")
			}
			frames := platformWakeRaceFrames(c)
			_, resync := frames[4].(generated.PlatformResyncEnvelope)
			if resync != test.resync {
				t.Fatal("backlog coverage did not distinguish a real missing wake")
			}
			for _, sequence := range test.tail {
				if signal := <-m.platformSignals; signal.Sequence != sequence {
					t.Fatal("backlog inspection changed FIFO order")
				}
			}
		})
	}
	for _, condition := range []string{"foreign-owner", "cursor-rollback", "owner-read-unavailable"} {
		t.Run(condition, func(t *testing.T) {
			m, c := platformWakeRaceFixture(t, 12)
			m.platformCursor = 11
			m.enqueuePlatformSignal(platformWakeRaceSignal(t, 12))
			switch condition {
			case "foreign-owner":
				c.organization = "org_foreign01"
			case "cursor-rollback":
				c.current = 10
			case "owner-read-unavailable":
				c.cursorError = status.Error(codes.Unavailable, "synthetic owner outage")
			}
			if !m.synchronizePlatform() || m.platformAvailable || m.platformCursor != 11 || len(m.platformSignals) != 1 || c.cursorReads != 1 {
				t.Fatal("queued wake overrode the authoritative owner cursor rejection")
			}
			if problem, ok := (<-c.frames).value.(generated.StreamProblemEnvelope); !ok || problem.Code != "PLATFORM_UNAVAILABLE" {
				t.Fatal("queued wake hid the closed owner rejection")
			}
		})
	}
	t.Run("queued-projection-still-rechecks-eligibility", func(t *testing.T) {
		m, c := platformWakeRaceFixture(t, 12)
		for sequence := int64(8); sequence <= 12; sequence++ {
			m.enqueuePlatformSignal(platformWakeRaceSignal(t, sequence))
		}
		if !m.heartbeat(time.Unix(1, 0)) {
			t.Fatal("heartbeat failed")
		}
		platformWakeRaceFrames(c)
		c.failure = status.Error(codes.PermissionDenied, "synthetic projection denial")
		if !m.applyPlatformSignal(<-m.platformSignals) || len(c.requests) != 5 {
			t.Fatal("queued projection bypassed fresh eligibility")
		}
		if cursor, ok := (<-c.frames).value.(generated.PlatformCursorEnvelope); !ok || cursor.Cursor != 12 {
			t.Fatal("denied queued projection leaked a snapshot")
		}
	})
}

// TestPlatformBacklogInspectionConcurrentEnqueue inspects bounded coverage while one joined goroutine enqueues signals, then verifies complete queue length and unchanged FIFO values; it is not a live NATS test.
// TestPlatformBacklogInspectionConcurrentEnqueue проверяет покрытие при добавлении событий одной ожидаемой goroutine, затем сверяет полноту очереди и неизменный FIFO; это не тест настоящего NATS.
func TestPlatformBacklogInspectionConcurrentEnqueue(t *testing.T) {
	m, _ := platformWakeRaceFixture(t, 31)
	signals := make([]platformSignal, 24)
	for index := range signals {
		signals[index] = platformWakeRaceSignal(t, int64(8+index))
	}
	var joined sync.WaitGroup
	joined.Add(1)
	go func() {
		defer joined.Done()
		for _, signal := range signals {
			m.enqueuePlatformSignal(signal)
		}
	}()
	for index := 0; index < 100; index++ {
		m.queuedPlatformWakesCoverCursor(31)
	}
	joined.Wait()
	if !m.queuedPlatformWakesCoverCursor(31) || len(m.platformSignals) != len(signals) {
		t.Fatal("concurrent enqueue lost bounded coverage")
	}
	for _, expected := range signals {
		if actual := <-m.platformSignals; actual != expected {
			t.Fatal("concurrent enqueue changed FIFO order")
		}
	}
}

// TestPlatformHeartbeatWakeDrainScopedControls verifies duplicate budget accounting, foreign-project and denied-projection cursor-only responses, and exact authoritative resync for a noncontiguous prefix.
// TestPlatformHeartbeatWakeDrainScopedControls проверяет расход бюджета дубликатами, ответы только с курсором для чужого проекта и запрещённой проекции и точный авторитетный resync при разрыве префикса.
func TestPlatformHeartbeatWakeDrainScopedControls(t *testing.T) {
	t.Run("duplicate-consumes-budget-without-owner-projection", func(t *testing.T) {
		m, c := platformWakeRaceFixture(t, 8)
		m.platformSignals <- platformWakeRaceSignal(t, 7)
		m.platformSignals <- platformWakeRaceSignal(t, 8)
		if !m.heartbeat(time.Unix(1, 0)) {
			t.Fatal("duplicate wake heartbeat failed")
		}
		frames := platformWakeRaceFrames(c)
		if len(frames) != 2 || len(c.requests) != 1 || c.cursorReads != 1 {
			t.Fatal("duplicate wake repeated owner projection")
		}
		assertPlatformWakeRaceDelta(t, frames[0], 8)
	})
	t.Run("foreign-project-produces-only-owner-cursor", func(t *testing.T) {
		m, c := platformWakeRaceFixture(t, 8)
		signal := platformWakeRaceSignal(t, 8)
		signal.ProjectRef = "prj_foreign01"
		m.platformSignals <- signal
		if !m.heartbeat(time.Unix(1, 0)) {
			t.Fatal("foreign project cursor heartbeat failed")
		}
		frames := platformWakeRaceFrames(c)
		cursor, ok := frames[0].(generated.PlatformCursorEnvelope)
		if !ok || cursor.Cursor != 8 || cursor.ProjectRef != nil ||
			len(frames) != 2 || len(c.requests) != 0 || c.cursorReads != 1 {
			t.Fatal("foreign project wake projected content instead of exact owner cursor")
		}
	})
	t.Run("denied-projection-retains-existing-cursor-only-path", func(t *testing.T) {
		m, c := platformWakeRaceFixture(t, 8)
		c.failure = status.Error(codes.PermissionDenied, "synthetic projection denial")
		m.platformSignals <- platformWakeRaceSignal(t, 8)
		if !m.heartbeat(time.Unix(1, 0)) {
			t.Fatal("denied projection heartbeat failed")
		}
		frames := platformWakeRaceFrames(c)
		if len(frames) != 2 || len(c.requests) != 1 || c.cursorReads != 1 {
			t.Fatal("denied projection was retried or bypassed")
		}
		if cursor, ok := frames[0].(generated.PlatformCursorEnvelope); !ok || cursor.Cursor != 8 || cursor.ProjectRef != nil {
			t.Fatal("denied projection did not preserve the existing cursor-only result")
		}
	})
	t.Run("noncontiguous-prefix-retains-exact-resync", func(t *testing.T) {
		m, c := platformWakeRaceFixture(t, 9)
		m.platformSignals <- platformWakeRaceSignal(t, 9)
		if !m.heartbeat(time.Unix(1, 0)) {
			t.Fatal("queued gap heartbeat failed")
		}
		frames := platformWakeRaceFrames(c)
		if len(frames) != 2 || len(c.requests) != 0 {
			t.Fatal("queued gap invented owner delta content")
		}
		if resync, ok := frames[0].(generated.PlatformResyncEnvelope); !ok || resync.Cursor != 9 || resync.Reason != "AUTHORITATIVE_READ_REQUIRED" {
			t.Fatal("queued gap no longer required authoritative recovery")
		}
	})
}

// TestPlatformHeartbeatWakeDrainFailureAndContext checks dependency/deadline/cancellation and preexisting overflow paths, preserving queued tail and session context, canceling child contexts and avoiding later cursor reads or fabricated frames.
// TestPlatformHeartbeatWakeDrainFailureAndContext проверяет отказы зависимости, срока, отмены и прежнего переполнения, сохраняя хвост и контекст сессии, отменяя дочерние контексты без следующих чтений курсора и выдуманных кадров.
func TestPlatformHeartbeatWakeDrainFailureAndContext(t *testing.T) {
	for _, condition := range []string{"projection-unavailable", "projection-deadline"} {
		t.Run(condition, func(t *testing.T) {
			m, c := platformWakeRaceFixture(t, 9)
			c.beforeInvoke = func(ctx context.Context, response any) error {
				deadline, bounded := ctx.Deadline()
				if !bounded || time.Until(deadline) > heartbeatWakeTimeout || ctx == m.ctx {
					t.Fatal("drain RPC lacks its separate two-second aggregate parent deadline")
				}
				if _, ok := response.(*cp.ListAssistantConversationsResponse); ok {
					if condition == "projection-deadline" {
						return status.Error(codes.DeadlineExceeded, "synthetic projection deadline")
					}
					return status.Error(codes.Unavailable, "synthetic projection unavailable")
				}
				return nil
			}
			m.platformSignals <- platformWakeRaceSignal(t, 8)
			m.platformSignals <- platformWakeRaceSignal(t, 9)
			if !m.heartbeat(time.Unix(1, 0)) {
				t.Fatal("existing closed stream failure could not be delivered")
			}
			frames := platformWakeRaceFrames(c)
			if len(frames) != 1 || m.platformCursor != 7 || m.platformAvailable || len(m.platformSignals) != 1 || c.cursorReads != 0 || m.ctx.Err() != nil {
				t.Fatal("failed projection advanced cursor, continued drain or changed the session context")
			}
			if problem, ok := frames[0].(generated.StreamProblemEnvelope); !ok || problem.Code != "PLATFORM_UNAVAILABLE" || problem.Cursor != 7 {
				t.Fatal("projection failure lost the existing closed platform result")
			}
		})
	}
	t.Run("drain-context-joined-original-context-preserved", func(t *testing.T) {
		m, c := platformWakeRaceFixture(t, 8)
		original := m.ctx
		var drain context.Context
		c.beforeInvoke = func(ctx context.Context, _ any) error {
			if drain == nil {
				drain = ctx
			}
			return nil
		}
		m.platformSignals <- platformWakeRaceSignal(t, 8)
		available, ok := m.drainHeartbeatWakes()
		if !available || !ok || drain == nil || drain.Err() != context.Canceled || m.ctx != original || original.Err() != nil {
			t.Fatal("drain did not cancel its own context or replaced the original session context")
		}
	})
	for _, during := range []bool{false, true} {
		t.Run(map[bool]string{false: "cancel-before-drain", true: "cancel-during-projection"}[during], func(t *testing.T) {
			m, c := platformWakeRaceFixture(t, 8)
			ctx, cancel := context.WithCancel(m.ctx)
			defer cancel()
			m.ctx = ctx
			if during {
				c.beforeInvoke = func(_ context.Context, _ any) error {
					cancel()
					return status.Error(codes.Canceled, "synthetic cancel")
				}
			} else {
				cancel()
			}
			m.platformSignals <- platformWakeRaceSignal(t, 8)
			if m.heartbeat(time.Unix(1, 0)) || c.cursorReads != 0 || m.platformCursor != 7 {
				t.Fatal("cancelled drain continued owner cursor reads or heartbeat")
			}
		})
	}
	t.Run("existing-overflow-closes-before-owner-read", func(t *testing.T) {
		m, c := platformWakeRaceFixture(t, 8)
		m.platformSignals <- platformWakeRaceSignal(t, 8)
		m.signalOverflow()
		written := make(chan outboundFrame, 1)
		go func() {
			frame := <-c.frames
			close(frame.written)
			written <- frame
		}()
		if m.heartbeat(time.Unix(1, 0)) || c.cursorReads != 0 || len(c.requests) != 0 || len(m.platformSignals) != 1 {
			t.Fatal("overflow did not close before consuming queued wakes")
		}
		frame := <-written
		if problem, ok := frame.value.(generated.SessionProblemEnvelope); !ok || problem.Code != "BACKPRESSURE_EXCEEDED" || frame.closeReason != "BACKPRESSURE_EXCEEDED" {
			t.Fatal("overflow lost the existing typed close")
		}
	})
}

// TestPlatformHeartbeatWakeDrainRunRefreshDeadline separates gap/cursor catalog time from full run refresh time, preserving the authoritative resync and either a complete lineage snapshot or closed run-unavailable problem.
// TestPlatformHeartbeatWakeDrainRunRefreshDeadline отделяет время каталога и курсора при разрыве от полного обновления запуска, сохраняя авторитетный resync и полный снимок связей либо закрытый отказ запуска.
func TestPlatformHeartbeatWakeDrainRunRefreshDeadline(t *testing.T) {
	for _, denied := range []bool{false, true} {
		t.Run(map[bool]string{false: "gap-refresh-has-separate-owner-budget", true: "run-deadline-remains-closed"}[denied], func(t *testing.T) {
			m, c := platformWakeRaceFixture(t, 9)
			c.runSnapshot = completeRunSnapshotFixture()
			root := c.runSnapshot.Run.Ref
			subscription := &runSubscription{rootRef: root, cursor: 7, requestRef: "request_run001", available: true}
			m.runs[root] = subscription
			reads := 0
			c.beforeInvoke = func(ctx context.Context, response any) error {
				deadline, bounded := ctx.Deadline()
				if _, ok := response.(*cp.GetRunGraphResponse); ok {
					if !bounded || time.Until(deadline) <= heartbeatWakeTimeout || time.Until(deadline) > runSnapshotReadTimeout {
						t.Fatal("run refresh lost its separate bounded owner-read budget")
					}
					reads++
					if denied {
						return status.Error(codes.DeadlineExceeded, "synthetic run deadline")
					}
				} else if !bounded || time.Until(deadline) > heartbeatWakeTimeout {
					t.Fatal("gap cursor read escaped the catalog drain budget")
				}
				return nil
			}
			m.platformSignals <- platformWakeRaceSignal(t, 9)
			available, ok := m.drainHeartbeatWakes()
			if !available || !ok || reads != 1 || c.cursorReads != 1 || m.platformCursor != 9 || m.ctx.Err() != nil {
				t.Fatal("bounded gap recovery changed the owner cursor or session lifetime")
			}
			frames := platformWakeRaceFrames(c)
			if len(frames) != 2 {
				t.Fatal("gap recovery lost its paired platform/run result")
			}
			if resync, ok := frames[0].(generated.PlatformResyncEnvelope); !ok || resync.Cursor != 9 || resync.Reason != "AUTHORITATIVE_READ_REQUIRED" {
				t.Fatal("gap recovery lost the authoritative resync")
			}
			if denied {
				if problem, ok := frames[1].(generated.StreamProblemEnvelope); !ok || problem.Code != "RUN_UNAVAILABLE" || subscription.available {
					t.Fatal("run deadline was hidden or treated as a completed snapshot")
				}
			} else if snapshot, ok := frames[1].(generated.RunSnapshotEnvelope); !ok || snapshot.StreamRef != root || len(snapshot.Runs) != 2 {
				t.Fatal("bounded run refresh lost the complete authoritative lineage")
			}
		})
	}
}
