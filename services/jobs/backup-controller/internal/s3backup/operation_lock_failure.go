package s3backup

import "errors"

// errOperationAlreadyLocked keeps the CLI diagnostic for an active lock or a conflict while replacing it.
// RU: errOperationAlreadyLocked сохраняет текст CLI для действующей блокировки и конфликта при её замене.
var errOperationAlreadyLocked = errors.New("backup repository operation is already locked")

// LockFailureBusy indicates a verified unexpired lock held by another operation.
// RU: LockFailureBusy обозначает подтверждённую непросроченную блокировку другой операции.
const LockFailureBusy = "lock_busy"

// operationLockFailure attaches a closed reason to the existing cause without changing retry or ownership.
// RU: operationLockFailure добавляет закрытую причину к прежней ошибке без изменения повторов и владения.
type operationLockFailure struct {
	reason string
	cause  error
}

// Error preserves the runner's existing failure text for operator commands.
// RU: Error сохраняет существующий текст ошибки для операторских команд.
func (failure *operationLockFailure) Error() string {
	return failure.cause.Error()
}

// Unwrap preserves matching by error type or sentinel inside the repository and runner.
// RU: Unwrap сохраняет поиск по типу и sentinel внутри репозитория и runner.
func (failure *operationLockFailure) Unwrap() error {
	return failure.cause
}

// OperationLockFailureReason returns only a registered reason from the lock boundary, without formatting external errors.
// RU: OperationLockFailureReason возвращает только зарегистрированную причину с границы блокировки без форматирования внешних ошибок.
func OperationLockFailureReason(err error) string {
	var failure *operationLockFailure
	if errors.As(err, &failure) {
		switch failure.reason {
		case "lock_write", "lock_readback", LockFailureBusy, "lock_reclaim", "lock_replace_conflict", "lock_replace":
			return failure.reason
		}
	}
	return ""
}
