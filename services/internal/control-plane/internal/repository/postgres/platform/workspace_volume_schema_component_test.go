package platform

import (
	"context"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

// workflowFileProvenanceFixtureVersion selects the installed schema with an exact release catalog proof.
// workflowFileProvenanceFixtureVersion выбирает установленную схему с точным доказательством каталога поставки.
const workflowFileProvenanceFixtureVersion int64 = 20261121000200

// runtimeImagePurgeFixtureVersion selects the current full migration history after closing the image-preparation purge graph.
// runtimeImagePurgeFixtureVersion выбирает полную текущую историю миграций после замыкания графа удаления подготовки образа.
const runtimeImagePurgeFixtureVersion int64 = 20261206000100

// currentWorkspaceCatalogPinJSON stores the exact disposable catalog and history pins shared with the PostgreSQL harness.
// currentWorkspaceCatalogPinJSON хранит точные отпечатки одноразовой схемы и истории для общей оснастки PostgreSQL.
//
//go:embed testdata/current_workspace_catalog.json
var currentWorkspaceCatalogPinJSON []byte

// queryCurrentWorkspaceHistoryDigest reads the ordered Goose history identity without changing catalogue or owner state.
// queryCurrentWorkspaceHistoryDigest читает отпечаток упорядоченной истории Goose без изменения каталога или состояния владельца.
//
//go:embed testdata/sql/current_workspace_history_digest.sql
var queryCurrentWorkspaceHistoryDigest string

// workspaceCatalogPin binds a supported fixture to its canonical and backup catalogues and the complete ordered migration history.
// workspaceCatalogPin связывает поддерживаемую фикстуру с каноническим и резервным каталогами и полной упорядоченной историей миграций.
type workspaceCatalogPin struct {
	Version             int64  `json:"version"`
	CatalogDigest       string `json:"catalogDigest"`
	BackupCatalogDigest string `json:"backupCatalogDigest"`
	HistoryDigest       string `json:"historyDigest"`
}

// currentWorkspaceCatalogPin validates the immutable fixture before any of its digests can attest a schema.
// currentWorkspaceCatalogPin проверяет неизменяемую фикстуру до использования её отпечатков для доказательства схемы.
func currentWorkspaceCatalogPin(t *testing.T) workspaceCatalogPin {
	t.Helper()
	var pin workspaceCatalogPin
	if err := json.Unmarshal(currentWorkspaceCatalogPinJSON, &pin); err != nil || pin.Version != runtimeImagePurgeFixtureVersion {
		t.Fatal("current workspace catalog fixture is invalid", err)
	}
	for _, digest := range []string{pin.CatalogDigest, pin.BackupCatalogDigest, pin.HistoryDigest} {
		if len(digest) != 64 {
			t.Fatal("current workspace catalog digest length is invalid")
		}
		if _, err := hex.DecodeString(digest); err != nil {
			t.Fatal("current workspace catalog digest is invalid", err)
		}
	}
	return pin
}

// usesWorkspaceReleaseCatalog selects only the two registered fixtures verified through the full catalogue projection.
// usesWorkspaceReleaseCatalog выбирает только две зарегистрированные фикстуры, проверяемые по полному каталогу.
func usesWorkspaceReleaseCatalog(version int64) bool {
	return version == workflowFileProvenanceFixtureVersion || version == runtimeImagePurgeFixtureVersion
}

// matchesWorkspaceReleaseCatalog compares the actual catalogue with its exact historical or current fixture.
// matchesWorkspaceReleaseCatalog сравнивает фактический каталог с его точной исторической или актуальной фикстурой.
func matchesWorkspaceReleaseCatalog(t *testing.T, proof map[string]any, version int64, backup bool) bool {
	t.Helper()
	if version == workflowFileProvenanceFixtureVersion {
		return proof["schemaMatches"] == true
	}
	if version != runtimeImagePurgeFixtureVersion {
		t.Fatal("workspace catalog fixture version is unknown")
	}
	pin := currentWorkspaceCatalogPin(t)
	want := pin.CatalogDigest
	if backup {
		want = pin.BackupCatalogDigest
	}
	catalog, ok := proof["schemaCatalog"].(map[string]any)
	digest, digestOK := catalog["catalogDigest"].(string)
	if !ok || !digestOK || len(digest) != 64 {
		t.Fatal("workspace catalog proof omitted its actual digest")
	}
	if _, err := hex.DecodeString(digest); err != nil {
		t.Fatal("workspace catalog proof digest is invalid", err)
	}
	return digest == want
}

// matchesWorkspaceReleaseHistory checks the full ordered Goose history for the selected disposable release.
// matchesWorkspaceReleaseHistory проверяет полную упорядоченную историю Goose для заданной одноразовой схемы.
func matchesWorkspaceReleaseHistory(t *testing.T, ctx context.Context, conn *pgx.Conn, proof map[string]any, version int64) bool {
	t.Helper()
	if version == workflowFileProvenanceFixtureVersion {
		return proof["historyMatches"] == true
	}
	if version != runtimeImagePurgeFixtureVersion {
		t.Fatal("workspace history fixture version is unknown")
	}
	var actual string
	if err := conn.QueryRow(ctx, queryCurrentWorkspaceHistoryDigest).Scan(&actual); err != nil {
		t.Fatal("read current disposable workspace history", err)
	}
	return actual == currentWorkspaceCatalogPin(t).HistoryDigest
}

// readComponentSchemaProof reads one bounded JSON row from trusted schema-proof SQL on a disposable database.
// readComponentSchemaProof читает одну ограниченную строку JSON доверенной SQL-проверки схемы в одноразовой БД.
func readComponentSchemaProof(ctx context.Context, conn *pgx.Conn, source string) (map[string]any, error) {
	results, err := conn.PgConn().Exec(ctx, source).ReadAll()
	if err != nil {
		return nil, err
	}
	var proof map[string]any
	for _, result := range results {
		if result.Err != nil {
			return nil, result.Err
		}
		if len(result.Rows) == 0 {
			continue
		}
		if proof != nil || len(result.Rows) != 1 || len(result.Rows[0]) != 1 || len(result.Rows[0][0]) > 1<<20 ||
			json.Unmarshal(result.Rows[0][0], &proof) != nil || proof == nil {
			return nil, errors.New("component schema proof has an invalid shape")
		}
	}
	if proof == nil {
		return nil, errors.New("component schema proof omitted its result")
	}
	return proof, nil
}

// assertWorkspaceReleaseCatalog distinguishes the exact historical or current catalogue from an intentional schema mutation.
// assertWorkspaceReleaseCatalog отличает точный исторический или текущий каталог от намеренного изменения схемы.
func assertWorkspaceReleaseCatalog(t *testing.T, ctx context.Context, conn *pgx.Conn, version int64, matches bool) {
	t.Helper()
	source, err := os.ReadFile("../../../../../../../tools/release/workflow-file-provenance-migration-postcondition.sql")
	if err != nil {
		t.Fatal("read exact workspace catalog proof", err)
	}
	proof, err := readComponentSchemaProof(ctx, conn, string(source))
	if err != nil || proof["profile"] != "WORKFLOW_FILE_PROVENANCE_051" ||
		proof["gooseVersion"] != float64(version) ||
		proof["database"] != conn.Config().Database || proof["readOnly"] != "on" ||
		proof["serverVersionNum"] != float64(180003) || proof["backupQualification"] != "NONE" ||
		proof["publicSequenceSafe"] != true || !matchesWorkspaceReleaseHistory(t, ctx, conn, proof, version) {
		t.Fatal("exact workspace catalog proof identity mismatch", err)
	}
	if actual := matchesWorkspaceReleaseCatalog(t, proof, version, false); actual != matches {
		t.Fatalf("workspace catalog match: got %t; want %t", actual, matches)
	}
	if !matches {
		return
	}
	// The catalog fingerprint does not cover reachable role attributes or any purge context rows.
	// Отпечаток каталога не охватывает атрибуты достижимых ролей и строки контекста удаления проекта.
	authoritySQL, err := os.ReadFile("../../../../../../../tools/release/project-purge-authority-migration-postcondition.sql")
	if err != nil {
		t.Fatal("read project purge authority proof", err)
	}
	authority, err := readComponentSchemaProof(ctx, conn, string(authoritySQL))
	if err != nil || authority["database"] != conn.Config().Database || authority["readOnly"] != "on" ||
		authority["gooseVersion"] != float64(version) {
		t.Fatal("project purge authority proof identity mismatch", err)
	}
	for _, field := range []string{"tableOwners", "runtimeRolesUnprivileged", "runtimeRead", "runtimeMutationDenied",
		"runtimeColumnMutationDenied", "runtimeGrantOptionDenied", "publicPrivilegesRevoked", "ownerWrite",
		"authorizationFunction", "contextsEmpty"} {
		if authority[field] != true {
			t.Errorf("workspace project purge authority rejected: %s", field)
		}
	}
}

// readWorkspaceVolumeSchemaProof separates the exact actual volume or restore envelope from its versioned inverse014 projection.
// It executes only shipped read-only metadata SQL against an exact disposable loopback clone, never business fixtures or live credentials.
// readWorkspaceVolumeSchemaProof отделяет exact actual volume либо restore envelope от versioned inverse014 projection.
// Исполняет только поставляемый read-only metadata SQL на exact disposable loopback clone, без business fixtures и live credentials.
func readWorkspaceVolumeSchemaProof(t *testing.T, ctx context.Context, conn *pgx.Conn) (map[string]any, map[string]any) {
	t.Helper()
	config := conn.Config()
	if config.Host != "127.0.0.1" && config.Host != "localhost" || config.Port < 1024 ||
		config.User != "postgres" || !strings.HasPrefix(config.Database, "kodex_assistant_test_") {
		t.Fatal("schema proof requires an isolated loopback clone")
	}
	version := workspaceComponentSchemaVersion(t, ctx, conn)
	profile, filename := "WORKSPACE_VOLUME_SSH_V1", "workspace-volume-ssh-migration-postcondition.sql"
	if version == 20261028000100 {
		profile, filename = "WORKSPACE_RESTORE_V2", "workspace-restore-migration-postcondition.sql"
	}
	if version == 20261029000100 {
		profile, filename = "GITHUB_AUTONOMOUS_PDLC_V1", "github-autonomous-migration-postcondition.sql"
	}
	if version == 20261029000200 {
		profile, filename = "GITHUB_PR_COLLABORATION_V1", "github-pr-migration-postcondition.sql"
	}
	if version == 20261029000300 {
		profile, filename = "GITHUB_PDLC_V1", "workflow-pdlc-migration-postcondition.sql"
	}
	if version == 20261030000100 {
		profile, filename = "WORKFLOW_CONTENT_PAGE_V1", "workflow-content-page-migration-postcondition.sql"
	}
	switch version {
	case 20261105000100:
		profile, filename = "PLATFORM_OIDC_IDENTITY_V1", "platform-oidc-identity-migration-postcondition.sql"
	case 20261106000100:
		profile, filename = "PERSONAL_INTEGRATION_CREDENTIALS_V1", "personal-credentials-migration-postcondition.sql"
	case 20261107000100:
		profile, filename = "JIRA_CREATE_FIELDS_V1", "jira-create-fields-migration-postcondition.sql"
	case 20261108000100:
		profile, filename = "AUTHORITY_PROOF_COUNTER_V1", "authority-proof-counter-migration-postcondition.sql"
	case 20261109000100, 20261110000100, 20261110000200, 20261111000100, 20261111000200, 20261112000100, 20261113000100:
		profile, filename = "WORKSPACE_SCHEMA_REGRESSION_V1", "workspace_schema_regression.sql"
	}
	path := "../../../../../../../tools/release/" + filename
	if version >= 20261109000100 {
		path = "testdata/sql/" + filename
	}
	source, err := os.ReadFile(path)
	if err != nil {
		t.Fatal("read shipped current workspace schema proof")
	}
	actual, err := readComponentSchemaProof(ctx, conn, string(source))
	if err != nil {
		t.Fatal("execute read-only current workspace schema proof", err)
	}
	projection, ok := actual["predecessorProjection"].(map[string]any)
	if !ok || actual["profile"] != profile || actual["readOnly"] != "on" ||
		actual["gooseVersion"] != float64(version) || projection["database"] != config.Database ||
		projection["gooseVersion"] != float64(20261026001400) || projection["reviewQAEvidenceProfile"] != "GITHUB_REVIEW_QA_V1" {
		t.Fatal("actual workspace schema or inverse predecessor identity mismatch")
	}
	return actual, projection
}

// workspaceComponentSchemaVersion selects only a registered actual schema in an already isolated administrator fixture.
// Unknown successors never inherit acceptance from a historical proof or caller-provided version.
// workspaceComponentSchemaVersion выбирает только зарегистрированную actual schema в уже изолированной admin fixture.
// Неизвестный successor не наследует допуск historical proof либо caller-provided version.
func workspaceComponentSchemaVersion(t *testing.T, ctx context.Context, conn *pgx.Conn) int64 {
	t.Helper()
	configuration := conn.Config()
	if (configuration.Host != "127.0.0.1" && configuration.Host != "localhost") || configuration.Port < 1024 ||
		configuration.User != "postgres" || !strings.HasPrefix(configuration.Database, "kodex_assistant_test_") {
		t.Fatal("schema version requires an isolated administrator fixture")
	}
	var version int64
	if err := conn.QueryRow(ctx, "SELECT max(version_id) FROM public.goose_db_version WHERE is_applied").Scan(&version); err != nil {
		t.Fatal("read disposable workspace schema")
	}
	switch version {
	case 20261027000100, 20261028000100, 20261029000100, 20261029000200, 20261029000300, 20261030000100,
		20261105000100, 20261106000100, 20261107000100, 20261108000100, 20261109000100, 20261110000100, 20261110000200, 20261111000100, 20261111000200, 20261112000100, 20261113000100,
		workflowFileProvenanceFixtureVersion, runtimeImagePurgeFixtureVersion:
	default:
		t.Fatal("unregistered disposable workspace schema")
	}
	return version
}

// assertWorkspaceVolumeSchemaCanonical checks the complete actual envelope without substituting inverse graph counts or versions.
// Counterfactual callers inspect their specific false predicate before invoking this canonical-only assertion.
// assertWorkspaceVolumeSchemaCanonical проверяет полный actual envelope без подмены inverse graph counts и versions.
// Counterfactual callers проверяют свой false predicate до этой проверки исключительно canonical schema.
func assertWorkspaceVolumeSchemaCanonical(t *testing.T, actual map[string]any) {
	t.Helper()
	if actual["profile"] == "WORKSPACE_SCHEMA_REGRESSION_V1" {
		nodes, nodeDigest := float64(111), "3eb558fae167872ba6bd17bc68f7a303"
		edges, edgeDigest := float64(306), "19782286a860f9e05cdaad7b6e5f8ef3"
		if actual["gooseVersion"] == float64(20261111000200) || actual["gooseVersion"] == float64(20261112000100) {
			edges, edgeDigest = 308, "d6aa5b9aa21c5e065c3106f2a6119e0f"
		}
		if actual["gooseVersion"] == float64(20261113000100) {
			nodes, nodeDigest, edges, edgeDigest = 112, "97039cc15f63901977000dabe1167d5d", 310, "2f32d3b42715f0a7c905ddc9f6957e71"
		}
		for key, expected := range map[string]any{
			"purgeNodes": nodes, "purgeEdges": edges, "workspacePurgeGuard": true,
			"purgeNodeFingerprint": nodeDigest, "purgeEdgeFingerprint": edgeDigest,
			"sshComposeProfile": "SSH_COMPOSE_V1", "sshColumns": true, "sshConstraints": true,
			"sshFunctions": true, "sshTriggers": true, "sshRuntimeColumns": true,
		} {
			if actual[key] != expected {
				t.Errorf("workspace regression mismatch: field=%s actual=%v expected=%v", key, actual[key], expected)
			}
		}
		return
	}
	nodes, edges := float64(109), float64(303)
	switch actual["profile"] {
	case "AUTHORITY_PROOF_COUNTER_V1", "JIRA_CREATE_FIELDS_V1", "PERSONAL_INTEGRATION_CREDENTIALS_V1", "PLATFORM_OIDC_IDENTITY_V1":
		for _, field := range []string{"restoreCatalog", "githubPRCatalog", "githubAutonomousWrites", "workflowPDLCCatalog", "workflowContentPageCatalog", "platformOIDCCatalog"} {
			if actual[field] != true {
				t.Errorf("actual successor workspace catalog is unconfirmed: field=%s", field)
			}
		}
		if actual["profile"] != "PLATFORM_OIDC_IDENTITY_V1" {
			nodes, edges = 111, 306
			if actual["personalCredentialsCatalog"] != true || actual["purgeNodeFingerprint"] != "3eb558fae167872ba6bd17bc68f7a303" || actual["purgeEdgeFingerprint"] != "19782286a860f9e05cdaad7b6e5f8ef3" {
				t.Error("actual personal credentials catalog or graph is unconfirmed")
			}
		}
		if actual["profile"] == "AUTHORITY_PROOF_COUNTER_V1" && actual["authorityProofCounterCatalog"] != true {
			t.Error("actual authority proof counter catalog is unconfirmed")
		}
	}
	if (actual["profile"] == "WORKSPACE_RESTORE_V2" || actual["profile"] == "GITHUB_AUTONOMOUS_PDLC_V1" || actual["profile"] == "GITHUB_PR_COLLABORATION_V1" || actual["profile"] == "GITHUB_PDLC_V1" || actual["profile"] == "WORKFLOW_CONTENT_PAGE_V1") && actual["restoreCatalog"] != true {
		t.Error("actual workspace restore catalog is unconfirmed")
	}
	if actual["profile"] == "GITHUB_AUTONOMOUS_PDLC_V1" && actual["githubHistoricalCatalog"] != true {
		t.Error("actual GitHub admission catalog is unconfirmed")
	}
	if (actual["profile"] == "GITHUB_PR_COLLABORATION_V1" || actual["profile"] == "GITHUB_PDLC_V1" || actual["profile"] == "WORKFLOW_CONTENT_PAGE_V1") && (actual["githubPRCatalog"] != true || actual["githubAutonomousWrites"] != true) {
		t.Error("actual GitHub PR catalog is unconfirmed")
	}
	if (actual["profile"] == "GITHUB_PDLC_V1" || actual["profile"] == "WORKFLOW_CONTENT_PAGE_V1") && (actual["workflowPDLCCatalog"] != true || actual["workflowPDLCFunctions"] != float64(14)) {
		t.Error("actual PDLC owner catalog is unconfirmed")
	}
	if actual["profile"] == "WORKFLOW_CONTENT_PAGE_V1" && actual["workflowContentPageCatalog"] != true {
		t.Error("actual content page catalog is unconfirmed")
	}
	for key, expected := range map[string]any{
		"purgeNodes": nodes, "purgeEdges": edges, "workspacePurgeGuard": true,
		"workspaceCatalog": true, "checkpointCatalog": true, "volumeCatalog": true,
		"sshComposeProfile": "SSH_COMPOSE_V1", "sshColumns": true, "sshConstraints": true,
		"sshFunctions": true, "sshTriggers": true, "sshRuntimeColumns": true,
	} {
		if actual[key] != expected {
			t.Errorf("actual workspace schema proof mismatch: field=%s", key)
		}
	}
	for _, key := range []string{"purgeNodeFingerprint", "purgeEdgeFingerprint"} {
		value, ok := actual[key].(string)
		decoded, err := hex.DecodeString(value)
		if !ok || err != nil || len(decoded) != 16 {
			t.Errorf("actual workspace graph fingerprint is invalid: field=%s", key)
		}
	}
}
