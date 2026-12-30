package main

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/pressly/goose/v3"
)

// TestApplicationReleaseForwardUpgrade verifies the last installed beta, every intermediate
// catalogue, and a no-op replay using the same backup permissions as the installer.
// TestApplicationReleaseForwardUpgrade сверяет установленную beta, все промежуточные
// каталоги и повторное применение с теми же правами резервирования, что у установщика.
func TestApplicationReleaseForwardUpgrade(t *testing.T) {
	ctx, db, observer := newWorkflowUpgradeDatabase(t)
	if err := goose.UpToContext(ctx, db, "migrations", 20261230000600); err != nil {
		t.Fatal("install application release predecessor", err)
	}
	key := "catalogDigest"
	if os.Getenv("KODEX_APPLICATION_RELEASE_UPGRADE_MODE") == "backup" {
		key = "backupCatalogDigest"
		if _, err := observer.Exec(ctx, canonicalGitHubBackupInitializer(t)); err != nil {
			t.Fatal("install backup profile", err)
		}
	}
	catalog, err := os.ReadFile("../../../../../tools/release/managed-kubernetes-catalog.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"github_review_url", "git_workspace", "application_release", "application_release"} {
		raw, err := os.ReadFile("../../internal/repository/postgres/platform/testdata/" + name + "_catalog.json")
		if err != nil {
			t.Fatal(err)
		}
		var expected map[string]any
		if err := json.Unmarshal(raw, &expected); err != nil {
			t.Fatal(err)
		}
		version := int64(expected["version"].(float64))
		if err := goose.UpToContext(ctx, db, "migrations", version); err != nil {
			t.Fatal("upgrade application release", err)
		}
		tx, err := observer.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(ctx, "SET TRANSACTION READ ONLY; SET LOCAL search_path=pg_catalog"); err != nil {
			t.Fatal(err)
		}
		var observed map[string]any
		if err := tx.QueryRow(ctx, string(catalog)).Scan(&observed); err != nil {
			t.Fatal(err)
		}
		var history string
		if err := tx.QueryRow(ctx, `SELECT encode(sha256(convert_to(jsonb_agg(jsonb_build_array(version_id,is_applied)
			ORDER BY id)::text,'UTF8')),'hex') FROM public.goose_db_version`).Scan(&history); err != nil {
			t.Fatal(err)
		}
		if err := tx.Rollback(ctx); err != nil {
			t.Fatal(err)
		}
		if expected[key] == nil || observed["catalogDigest"] != expected[key] || history != expected["historyDigest"] {
			t.Fatal("unexpected application release catalogue", name, key, observed["catalogDigest"], history)
		}
	}
}
