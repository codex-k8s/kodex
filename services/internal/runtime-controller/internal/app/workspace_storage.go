package app

import (
	"context"
	"errors"
	"time"

	controlplanev1 "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/internal/runtime-controller/internal/workload"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// workspaceUnboundInputInvalid is the closed diagnostic for malformed unbound owner requests.
// workspaceUnboundInputInvalid — закрытая диагностика malformed unbound owner requests.
const workspaceUnboundInputInvalid = "runtime workspace unbound input is invalid"

// reconcileWorkspaceStorage commits exact stopped writers before releasing their retained Pod finalizer.
// The existing poll owns cancellation; bounded inspection and acknowledgement use separate request budgets.
// reconcileWorkspaceStorage фиксирует exact stopped writer до снятия retained Pod finalizer.
// Текущий poll владеет отменой, а чтение и подтверждение получают отдельные ограниченные бюджеты.
func (runtime *runtime) reconcileWorkspaceStorage(ctx context.Context) error {
	inspection, cancelInspection := context.WithTimeout(ctx, runtime.config.RequestTimeout)
	values, err := runtime.manager.PendingWorkspaceQuiescence(inspection)
	cancelInspection()
	if err != nil {
		return err
	}
	return runtime.reconcileWorkspaceObservations(ctx, values)
}

// reconcileCompletedWorkspace polls just the tracked writer after the owner has accepted completion.
// Cancellation joins the existing tracker. Missing proof or budget expiry leaves the paginated sweep intact.
// reconcileCompletedWorkspace после квитанции владельца опрашивает только завершившийся процесс записи.
// Отмена завершает опрос вместе с наблюдателем. При нехватке времени или доказательств остаётся постраничный обход.
func (runtime *runtime) reconcileCompletedWorkspace(parent context.Context, input runtimecontract.RunnerInput) {
	ctx, cancel := context.WithTimeout(parent, 12*time.Second)
	defer cancel()
	poll := time.NewTicker(time.Second)
	defer poll.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-poll.C:
			values, retry := runtime.manager.CompletedWorkspaceQuiescence(ctx, input)
			if !retry {
				return
			}
			if len(values) != 0 {
				if runtime.reconcileWorkspaceObservations(ctx, values) != nil {
					return
				}
			}
		}
	}
}

// reconcileWorkspaceObservations releases resources only after an exact matching owner receipt.
// reconcileWorkspaceObservations освобождает ресурсы только после проверки точной квитанции владельца.
func (runtime *runtime) reconcileWorkspaceObservations(ctx context.Context, values []workload.WorkspaceQuiescenceObservation) error {
	ctx, cancel := context.WithTimeout(ctx, runtime.config.RequestTimeout)
	defer cancel()
	for _, value := range values {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if value.StopRemaining {
			// До нового наблюдения нельзя ни передать подтверждение владельцу, ни освободить том.
			_ = runtime.manager.StopRemainingWorkspaceContainers(ctx, value)
			continue
		}
		absent, absenceErr := runtime.manager.WorkspacePodAbsent(ctx, value.Input)
		if absenceErr != nil {
			continue
		}
		if absent {
			if retired, retireErr := runtime.observeWorkspaceUnbound(ctx, value.Input, nil); retireErr == nil {
				if record, proofErr := unboundWorkspaceReceipt(retired, value.Input); proofErr == nil {
					_ = runtime.manager.CleanupWorkspaceUnboundDependencies(ctx, value.Input, record)
					continue
				}
			}
			released, err := runtime.observeWorkspaceReleased(ctx, value.Input)
			if err == nil {
				ack, record, proofErr := releasedWorkspaceReceipt(released, value.Input)
				if proofErr == nil {
					value.Record = record
					_ = runtime.manager.CleanupWorkspaceDependencies(ctx, value, ack)
				}
				continue
			}
			if status.Code(err) != codes.PermissionDenied && status.Code(err) != codes.NotFound {
				continue
			}
		}
		if value.UnboundStop != nil {
			raw, encodeErr := runtimecontract.EncodeWorkspaceUnboundStop(*value.UnboundStop)
			if encodeErr == nil {
				retired, retireErr := runtime.observeWorkspaceUnbound(ctx, value.Input, raw)
				if retireErr == nil {
					record, proofErr := unboundWorkspaceReceipt(retired, value.Input)
					if proofErr == nil && record == *value.UnboundStop {
						if runtime.manager.ReleaseWorkspaceUnboundStop(ctx, value.Input, record) == nil {
							_ = runtime.manager.CleanupWorkspaceUnboundDependencies(ctx, value.Input, record)
						}
						continue
					}
				}
			}
		}
		response, err := runtime.observeWorkspaceStorage(ctx, value)
		if err != nil || !response.GetCurrentTuple() {
			continue
		}
		ack, err := runtimecontract.DecodeWorkspaceWriterAcknowledgement(response.GetWriterAcknowledgement())
		if err != nil || !ack.Matches(value.Input) {
			continue
		}
		if len(response.GetQuiescence()) > 0 {
			record, err := runtimecontract.DecodeWorkspaceQuiescence(response.GetQuiescence())
			if err != nil || record.Writer != ack.Writer || !record.Matches(value.Input, *value.Input.WorkspaceStorage, ack.Writer.PodUID, ack.Writer.PVCUID) ||
				!workspaceCheckpointState(response.GetStorageState()) || response.GetBlockReason() != "" {
				continue
			}
			value.Record, value.BlockReason = record, ""
			_ = runtime.reconcileWorkspaceRelease(ctx, value, ack)
			continue
		}
		if response.GetStorageState() != "BLOCKED" || !runtimecontract.ValidWorkspaceBlockReason(response.GetBlockReason()) {
			continue
		}
		if record, ok := runtime.manager.QuiescenceBeforeMain(ctx, value.Input, ack); ok {
			value.Record, value.BlockReason = record, ""
			confirmed, err := runtime.observeWorkspaceStorage(ctx, value)
			if err != nil || !confirmed.GetCurrentTuple() {
				continue
			}
			confirmedAck, err := runtimecontract.DecodeWorkspaceWriterAcknowledgement(confirmed.GetWriterAcknowledgement())
			stored, decodeErr := runtimecontract.DecodeWorkspaceQuiescence(confirmed.GetQuiescence())
			if err != nil || decodeErr != nil || confirmedAck != ack || stored != record || !workspaceCheckpointState(confirmed.GetStorageState()) {
				continue
			}
			_ = runtime.reconcileWorkspaceRelease(ctx, value, ack)
		}
	}
	return nil
}

// observeWorkspaceStorage sends one immutable controller-owned report using pins from the retained ticket.
// UNKNOWN/missing objects report BLOCKED, never an invented quiescence or successful business outcome.
// observeWorkspaceStorage отправляет один immutable controller-owned report по retained ticket pins.
// UNKNOWN/missing object передаёт BLOCKED, не выдуманную quiescence или successful business outcome.
func (runtime *runtime) observeWorkspaceStorage(ctx context.Context, value workload.WorkspaceQuiescenceObservation) (*controlplanev1.ObserveWorkspaceResponse, error) {
	input := value.Input
	if input.WorkspaceStorage == nil {
		return nil, errors.New("runtime workspace observation input is invalid")
	}
	request := &controlplanev1.ObserveWorkspaceRequest{LeaseRef: input.LeaseRef, Fence: input.LeaseFence, Generation: input.LeaseGeneration,
		RuntimeRevisionDigest: input.RuntimeRevisionDigest, ExecutionBindingDigest: input.ExecutionBindingDigest,
		WorkspaceRef: input.WorkspaceStorage.WorkspaceRef, WorkspaceGeneration: input.WorkspaceStorage.Generation}
	key := "workspace:" + runtimecontract.WorkspaceObserveQuiescent
	if value.BlockReason != "" {
		if !runtimecontract.ValidWorkspaceBlockReason(value.BlockReason) {
			return nil, errors.New("runtime workspace blocked reason is invalid")
		}
		request.Phase = controlplanev1.RuntimeWorkspaceObservationPhase_RUNTIME_WORKSPACE_OBSERVATION_PHASE_BLOCKED
		request.BlockReason = value.BlockReason
		key = "workspace:" + runtimecontract.WorkspaceObserveBlocked + ":" + value.BlockReason
	} else {
		raw, err := runtimecontract.EncodeWorkspaceQuiescence(value.Record)
		if err != nil || !value.Record.Matches(input, *input.WorkspaceStorage, value.Record.Writer.PodUID, value.Record.Writer.PVCUID) {
			return nil, errors.New("runtime workspace quiescence is invalid")
		}
		request.Phase = controlplanev1.RuntimeWorkspaceObservationPhase_RUNTIME_WORKSPACE_OBSERVATION_PHASE_QUIESCENT
		request.Quiescence, request.PodUid, request.PvcUid = raw, value.Record.Writer.PodUID, value.Record.Writer.PVCUID
	}
	request.Mutation = &controlplanev1.MutationContext{IdempotencyKey: stableIdempotency(input.LeaseRef, key)}
	return runtime.control.ObserveWorkspace(ctx, request)
}

// workspaceCheckpointState closes the owner phases that retain a positive committed stopped writer.
// workspaceCheckpointState замыкает owner phases с positive committed stopped writer.
func workspaceCheckpointState(value string) bool {
	switch value {
	case "CHECKPOINT_PENDING", "CHECKPOINT_READY", "DELETE_READY", "ARCHIVED":
		return true
	default:
		return false
	}
}

// reconcileWorkspaceRelease first releases the joined Pod, then commits observed absence before private cleanup.
// An uncertain patch/RPC retains dependencies; a later poll replays exactly the same immutable request.
// reconcileWorkspaceRelease снимает joined Pod, затем фиксирует observed absence до private cleanup.
// Uncertain patch/RPC сохраняет dependencies; поздний poll повторяет exact immutable request.
func (runtime *runtime) reconcileWorkspaceRelease(ctx context.Context, value workload.WorkspaceQuiescenceObservation, ack runtimecontract.WorkspaceWriterAcknowledgement) error {
	_ = runtime.manager.ReleaseWorkspacePod(ctx, value, ack)
	absent, err := runtime.manager.WorkspacePodAbsent(ctx, value.Input)
	if err != nil || !absent {
		return errors.New("runtime workspace Pod release is unconfirmed")
	}
	response, err := runtime.observeWorkspaceReleased(ctx, value.Input)
	if err != nil {
		return err
	}
	confirmed, record, err := releasedWorkspaceReceipt(response, value.Input)
	if err != nil || confirmed != ack || record != value.Record {
		return errors.New("runtime workspace released receipt differs")
	}
	return runtime.manager.CleanupWorkspaceDependencies(ctx, value, confirmed)
}

// observeWorkspaceReleased uses only frozen tuple fields; the owner resolves its already-saved positive join.
// Missing Pod without that saved proof cannot create a release receipt or advance the workspace.
// observeWorkspaceReleased использует frozen tuple; owner разрешает свой already-saved positive join.
// Missing Pod без saved proof не создаёт release receipt и не продвигает workspace.
func (runtime *runtime) observeWorkspaceReleased(ctx context.Context, input runtimecontract.RunnerInput) (*controlplanev1.ObserveWorkspaceResponse, error) {
	if input.WorkspaceStorage == nil || input.WorkspaceStorage.ValidateForInput(input) != nil {
		return nil, errors.New("runtime workspace release input is invalid")
	}
	return runtime.control.ObserveWorkspace(ctx, &controlplanev1.ObserveWorkspaceRequest{
		Mutation: &controlplanev1.MutationContext{IdempotencyKey: stableIdempotency(input.LeaseRef, "workspace:"+runtimecontract.WorkspaceObserveReleased)},
		LeaseRef: input.LeaseRef, Fence: input.LeaseFence, Generation: input.LeaseGeneration, RuntimeRevisionDigest: input.RuntimeRevisionDigest,
		ExecutionBindingDigest: input.ExecutionBindingDigest, WorkspaceRef: input.WorkspaceStorage.WorkspaceRef, WorkspaceGeneration: input.WorkspaceStorage.Generation,
		Phase: controlplanev1.RuntimeWorkspaceObservationPhase_RUNTIME_WORKSPACE_OBSERVATION_PHASE_RELEASED})
}

// releasedWorkspaceReceipt validates immutable release proof independently of later current tuple metadata.
// It authorizes only exact old private-resource cleanup, never restore, a new writer or PVC deletion.
// releasedWorkspaceReceipt проверяет immutable release proof отдельно от поздней current tuple metadata.
// Разрешён лишь exact old private-resource cleanup, не restore, новый writer или PVC deletion.
func releasedWorkspaceReceipt(response *controlplanev1.ObserveWorkspaceResponse, input runtimecontract.RunnerInput) (runtimecontract.WorkspaceWriterAcknowledgement, runtimecontract.WorkspaceQuiescence, error) {
	ack, err := runtimecontract.DecodeWorkspaceWriterAcknowledgement(response.GetWriterAcknowledgement())
	record, recordErr := runtimecontract.DecodeWorkspaceQuiescence(response.GetCommittedQuiescence())
	if err != nil || recordErr != nil || response.GetCommittedPhase() != runtimecontract.WorkspaceObserveReleased || !ack.Matches(input) ||
		ack.Writer != record.Writer || !record.Matches(input, *input.WorkspaceStorage, ack.Writer.PodUID, ack.Writer.PVCUID) {
		return runtimecontract.WorkspaceWriterAcknowledgement{}, runtimecontract.WorkspaceQuiescence{}, errors.New("runtime workspace immutable release receipt is invalid")
	}
	return ack, record, nil
}

// observeWorkspaceUnbound submits or rejoins one exact controller-only stopped-before-BIND fact;
// empty bytes read only a durable previous receipt, never infer a stop from API absence.
// observeWorkspaceUnbound отправляет либо перечитывает exact controller-only stopped-before-BIND fact;
// empty bytes читают только durable previous receipt, не выводя stop из API absence.
func (runtime *runtime) observeWorkspaceUnbound(ctx context.Context, input runtimecontract.RunnerInput, raw []byte) (*controlplanev1.ObserveWorkspaceResponse, error) {
	if input.WorkspaceStorage == nil || input.WorkspaceStorage.ValidateForInput(input) != nil {
		return nil, errors.New(workspaceUnboundInputInvalid)
	}
	if len(raw) > 0 {
		record, err := runtimecontract.DecodeWorkspaceUnboundStop(raw)
		if err != nil || !record.Matches(input) {
			return nil, errors.New(workspaceUnboundInputInvalid)
		}
	}
	key := "workspace:" + runtimecontract.WorkspaceObserveUnboundStop
	if len(raw) == 0 {
		key += ":read"
	}
	return runtime.control.ObserveWorkspace(ctx, &controlplanev1.ObserveWorkspaceRequest{
		Mutation: &controlplanev1.MutationContext{IdempotencyKey: stableIdempotency(input.LeaseRef, key)},
		LeaseRef: input.LeaseRef, Fence: input.LeaseFence, Generation: input.LeaseGeneration, RuntimeRevisionDigest: input.RuntimeRevisionDigest, ExecutionBindingDigest: input.ExecutionBindingDigest,
		WorkspaceRef: input.WorkspaceStorage.WorkspaceRef, WorkspaceGeneration: input.WorkspaceStorage.Generation,
		Phase: controlplanev1.RuntimeWorkspaceObservationPhase_RUNTIME_WORKSPACE_OBSERVATION_PHASE_STOPPED_BEFORE_BIND, UnboundStop: raw})
}

// unboundWorkspaceReceipt admits only the exact immutable no-BIND receipt; mixed ACK/join or
// mutable current-state fields cannot become cleanup permission for an unadmitted intent.
// unboundWorkspaceReceipt принимает лишь exact immutable no-BIND receipt; смешанные ACK/join и
// mutable current-state fields не дают cleanup permission для недопущенного intent.
func unboundWorkspaceReceipt(response *controlplanev1.ObserveWorkspaceResponse, input runtimecontract.RunnerInput) (runtimecontract.WorkspaceUnboundStop, error) {
	record, err := runtimecontract.DecodeWorkspaceUnboundStop(response.GetUnboundStop())
	if err != nil || !record.Matches(input) || response.GetCommittedPhase() != runtimecontract.WorkspaceObserveUnboundStop ||
		len(response.GetWriterAcknowledgement()) != 0 || len(response.GetQuiescence()) != 0 || len(response.GetCommittedQuiescence()) != 0 ||
		response.GetCurrentTuple() || response.GetWriterReleased() || response.GetStorageState() != "" || response.GetBlockReason() != "" {
		return runtimecontract.WorkspaceUnboundStop{}, errors.New("runtime workspace immutable unbound receipt is invalid")
	}
	return record, nil
}
