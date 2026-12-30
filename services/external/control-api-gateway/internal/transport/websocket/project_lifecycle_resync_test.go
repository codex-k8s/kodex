package websockettransport

import (
	"context"
	"encoding/json"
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

// TestInstructionDraftSignalRequiresFreshEligibleAgentProjection validates the broker wake and distinguishes agent deltas from authority changes and failed scope checks.
// TestInstructionDraftSignalRequiresFreshEligibleAgentProjection проверяет сигнал брокера и разделяет дельты каталога сотрудников, смену полномочий и отказы проверки области.
func TestInstructionDraftSignalRequiresFreshEligibleAgentProjection(t *testing.T) {
	var wake platformBusEnvelope
	if err := json.Unmarshal(platformSignalBoundFixture(t, "fixture"), &wake); err != nil {
		t.Fatal(err)
	}
	wake.EventName = string(generated.PlatformEventNameAgentInstructionsDraftChanged)
	wake.OrganizationRef, wake.ProjectRef, wake.AggregateRef = "org_fixture01", "prj_fixture01", "agt_fixture01"
	wake.Data.Kind, wake.Sequence = "AGENT", 8
	decode := func(event platformBusEnvelope) (platformSignal, bool) {
		payload, err := json.Marshal(event)
		if err != nil {
			t.Fatal(err)
		}
		return decodePlatformSignal(payload, "org_fixture01")
	}
	for _, alter := range []func(*platformBusEnvelope){
		func(w *platformBusEnvelope) { w.ProjectRef = "" },
		func(w *platformBusEnvelope) { w.OrganizationRef = "org_other0001" },
		func(w *platformBusEnvelope) { w.Data.Kind = "INSTRUCTIONS" },
	} {
		invalid := wake
		alter(&invalid)
		if _, ok := decode(invalid); ok {
			t.Fatal("invalid draft scope or event kind accepted")
		}
	}
	for _, scenario := range []string{"delta", "foreign", "denied", "gap", "agent", "membership"} {
		t.Run(scenario, func(t *testing.T) {
			event := wake
			switch scenario {
			case "foreign":
				event.ProjectRef = "prj_other0001"
			case "gap":
				event.Sequence++
			case "agent":
				event.EventName = "AGENT_CHANGED"
			case "membership":
				event.EventName, event.Data.Kind = "MEMBERSHIP_CHANGED", "MEMBERSHIP"
			}
			signal, ok := decode(event)
			if !ok {
				t.Fatal("valid owner event rejected")
			}
			m, owner := platformWakeRaceFixture(t, event.Sequence)
			reads, refreshes := 0, 0
			read := func(_ context.Context, envelope generated.PlatformSnapshotEnvelope) (generated.PlatformSnapshotEnvelope, error) {
				reads++
				if envelope.ProjectRef == nil || *envelope.ProjectRef != m.projectRef || envelope.Kind != "AGENT" {
					t.Fatal("unscoped draft projection")
				}
				if scenario == "denied" {
					return generated.PlatformSnapshotEnvelope{}, status.Error(codes.PermissionDenied, "fixture")
				}
				return envelope, nil
			}
			refresh := func(context.Context) bool { refreshes++; return true }
			for range 2 {
				if !m.applyPlatformSignalWithReaders(t.Context(), signal, refresh, read) {
					t.Fatal("draft signal processing failed")
				}
			}
			frames := platformWakeRaceFrames(owner)
			if len(frames) != 1 || m.platformCursor != event.Sequence {
				t.Fatal("wake advanced more than once or lost its cursor")
			}
			switch scenario {
			case "delta":
				delta, ok := frames[0].(generated.PlatformSnapshotEnvelope)
				if !ok || reads != 1 || refreshes != 0 || delta.Mode != generated.PlatformSnapshotModeDelta || delta.Cursor != event.Sequence || delta.EventName == nil || *delta.EventName != generated.PlatformEventNameAgentInstructionsDraftChanged {
					t.Fatal("draft did not emit one authorized agent delta")
				}
			case "foreign":
				cursor, ok := frames[0].(generated.PlatformCursorEnvelope)
				if !ok || reads != 0 || refreshes != 0 || cursor.Cursor != event.Sequence || cursor.ProjectRef != nil {
					t.Fatal("foreign draft exposed catalog data")
				}
			default:
				resync, ok := frames[0].(generated.PlatformResyncEnvelope)
				if !ok || refreshes != 1 || resync.Cursor != event.Sequence || resync.Reason != "AUTHORITATIVE_READ_REQUIRED" || scenario == "denied" && reads != 1 || scenario != "denied" && reads != 0 {
					t.Fatal("eligibility change or gap bypassed full resync")
				}
			}
		})
	}
}
