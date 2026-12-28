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

// TestBackupBoundary rejects attempts to specify executable options and verifies archive metadata on readback.
// TestBackupBoundary отклоняет параметры запуска и проверяет сведения об архиве при повторном чтении.
func TestBackupBoundary(t *testing.T) {
	server := &Server{}
	digest := strings.Repeat("a", 64)
	for _, body := range []string{
		`{"action":"RESTORE","targetSha256":"` + digest + `"}`,
		`{"action":"CREATE","targetSha256":"` + digest + `","path":"local"}`,
		`{"action":"CREATE_AND_TEST","targetSha256":"invalid"}`,
	} {
		request := httptest.NewRequest(http.MethodPost, "/api/v1/administration/backups", strings.NewReader(body))
		recorder := httptest.NewRecorder()
		server.RequestInstallationBackup(recorder, request, generated.RequestInstallationBackupParams{IfMatch: `"2"`, IdempotencyKey: "backup-request"})
		if recorder.Code != http.StatusBadRequest {
			t.Fatalf("invalid backup request returned %d", recorder.Code)
		}
	}
	size := int64(2147483648)
	action := "TEST_LATEST"
	now := timestamppb.Now()
	backup := &cp.InstallationBackupStatus{Version: 8, RehearsalUntil: now, Step: "SUCCEEDED", Action: &action, ArchiveBytes: &size, ArchiveSha256: &digest, TargetSha256: digest, OfferedUntil: now, UpdatedAt: now}
	recorder := httptest.NewRecorder()
	writeReadRPCResult(recorder, &cp.GetAdministrationResponse{State: &cp.AdministrationState{Maintenance: &cp.MaintenanceState{Version: 1, ChangedAt: now, Backup: backup}}}, nil, "state", "")
	var state generated.AdministrationState
	if err := json.Unmarshal(recorder.Body.Bytes(), &state); err != nil || state.Maintenance == nil || state.Maintenance.Backup == nil {
		t.Fatalf("missing backup readback: %v", err)
	}
	result := state.Maintenance.Backup
	if result.ArchiveBytes == nil || *result.ArchiveBytes != size || result.ArchiveSha256 == nil || *result.ArchiveSha256 != digest || result.Action == nil || string(*result.Action) != action || result.Version != 8 || result.RehearsalUntil == nil {
		t.Fatal("archive metadata changed")
	}
}

// TestAvailabilityBoundary excludes raw patch options and preserves the zero interval for owner confirmation.
// TestAvailabilityBoundary исключает прямые параметры изменения и сохраняет нулевой интервал для подтверждения.
func TestAvailabilityBoundary(t *testing.T) {
	server := &Server{}
	digest := strings.Repeat("a", 64)
	for _, body := range []string{
		`{"planSha256":"` + digest + `","patch":{}}`,
		`{"planSha256":"` + digest + `","service":"control-plane"}`,
		`{"planSha256":"` + strings.Repeat("x", 64) + `"}`,
		`{}`,
	} {
		request := httptest.NewRequest(http.MethodPost, "/api/v1/administration/availability", strings.NewReader(body))
		recorder := httptest.NewRecorder()
		server.RequestInstallationAvailability(recorder, request, generated.RequestInstallationAvailabilityParams{IfMatch: `"2"`, IdempotencyKey: "availability-request"})
		if recorder.Code != http.StatusBadRequest {
			t.Fatalf("invalid availability request returned %d", recorder.Code)
		}
	}
	before := int32(0)
	now := timestamppb.Now()
	plan := &cp.InstallationAvailabilityStatus{Version: 1, PlanSha256: digest, Step: "READY", OfferedUntil: now, UpdatedAt: now, Changes: []*cp.AvailabilityChange{{Service: "control-plane", BeforeSeconds: &before, AfterSeconds: 10, Status: "PENDING"}}}
	recorder := httptest.NewRecorder()
	writeReadRPCResult(recorder, &cp.GetAdministrationResponse{State: &cp.AdministrationState{Maintenance: &cp.MaintenanceState{Version: 1, ChangedAt: now, Availability: plan}}}, nil, "state", "")
	var state generated.AdministrationState
	if err := json.Unmarshal(recorder.Body.Bytes(), &state); err != nil || state.Maintenance == nil || state.Maintenance.Availability == nil || len(state.Maintenance.Availability.Changes) != 1 || !strings.Contains(recorder.Body.String(), `"beforeSeconds":0`) {
		t.Fatalf("missing readiness plan or zero interval: %v", err)
	}
}

// TestMaintenanceViewStatus keeps incomplete or closed windows inaccessible and reports recoverable replica changes.
// TestMaintenanceViewStatus сохраняет запрет для закрытого окна и отличает временную смену реплик.
func TestMaintenanceViewStatus(t *testing.T) {
	valid := strings.Repeat("a", 64)
	for _, row := range []struct {
		enabled      bool
		state, stamp string
		want         int
	}{
		{false, "PROBE_REQUIRED", valid, http.StatusForbidden},
		{false, "PREPARING", "", http.StatusForbidden},
		{true, "PROBE_REQUIRED", "", http.StatusForbidden},
		{true, "UNKNOWN", valid, http.StatusForbidden},
		{true, "UNAVAILABLE", "", http.StatusServiceUnavailable},
		{true, "PREPARING", "", http.StatusServiceUnavailable},
		{true, "PROBE_REQUIRED", valid, http.StatusOK},
	} {
		mode := &cp.MaintenanceState{Enabled: row.enabled, ChannelState: &row.state, ChannelFingerprint: &row.stamp}
		if got := maintenanceViewStatus(mode); got != row.want {
			t.Fatalf("unexpected status for enabled=%t state=%s: %d", row.enabled, row.state, got)
		}
	}
}
