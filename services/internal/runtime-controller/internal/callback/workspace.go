package callback

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	controlplanev1 "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/internal/runtime-controller/internal/workload"
)

// observeWorkspace authenticates the exact ticket and asks the owner only with controller-observed storage IDs.
// Only the same receipt may be requested again after transport failure and a fresh observation.
// observeWorkspace аутентифицирует exact ticket и передаёт owner только controller-observed storage IDs.
// После ошибки транспорта и свежей проверки разрешено запросить только ту же квитанцию.
func (server *Server) observeWorkspace(writer http.ResponseWriter, request *http.Request, leaseRef string) {
	input, ok := server.authorize(request, leaseRef)
	if !ok || input.WorkspaceStorage == nil {
		server.logWorkspaceRejection(request.Context(), "AUTHORITY", nil)
		http.NotFound(writer, request)
		return
	}
	var payload runtimecontract.RunnerWorkspaceObservation
	if decode(request, &payload, runtimecontract.MaximumWorkspaceObservationBytes) != nil || payload.ValidateForInput(input) != nil {
		server.logWorkspaceRejection(request.Context(), "INPUT", nil)
		http.Error(writer, "invalid runtime workspace observation", http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(request.Context(), server.config.RequestTimeout)
	defer cancel()
	// QUIESCENT requires the separate finalizer/positive writer-join path; no phase-only fallback is permitted.
	// QUIESCENT требует отдельный finalizer/positive writer-join path; phase-only fallback запрещён.
	if payload.Phase != runtimecontract.WorkspaceObserveBind {
		server.logWorkspaceRejection(request.Context(), "PHASE", nil)
		http.Error(writer, "runtime workspace quiescence requires controller observation", http.StatusForbidden)
		return
	}
	observation, err := server.manager.ObserveWorkspaceBind(ctx, input)
	if err != nil {
		server.logWorkspaceRejection(ctx, "STORAGE_OBSERVATION", nil)
		http.Error(writer, "runtime workspace owned storage is unavailable", http.StatusServiceUnavailable)
		return
	}
	binding := &controlplanev1.ObserveWorkspaceRequest{
		Mutation: &controlplanev1.MutationContext{IdempotencyKey: stableKey(input.LeaseRef, "workspace:"+payload.Phase)},
		LeaseRef: input.LeaseRef, Fence: input.LeaseFence, Generation: input.LeaseGeneration,
		RuntimeRevisionDigest: input.RuntimeRevisionDigest, ExecutionBindingDigest: input.ExecutionBindingDigest,
		WorkspaceRef: input.WorkspaceStorage.WorkspaceRef, WorkspaceGeneration: input.WorkspaceStorage.Generation,
		Phase:  controlplanev1.RuntimeWorkspaceObservationPhase_RUNTIME_WORKSPACE_OBSERVATION_PHASE_BIND,
		PodUid: observation.PodUID, PvcUid: observation.PVCUID,
	}
	response, err := confirmWorkspaceBind(ctx, binding, server.control.Runtime.ObserveWorkspace, func() (workload.WorkspacePodObservation, error) {
		return server.manager.ObserveWorkspaceBind(ctx, input)
	})
	if err != nil {
		server.logWorkspaceRejection(ctx, "OWNER_RPC", err)
		writeControlError(writer, err)
		return
	}
	raw := response.GetWriterAcknowledgement()
	ack, err := runtimecontract.DecodeWorkspaceWriterAcknowledgement(raw)
	if err != nil || !ack.Matches(input) || ack.Writer.PodUID != observation.PodUID || ack.Writer.PVCUID != observation.PVCUID ||
		!response.GetCurrentTuple() || response.GetStorageState() != "WRITING" || response.GetWriterReleased() || response.GetCommittedPhase() != runtimecontract.WorkspaceObserveBind {
		server.logWorkspaceRejection(ctx, "OWNER_ACKNOWLEDGEMENT", nil)
		http.Error(writer, "runtime workspace owner acknowledgement is invalid", http.StatusServiceUnavailable)
		return
	}
	writer.Header().Set("Content-Type", "application/json")
	writer.WriteHeader(http.StatusOK)
	_, _ = writer.Write(json.RawMessage(raw))
}

// logWorkspaceRejection records only a fixed call-site class and optional gRPC status code.
// Request fields, writer identities, credentials, bodies and raw upstream errors never enter the log.
// logWorkspaceRejection сохраняет только fixed class вызывающей точки и optional gRPC status code.
// Поля запроса, writer identities, credentials, body и raw upstream errors не журналируются.
func (server *Server) logWorkspaceRejection(ctx context.Context, class string, rpcError error) {
	if server.logger == nil {
		return
	}
	fields := []any{"error_class", class}
	if rpcError != nil {
		fields = append(fields, "rpc_code", status.Code(rpcError).String())
	}
	server.logger.WarnContext(ctx, "runtime workspace observation rejected", fields...)
}

// confirmWorkspaceBind re-reads one idempotent BIND after Unavailable within the original request deadline.
// The owner refreshes current tuple eligibility even on a receipt hit. Only the handler validates and returns the ACK.
// confirmWorkspaceBind повторно запрашивает тот же BIND при Unavailable в пределах исходного срока.
// Владелец сверяет полномочия даже при наличии квитанции. Проверку и выдачу ответа выполняет обработчик.
func confirmWorkspaceBind(ctx context.Context, binding *controlplanev1.ObserveWorkspaceRequest,
	observe func(context.Context, *controlplanev1.ObserveWorkspaceRequest, ...grpc.CallOption) (*controlplanev1.ObserveWorkspaceResponse, error),
	recheck func() (workload.WorkspacePodObservation, error),
) (*controlplanev1.ObserveWorkspaceResponse, error) {
	if binding.GetPhase() != controlplanev1.RuntimeWorkspaceObservationPhase_RUNTIME_WORKSPACE_OBSERVATION_PHASE_BIND ||
		binding.GetMutation().GetIdempotencyKey() == "" || binding.PodUid == "" || binding.PvcUid == "" {
		return nil, status.Error(codes.FailedPrecondition, "invalid workspace bind identity")
	}
	delays := [...]time.Duration{100 * time.Millisecond, 300 * time.Millisecond}
	for attempt := 0; ; attempt++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		response, err := observe(ctx, proto.Clone(binding).(*controlplanev1.ObserveWorkspaceRequest))
		if status.Code(err) != codes.Unavailable || attempt == len(delays) {
			return response, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(delays[attempt]):
		}
		current, err := recheck()
		if err != nil || current.PodUID != binding.PodUid || current.PVCUID != binding.PvcUid {
			return nil, status.Error(codes.FailedPrecondition, "workspace bind ownership changed")
		}
	}
}
