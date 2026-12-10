package main

import (
	_ "embed"
	"testing"

	"github.com/pressly/goose/v3"
)

// workspaceSnapshotFailedBoundary verifies the exact function grants and checks the delivery constraint.
// workspaceSnapshotFailedBoundary сверяет точные права выполнения функции и проверяет ограничение доставки.
//
//go:embed testdata/workspace_snapshot_failed_boundary.sql
var workspaceSnapshotFailedBoundary string

// TestWorkspaceSnapshotFailedUpgrade validates the exact forward edge and confirms replay preserves the same authority.
// TestWorkspaceSnapshotFailedUpgrade проверяет точный переход схемы и сохранение полномочий после повтора.
func TestWorkspaceSnapshotFailedUpgrade(t *testing.T) {
	ctx, database, observer := newWorkflowUpgradeDatabase(t)
	if err := goose.UpToContext(ctx, database, "migrations", 20261210000100); err != nil {
		t.Fatal("prepare workspace snapshot failure predecessor", err)
	}
	for i := 0; i < 2; i++ {
		if err := goose.UpToContext(ctx, database, "migrations", 20261210000200); err != nil {
			t.Fatal("migrate workspace snapshot failure", err)
		}
		if _, err := observer.Exec(ctx, workspaceSnapshotFailedBoundary); err != nil {
			t.Fatal("verify workspace snapshot failure authority and constraint", err)
		}
	}
}
