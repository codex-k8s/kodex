package platform

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// TestWorkflowReviewQAEvidenceMigrationProofComponent executes the exact release catalogue or the historical read-only 014 proof on canonical and independently drifted disposable clones; it never prepares business rows.
// TestWorkflowReviewQAEvidenceMigrationProofComponent сверяет точный каталог выпуска либо историческую проверку 014 на чистой и изменённых временных копиях схемы без бизнес-данных.
func TestWorkflowReviewQAEvidenceMigrationProofComponent(t *testing.T) {
	for _, fixture := range []struct{ name, rejected string }{
		{"canonical", ""}, {"partial_trigger", "reviewQAEvidenceTriggers"}, {"public_execute", "reviewQAEvidenceFunctionACL"},
		{"changed_function", "reviewQAEvidenceFunctionSources"}, {"definer", "reviewQAEvidenceFunctionMetadata"},
		{"changed_purge_body", "reviewQAEvidencePurgeGuard"}, {"missing_function", "reviewQAEvidenceFunctionSources"},
		{"retention_body", "reviewQAEvidenceFunctionSources"}, {"custody_execute", "reviewQAEvidenceFunctionACL"}, {"extra_overload", "reviewQAEvidenceExactFunctions"},
		{"predecessor_context", "workflowContextFunctions"},
		{"predecessor_context_acl", "workflowContextFunctions"},
		{"predecessor_reader", "functionSources"},
		{"predecessor_gate_grouping", "upstreamConstraint"},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			runtime, err := pgx.ParseConfig(isolatedAssistantComponentDSN(t))
			if err != nil || !strings.HasPrefix(runtime.Database, "kodex_assistant_test_") {
				t.Fatal("invalid disposable review QA schema")
			}
			admin, err := pgx.ParseConfig(os.Getenv("KODEX_CONTROL_PLANE_TEST_ADMIN_DSN"))
			if err != nil || admin.Host != runtime.Host || admin.Port != runtime.Port || admin.Database != "postgres" || admin.User != "postgres" {
				t.Fatal("invalid disposable review QA administrator")
			}
			admin.Database = runtime.Database
			conn, err := pgx.ConnectConfig(ctx, admin)
			if err != nil {
				t.Fatal("connect disposable review QA administrator")
			}
			defer func() {
				cleanup, stop := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
				defer stop()
				_ = conn.Close(cleanup)
			}()
			if fixture.rejected != "" {
				mutation, err := os.ReadFile("testdata/sql/workflow_evidence_schema_" + fixture.name + ".sql")
				if err != nil {
					t.Fatal("read disposable review QA schema drift")
				}
				if _, err := conn.Exec(ctx, string(mutation)); err != nil {
					t.Fatal("apply disposable review QA schema drift")
				}
			}
			if assertCurrentWorkflowReworkCatalog(t, ctx, conn, fixture.rejected == "") {
				return
			}
			source, err := os.ReadFile("../../../../../../../tools/release/workflow-review-qa-evidence-migration-postcondition.sql")
			if err != nil {
				t.Fatal("read shipped review QA schema proof")
			}
			results, err := conn.PgConn().Exec(ctx, string(source)).ReadAll()
			if err != nil {
				t.Fatal("execute shipped review QA schema proof")
			}
			var proof map[string]any
			for _, result := range results {
				if result.Err != nil {
					t.Fatal("review QA proof statement failed")
				}
				if len(result.Rows) == 1 && len(result.Rows[0]) == 1 {
					if proof != nil || json.Unmarshal(result.Rows[0][0], &proof) != nil {
						t.Fatal("decode unique review QA schema proof")
					}
				}
			}
			if proof["readOnly"] != "on" || proof["database"] != runtime.Database || proof["gooseVersion"] != float64(20261026001400) || proof["reviewQAEvidenceProfile"] != "GITHUB_REVIEW_QA_V1" {
				t.Fatal("review QA schema proof identity mismatch")
			}
			if fixture.rejected != "" {
				if proof[fixture.rejected] != false {
					t.Fatal("review QA schema drift falsely passed", fixture.rejected)
				}
				return
			}
			for _, field := range []string{"schemaOwner", "columns", "constraints", "indexes", "triggers", "functionSources", "functionMetadata", "functionACL",
				"visibilitySource", "retentionSource", "runtimeColumnAccess", "purgeGraphGuard", "bundleNoBodyColumns", "bundleGuard",
				"tableOwners", "runtimeRolesUnprivileged", "runtimeRead", "runtimeMutationDenied", "runtimeColumnMutationDenied", "runtimeGrantOptionDenied",
				"publicPrivilegesRevoked", "ownerWrite", "authorizationFunction", "contextsEmpty", "legacyColumns", "legacyForeignKeys", "legacyConstraint",
				"legacyIndexes", "legacyTriggers", "legacyFunctions", "legacyColumnAccess", "legacyPurgeSource", "workflowContextFunctions", "workflowContextExactFunctions", "upstreamFunctions", "upstreamExactFunctions",
				"upstreamColumns", "upstreamForeignKey", "upstreamConstraint", "upstreamIndex", "upstreamTriggers", "upstreamColumnAccess", "reviewQAEvidenceSchemaOwner", "reviewQAEvidenceExactFunctions", "reviewQAEvidenceFunctionSources", "reviewQAEvidenceFunctionMetadata", "reviewQAEvidenceFunctionACL", "reviewQAEvidenceRuntimeRolesUnprivileged", "reviewQAEvidenceTriggers", "reviewQAEvidencePurgeGuard"} {
				if proof[field] != true {
					t.Error("canonical review QA proof rejected", field)
				}
			}
			if proof["reviewQAEvidenceFunctionCount"] != float64(8) || proof["purgeNodes"] != float64(105) || proof["purgeEdges"] != float64(287) {
				t.Fatal("review QA schema composition mismatch")
			}
		})
	}
}
