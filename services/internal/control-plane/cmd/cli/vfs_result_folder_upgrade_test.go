package main

import (
	_ "embed"
	"testing"

	"github.com/pressly/goose/v3"
)

// resultFolderBoundary verifies the exact parent and read/insert-only runtime permissions.
// resultFolderBoundary проверяет родительский ключ и ограничение прав процесса чтением и вставкой.
//
//go:embed testdata/vfs_result_folder_boundary.sql
var resultFolderBoundary string

// TestVFSResultFolderUpgrade checks upgrade and replay on the real capacity-pause predecessor.
// TestVFSResultFolderUpgrade проверяет обновление и повтор на предыдущей схеме с приостановкой подготовки.
func TestVFSResultFolderUpgrade(t *testing.T) {
	ctx, database, observer := newWorkflowUpgradeDatabase(t)
	if err := goose.UpToContext(ctx, database, "migrations", 20261217000100); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := goose.UpToContext(ctx, database, "migrations", 20261217000300); err != nil {
			t.Fatal(err)
		}
		if _, err := observer.Exec(ctx, resultFolderBoundary); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := observer.Exec(ctx, resultPurgeDrift); err != nil {
		t.Fatal(err)
	}
	if err := goose.UpToContext(ctx, database, "migrations", 20261217000400); err == nil {
		t.Fatal("project purge upgrade accepted a renamed result folder cascade")
	}
	if _, err := observer.Exec(ctx, resultPurgeRepair); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := goose.UpToContext(ctx, database, "migrations", 20261217000400); err != nil {
			t.Fatal(err)
		}
		if _, err := observer.Exec(ctx, resultFolderBoundary); err != nil {
			t.Fatal(err)
		}
		if _, err := observer.Exec(ctx, resultPurgeBoundary); err != nil {
			t.Fatal(err)
		}
	}
}

// resultPurgeDrift changes only the catalog identity of the cascade in the disposable database.
// resultPurgeDrift меняет только имя каскадного внешнего ключа в одноразовой базе.
//
//go:embed testdata/vfs_result_purge_drift.sql
var resultPurgeDrift string

// resultPurgeRepair restores the original foreign key name after the expected migration failure.
// resultPurgeRepair возвращает исходное имя внешнего ключа после ожидаемого отказа миграции.
//
//go:embed testdata/vfs_result_purge_repair.sql
var resultPurgeRepair string

// resultPurgeBoundary checks the final graph guard, owner and exact execution privileges.
// resultPurgeBoundary проверяет итоговую защиту графа, владельца и точные права выполнения.
//
//go:embed testdata/vfs_result_purge_boundary.sql
var resultPurgeBoundary string
