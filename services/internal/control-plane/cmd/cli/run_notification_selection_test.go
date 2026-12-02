package main

import (
	"testing"

	"github.com/pressly/goose/v3"
)

// TestRunNotificationSelectionSchema verifies the additive migration against the complete
// predecessor chain and its exact relation, type, and immutable policy trigger.
// TestRunNotificationSelectionSchema проверяет добавочную миграцию на полной цепочке
// предшественников и сверяет таблицу, тип и триггер неизменяемости выбора.
func TestRunNotificationSelectionSchema(t *testing.T) {
	ctx, database, observer := newWorkflowUpgradeDatabase(t)
	const version = 20261202000100
	if err := goose.UpToContext(ctx, database, "migrations", version); err != nil {
		t.Fatal("migrate isolated run notification schema", err)
	}
	var column, guard bool
	if err := observer.QueryRow(ctx, `SELECT
		EXISTS(SELECT 1 FROM pg_attribute WHERE attrelid='control_plane.runs'::regclass
		  AND attname='notification_channels' AND atttypid='jsonb'::regtype AND NOT attnotnull),
		EXISTS(SELECT 1 FROM pg_trigger WHERE tgrelid='control_plane.runs'::regclass
		  AND tgname='run_notification_channels_immutable' AND tgenabled='O')`).Scan(&column, &guard); err != nil || !column || !guard {
		t.Fatal("run notification policy schema did not materialize", err)
	}
}
