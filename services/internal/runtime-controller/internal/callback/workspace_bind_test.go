package callback

import (
	"context"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	controlplanev1 "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/services/internal/runtime-controller/internal/workload"
)

// TestConfirmWorkspaceBind checks exact receipt replay and blocks further requests on ownership or transport ambiguity.
// TestConfirmWorkspaceBind проверяет точный повтор квитанции и остановку при смене владельца или неоднозначной ошибке.
func TestConfirmWorkspaceBind(t *testing.T) {
	for _, tt := range []struct {
		name         string
		code         codes.Code
		calls, reads int
	}{
		{"lost", codes.Unavailable, 2, 1}, {"exhausted", codes.Unavailable, 3, 2},
		{"pod", codes.Unavailable, 1, 1}, {"pvc", codes.Unavailable, 1, 1}, {"read", codes.Unavailable, 1, 1},
		{"canceled", codes.Unavailable, 1, 0}, {"denied", codes.PermissionDenied, 1, 0},
		{"deadline", codes.DeadlineExceeded, 1, 0}, {"unknown", codes.Unknown, 1, 0}, {"phase", codes.OK, 0, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			req := &controlplanev1.ObserveWorkspaceRequest{Mutation: &controlplanev1.MutationContext{IdempotencyKey: "same"}, Phase: controlplanev1.RuntimeWorkspaceObservationPhase_RUNTIME_WORKSPACE_OBSERVATION_PHASE_BIND, LeaseRef: "lease", Generation: 3, WorkspaceGeneration: 2, PodUid: "pod", PvcUid: "pvc"}
			if tt.name == "phase" {
				req.Phase = 0
			}
			calls, reads := 0, 0
			ack := &controlplanev1.ObserveWorkspaceResponse{CurrentTuple: true}
			got, err := confirmWorkspaceBind(ctx, req, func(_ context.Context, in *controlplanev1.ObserveWorkspaceRequest, _ ...grpc.CallOption) (*controlplanev1.ObserveWorkspaceResponse, error) {
				calls++
				if !proto.Equal(in, req) || in.Mutation.IdempotencyKey != "same" {
					t.Fatal("request changed")
				}
				in.Mutation.IdempotencyKey = "mutated"
				if tt.name == "canceled" {
					cancel()
				}
				if tt.name == "lost" && calls == 2 {
					return ack, nil
				}
				return nil, status.Error(tt.code, "transport")
			}, func() (workload.WorkspacePodObservation, error) {
				reads++
				fresh := workload.WorkspacePodObservation{PodUID: "pod", PVCUID: "pvc"}
				switch tt.name {
				case "pod":
					fresh.PodUID = "replaced"
				case "pvc":
					fresh.PVCUID = "replaced"
				case "read":
					return fresh, context.DeadlineExceeded
				}
				return fresh, nil
			})
			if calls != tt.calls || reads != tt.reads || (err == nil) != (tt.name == "lost") || (got == ack) != (tt.name == "lost") {
				t.Fatalf("calls=%d reads=%d error=%v", calls, reads, err)
			}
		})
	}
}
