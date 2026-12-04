package websockettransport

import (
	"context"
	"testing"

	generated "github.com/codex-k8s/kodex/services/external/control-api-gateway/internal/transport/websocket/generated"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// TestProjectLifecycleSignalResyncsDependentCatalogs requires project lifecycle wakes to invalidate all owner catalogs and refresh registered roots, rather than returning only a project page with stale run and gate data.
// TestProjectLifecycleSignalResyncsDependentCatalogs требует инвалидации всех каталогов владельца и обновления зарегистрированных корней при событии проекта вместо одной страницы проектов с устаревшими запусками и решениями.
func TestProjectLifecycleSignalResyncsDependentCatalogs(t *testing.T) {
	m, recorder := platformWakeRaceFixture(t, 8)
	signal := platformWakeRaceSignal(t, 8)
	signal.Kind, signal.EventName = "PROJECT", "PROJECT_CHANGED"
	refreshes, pageReads := 0, 0
	ok := m.applyPlatformSignalWithReaders(t.Context(), signal, func(context.Context) bool {
		refreshes++
		return true
	}, func(_ context.Context, envelope generated.PlatformSnapshotEnvelope) (generated.PlatformSnapshotEnvelope, error) {
		pageReads++
		return envelope, nil
	})
	frames := platformWakeRaceFrames(recorder)
	if !ok || refreshes != 1 || pageReads != 0 || len(frames) != 1 {
		t.Fatal("project lifecycle did not refresh dependent catalogs and subscribed roots")
	}
	resync, ok := frames[0].(generated.PlatformResyncEnvelope)
	if !ok || resync.Cursor != 8 || resync.Reason != "AUTHORITATIVE_READ_REQUIRED" {
		t.Fatal("project lifecycle lost authoritative resync cursor")
	}
}

func TestAgentRuntimeSignalReadsOneCatalogWithoutResync(t *testing.T) {
	m, recorder := platformWakeRaceFixture(t, 8)
	signal := platformWakeRaceSignal(t, 8)
	signal.Kind, signal.EventName = "AGENT", "AGENT_RUNTIME_CHANGED"
	refreshes, pageReads := 0, 0
	ok := m.applyPlatformSignalWithReaders(t.Context(), signal, func(context.Context) bool {
		refreshes++
		return true
	}, func(_ context.Context, envelope generated.PlatformSnapshotEnvelope) (generated.PlatformSnapshotEnvelope, error) {
		pageReads++
		return envelope, nil
	})
	frames := platformWakeRaceFrames(recorder)
	if !ok || refreshes != 0 || pageReads != 1 || len(frames) != 1 || m.platformCursor != 8 {
		t.Fatal("agent runtime save did not deliver exactly one catalog delta")
	}
	delta, ok := frames[0].(generated.PlatformSnapshotEnvelope)
	if !ok || delta.Cursor != 8 || delta.Kind != "AGENT" || delta.Mode != generated.PlatformSnapshotModeDelta ||
		delta.EventName == nil || *delta.EventName != generated.PlatformEventNameAgentRuntimeChanged {
		t.Fatal("agent runtime save lost the exact catalog event")
	}
}

// TestProjectMetadataSignalRefreshesOnlyProjectCatalog exercises current-scope
// readback of a metadata wake, duplicate suppression and permission recovery
// without exposing the wake's project as an authorized browser scope.
// TestProjectMetadataSignalRefreshesOnlyProjectCatalog проверяет чтение текущей
// области по сигналу метаданных, подавление дубля и восстановление после отказа
// в доступе. Проект сигнала не подменяет разрешённую область браузера.
func TestProjectMetadataSignalRefreshesOnlyProjectCatalog(t *testing.T) {
	for _, denied := range []bool{false, true} {
		name := "delta"
		if denied {
			name = "permission-denied"
		}
		t.Run(name, func(t *testing.T) {
			m, recorder := platformWakeRaceFixture(t, 8)
			signal := platformSignal{Sequence: 8, Kind: "PROJECT", EventName: "PROJECT_METADATA_CHANGED", ProjectRef: "prj_other01"}
			refreshes, pageReads := 0, 0
			refresh := func(context.Context) bool {
				refreshes++
				return true
			}
			read := func(_ context.Context, envelope generated.PlatformSnapshotEnvelope) (generated.PlatformSnapshotEnvelope, error) {
				pageReads++
				if envelope.ProjectRef == nil || *envelope.ProjectRef != m.projectRef || envelope.Kind != "PROJECT" {
					t.Fatal("metadata wake changed the authoritative session scope")
				}
				if denied {
					return generated.PlatformSnapshotEnvelope{}, status.Error(codes.PermissionDenied, "fixture project eligibility changed")
				}
				return envelope, nil
			}
			if !m.applyPlatformSignalWithReaders(t.Context(), signal, refresh, read) ||
				!m.applyPlatformSignalWithReaders(t.Context(), signal, refresh, read) {
				t.Fatal("metadata wake and duplicate did not complete")
			}
			frames := platformWakeRaceFrames(recorder)
			if pageReads != 1 || len(frames) != 1 || m.platformCursor != 8 {
				t.Fatal("metadata wake did not advance exactly once")
			}
			if denied {
				resync, ok := frames[0].(generated.PlatformResyncEnvelope)
				if !ok || resync.Cursor != 8 || refreshes != 1 || recorder.cursorReads != 1 {
					t.Fatal("permission denial did not trigger an authoritative resync")
				}
				return
			}
			delta, ok := frames[0].(generated.PlatformSnapshotEnvelope)
			if !ok || delta.Cursor != 8 || delta.Kind != "PROJECT" || delta.Mode != generated.PlatformSnapshotModeDelta ||
				delta.EventName == nil || *delta.EventName != generated.PlatformEventNameProjectMetadataChanged ||
				refreshes != 0 || recorder.cursorReads != 0 {
				t.Fatal("metadata wake expanded beyond the authorized project catalog delta")
			}
		})
	}
}
