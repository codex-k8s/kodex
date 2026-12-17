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
}
