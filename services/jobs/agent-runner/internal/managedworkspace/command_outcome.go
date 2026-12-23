package managedworkspace

import "fmt"

var (
	// errCommandDenied represents an explicit negative policy decision before any dispatch.
	// errCommandDenied фиксирует явный запрет политики до передачи команды.
	errCommandDenied = fmt.Errorf("Command blocked by execution policy before start: %w", errExecutor)
	// errCommandConnect means the local socket connection was never established.
	// errCommandConnect означает, что соединение с локальным исполнителем не установлено.
	errCommandConnect = fmt.Errorf("Executor unavailable before dispatch: %w", errExecutor)
	// errCommandStart is reserved for a confirmed failure before process creation.
	// errCommandStart используется только при подтверждённом отказе до создания процесса.
	errCommandStart = fmt.Errorf("Program did not start. Check the program and working directory: %w", errExecutor)
	// errCommandAfter withholds process data when final authorization cannot be established.
	// errCommandAfter скрывает данные процесса при отсутствии итогового подтверждения доступа.
	errCommandAfter = fmt.Errorf("Result withheld after dispatch. Check effects before retrying: %w", errExecutor)
	// errCommandUnknown never authorizes replay after a lost response.
	// errCommandUnknown не разрешает повтор при потере ответа.
	errCommandUnknown = fmt.Errorf("Command outcome unknown. Verify effects before any retry: %w", errExecutor)
)

// commandOutcome records only closed observations, never a path, argument or error string.
// commandOutcome записывает только фиксированные исходы без пути, аргументов и текста ошибки.
func commandOutcome(err error) string {
	switch err {
	case errCommandDenied:
		return "POLICY_DENIED"
	case errAdmission:
		return "ADMISSION_UNVERIFIED"
	case errCommandConnect:
		return "EXECUTOR_UNAVAILABLE"
	case errCommandStart:
		return "START_FAILED"
	case errCommandAfter:
		return "RESULT_WITHHELD"
	default:
		return "RESULT_UNCONFIRMED"
	}
}
