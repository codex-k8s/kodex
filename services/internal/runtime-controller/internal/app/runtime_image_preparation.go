package app

import (
	"context"
	"errors"
	"time"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/libs/go/observability/errorclass"
	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/libs/go/runtimepolicywire"
)

// runtimeImagePreparationOffer holds a short-lived report fence in controller memory, outside Kubernetes Pod input.
// runtimeImagePreparationOffer хранит короткий барьер отчёта в памяти контроллера, вне входа Pod Kubernetes.
type runtimeImagePreparationOffer struct {
	work      runtimecontract.RuntimeImagePreparationWork
	fence     string
	expiresAt time.Time
}

// reportable only prioritizes live observations. The owner still verifies the exact fence and receipt.
// reportable даёт приоритет только действующим наблюдениям. Владелец по-прежнему проверяет барьер и квитанцию.
func (offer *runtimeImagePreparationOffer) reportable(now time.Time) bool {
	return offer != nil && offer.expiresAt.After(now) && offer.work.DeadlineUnix > now.Unix()
}

// newTaskAfter resets idle polling once per physical task, never for a renewed reporting lease alone.
// newTaskAfter сбрасывает задержку при смене физической задачи, но не при одном лишь продлении аренды отчёта.
func (offer *runtimeImagePreparationOffer) newTaskAfter(previous *runtimeImagePreparationOffer, now time.Time) bool {
	return offer.reportable(now) && (previous == nil || previous.work.TaskRef != offer.work.TaskRef)
}

// attachImagePreparation re-observes one live owner offer before claiming and supplies only a typed report.
// attachImagePreparation перечитывает одно действующее предложение владельца перед захватом и передаёт типизированный отчёт.
func (runtime *runtime) attachImagePreparation(ctx context.Context, request *cp.ClaimExecutionRequest, previous *runtimeImagePreparationOffer) error {
	if !runtime.config.ImagePreparation {
		return nil
	}
	request.ImagePreparationSupported = true
	request.ImagePreparationScheduling = true
	now := time.Now()
	if previous == nil {
		return nil
	}
	request.PreviousImagePreparationRef = previous.work.TaskRef
	if !previous.expiresAt.After(now) {
		return nil
	}
	deadline := now.Add(runtime.config.RequestTimeout)
	if previous.expiresAt.Before(deadline) {
		deadline = previous.expiresAt
	}
	budget, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	observation, err := runtime.manager.ReconcileRuntimeImagePreparation(budget, previous.work, now)
	if err != nil {
		return err
	}
	if observation != nil && observation.Valid() && previous.expiresAt.After(time.Now()) {
		request.ImagePreparationObservation = runtimepolicywire.ImagePreparationObservationToProto(*observation)
		request.ImagePreparationFence = previous.fence
	}
	return nil
}

// acceptImagePreparationOffer stores at most one exact, still reportable Pod intent from the protected claim response.
// acceptImagePreparationOffer сохраняет не более одного точного ещё действующего предложения Pod из защищённого ответа.
func (runtime *runtime) acceptImagePreparationOffer(ctx context.Context, response *cp.ClaimExecutionResponse) error {
	if response.GetPreviousImagePreparationRetired() {
		if runtime.imagePreparation == nil {
			return errors.New("owner retired unknown runtime image preparation")
		}
		cleanup, cancel := context.WithTimeout(ctx, runtime.config.RequestTimeout)
		if err := runtime.manager.RetireRuntimeImagePreparation(cleanup, runtime.imagePreparation.work); err != nil {
			runtime.logger.With(errorclass.Cause(err)).WarnContext(ctx, "retired runtime image preparation cleanup unavailable")
		}
		cancel()
		runtime.imagePreparation = nil
	}
	if response.GetImagePreparation() == nil {
		if len(response.GetExecutions()) > 0 || runtime.imagePreparation != nil && time.Now().Unix() >= runtime.imagePreparation.work.DeadlineUnix {
			runtime.imagePreparation = nil
		}
		return nil
	}
	message, valid := runtimepolicywire.ImagePreparationFromProto(response.GetImagePreparation())
	expires := response.GetImagePreparationExpiresAt()
	fence := response.GetImagePreparationFence()
	now := time.Now()
	if !runtime.config.ImagePreparation || !valid || len(response.GetExecutions()) != 0 ||
		len(fence) < 12 || len(fence) > 80 || expires == nil || expires.CheckValid() != nil ||
		!expires.AsTime().After(now) || expires.AsTime().Unix() > message.DeadlineUnix {
		return errors.New("owner runtime image preparation offer is invalid")
	}
	runtime.imagePreparation = &runtimeImagePreparationOffer{work: message, fence: fence, expiresAt: expires.AsTime()}
	return nil
}

// verifyImagePreparationHandoff joins the protected claim, the locally submitted receipt and current Pod and node before credentials.
// verifyImagePreparationHandoff связывает защищённую аренду, отправленную квитанцию и текущие Pod и ноду до учётных данных.
func (runtime *runtime) verifyImagePreparationHandoff(ctx context.Context, input runtimecontract.RunnerInput,
	execution *cp.ClaimedExecution, previous *runtimeImagePreparationOffer, submitted *cp.RuntimeImagePreparationObservation,
) (string, error) {
	if !runtime.config.ImagePreparation || input.ProjectRef == "" || input.AssistantScope != runtimecontract.AssistantScopeNone {
		return "", nil
	}
	observed, valid := runtimepolicywire.ImagePreparationObservationFromProto(execution.GetPreparedImages())
	local, localValid := runtimepolicywire.ImagePreparationObservationFromProto(submitted)
	if previous == nil || !valid || !localValid || observed != local || observed.Failure != "" {
		return "", errors.New("owner runtime image preparation acknowledgement is invalid")
	}
	budget, cancel := context.WithTimeout(ctx, runtime.config.RequestTimeout)
	defer cancel()
	if err := runtime.manager.VerifyRuntimeImagePreparationHandoff(budget, previous.work, observed.RuntimeImagePreparationReceipt, input, time.Now()); err != nil {
		return "", err
	}
	return observed.NodeName, nil
}
