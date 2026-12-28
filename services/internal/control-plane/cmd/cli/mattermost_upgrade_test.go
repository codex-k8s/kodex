package main

import (
	_ "embed"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/pressly/goose/v3"
)

// mattermostUpgradeSeed creates a synthetic connection, grant, identity and historical receipt on the previous schema.
// mattermostUpgradeSeed создаёт тестовые подключение, разрешение, привязку и квитанцию на прежней схеме.
//
//go:embed testdata/mattermost_upgrade_seed.sql
var mattermostUpgradeSeed string

// mattermostUpgradeRead collects ordered snapshots inside a disposable database without logging any row.
// mattermostUpgradeRead собирает упорядоченные снимки в одноразовой базе без вывода строк в журнал.
//
//go:embed testdata/mattermost_upgrade_read.sql
var mattermostUpgradeRead string

// mattermostUpgradeInterrupt forces the version write to fail after the last schema change.
// mattermostUpgradeInterrupt вызывает отказ записи версии после последнего изменения схемы.
//
//go:embed testdata/mattermost_upgrade_interrupt.sql
var mattermostUpgradeInterrupt string

// mattermostUpgradeResume removes the injected failure without changing the recorded versions.
// mattermostUpgradeResume устраняет причину отказа без изменения записей версий.
//
//go:embed testdata/mattermost_upgrade_resume.sql
var mattermostUpgradeResume string

// TestMattermostConnectedUpgrade checks that an interrupted upgrade preserves existing integration state and history.
// TestMattermostConnectedUpgrade проверяет сохранность действующей интеграции и истории при прерванном обновлении.
func TestMattermostConnectedUpgrade(t *testing.T) {
	checkMattermostUpgrade(t, true)
}

// TestMattermostAbsentUpgrade checks that a previous installation without connections stays disconnected.
// TestMattermostAbsentUpgrade проверяет, что обновление не подключает Mattermost автоматически.
func TestMattermostAbsentUpgrade(t *testing.T) {
	checkMattermostUpgrade(t, false)
}

// checkMattermostUpgrade runs one previous configuration per fresh database. It stops at a committed
// intermediate version, resumes and repeats the forward migration, checking every row at each boundary.
// checkMattermostUpgrade запускает каждую прежнюю конфигурацию в новой базе. Проверяет все строки после
// остановки на промежуточной версии схемы, после продолжения и после повтора обновления.
func checkMattermostUpgrade(t *testing.T, connected bool) {
	t.Helper()
	ctx, db, observer := newWorkflowUpgradeDatabase(t)
	if err := goose.UpToContext(ctx, db, "migrations", 20261224000200); err != nil {
		t.Fatal("prepare previous schema", err)
	}
	want := 0
	if connected {
		want = 1
		if _, err := observer.Exec(ctx, mattermostUpgradeSeed); err != nil {
			t.Fatal("populate synthetic integration state", err)
		}
	}
	read := func() string {
		t.Helper()
		var count, history int
		var state string
		if err := observer.QueryRow(ctx, mattermostUpgradeRead).Scan(&count, &history, &state); err != nil || count != want || history != want {
			t.Fatalf("unexpected connection or authorized delivery count %d/%d: %v", count, history, err)
		}
		return state
	}
	before := read()
	for _, version := range []int64{20261228000100, 20261228000200, 20261228000250, 20261228000300} {
		if err := goose.UpToContext(ctx, db, "migrations", version); err != nil {
			t.Fatal("advance schema", err)
		}
		current, err := goose.GetDBVersionContext(ctx, db)
		if err != nil || current != version || read() != before {
			t.Fatalf("schema version or integration state changed unexpectedly at %d", version)
		}
	}
	if _, err := observer.Exec(ctx, mattermostUpgradeInterrupt); err != nil {
		t.Fatal("prepare migration interruption", err)
	}
	err := goose.UpToContext(ctx, db, "migrations", 20261228000400)
	var failure *pgconn.PgError
	if !errors.As(err, &failure) || failure.Code != "23514" || failure.ConstraintName != "mattermost_upgrade_interruption" {
		t.Fatalf("expected the injected migration failure, got %v", err)
	}
	if current, err := goose.GetDBVersionContext(ctx, db); err != nil || current != 20261228000300 || read() != before {
		t.Fatal("migration failure changed schema version or integration state")
	}
	if _, err := observer.Exec(ctx, mattermostUpgradeResume); err != nil {
		t.Fatal("remove migration interruption", err)
	}
	for range 2 {
		if err := goose.UpToContext(ctx, db, "migrations", 20261228000400); err != nil {
			t.Fatal("resume or repeat migration", err)
		}
		if current, err := goose.GetDBVersionContext(ctx, db); err != nil || current != 20261228000400 || read() != before {
			t.Fatal("unexpected schema version or integration state after retry")
		}
	}
}
