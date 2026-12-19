package main

import (
	_ "embed"
	"testing"

	"github.com/pressly/goose/v3"
)

// runtimeCapacityPauseBoundary checks fencing, partial uniqueness and runtime privileges after the upgrade.
// runtimeCapacityPauseBoundary проверяет ограничение барьера, частичную уникальность и права после обновления.
//
//go:embed testdata/runtime_capacity_pause_boundary.sql
var runtimeCapacityPauseBoundary string

// TestRuntimeCapacityPauseUpgrade verifies the previous schema upgrades once and safely tolerates a repeated rollout.
// TestRuntimeCapacityPauseUpgrade проверяет однократное обновление прежней схемы и безопасный повтор установки.
func TestRuntimeCapacityPauseUpgrade(t *testing.T) {
	ctx, database, observer := newWorkflowUpgradeDatabase(t)
	if err := goose.UpToContext(ctx, database, "migrations", 20261214000100); err != nil {
		t.Fatal("prepare runtime capacity pause predecessor", err)
	}
	for i := 0; i < 2; i++ {
		if err := goose.UpToContext(ctx, database, "migrations", 20261217000100); err != nil {
			t.Fatal("migrate runtime capacity pause", err)
		}
		if _, err := observer.Exec(ctx, runtimeCapacityPauseBoundary); err != nil {
			t.Fatal("verify runtime capacity pause authority and constraints", err)
		}
	}
}
