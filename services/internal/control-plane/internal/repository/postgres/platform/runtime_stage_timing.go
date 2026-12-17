package platform

import (
	"context"
	"time"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/jackc/pgx/v5"
)

// suspendedPreparationRemaining shares the owner calculation between display and resumption. A blocked scheduler
// preserves the active budget captured before probing while other capacity pauses freeze the remaining duration.
// suspendedPreparationRemaining использует один расчёт для показа и возобновления. Блокировка планировщика
// сохраняет бюджет до проверки размещения, другие остановки по ресурсам сохраняют остаток на момент остановки.
func suspendedPreparationRemaining(row runtimeImagePreparationRow, scheduler bool, budget time.Duration) time.Duration {
	if scheduler && row.work.ActiveBudgetSeconds > 0 {
		return min(time.Duration(row.work.ActiveBudgetSeconds)*time.Second, budget)
	}
	return min(row.deadline.Sub(row.updatedAt), budget)
}

// preparationTiming projects only the exact queued generation. Before any image task exists, capacity waiting
// has no measurable limit. A suspended task exposes a frozen duration rounded up to the displayed second.
// preparationTiming отображает только точное поколение в очереди. До создания задачи подготовки у ожидания
// ресурсов нет измеримого предела. При остановке остаток округляется вверх до целой секунды для показа.
func preparationTiming(row runtimeImagePreparationRow, candidate claimableExecution, reason string) *entity.RunStageTiming {
	if row.ref == "" || row.executionAttempt != candidate.attempt || row.executionGeneration != candidate.generation ||
		row.work.NodeRef != candidate.nodeRef || row.work.RunRef != candidate.runRef || row.work.TurnRef != candidate.turnRef ||
		row.work.RootRunRef != candidate.rootRunRef || row.work.Scope.SessionRef != candidate.sessionRef {
		return nil
	}
	if reason == "i18n:RUNTIME_PREPARING_IMAGES" {
		if row.state != "OPEN" {
			return nil
		}
		deadline := row.deadline.UTC()
		return &entity.RunStageTiming{Stage: "IMAGE_PREPARATION", DeadlineAt: &deadline}
	}
	if row.state != "SUSPENDED" {
		return nil
	}
	budget := runtimeImagePreparationBudget
	if row.work.ImagePreparationSeconds > 0 {
		budget = time.Duration(row.work.ImagePreparationSeconds) * time.Second
	}
	remaining := suspendedPreparationRemaining(row, reason == "i18n:RUNTIME_WAITING_SCHEDULER", budget)
	if remaining <= 0 {
		return nil
	}
	seconds := int32((remaining + time.Second - 1) / time.Second)
	return &entity.RunStageTiming{Stage: "IMAGE_PREPARATION", PausedSeconds: &seconds}
}

// emitPreparationProgress reads the same task as the next claim under the node lock and publishes a single
// state change in the caller transaction, including an optional informational clock.
// emitPreparationProgress читает под блокировкой узла ту же задачу, что и следующая выдача аренды, и сохраняет
// в транзакции вызывающего одно изменение состояния с необязательным информационным сроком.
func (repository *Repository) emitPreparationProgress(ctx context.Context, tx pgx.Tx, current scope, candidate claimableExecution, summary, runState string) error {
	row, err := readRuntimeImagePreparation(ctx, tx, current, candidate)
	if err != nil {
		return err
	}
	var evidence []runEventEvidence
	if timing := preparationTiming(row, candidate, summary); timing != nil {
		evidence = []runEventEvidence{{stageTiming: timing}}
	}
	_, err = repository.emitRunEventWithBinding(ctx, tx, current, candidate.projectID, candidate.rootRunID, candidate.nodeRef,
		"NODE_STATE_CHANGED", candidate.nodeRef, "", "", "", nil, nil, summary, runState, "QUEUED", "", evidence...)
	return err
}

// controllerTiming accepts a deadline only on the controller's closed progress vocabulary. The timestamp
// cannot renew the lease, extend execution, or supply metadata for a model or user message.
// controllerTiming принимает срок только с закрытыми кодами контроллера. Время не продлевает аренду или
// выполнение и не дополняет сообщения пользователя либо модели.
func controllerTiming(payload command.LeaseInput) ([]runEventEvidence, error) {
	if payload.StageDeadlineAt == nil {
		return nil, nil
	}
	if payload.StageDeadlineAt.IsZero() || payload.Message != nil || payload.ModelMeasurement != nil || payload.ModelInput != nil || payload.Financial != nil {
		return nil, errs.ErrInvalid
	}
	stage := "POD_STARTUP"
	switch payload.Progress {
	case "i18n:WORKLOAD_STARTING", "i18n:WORKLOAD_WAITING_SCHEDULER", "i18n:WORKLOAD_WAITING_REGISTRY", "i18n:WORKLOAD_PREPARING_WORKSPACE":
	case "i18n:WORKLOAD_SCHEDULED":
		stage = "TURN"
	default:
		return nil, errs.ErrInvalid
	}
	return []runEventEvidence{{stageTiming: &entity.RunStageTiming{Stage: stage, DeadlineAt: payload.StageDeadlineAt}}}, nil
}
