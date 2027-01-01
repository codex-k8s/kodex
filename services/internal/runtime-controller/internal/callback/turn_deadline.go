package callback

import (
	"context"
	"time"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
)

// turnDeadlineHeader carries a read-only ceiling on the existing authenticated progress receipt.
// turnDeadlineHeader передаёт предел времени в существующем подтверждении прогресса с проверкой доступа.
const turnDeadlineHeader = "X-Kodex-Turn-Deadline"

// matchesTurn requires the exact registered execution and lease. It never replaces ticket checks.
// matchesTurn требует точного совпадения исполнения и аренды. Проверка билета остаётся обязательной.
func (execution providerProcessExecution) matchesTurn(input runtimecontract.RunnerInput) bool {
	return execution.binding == runtimecontract.BindProviderProcessObservation(input, "") &&
		execution.generation == input.LeaseGeneration && execution.fence == input.LeaseFence
}

// SetTurnDeadline releases a waiting runner once the tracker has its exact ceiling. A zero value
// signals that the earlier parent deadline must not be reported as a turn timeout.
// SetTurnDeadline освобождает ожидающего исполнителя после определения точной границы наблюдателем.
// Нулевое значение означает, что более ранний срок родителя нельзя выдавать за истечение срока хода.
func (coordinator *Coordinator) SetTurnDeadline(input runtimecontract.RunnerInput, deadline time.Time) {
	coordinator.mu.Lock()
	defer coordinator.mu.Unlock()
	current, ok := coordinator.providerExecutions[input.LeaseRef]
	if !ok || !current.matchesTurn(input) || current.deadlineReady == nil {
		return
	}
	current.deadline = deadline
	close(current.deadlineReady)
	current.deadlineReady = nil
	coordinator.providerExecutions[input.LeaseRef] = current
}

// turnDeadline handles an early warm or cold start without holding the coordinator lock while
// waiting. Completion, replacement and cancellation end the wait within the progress budget.
// turnDeadline учитывает ранний старт нового или прогретого Pod без удержания блокировки при
// ожидании. Завершение, замена и отмена прекращают ожидание в пределах бюджета запроса.
func (coordinator *Coordinator) turnDeadline(ctx context.Context, input runtimecontract.RunnerInput) time.Time {
	if coordinator == nil || input.ExecutionDeadline != nil {
		return time.Time{}
	}
	for ctx.Err() == nil {
		coordinator.mu.Lock()
		current, ok := coordinator.providerExecutions[input.LeaseRef]
		coordinator.mu.Unlock()
		if !ok || !current.matchesTurn(input) {
			return time.Time{}
		}
		if current.deadlineReady == nil {
			return current.deadline
		}
		select {
		case <-ctx.Done():
			return time.Time{}
		case <-current.deadlineReady:
		}
	}
	return time.Time{}
}
