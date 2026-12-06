package websockettransport

import (
	"context"
	"strings"
	"testing"
	"time"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	generated "github.com/codex-k8s/kodex/services/external/control-api-gateway/internal/transport/websocket/generated"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// releaseUpdateQueries checks the narrow bounded read and supplies distinct fixture outcomes.
// releaseUpdateQueries проверяет узкое ограниченное чтение и выдаёт разные результаты оснастки.
type releaseUpdateQueries struct {
	queryClient
	reads    int
	response *cp.GetAdministrationResponse
	err      error
}

// GetAdministration rejects any full request or unbounded read from the socket test path.
// GetAdministration отклоняет полное или неограниченное чтение из тестового пути сокета.
func (queries *releaseUpdateQueries) GetAdministration(ctx context.Context, req *cp.GetAdministrationRequest, _ ...grpc.CallOption) (*cp.GetAdministrationResponse, error) {
	queries.reads++
	if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > releaseUpdateReadTimeout || !req.GetReleaseUpdateOnly() {
		return nil, status.Error(codes.Internal, "fixture narrow deadline missing")
	}
	return queries.response, queries.err
}

// TestReleaseUpdateWatchRefreshesOnlyChangedAuthorizedState covers scope, replacement, denial, recovery and cancellation.
// TestReleaseUpdateWatchRefreshesOnlyChangedAuthorizedState покрывает область, замену, отказ, восстановление и отмену.
func TestReleaseUpdateWatchRefreshesOnlyChangedAuthorizedState(t *testing.T) {
	queries := &releaseUpdateQueries{response: &cp.GetAdministrationResponse{ReleaseUpdateObservation: &cp.ReleaseUpdateObservation{
		Report: &cp.ReleaseUpdateStatus{Status: "NOT_CHECKED"},
	}}}
	frames := make(chan outboundFrame, 8)
	multiplexer := &sessionMultiplexer{server: &Server{query: queries}, ctx: t.Context(), outbound: frames}
	const ref = "request_release_fixture"
	requireFrame := func(outcome generated.ReleaseUpdateWatchOutcome, reportStatus string) {
		t.Helper()
		select {
		case frame := <-frames:
			value, ok := frame.value.(generated.ReleaseUpdateWatchStatusEnvelope)
			if !ok || value.RequestRef != ref || value.Outcome != outcome ||
				((value.Report == nil) != (reportStatus == "")) || (value.Report != nil && value.Report.Status != reportStatus) {
				t.Fatalf("unexpected release watch frame: %v", value.Outcome)
			}
		default:
			t.Fatalf("missing release watch frame: %v", outcome)
		}
	}
	if !multiplexer.applyCommand(watchReleaseUpdateCommand{generated.WatchReleaseUpdateEnvelope{RequestRef: ref}}) {
		t.Fatal("could not register release watch")
	}
	requireFrame(generated.ReleaseUpdateWatchOutcomeReady, "NOT_CHECKED")
	firstRead := multiplexer.lastReleaseUpdateRead
	if !multiplexer.refreshReleaseUpdate(firstRead.Add(releaseUpdateReadInterval/2)) || queries.reads != 1 {
		t.Fatal("release view bypassed its per-socket read bound")
	}
	if !multiplexer.refreshReleaseUpdate(firstRead.Add(releaseUpdateReadInterval)) || len(frames) != 0 {
		t.Fatal("unchanged report emitted a frame")
	}
	queries.response.ReleaseUpdateObservation.Report = &cp.ReleaseUpdateStatus{
		Status: "NO_RELEASE_TAGS", Channel: "stable", CheckedAt: timestamppb.Now(),
	}
	if !multiplexer.refreshReleaseUpdate(firstRead.Add(2 * releaseUpdateReadInterval)) {
		t.Fatal("changed report did not rejoin")
	}
	requireFrame(generated.ReleaseUpdateWatchOutcomeReady, "NO_RELEASE_TAGS")
	queries.err = status.Error(codes.PermissionDenied, "fixture report revoked")
	if !multiplexer.refreshReleaseUpdate(firstRead.Add(3 * releaseUpdateReadInterval)) {
		t.Fatal("access loss closed unrelated streams")
	}
	requireFrame(generated.ReleaseUpdateWatchOutcomeForbidden, "")
	queries.err = nil
	queries.response = &cp.GetAdministrationResponse{State: &cp.AdministrationState{
		ReleaseUpdate: &cp.ReleaseUpdateStatus{Status: "INSTALLED_VERSION_UNKNOWN", CandidateTag: "v1.2.0"},
	}}
	if !multiplexer.refreshReleaseUpdate(firstRead.Add(4 * releaseUpdateReadInterval)) {
		t.Fatal("legacy response closed unrelated streams")
	}
	requireFrame(generated.ReleaseUpdateWatchOutcomeUnsupported, "")
	if !multiplexer.applyCommand(unwatchReleaseUpdateCommand{generated.UnwatchReleaseUpdateEnvelope{RequestRef: "request_expired_fixture"}}) ||
		multiplexer.releaseUpdate == nil {
		t.Fatal("old cancellation stopped the live watch")
	}
	if !multiplexer.applyCommand(unwatchReleaseUpdateCommand{generated.UnwatchReleaseUpdateEnvelope{RequestRef: ref}}) ||
		!multiplexer.refreshReleaseUpdate(firstRead.Add(5*releaseUpdateReadInterval)) || queries.reads != 5 || len(frames) != 0 {
		t.Fatal("cancelled release watch made another read")
	}
}

// TestReleaseUpdateWriteDeadline verifies the final authorization bound and strips an expired report before serialization.
// TestReleaseUpdateWriteDeadline проверяет финальный срок допуска и очищает просроченный отчёт до сериализации.
func TestReleaseUpdateWriteDeadline(t *testing.T) {
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	short := now.Add(time.Second)
	expires := short.Format(time.RFC3339Nano)
	frame := generated.ReleaseUpdateWatchStatusEnvelope{Type: "RELEASE_UPDATE_WATCH_STATUS", RequestRef: "request_release_fixture",
		Outcome: generated.ReleaseUpdateWatchOutcomeReady, Report: &generated.ReleaseUpdateReport{Status: "NOT_CHECKED"}, ValidUntil: &expires,
	}
	wire, deadline := releaseUpdateWriteBounds(frame, now)
	if wire.(generated.ReleaseUpdateWatchStatusEnvelope).Report == nil || !deadline.Equal(short) {
		t.Fatal("valid report did not keep its short disclosure deadline")
	}
	wire, _ = releaseUpdateWriteBounds(frame, short)
	after := wire.(generated.ReleaseUpdateWatchStatusEnvelope)
	if after.Outcome != generated.ReleaseUpdateWatchOutcomeForbidden || after.Report != nil || after.ValidUntil != nil {
		t.Fatal("queued report crossed its authorization deadline")
	}
}

// TestReleaseUpdateCommandRejectsCallerAuthority verifies that the frame cannot select authority, file, tag or organization.
// TestReleaseUpdateCommandRejectsCallerAuthority проверяет, что кадр не задаёт полномочие, файл, тег или организацию.
func TestReleaseUpdateCommandRejectsCallerAuthority(t *testing.T) {
	for _, body := range []string{
		`{"type":"WATCH_RELEASE_UPDATE","requestRef":"","projectRef":"prj_fixture"}`,
		`{"type":"WATCH_RELEASE_UPDATE","requestRef":"request_fixture","organizationRef":"org_fixture"}`,
		`{"type":"UNWATCH_RELEASE_UPDATE","requestRef":""}`,
	} {
		result, err := decodeSessionCommand([]byte(body))
		if err == nil || result != nil || strings.Contains(err.Error(), "org_fixture") {
			t.Fatal("invalid release update frame was accepted or exposed attacker input")
		}
	}
}
