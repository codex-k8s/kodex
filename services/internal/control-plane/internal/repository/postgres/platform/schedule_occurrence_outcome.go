package platform

import (
	"context"
	_ "embed"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/jackc/pgx/v5"
)

// queryScheduleOccurrenceCloseForRun closes materialized occurrences of an already authorized run.
// It returns only changed rows and preserves the existing schedule timestamp policy.
// queryScheduleOccurrenceCloseForRun завершает материализованные срабатывания уже авторизованного запуска.
// Возвращает изменённые строки и сохраняет действующие правила обновления времени расписания.
//
//go:embed sql/schedule_occurrence__close_for_run.sql
var queryScheduleOccurrenceCloseForRun string

// closeScheduleOccurrencesForRun records a terminal outcome and emits one invalidation per changed occurrence.
// The caller owns the terminal run transaction and the run identity. Replayed or unrelated runs produce no event.
// closeScheduleOccurrencesForRun фиксирует конечный исход и создаёт одно событие на изменённое срабатывание.
// Вызывающая команда владеет транзакцией завершения и определяет запуск. При повторе или отсутствии связи события нет.
func (repository *Repository) closeScheduleOccurrencesForRun(ctx context.Context, tx pgx.Tx, current scope, runID, runState string) error {
	state := runState
	switch runState {
	case "SUCCEEDED":
		state = "COMPLETED"
	case "FAILED", "CANCELLED":
	default:
		return errs.ErrInvalid
	}
	rows, err := tx.Query(ctx, queryScheduleOccurrenceCloseForRun, pgx.StrictNamedArgs{
		"organization_id": current.organizationID, "run_id": runID, "state": state,
	})
	if err != nil {
		return serializableTransactionError(err, errs.ErrUnavailable)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return serializableTransactionError(err, errs.ErrUnavailable)
	}
	for _, occurrenceID := range ids {
		if err := repository.emitScheduleOccurrenceChange(ctx, tx, current, occurrenceID); err != nil {
			return err
		}
	}
	return nil
}
