package app

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"os/exec"
	"syscall"
	"time"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/jobs/agent-runner/internal/model"
	workspacepolicy "github.com/codex-k8s/kodex/services/jobs/agent-runner/internal/workspace"
)

// runWorkspaceCanary probes the declared workspace first and only on success probes environment volumes using the same caller context; a failure prevents the next probe.
// runWorkspaceCanary сначала проверяет объявленный workspace и лишь при успехе тома окружения в том же контексте; отказ предотвращает следующую пробу.
func runWorkspaceCanary(ctx context.Context, input model.Input) error {
	if err := workspacepolicy.RunCanary(ctx, input.WorkspaceRoot, input.WorkspacePolicy); err != nil {
		return err
	}
	return workspacepolicy.RunEnvironmentCanary(ctx, input.WorkspaceRoot, input.EnvironmentPolicy)
}

const (
	// workspaceCanaryMode is the fixed runner subcommand used solely for isolated filesystem readiness probing rather than model or network work.
	// workspaceCanaryMode — фиксированная подкоманда runner для изолированной файловой пробы готовности, не model- или network-работы.
	workspaceCanaryMode = "runtime-workspace-canary"
	// workspaceCanaryBudget limits each production canary process context to two seconds before the configured graceful/forced cleanup path.
	// workspaceCanaryBudget ограничивает контекст каждой production canary двумя секундами до заданной graceful/forced очистки процесса.
	workspaceCanaryBudget = 2 * time.Second
	// workspaceCanaryCleanupBudget bounds exec.WaitDelay after cancellation or child exit, allowing SIGTERM before forced child/pipe cleanup without promising process-group termination.
	// workspaceCanaryCleanupBudget ограничивает exec.WaitDelay после отмены или выхода child, оставляя SIGTERM до принудительной очистки child/pipes без обещания завершения всей process group.
	workspaceCanaryCleanupBudget = time.Second
	// workspaceCanaryInterval delays the next probe by five seconds after the preceding check finishes, avoiding concurrent filesystem probes in one monitor.
	// workspaceCanaryInterval откладывает следующую пробу на пять секунд после предыдущей, исключая одновременные файловые пробы одного monitor.
	workspaceCanaryInterval = 5 * time.Second
	// workspaceCanaryFreshness is the maximum accepted snapshot age; missing or future timestamps also deny readiness without filesystem access in the health handler.
	// workspaceCanaryFreshness — максимальный допустимый возраст снимка; отсутствие и будущие timestamps также запрещают готовность без обращения health handler к ФС.
	workspaceCanaryFreshness = 10 * time.Second
)

// workspaceHealth stores the completion time and error of one monitor probe for atomic publication to readiness readers, not a durable filesystem guarantee.
// workspaceHealth хранит время завершения и ошибку одной пробы для атомарной публикации readiness readers, а не устойчивую гарантию состояния ФС.
type workspaceHealth struct {
	checked time.Time
	err     error
}

// workspaceStatus returns only a present, nonfuture snapshot no older than the freshness budget; otherwise it returns a generic workspace denial and never performs filesystem I/O itself.
// workspaceStatus возвращает лишь имеющийся не-будущий снимок в пределах freshness budget; иначе даёт общий workspace denial и сам не выполняет файловый I/O.
func (state *health) workspaceStatus(now time.Time) error {
	result := state.workspace.Load()
	if result == nil || now.Before(result.checked) || now.Sub(result.checked) > workspaceCanaryFreshness {
		return &workspacepolicy.Denial{Reason: runtimecontract.RuntimeWorkspaceIOError}
	}
	return result.err
}

// startWorkspaceMonitor waits for the owner's one-shot readiness signal before probing.
// A failed preparation can stop the monitor without ever starting a competing child.
// startWorkspaceMonitor ждёт однократного сигнала готовности от владельца перед первой пробой.
// При отказе подготовки монитор останавливается без запуска конкурирующего процесса.
func startWorkspaceMonitor(ctx context.Context, state *health, check func(context.Context) error) (ready, stop func()) {
	prepared := make(chan struct{})
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer state.workspace.Store(nil)
		select {
		case <-ctx.Done():
			return
		case <-prepared:
		}
		for {
			if ctx.Err() != nil {
				return
			}
			err := check(ctx)
			state.workspace.Store(&workspaceHealth{checked: time.Now(), err: err})
			timer := time.NewTimer(workspaceCanaryInterval)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
		}
	}()
	ready = func() { state.ready.Store(true); close(prepared) }
	stop = func() { state.ready.Store(false); cancel(); <-done }
	return ready, stop
}

// checkWorkspaceProcess starts the fixed runner canary under a two-second context with only LANG=C in its environment, delegating bounded stdout and cleanup to runCanaryCommand; no provider credential environment is forwarded.
// checkWorkspaceProcess запускает фиксированную runner canary с двухсекундным контекстом и только LANG=C в окружении, передавая ограничение stdout и очистку runCanaryCommand; окружение provider-реквизитов не передаётся.
func checkWorkspaceProcess(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, workspaceCanaryBudget)
	defer cancel()
	command := exec.CommandContext(ctx, "/usr/local/bin/kodex-agent-runner", workspaceCanaryMode)
	// Helper не получает credentials из окружения и не открывает сетевые клиенты.
	command.Env = []string{"LANG=C"}
	raw, err := workspacepolicy.CurrentPrivateUsage(ctx).CanaryInput()
	if err != nil {
		return &workspacepolicy.Denial{Reason: runtimecontract.RuntimeWorkspaceIOError}
	}
	if len(raw) != 0 {
		command.Stdin = bytes.NewReader(raw)
	}
	return runCanaryCommand(ctx, command)
}

// canaryLockMarker is a private stderr token. The public stdout denial stays unchanged.
// canaryLockMarker — внутренний маркер stderr. Публичный код отказа stdout сохраняется.
const canaryLockMarker = "WORKSPACE_LOCK"

// writeCanaryResult emits only reviewed diagnostic codes, never subprocess or filesystem text.
// writeCanaryResult возвращает только проверенные коды без вывода процесса и файловых ошибок.
func writeCanaryResult(output, diagnostic io.Writer, err error) error {
	result := "OK"
	if err != nil {
		result = closedWorkspaceReason(workspacepolicy.DenialReason(err))
		if errors.Is(err, workspacepolicy.ErrCanaryLock) {
			_, _ = io.WriteString(diagnostic, canaryLockMarker)
		}
	}
	_, writeErr := io.WriteString(output, result)
	return writeErr
}

// canaryFailure adds the local execution stage to the existing public workspace denial.
// canaryFailure добавляет локальный этап выполнения к прежнему публичному отказу рабочей папки.
type canaryFailure struct {
	*workspacepolicy.Denial
	stage string
}

// Unwrap keeps the public denial visible to completion and health checks.
// Unwrap сохраняет публичный отказ для проверок завершения и готовности.
func (failure *canaryFailure) Unwrap() error { return failure.Denial }

// canaryDiagnostic adds only fixed stage names and a closed denial reason to existing logs.
// canaryDiagnostic добавляет в прежний журнал только фиксированный этап и допустимый код отказа.
func canaryDiagnostic(err error) slog.Attr {
	var failure *canaryFailure
	if !errors.As(err, &failure) {
		return slog.Attr{}
	}
	return slog.Group("workspace_canary", "stage", failure.stage, "reason", closedWorkspaceReason(failure.Reason))
}

// runCanaryCommand runs a caller-context-bound command with bounded stdout, SIGTERM cancellation and a one-second WaitDelay. Only exact OK succeeds; known failure tokens survive and all process, cancellation, overflow or unknown-output failures map to generic I/O without exposing stdout.
// runCanaryCommand запускает привязанную к контексту вызывающего команду с ограниченным stdout, отменой SIGTERM и WaitDelay одна секунда. Успешен лишь точный OK; известные отказы сохраняются, а ошибки процесса, отмена, overflow и неизвестный вывод становятся общей I/O без раскрытия stdout.
func runCanaryCommand(ctx context.Context, command *exec.Cmd) error {
	var output, diagnostic canaryOutput
	command.Stdout = &output
	if command.Stderr == nil {
		command.Stderr = &diagnostic
	}
	command.Cancel = func() error { return command.Process.Signal(syscall.SIGTERM) }
	command.WaitDelay = workspaceCanaryCleanupBudget
	err := command.Run()
	failure := &canaryFailure{Denial: &workspacepolicy.Denial{Reason: runtimecontract.RuntimeWorkspaceIOError}}
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		failure.stage = "DEADLINE"
	case ctx.Err() != nil:
		failure.stage = "CANCELLED"
	case output.overflow || diagnostic.overflow:
		failure.stage = "OVERFLOW"
	case err != nil && command.Process == nil:
		failure.stage = "START"
	case err != nil:
		failure.stage = "EXIT"
	case string(output.value) == "OK" && len(diagnostic.value) == 0:
		return nil
	case string(output.value) != closedWorkspaceReason(string(output.value)):
		failure.stage = "RESPONSE"
	default:
		failure.Reason = string(output.value)
		failure.stage = "PROBE"
		if string(diagnostic.value) == canaryLockMarker {
			failure.stage = "LOCK"
		}
	}
	return failure
}

// canaryOutput retains at most sixty-four stdout bytes and a sticky overflow flag so an oversized response cannot later be accepted as a valid canary token.
// canaryOutput сохраняет не более шестидесяти четырёх байтов stdout и sticky overflow flag, не позволяя позднее принять чрезмерный ответ за корректный canary token.
type canaryOutput struct {
	value    []byte
	overflow bool
}

// Write appends only a fully fitting chunk; an overflowing chunk is rejected with zero progress and a fixed error while the overflow flag remains set for the final process check.
// Write добавляет лишь целиком помещающийся фрагмент; чрезмерный отклоняет с нулевым прогрессом и фиксированной ошибкой, сохраняя overflow flag для итоговой проверки процесса.
func (output *canaryOutput) Write(value []byte) (int, error) {
	if len(value) > 64-len(output.value) {
		output.overflow = true
		return 0, errors.New("workspace canary response exceeds limit")
	}
	output.value = append(output.value, value...)
	return len(value), nil
}
