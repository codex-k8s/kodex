package httptransport

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/services/external/control-api-gateway/internal/transport/http/generated"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// TestSetMaintenanceModeRejectsIncompleteCommand checks that absent choices and mutation pins stop at the public boundary.
// TestSetMaintenanceModeRejectsIncompleteCommand проверяет отказ на публичной границе при отсутствии выбора либо реквизитов изменения.
func TestSetMaintenanceModeRejectsIncompleteCommand(t *testing.T) {
	server := &Server{}
	for _, row := range []struct {
		body, idempotency, version string
	}{
		{body: `{}`, idempotency: "request-key", version: `"1"`},
		{body: `{"enabled":null}`, idempotency: "request-key", version: `"1"`},
		{body: `{"enabled":false}`, idempotency: "request-key"},
		{body: `{"enabled":true}`, version: `"1"`},
		{body: `{"enabled":true,"organizationRef":"other"}`, idempotency: "request-key", version: `"1"`},
	} {
		request := httptest.NewRequest(http.MethodPut, "/api/v1/administration/maintenance", strings.NewReader(row.body))
		recorder := httptest.NewRecorder()
		server.SetMaintenanceMode(recorder, request, generated.SetMaintenanceModeParams{
			IfMatch: row.version, IdempotencyKey: row.idempotency,
		})
		if recorder.Code != http.StatusBadRequest {
			t.Fatalf("incomplete maintenance command returned HTTP %d", recorder.Code)
		}
	}
}

// TestMaintenancePublicProjection preserves optional counts, including authoritative zero, through the gateway.
// TestMaintenancePublicProjection сохраняет необязательные числа, включая подтверждённый ноль, при преобразовании ответа шлюзом.
func TestMaintenancePublicProjection(t *testing.T) {
	changedAt := time.Date(2026, 12, 4, 17, 0, 0, 0, time.UTC)
	active, queued := int64(0), int64(3)
	for _, state := range []*cp.MaintenanceState{
		nil,
		{Version: 1, ChangedAt: timestamppb.New(changedAt)},
		{Enabled: true, Version: 2, ChangedAt: timestamppb.New(changedAt), ActiveRuns: &active, QueuedRuns: &queued},
	} {
		rpc, err := ProtoMap(&cp.GetAdministrationResponse{State: &cp.AdministrationState{
			Profile: "WEB_ONLY", CoreReady: true, Maintenance: state,
		}})
		if err != nil {
			t.Fatal(err)
		}
		encoded, err := json.Marshal(rpc["state"])
		if err != nil {
			t.Fatal(err)
		}
		var public generated.AdministrationState
		if err = json.Unmarshal(encoded, &public); err != nil {
			t.Fatal(err)
		}
		if state == nil {
			if public.Maintenance != nil {
				t.Fatal("maintenance must be absent without the installation view")
			}
			continue
		}
		view := public.Maintenance
		if view == nil || view.Enabled != state.Enabled || view.Version != state.Version || !view.ChangedAt.Equal(changedAt) {
			t.Fatal("maintenance mode and version were not preserved")
		}
		if state.Enabled && (view.ActiveRuns == nil || *view.ActiveRuns != active || view.QueuedRuns == nil || *view.QueuedRuns != queued) {
			t.Fatal("authoritative run counts were lost")
		}
		if !state.Enabled && (view.ActiveRuns != nil || view.QueuedRuns != nil) {
			t.Fatal("open admission has no queue count projection")
		}
	}
}
