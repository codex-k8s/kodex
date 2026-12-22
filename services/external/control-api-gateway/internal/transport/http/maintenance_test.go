package httptransport

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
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
	zero := int32(0)
	channel, proof := "PROBE_REQUIRED", strings.Repeat("a", 64)
	active, queued := int64(0), int64(3)
	for _, state := range []*cp.MaintenanceState{
		nil,
		{Version: 1, ChangedAt: timestamppb.New(changedAt)},
		{Version: 1, ChangedAt: timestamppb.New(changedAt), ActiveRuns: &active, QueuedRuns: &queued},
		{Enabled: true, Version: 2, Services: []*cp.MaintenanceServiceObservation{{Service: "control-plane", Status: "UNSTABLE", Available: &zero}, {Service: "egress-gateway", Status: "UNAVAILABLE"}}, ChannelState: &channel, ChannelFingerprint: &proof, ChangedAt: timestamppb.New(changedAt), ActiveRuns: &active, QueuedRuns: &queued},
	} {
		recorder := httptest.NewRecorder()
		writeReadRPCResult(recorder, &cp.GetAdministrationResponse{State: &cp.AdministrationState{
			Profile: "WEB_ONLY", CoreReady: true, Maintenance: state,
		}}, nil, "state", "")
		if recorder.Code != http.StatusOK {
			t.Fatalf("administration returned HTTP %d", recorder.Code)
		}
		var public generated.AdministrationState
		if err := json.Unmarshal(recorder.Body.Bytes(), &public); err != nil {
			t.Fatal(err)
		}
		var wire struct {
			Maintenance map[string]json.RawMessage `json:"maintenance"`
		}
		if err := json.Unmarshal(recorder.Body.Bytes(), &wire); err != nil {
			t.Fatal(err)
		}
		if state == nil {
			if public.Maintenance != nil || wire.Maintenance != nil {
				t.Fatal("maintenance must be absent without the installation view")
			}
			continue
		}
		if value := wire.Maintenance["enabled"]; string(value) != strconv.FormatBool(state.Enabled) {
			t.Fatalf("required maintenance flag lost or changed: %q", value)
		}
		view := public.Maintenance
		if view == nil || view.Enabled != state.Enabled || view.Version != state.Version || !view.ChangedAt.Equal(changedAt) {
			t.Fatal("maintenance mode and version were not preserved")
		}
		if len(state.Services) > 0 && (view.Services == nil || len(*view.Services) != 2 || (*view.Services)[0].Available == nil || *(*view.Services)[0].Available != 0 || (*view.Services)[1].Available != nil) {
			t.Fatal("zero and unobserved availability must be distinct")
		}
		if state.ChannelState == nil && (view.ChannelState != nil || view.ChannelFingerprint != nil) || state.ChannelState != nil && (view.ChannelState == nil || string(*view.ChannelState) != channel || view.ChannelFingerprint == nil || *view.ChannelFingerprint != proof) {
			t.Fatal("maintenance check binding changed")
		}
		if state.ActiveRuns != nil && (view.ActiveRuns == nil || *view.ActiveRuns != active || view.QueuedRuns == nil || *view.QueuedRuns != queued) {
			t.Fatal("authoritative run counts were lost")
		}
		if state.ActiveRuns == nil && (view.ActiveRuns != nil || view.QueuedRuns != nil) {
			t.Fatal("absent queue counts must not be reported as zero")
		}
	}
}
