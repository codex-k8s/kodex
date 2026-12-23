package websockettransport

import (
	"context"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/services/external/control-api-gateway/internal/transport/websocket/generated"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// queuedCatalogWake creates a same-project wake at the caller's exact cursor for the two batchable catalog kinds.
// queuedCatalogWake создаёт сигнал одного проекта с заданным курсором для двух видов каталогов, допускающих совместное чтение.
func queuedCatalogWake(kind string, sequence int64) platformSignal {
	return platformSignal{Kind: kind, EventName: kind + "_CHANGED", Sequence: sequence, ProjectRef: "prj_fixture01"}
}

// TestSocketCatalogPrefixPreservesOrderAndScope measures both socket selection and heartbeat dispatch. Every already committed change gets its own cursor, including across page boundaries and concurrent arrivals.
// TestSocketCatalogPrefixPreservesOrderAndScope измеряет обработку из цикла сокета и по heartbeat. Каждое завершённое изменение сохраняет свой курсор, в том числе на границах групп и при одновременных поступлениях.
func TestSocketCatalogPrefixPreservesOrderAndScope(t *testing.T) {
	for _, kind := range []string{"RUN", "ARTIFACT"} {
		for _, path := range []string{"socket", "heartbeat"} {
			t.Run(kind+"/"+path, func(t *testing.T) {
				owner := &bootstrapOwner{current: 12, organization: "org_fixture01"}
				m, frames := bootstrapSession(t, owner)
				expectedReads := []string{"artifacts", "overview"}
				if kind == "RUN" {
					expectedReads = []string{"runs", "gates", "overview"}
				}
				owner.fail = func(value any) error {
					if _, ok := value.(*cp.GetOverviewResponse); ok && len(owner.scopes) == 1 {
						m.enqueuePlatformSignal(queuedCatalogWake(kind, 12))
					}
					return nil
				}
				for sequence := int64(8); sequence <= 11; sequence++ {
					m.enqueuePlatformSignal(queuedCatalogWake(kind, sequence))
				}
				if path == "socket" {
					if !m.dispatchPlatformSignal(<-m.platformSignals) {
						t.Fatal("failed to dispatch queued catalog")
					}
				} else if available, ok := m.drainHeartbeatWakes(); !available || !ok {
					t.Fatal("failed to drain queued catalog")
				}
				if !slices.Equal(owner.reads, expectedReads) || len(m.platformSignals) != 1 || m.platformCursor != 11 {
					t.Fatalf("read count, cursor or concurrent arrival changed: %v", owner.reads)
				}
				if !m.dispatchPlatformSignal(<-m.platformSignals) || len(owner.scopes) != 2 || m.platformCursor != 12 {
					t.Fatal("later arrival inherited an earlier owner response")
				}
				values := platformWakeRaceFrames(frames)
				if len(values) != 5 {
					t.Fatal("catalog delivery lost a cursor")
				}
				for index, value := range values {
					frame := value.(generated.PlatformSnapshotEnvelope)
					if string(frame.Kind) != kind || frame.Cursor != int64(8+index) || frame.ProjectRef == nil || *frame.ProjectRef != m.projectRef ||
						frame.Mode != generated.PlatformSnapshotModeDelta || frame.EventName == nil || string(*frame.EventName) != kind+"_CHANGED" ||
						frame.Snapshot.Overview.Overview.AgentCount != 1+index/4 {
						t.Fatal("catalog content or event selector drifted")
					}
				}
			})
		}
	}
}

// TestSocketCatalogBoundaries exercises changes of kind, permission, scope and sequence, a bounded prefix and denial or failure of an owner read.
// TestSocketCatalogBoundaries проверяет смену вида, полномочий, области и позиции, предел группы и отказ владельца либо ошибку чтения.
func TestSocketCatalogBoundaries(t *testing.T) {
	for _, scenario := range []string{"kind", "authority", "project", "gap", "duplicate", "limit", "denied", "failure", "cancel"} {
		t.Run(scenario, func(t *testing.T) {
			m, owner := heartbeatRunBatchFixture(t)
			second := queuedCatalogWake("RUN", 9)
			switch scenario {
			case "kind":
				second = queuedCatalogWake("ARTIFACT", 9)
			case "authority":
				second.Kind, second.EventName = "MEMBERSHIP", "MEMBERSHIP_CHANGED"
			case "project":
				second.ProjectRef = "prj_another01"
			case "gap":
				second.Sequence = 10
			case "duplicate":
				second.Sequence = 8
			case "denied":
				owner.denyCatalog = true
			case "failure", "cancel":
				var cancel context.CancelFunc
				m.ctx, cancel = context.WithCancel(m.ctx)
				defer cancel()
				owner.beforeInvoke = func(_ context.Context, value any) error {
					if _, ok := value.(*cp.ListRunsResponse); ok {
						if scenario == "cancel" {
							cancel()
						}
						return status.Error(codes.Unavailable, "synthetic read failure")
					}
					return nil
				}
			}
			m.enqueuePlatformSignal(second)
			if scenario == "limit" {
				for sequence := int64(10); sequence <= 12; sequence++ {
					m.enqueuePlatformSignal(queuedCatalogWake("RUN", sequence))
				}
			}
			ok := m.dispatchPlatformSignal(queuedCatalogWake("RUN", 8))
			values := platformWakeRaceFrames(&owner.platformWakeRaceRecorder)
			switch scenario {
			case "cancel":
				if ok || m.platformCursor != 7 || len(values) != 0 || len(m.platformSignals) != 1 {
					t.Fatal("canceled owner advanced the queue")
				}
			case "failure":
				if !ok || m.platformAvailable || m.platformCursor != 7 || len(values) != 1 || len(m.platformSignals) != 1 ||
					values[0].(generated.StreamProblemEnvelope).Code != "PLATFORM_UNAVAILABLE" {
					t.Fatal("failed read reused data or advanced the cursor")
				}
			case "denied":
				if !ok || owner.catalogReads != 2 || owner.runReads != 1 || m.platformCursor != 9 || len(values) != 3 {
					t.Fatal("denial replaced an independent access check")
				}
				for index := range 2 {
					if values[index].(generated.PlatformCursorEnvelope).Cursor != int64(8+index) {
						t.Fatal("denied catalog leaked payload or lost its cursor")
					}
				}
			case "limit":
				if !ok || owner.catalogReads != 1 || owner.runReads != 1 || m.platformCursor != 11 || len(values) != 5 ||
					len(m.platformSignals) != 1 || (<-m.platformSignals).Sequence != 12 {
					t.Fatal("bounded group lost its single full graph refresh or consumed a later wake")
				}
			default:
				if !ok || m.platformCursor != 8 || len(m.platformSignals) != 1 || owner.catalogReads != 1 || owner.runReads != 1 || len(values) != 2 ||
					<-m.platformSignals != second {
					t.Fatal("catalog reuse crossed an event, authority, project or sequence boundary")
				}
			}
		})
	}
}

// TestPlatformCursorFailuresStayClosed checks that owner errors and position mismatches yield distinct diagnostics, while the browser sees only the existing safe problem.
// TestPlatformCursorFailuresStayClosed проверяет разные диагностические причины для ошибок владельца и расхождения позиций. Браузер получает только прежнюю безопасную ошибку.
func TestPlatformCursorFailuresStayClosed(t *testing.T) {
	for _, reason := range []string{"dependency", "organization", "rollback", "below_floor"} {
		t.Run(reason, func(t *testing.T) {
			m, owner := platformWakeRaceFixture(t, 7)
			switch reason {
			case "dependency":
				owner.cursorError = status.Error(codes.Unavailable, "PRIVATE_SENTINEL")
			case "organization":
				owner.organization = "PRIVATE_SENTINEL"
			case "rollback":
				owner.current = 6
			}
			rows := snapshotDiagnosticLogs(t, func() {
				if !m.synchronizePlatformWithFloor(m.ctx, m.refreshSubscribedRunsWithin, 8) {
					t.Fatal("cursor failure could not be reported")
				}
			})
			if len(rows) != 1 || rows[0][runSnapshotDiagnosticErrorClassKey] != reason || rows[0][runSnapshotDiagnosticStageKey] != "PLATFORM_CURSOR_GET" {
				t.Fatal("missing or ambiguous cursor diagnostic")
			}
			values := platformWakeRaceFrames(owner)
			if m.platformCursor != 7 || m.platformAvailable || len(values) != 1 || values[0].(generated.StreamProblemEnvelope).Code != "PLATFORM_UNAVAILABLE" {
				t.Fatal("failed cursor advanced the stream or lost the recovery signal")
			}
		})
	}
}

// TestCatalogBurstWindow pins the number of owner reads and cursors for signals spaced across scheduler ticks.
// TestCatalogBurstWindow закрепляет число чтений владельца и курсоров для сигналов из разных тактов планировщика.
func TestCatalogBurstWindow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		owner := &bootstrapOwner{current: 11, organization: "org_fixture01"}
		m, frames := bootstrapSession(t, owner)
		first := queuedCatalogWake("RUN", 8)
		start := time.Now()
		go func() {
			for n := int64(9); n <= 11; n++ {
				time.Sleep(20 * time.Millisecond)
				m.enqueuePlatformSignal(queuedCatalogWake("RUN", n))
			}
		}()
		if !m.collectCatalogBurst(first, nil) || !m.dispatchPlatformSignal(first) {
			t.Fatal("failed to process catalog burst")
		}
		values := platformWakeRaceFrames(frames)
		if time.Since(start) >= 200*time.Millisecond || len(owner.scopes) != 1 || m.platformCursor != 11 || len(values) != 4 {
			t.Fatalf("reads=%d cursor=%d frames=%d", len(owner.scopes), m.platformCursor, len(values))
		}
		start = time.Now()
		if !m.collectCatalogBurst(platformSignal{Kind: "MEMBERSHIP", Sequence: 12}, nil) || !time.Now().Equal(start) {
			t.Fatal("delayed authority signal")
		}
		canceled, cancel := context.WithCancel(m.ctx)
		cancel()
		m.ctx = canceled
		if m.collectCatalogBurst(queuedCatalogWake("RUN", 12), nil) {
			t.Fatal("canceled socket started a read")
		}
	})
}
