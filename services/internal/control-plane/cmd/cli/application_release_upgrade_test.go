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
	checkBeta4Upgrade(t, os.Getenv("KODEX_APPLICATION_RELEASE_UPGRADE_MODE"), "application_release")
}

// TestGitWorkflowForwardUpgrade verifies the release chain and all existing user function grants
// through the in-place replacement and a repeated migration with both supported backup profiles.
// TestGitWorkflowForwardUpgrade проверяет цепочку выпуска и сохранение прав на функции
// при обновлении на месте и повторной миграции с обоими профилями резервирования.
func TestGitWorkflowForwardUpgrade(t *testing.T) {
	checkBeta4Upgrade(t, os.Getenv("KODEX_GIT_WORKFLOW_UPGRADE_MODE"), "git_workflow")
}

// TestAutomationsForwardUpgrade verifies both backup modes before and after the event automation migration.
// TestAutomationsForwardUpgrade проверяет оба режима резервирования до и после добавления автоматизаций по событиям.
func TestAutomationsForwardUpgrade(t *testing.T) {
	checkBeta4Upgrade(t, os.Getenv("KODEX_AUTOMATIONS_UPGRADE_MODE"), "automations")
}

// TestGitTransferForwardUpgrade verifies both backup modes before and after the private Git transfer migration.
// TestGitTransferForwardUpgrade проверяет оба режима резервирования до и после добавления передачи Git по частям.
func TestGitTransferForwardUpgrade(t *testing.T) {
	checkBeta4Upgrade(t, os.Getenv("KODEX_GIT_TRANSFER_UPGRADE_MODE"), "git_transfer")
}

// TestCoordinatorRetryForwardUpgrade verifies both backup modes before and after the coordinator retry migration.
// TestCoordinatorRetryForwardUpgrade проверяет оба режима резервирования до и после добавления адресного повтора координатора.
func TestCoordinatorRetryForwardUpgrade(t *testing.T) {
	checkBeta4Upgrade(t, os.Getenv("KODEX_COORDINATOR_RETRY_UPGRADE_MODE"), "coordinator_retry")
}

// checkBeta4Upgrade checks each installed catalogue before advancing to the next version.
// checkBeta4Upgrade сверяет каждый установленный каталог до перехода к следующей версии.
func checkBeta4Upgrade(t *testing.T, mode, target string) {
	t.Helper()
	ctx, db, observer := newWorkflowUpgradeDatabase(t)
	if err := goose.UpToContext(ctx, db, "migrations", 20261230000600); err != nil {
		t.Fatal("install application release predecessor", err)
	}
	key := "catalogDigest"
	if mode == "backup" {
		key = "backupCatalogDigest"
		if _, err := observer.Exec(ctx, canonicalGitHubBackupInitializer(t)); err != nil {
			t.Fatal("install backup profile", err)
		}
	}
	catalog, err := os.ReadFile("../../../../../tools/release/managed-kubernetes-catalog.sql")
	if err != nil {
		t.Fatal(err)
	}
	chain := []string{"github_review_url", "git_workspace", "application_release"}
	if target != "application_release" {
		chain = append(chain, "git_workflow")
	}
	if target == "automations" || target == "git_transfer" || target == "coordinator_retry" {
		chain = append(chain, "automations")
	}
	if target == "git_transfer" || target == "coordinator_retry" {
		chain = append(chain, "git_transfer")
	}
	if target == "coordinator_retry" {
		chain = append(chain, target)
	}
	for index, name := range append(chain, target) {
		raw, err := os.ReadFile("../../internal/repository/postgres/platform/testdata/" + name + "_catalog.json")
		if err != nil {
			t.Fatal(err)
		}
		var expected map[string]any
		if err := json.Unmarshal(raw, &expected); err != nil {
			t.Fatal(err)
		}
		version := int64(expected["version"].(float64))
		preserve := (name == "git_workflow" || name == "git_transfer" || name == "coordinator_retry") && index < len(chain)
		functions := `control_plane.guard_workflow_effect_records(),
			control_plane.workflow_receipt_effect_proof(uuid,uuid,uuid,uuid,uuid,text),
			control_plane.workflow_receipt_lineage_proof(uuid,uuid,uuid,uuid,uuid,text)`
		if name == "git_transfer" {
			functions = "control_plane.integration_policy_legacy_capabilities(text,text,text,text,text)"
		}
		if name == "coordinator_retry" {
			functions = `control_plane.runtime_received_result_artifacts(uuid,uuid),
				control_plane.purge_project_database(uuid,uuid,text)`
		}
		if preserve {
			if _, err := observer.Exec(ctx, "CREATE ROLE git_workflow_fixture NOLOGIN; GRANT EXECUTE ON FUNCTION "+functions+" TO git_workflow_fixture"); err != nil {
				t.Fatal(err)
			}
		}
		if err := goose.UpToContext(ctx, db, "migrations", version); err != nil {
			t.Fatal("upgrade application release", err)
		}
		if preserve {
			want := 3
			if name == "git_transfer" {
				want = 1
			} else if name == "coordinator_retry" {
				want = 2
			}
			var count int
			if err := observer.QueryRow(ctx, `
				SELECT count(*) FROM pg_proc p CROSS JOIN LATERAL aclexplode(p.proacl) acl
				WHERE p.pronamespace='control_plane'::regnamespace
				  AND p.proname IN ('guard_workflow_effect_records','workflow_receipt_effect_proof','workflow_receipt_lineage_proof','integration_policy_legacy_capabilities','runtime_received_result_artifacts','purge_project_database')
				  AND acl.grantee=(SELECT oid FROM pg_roles WHERE rolname='git_workflow_fixture') AND acl.privilege_type='EXECUTE'`).Scan(&count); err != nil || count != want {
				t.Fatal("migration lost user grants", name, count, want, err)
			}
			if _, err := observer.Exec(ctx, "REVOKE EXECUTE ON FUNCTION "+functions+" FROM git_workflow_fixture; DROP ROLE git_workflow_fixture"); err != nil {
				t.Fatal(err)
			}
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
