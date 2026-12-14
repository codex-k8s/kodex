package platform

import (
	"context"
	_ "embed"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// queryIntegrationGitHubBackupFixture recreates only the approved backup-reader role and closed
// workspace/OIDC/personal/counter SELECT grants inside the separately verified disposable fixture.
// queryIntegrationGitHubBackupFixture воспроизводит только согласованную роль backup reader и
// закрытые workspace/OIDC/personal/counter SELECT grants внутри проверенной disposable fixture.
//
//go:embed testdata/sql/integration_github_backup_fixture.sql
var queryIntegrationGitHubBackupFixture string

// queryIntegrationGitHubOldWriteConstraint restores only the old CHECK in an isolated counterfactual schema, proving the new profile cannot accept a catalog-only upgrade.
// queryIntegrationGitHubOldWriteConstraint возвращает только старый CHECK в изолированной counterfactual schema, доказывая отказ нового профиля от обновления одного каталога.
//
//go:embed testdata/sql/integration_github_old_write_constraint_fixture.sql
var queryIntegrationGitHubOldWriteConstraint string

// applyCanonicalBackupFixtureACL provisions the production grant set on the verified disposable clone.
// applyCanonicalBackupFixtureACL применяет production-набор прав к проверенной одноразовой копии БД.
func applyCanonicalBackupFixtureACL(t *testing.T, ctx context.Context, admin *pgx.Conn) {
	t.Helper()
	source, err := os.ReadFile("../../../../../../../deploy/k8s/base/platform-state/postgresql/reconcile-runtime-credentials.sh")
	if err != nil {
		t.Fatal("read canonical backup ACL source", err)
	}
	const begin = "-- BEGIN CANONICAL CONTROL PLANE BACKUP ACL\n"
	const end = "-- END CANONICAL CONTROL PLANE BACKUP ACL"
	content := string(source)
	if strings.Count(content, begin) != 1 || strings.Count(content, end) != 1 {
		t.Fatal("canonical backup ACL markers changed")
	}
	_, block, _ := strings.Cut(content, begin)
	block, _, found := strings.Cut(block, end)
	const connect = "GRANT CONNECT ON DATABASE control_plane TO kodex_backup_reader;"
	if !found || strings.Count(block, connect) != 1 {
		t.Fatal("canonical backup ACL database grant changed")
	}
	block = strings.Replace(block, connect, "GRANT CONNECT ON DATABASE "+
		pgx.Identifier{admin.Config().Database}.Sanitize()+" TO kodex_backup_reader;", 1)
	if _, err := admin.Exec(ctx, block); err != nil {
		t.Fatal("apply canonical backup ACL to disposable clone", err)
	}
}

// TestIntegrationGitHubBackupSchemaProofComponent verifies the installed backup ACL against the pinned
// catalogue and rejects privilege drift while keeping the legacy schema probes for historical fixtures.
// TestIntegrationGitHubBackupSchemaProofComponent сверяет штатные права резервного копирования с
// закреплённым каталогом и обнаруживает изменения прав, сохраняя проверки исторических схем.
func TestIntegrationGitHubBackupSchemaProofComponent(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 120*time.Second)
	defer cancel()
	runtime, err := pgx.ParseConfig(isolatedAssistantComponentDSN(t))
	if err != nil {
		t.Fatal("parse isolated GitHub backup fixture")
	}
	admin := evidenceRetentionAdministrator(t, ctx, runtime)
	version := workspaceComponentSchemaVersion(t, ctx, admin)
	releaseCatalog := usesWorkspaceReleaseCatalog(version)
	if releaseCatalog {
		applyCanonicalBackupFixtureACL(t, ctx, admin)
	} else if _, err := admin.Exec(ctx, queryIntegrationGitHubBackupFixture); err != nil {
		t.Fatal("prepare isolated backup SELECT fixture")
	}
	filename, profile, catalogField := "github-autonomous-backup-migration-postcondition.sql", "GITHUB_AUTONOMOUS_PDLC_BACKUP_V1", "githubHistoricalCatalog"
	if version == 20261029000200 {
		filename, profile, catalogField = "github-pr-backup-migration-postcondition.sql", "GITHUB_PR_COLLABORATION_BACKUP_V1", "githubPRCatalog"
	}
	if version == 20261029000300 {
		filename, profile, catalogField = "workflow-pdlc-backup-migration-postcondition.sql", "GITHUB_PDLC_BACKUP_V1", "githubPRCatalog"
	}
	if version == 20261030000100 {
		filename, profile, catalogField = "workflow-content-page-backup-migration-postcondition.sql", "WORKFLOW_CONTENT_PAGE_BACKUP_V1", "githubPRCatalog"
	}
	switch version {
	case 20261105000100:
		filename, profile, catalogField = "platform-oidc-identity-backup-migration-postcondition.sql", "PLATFORM_OIDC_IDENTITY_BACKUP_V1", "githubPRCatalog"
	case 20261106000100:
		filename, profile, catalogField = "personal-credentials-backup-migration-postcondition.sql", "PERSONAL_INTEGRATION_CREDENTIALS_BACKUP_V1", "githubPRCatalog"
	case 20261107000100:
		filename, profile, catalogField = "jira-create-fields-backup-migration-postcondition.sql", "JIRA_CREATE_FIELDS_BACKUP_V1", "githubPRCatalog"
	case 20261109000100, 20261110000100, 20261110000200, 20261111000100, 20261111000200, 20261112000100, 20261113000100:
		filename, profile, catalogField = "integration-resource-policies-backup-migration-postcondition.sql", "INTEGRATION_RESOURCE_POLICIES_BACKUP_V2", "integrationPolicyFunctions"
	case 20261108000100:
		filename, profile, catalogField = "authority-proof-counter-backup-migration-postcondition.sql", "AUTHORITY_PROOF_COUNTER_BACKUP_V1", "githubPRCatalog"
	}
	if releaseCatalog {
		filename, profile, catalogField = "workflow-file-provenance-backup-migration.sql", "WORKFLOW_FILE_PROVENANCE_BACKUP_051", "schemaMatches"
	}
	source, err := os.ReadFile("../../../../../../../tools/release/" + filename)
	if err != nil {
		t.Fatal("read shipped GitHub backup schema proof")
	}
	backupField := "backupReaderCatalog"
	currentResourcePolicies := version >= 20261109000100 && !releaseCatalog
	if releaseCatalog {
		backupField = "schemaMatches"
	} else if currentResourcePolicies {
		backupField = "backupReaderReady"
	}
	proofField := func(proof map[string]any, field string) any {
		if releaseCatalog && field == "schemaMatches" {
			return matchesWorkspaceReleaseCatalog(t, proof, version, true)
		}
		return proof[field]
	}
	proof, err := readComponentSchemaProof(ctx, admin, string(source))
	if err != nil || proof["profile"] != profile || proof["gooseVersion"] != float64(version) ||
		proofField(proof, catalogField) != true || proofField(proof, backupField) != true {
		t.Fatal("native GitHub successor did not preserve the full backup schema", err)
	}
	_, artifactPredecessorObserved := proof["artifactPredecessorApplied"].(bool)
	if releaseCatalog && (proof["database"] != runtime.Database || proof["readOnly"] != "on" ||
		proof["serverVersionNum"] != float64(180003) || proof["backupQualification"] != "CANONICAL_BACKUP" ||
		!matchesWorkspaceReleaseHistory(t, ctx, admin, proof, version) || proof["publicSequenceSafe"] != true || !artifactPredecessorObserved) {
		t.Fatal("exact workspace backup catalog proof identity mismatch")
	}
	if currentResourcePolicies {
		for _, field := range []string{"migrationTablesReady", "integrationPolicyColumns", "integrationPolicyConstraints", "integrationPolicyFunctions", "integrationPolicyGuards", "integrationPolicyPrivileges", "workspaceGuards", "backupReaderConfigured", "backupReaderSafe"} {
			if proof[field] != true {
				t.Fatalf("current backup schema predicate rejected: %s", field)
			}
		}
	}
	if !releaseCatalog && !currentResourcePolicies && version >= 20261029000200 && proof["githubAutonomousWrites"] != true {
		t.Fatal("native GitHub write guards are unconfirmed")
	}
	if !releaseCatalog && !currentResourcePolicies && version >= 20261029000300 && (proof["workflowPDLCCatalog"] != true || proof["workflowPDLCFunctions"] != float64(14)) {
		t.Fatal("native PDLC owner catalog is unconfirmed")
	}
	if !releaseCatalog && !currentResourcePolicies && version >= 20261030000100 && proof["workflowContentPageCatalog"] != true {
		t.Fatal("native content page catalog is unconfirmed")
	}
	// Каждая мутация живёт в собственной rollback transaction, чтобы старый CHECK не
	// маскировал следующие ACL/trigger counterfactuals.
	// schemaProbe pairs a mutation with the schema predicate that must reject it.
	// schemaProbe связывает изменение с условием проверки каталога, которое должно его отклонить.
	type schemaProbe struct{ statement, rejectedField string }
	probes := []schemaProbe{
		{"GRANT EXECUTE ON FUNCTION control_plane.integration_github_legacy_capabilities(text,text,text,text) TO PUBLIC", catalogField},
		{"REVOKE SELECT ON control_plane.session_workspace_storage FROM kodex_backup_reader", backupField},
	}
	if releaseCatalog {
		probes = append(probes,
			schemaProbe{"ALTER TABLE control_plane.integration_invocations DISABLE TRIGGER email_mailbox_gate_valid", catalogField},
			schemaProbe{queryIntegrationGitHubOldWriteConstraint, catalogField},
			schemaProbe{"REVOKE USAGE ON SCHEMA control_plane FROM kodex_backup_reader", catalogField},
			schemaProbe{"ALTER DEFAULT PRIVILEGES FOR ROLE control_plane_owner IN SCHEMA control_plane REVOKE USAGE, SELECT ON SEQUENCES FROM kodex_backup_reader", catalogField},
			schemaProbe{"REVOKE USAGE ON SEQUENCE control_plane.oidc_identity_session_revisions FROM kodex_backup_reader", catalogField},
		)
	} else if currentResourcePolicies {
		probes = append(probes, schemaProbe{"ALTER TABLE control_plane.integration_invocations DISABLE TRIGGER email_mailbox_gate_valid", "integrationPolicyGuards"}, schemaProbe{queryIntegrationGitHubOldWriteConstraint, "integrationPolicyConstraints"})
	} else if version >= 20261029000200 {
		probes = append(probes,
			schemaProbe{"ALTER TABLE control_plane.integration_invocations DISABLE TRIGGER email_mailbox_gate_valid", "githubAutonomousWrites"},
			schemaProbe{queryIntegrationGitHubOldWriteConstraint, "githubAutonomousWrites"})
	}
	statement := strings.ReplaceAll(string(source), "BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY;", "")
	statement = strings.TrimSuffix(strings.TrimSpace(statement), "ROLLBACK;")
	verifyRestoredCatalog := func() {
		t.Helper()
		restored, err := readComponentSchemaProof(ctx, admin, string(source))
		if err != nil || restored["profile"] != profile || restored["gooseVersion"] != float64(version) ||
			proofField(restored, catalogField) != true || proofField(restored, backupField) != true {
			t.Fatal("backup counterfactual changed the canonical schema", err)
		}
	}
	for _, probe := range probes {
		tx, err := admin.Begin(ctx)
		if err != nil {
			t.Fatal("begin isolated backup schema counterfactual")
		}
		if _, err := tx.Exec(ctx, probe.statement); err != nil {
			_ = tx.Rollback(ctx)
			t.Fatal("prepare isolated backup schema counterfactual")
		}
		proof, proofErr := readComponentSchemaProof(ctx, admin, statement)
		rollbackErr := tx.Rollback(ctx)
		var rejected *pgconn.PgError
		if rollbackErr != nil || admin.PgConn().TxStatus() != 'I' || proofErr == nil && proofField(proof, probe.rejectedField) != false ||
			proofErr != nil && (releaseCatalog || !errors.As(proofErr, &rejected) || rejected.Code != "P0001") {
			t.Fatalf("backup schema accepted drift or did not roll back: predicate=%s SQLSTATE=%v rollback=%v", probe.rejectedField, proofErr, rollbackErr)
		}
		if !releaseCatalog {
			verifyRestoredCatalog()
		}
	}
	// With the full catalogue each rollback has an idle-session readback. Recheck the exact fingerprint after all probes.
	// При полной проверке каталога каждый откат подтверждается состоянием idle. Точный отпечаток перепроверяется после всех сценариев.
	if releaseCatalog {
		verifyRestoredCatalog()
	}
}
