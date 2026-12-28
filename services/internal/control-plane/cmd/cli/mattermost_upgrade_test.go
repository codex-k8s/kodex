package main

import (
	_ "embed"
	"testing"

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
		var count int
		var state string
		if err := observer.QueryRow(ctx, mattermostUpgradeRead).Scan(&count, &state); err != nil || count != want {
			t.Fatalf("unexpected connection count %d: %v", count, err)
		}
		return state
	}
	before := read()
	for _, version := range []int64{20261228000100, 20261228000200, 20261228000250, 20261228000300, 20261228000400} {
		if err := goose.UpToContext(ctx, db, "migrations", version); err != nil {
			t.Fatal("advance schema", err)
		}
		current, err := goose.GetDBVersionContext(ctx, db)
		if err != nil || current != version || read() != before {
			t.Fatalf("schema version or integration state changed unexpectedly at %d", version)
		}
	}
}
