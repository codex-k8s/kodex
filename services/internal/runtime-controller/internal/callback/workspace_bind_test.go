package callback

import (
	"context"
	"testing"
	"time"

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
		{"deadline", codes.DeadlineExceeded, 3, 2}, {"unknown", codes.Unknown, 1, 0}, {"phase", codes.OK, 0, 0},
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
			got, err := confirmWorkspaceBind(ctx, time.Second, req, func(_ context.Context, in *controlplanev1.ObserveWorkspaceRequest, _ ...grpc.CallOption) (*controlplanev1.ObserveWorkspaceResponse, error) {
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

// TestConfirmWorkspaceBindTimeout isolates the owner deadline from the HTTP budget and rejects a late ACK.
// TestConfirmWorkspaceBindTimeout отделяет срок владельца от срока HTTP и отклоняет опоздавшую квитанцию.
func TestConfirmWorkspaceBindTimeout(t *testing.T) {
	for _, outer := range []bool{false, true} {
		parent, rpc := 5*time.Second, 20*time.Millisecond
		if outer {
			parent, rpc = rpc, parent
		}
		ctx, cancel := context.WithTimeout(t.Context(), parent)
		req := &controlplanev1.ObserveWorkspaceRequest{Mutation: &controlplanev1.MutationContext{IdempotencyKey: "same"}, Phase: controlplanev1.RuntimeWorkspaceObservationPhase_RUNTIME_WORKSPACE_OBSERVATION_PHASE_BIND, PodUid: "pod", PvcUid: "pvc"}
		calls, reads := 0, 0
		got, err := confirmWorkspaceBind(ctx, rpc, req, func(attempt context.Context, _ *controlplanev1.ObserveWorkspaceRequest, _ ...grpc.CallOption) (*controlplanev1.ObserveWorkspaceResponse, error) {
			calls++
			if calls == 1 {
				<-attempt.Done()
				return &controlplanev1.ObserveWorkspaceResponse{}, nil
			}
			return &controlplanev1.ObserveWorkspaceResponse{CurrentTuple: true}, nil
		}, func() (workload.WorkspacePodObservation, error) {
			reads++
			return workload.WorkspacePodObservation{PodUID: "pod", PVCUID: "pvc"}, nil
		})
		cancel()
		if outer && (calls != 1 || reads != 0 || got != nil || status.Code(err) != codes.DeadlineExceeded) ||
			!outer && (calls != 2 || reads != 1 || !got.GetCurrentTuple() || err != nil) {
			t.Fatalf("outer=%t calls=%d reads=%d err=%v", outer, calls, reads, err)
		}
	}
}
