// Package model aliases and decodes the canonical immutable runner contract.
// Пакет model предоставляет псевдонимы и декодирует канонический неизменяемый контракт runner.
package model

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
)

// Input aliases the canonical RunnerInput contract without creating another input schema or decoder-owned state.
// Input является псевдонимом канонического контракта RunnerInput без создания второй входной схемы или состояния отдельного декодера.
type Input = runtimecontract.RunnerInput

// TLSBinding aliases the canonical runtime TLS binding so callers use the same wire fields and validation source.
// TLSBinding является псевдонимом канонической привязки TLS выполнения, сохраняя общий набор wire-полей и источник проверки.
type TLSBinding = runtimecontract.RuntimeTLSBinding

// DecodeInput opens a clean absolute path, bounds the read to MaximumRunnerInputBytes and delegates all payload validation to the canonical decoder.
// Opening follows ordinary os.Open semantics; this helper does not independently verify ownership, reject symlinks or authenticate the mounted source.
// DecodeInput открывает нормализованный абсолютный путь, ограничивает чтение MaximumRunnerInputBytes и передаёт проверку содержимого каноническому декодеру.
// Открытие использует обычную семантику os.Open; функция отдельно не проверяет владельца, не запрещает ссылки и не аутентифицирует смонтированный источник.
func DecodeInput(path string) (Input, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return Input{}, errors.New("runtime input path is invalid")
	}
	file, err := os.Open(path)
	if err != nil {
		return Input{}, errors.New("open runtime input")
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, runtimecontract.MaximumRunnerInputBytes+1))
	if err != nil || len(raw) == 0 || len(raw) > runtimecontract.MaximumRunnerInputBytes {
		return Input{}, errors.New("read runtime input")
	}
	return runtimecontract.DecodeRunnerInput(raw)
}

// errTurnTimeout distinguishes the configured turn deadline from parent cancellation or memory expiry.
// errTurnTimeout отличает срок хода от отмены родителя и окончания действия памяти.
var errTurnTimeout = errors.New("runtime turn deadline reached")

// BoundTurnContext applies the ordinary turn ceiling to the runner and broker independently.
// An existing workflow clock remains authoritative. No earlier parent deadline may be extended.
// BoundTurnContext ограничивает обычный ход и в исполнителе, и в посреднике.
// Срок процесса остаётся за владельцем. Более ранняя граница родителя сохраняется.
func BoundTurnContext(parent context.Context, input Input) (context.Context, context.CancelFunc) {
	seconds := input.EnvironmentPolicy.Resources.TurnSeconds
	if input.ExecutionDeadline != nil || seconds == nil {
		return input.BoundExecutionDeadline(parent, 0)
	}
	return context.WithTimeoutCause(parent, time.Duration(*seconds)*time.Second, errTurnTimeout)
}

// BoundControllerDeadline can only shorten an ordinary turn after progress admission.
// A pinned workflow, an earlier parent or memory expiry, and a missing receipt keep their clocks.
// BoundControllerDeadline может только сократить обычный ход после подтверждения прогресса.
// Срок процесса, более ранняя граница родителя или памяти и отсутствие ответа сохраняют прежние часы.
func BoundControllerDeadline(parent context.Context, input Input, limit time.Time) (context.Context, context.CancelFunc) {
	current, bounded := parent.Deadline()
	if input.ExecutionDeadline != nil || limit.IsZero() || bounded && !limit.Before(current) {
		return parent, func() {}
	}
	return context.WithDeadlineCause(parent, limit, errTurnTimeout)
}

// TurnTimedOut preserves workflow timeout reporting and identifies the local ordinary-turn limit.
// TurnTimedOut сохраняет отчёт об истечении срока процесса и учитывает местный предел обычного хода.
func TurnTimedOut(ctx context.Context, input Input) bool {
	if !errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return false
	}
	if input.ExecutionDeadline != nil {
		deadline, ok := ctx.Deadline()
		return ok && deadline.Equal(input.ExecutionDeadline.EffectiveDeadlineAt)
	}
	return errors.Is(context.Cause(ctx), errTurnTimeout)
}
