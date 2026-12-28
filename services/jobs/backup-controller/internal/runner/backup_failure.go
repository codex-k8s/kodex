package runner

import "errors"

// backupOperationFailure carries the stage of a failed backup without changing its CLI error or its error chain.
// RU: backupOperationFailure хранит этап сбоя копирования, сохраняя текст CLI и цепочку ошибок.
type backupOperationFailure struct {
	stage string
	cause error
}

// Error keeps the existing cause text for callers of the operator CLI.
// RU: Error сохраняет прежний текст причины для вызывающих операторский CLI.
func (failure *backupOperationFailure) Error() string {
	return failure.cause.Error()
}

// Unwrap preserves matching by error type or sentinel, including a joined cleanup failure.
// RU: Unwrap сохраняет поиск по типу и sentinel, включая объединённый отказ очистки.
func (failure *backupOperationFailure) Unwrap() error {
	return failure.cause
}

// BackupFailureStage projects the controlled runner stage without exposing errors or repository metadata.
// RU: BackupFailureStage возвращает закрытый этап копирования без ошибок и метаданных репозитория.
func BackupFailureStage(err error) string {
	if err == nil {
		return ""
	}
	var failure *backupOperationFailure
	if errors.As(err, &failure) {
		switch failure.stage {
		case "lock_acquire", "review", "retention", "workspace", "attempt_record", "database_snapshot", "database_store",
			"object_copy", "manifest_store", "payload_verify", "receipt_ensure", "lock_release":
			return failure.stage
		}
	}
	return "unknown"
}
