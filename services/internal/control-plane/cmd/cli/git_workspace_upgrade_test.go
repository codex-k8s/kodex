package main

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/pressly/goose/v3"
)

// TestGitWorkspaceForwardUpgrade exercises the installed predecessor, a separate local EXECUTE
// grant and two native upgrades. The exact catalog is checked after removing only the test grant.
// TestGitWorkspaceForwardUpgrade проверяет установленную предыдущую версию, отдельное право
// EXECUTE и два штатных обновления. Перед сверкой каталога снимается только тестовое право.
func TestGitWorkspaceForwardUpgrade(t *testing.T) {
	ctx, db, observer := newWorkflowUpgradeDatabase(t)
	if err := goose.UpToContext(ctx, db, "migrations", 20261230000600); err != nil {
		t.Fatal("install Git workspace predecessor", err)
	}
	key := "catalogDigest"
	if os.Getenv("KODEX_GIT_WORKSPACE_UPGRADE_MODE") == "backup" {
		key = "backupCatalogDigest"
		if _, err := observer.Exec(ctx, canonicalGitHubBackupInitializer(t)); err != nil {
			t.Fatal(err)
		}
	}
	catalog, err := os.ReadFile("../../../../../tools/release/managed-kubernetes-catalog.sql")
	if err != nil {
		t.Fatal(err)
	}
	check := func(name string) {
		t.Helper()
		expected, err := os.ReadFile("../../internal/repository/postgres/platform/testdata/" + name + "_catalog.json")
		if err != nil {
			t.Fatal(err)
		}
		var pin, observed map[string]any
		tx, err := observer.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback(ctx)
		if _, err := tx.Exec(ctx, "SET TRANSACTION READ ONLY; SET LOCAL search_path=pg_catalog"); err != nil {
			t.Fatal(err)
		}
		if err := tx.QueryRow(ctx, string(catalog)).Scan(&observed); err != nil {
			t.Fatal(err)
		}
		if json.Unmarshal(expected, &pin) != nil || pin[key] == nil || observed["catalogDigest"] != pin[key] {
			t.Fatal("unexpected Git workspace catalog", name, key, observed["catalogDigest"])
		}
	}
	check("github_review_url")
	if _, err := observer.Exec(ctx, `
		CREATE ROLE git_workspace_test_reader NOLOGIN;
		GRANT EXECUTE ON FUNCTION control_plane.integration_policy_legacy_capabilities(text,text,text,text,text) TO git_workspace_test_reader`); err != nil {
		t.Fatal(err)
	}
	attributes := func() string {
		t.Helper()
		var value string
		var granted bool
		if err := observer.QueryRow(ctx, `
			SELECT (to_jsonb(p)-ARRAY['prosrc','prosqlbody'])::text,
			       has_function_privilege('git_workspace_test_reader',p.oid,'EXECUTE')
			FROM pg_proc p WHERE oid='control_plane.integration_policy_legacy_capabilities(text,text,text,text,text)'::regprocedure`).Scan(&value, &granted); err != nil || !granted {
			t.Fatal("missing user grant", err)
		}
		return value
	}
	before := attributes()
	for range 2 {
		if err := goose.UpToContext(ctx, db, "migrations", 20261230000700); err != nil {
			t.Fatal("upgrade Git workspace policy", err)
		}
		if attributes() != before {
			t.Fatal("Git policy changed function identity, attributes or ACL")
		}
	}
	if _, err := observer.Exec(ctx, `
		REVOKE EXECUTE ON FUNCTION control_plane.integration_policy_legacy_capabilities(text,text,text,text,text) FROM git_workspace_test_reader;
		DROP ROLE git_workspace_test_reader`); err != nil {
		t.Fatal(err)
	}
	check("git_workspace")
}
