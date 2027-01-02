package managedworkspace

import (
	"context"
	"sync/atomic"
	"time"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	workspacefs "github.com/codex-k8s/kodex/services/jobs/agent-runner/internal/workspace"
)

// UsageMeter exposes only the last verified immutable receipt of one serialized handler.
// UsageMeter открывает только последнее проверенное неизменяемое подтверждение одного обработчика.
type UsageMeter struct {
	current atomic.Pointer[workspacefs.PrivateUsage]
}

// Current returns no allowance while a command can still change the private directories.
// Current не разрешает пропуск каталогов, пока команда может их изменять.
func (meter *UsageMeter) Current() *workspacefs.PrivateUsage {
	if meter == nil {
		return nil
	}
	return meter.current.Load()
}

// UsageMeter shares the read-only view with the role monitor, never with model tools.
// UsageMeter передаёт представление для чтения монитору роли без доступа инструментов модели.
func (handler *Handler) UsageMeter() *UsageMeter {
	if handler == nil {
		return nil
	}
	return handler.store.meter
}

// measured invalidates the previous totals before any executor action, including Git and package helpers.
// A lost response cannot reinstate old totals. Stopping writers and verifying quota are separate proofs.
// measured отзывает прежний объём до каждого действия, включая Git и установку пакетов.
// Потеря ответа не восстанавливает старые цифры. Остановка записи и проверка квоты независимы.
func (meter *UsageMeter) measured(input runtimecontract.RunnerInput, execute ExecutorCall) ExecutorCall {
	return func(ctx context.Context, request ExecutorRequest) (CommandResult, error) {
		previous := meter.current.Swap(nil)
		if request.Binding != input.InputDigest {
			return CommandResult{}, errExecutor
		}
		result, err := execute(ctx, request)
		if err == errCommandConnect || err == errCommandStart {
			meter.current.Store(previous)
			return result, err
		}
		if err != nil {
			return result, err
		}
		if result.usage.Verify(input) != nil || ctx.Err() != nil {
			if request.Action == "QUIESCE" && result.Status == "QUIESCENT" {
				meter.current.Store(&workspacefs.PrivateUsage{})
				return result, nil
			}
			return CommandResult{}, errExecutor
		}
		meter.current.Store(result.usage)
		return result, nil
	}
}

// checkCommandUsage rechecks the combined quota before acknowledging a direct command.
// Git and package helpers already own the workspace lock during their controlled staging.
// checkCommandUsage проверяет общую квоту перед подтверждением прямой команды.
// Вспомогательные команды Git и установки уже выполняются под блокировкой рабочей области.
func (store *fileStore) checkCommandUsage(ctx context.Context) error {
	if store.meter == nil {
		return nil
	}
	usage := store.meter.Current()
	if usage == nil {
		return errFiles
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	lock, err := workspacefs.Lock(ctx, store.root)
	if err != nil {
		return errFiles
	}
	defer lock.Close()
	if _, _, _, err := workspacefs.WritableUsageUnderLock(workspacefs.WithPrivateUsage(ctx, usage), store.root, store.input.WorkspacePolicy); err != nil || ctx.Err() != nil || usage != store.meter.Current() {
		return errFiles
	}
	return nil
}
