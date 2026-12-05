package httptransport

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/services/external/control-api-gateway/internal/transport/http/generated"
)

// TestIntegrationOperationApprovalReadback checks exact ETag and canonical public policies
// through the same response writer used by the new owner command.
// TestIntegrationOperationApprovalReadback проверяет точный ETag и публичные режимы
// тем же формирователем ответа, который обслуживает новую команду владельца.
func TestIntegrationOperationApprovalReadback(t *testing.T) {
	writer := httptest.NewRecorder()
	response := &cp.SetIntegrationOperationApprovalsResponse{Connection: &cp.IntegrationConnection{
		Ref: "int_fixture_minimum", Version: 4, CredentialPolicy: cp.IntegrationCredentialPolicy_INTEGRATION_CREDENTIAL_POLICY_PROJECT_SHARED,
		ApprovalMinimumPolicies: []*cp.IntegrationOperationApprovalMinimum{{
			CapabilityKey: "github.issue.comment.create", Minimum: cp.IntegrationApprovalPolicy_INTEGRATION_APPROVAL_POLICY_HUMAN_SCOPED,
		}},
	}}
	writeRPCResult(writer, http.StatusOK, response, nil, "connection", "")
	var observed generated.IntegrationConnection
	if err := json.Unmarshal(writer.Body.Bytes(), &observed); err != nil {
		t.Fatal(err)
	}
	if writer.Code != http.StatusOK || writer.Header().Get("ETag") != `"4"` ||
		observed.Ref != "int_fixture_minimum" || observed.ApprovalMinimumPolicies == nil ||
		len(*observed.ApprovalMinimumPolicies) != 1 || (*observed.ApprovalMinimumPolicies)[0].Minimum != "HUMAN_SCOPED" {
		t.Fatalf("unexpected operation approval readback: status=%d", writer.Code)
	}
}

// TestIntegrationPublicEnumsAndRiskPreserveAuthorityMeaning checks canonical risk, approval,
// resource kind and origin enums while preserving recipient identity and explicit false fields
// without internal duplicates.
// TestIntegrationPublicEnumsAndRiskPreserveAuthorityMeaning проверяет канонические enum риска,
// согласования, вида ресурса и происхождения с сохранением identity получателя и явных false-полей
// без внутренних дубликатов.
func TestIntegrationPublicEnumsAndRiskPreserveAuthorityMeaning(t *testing.T) {
	for risk, riskName := range map[cp.IntegrationRisk]string{cp.IntegrationRisk_INTEGRATION_RISK_READ: "READ", cp.IntegrationRisk_INTEGRATION_RISK_WRITE: "WRITE", cp.IntegrationRisk_INTEGRATION_RISK_SENSITIVE: "SENSITIVE", cp.IntegrationRisk_INTEGRATION_RISK_DESTRUCTIVE: "DESTRUCTIVE"} {
		for policy, policyName := range map[cp.IntegrationApprovalPolicy]string{cp.IntegrationApprovalPolicy_INTEGRATION_APPROVAL_POLICY_NONE: "NONE", cp.IntegrationApprovalPolicy_INTEGRATION_APPROVAL_POLICY_HUMAN_EACH_EFFECT: "HUMAN_EACH_EFFECT"} {
			for kind, kindName := range cp.IntegrationResourceKind_name {
				if kind == 0 {
					continue
				}
				value, err := messageMap(&cp.IntegrationGrant{Ref: "igr_fixture01", AgentRef: "agt_fixture01", TypedRisk: risk, ApprovalPolicy: policy, ResourceScope: &cp.IntegrationResourceScope{Kind: cp.IntegrationResourceKind(kind)}})
				if err != nil || value["risk"] != riskName || value["approvalPolicy"] != policyName || value["agentRef"] != "agt_fixture01" || value["enabled"] != false {
					t.Fatal("grant risk, approval or recipient changed")
				}
				if _, exists := value["typedRisk"]; exists {
					t.Fatal("internal risk duplicate leaked")
				}
				if value["resourceScope"].(map[string]any)["kind"] != strings.TrimPrefix(kindName, "INTEGRATION_RESOURCE_KIND_") {
					t.Fatal("internal resource kind leaked")
				}
			}
		}
	}
	value, err := messageMap(&cp.IntegrationDefinition{Version: 3, Origin: cp.IntegrationDefinitionOrigin_INTEGRATION_DEFINITION_ORIGIN_SHIPPED})
	if err != nil || value["origin"] != "SHIPPED" || value["available"] != false || value["builtIn"] != false {
		t.Fatal("definition source/readiness changed")
	}
}

// TestIntegrationFieldDisplayTextsAreLiteral checks that generic enum normalization leaves
// translated captions and their canonical option keys intact.
// TestIntegrationFieldDisplayTextsAreLiteral проверяет, что общая нормализация перечислений
// сохраняет переведённые подписи и их канонические ключи вариантов.
func TestIntegrationFieldDisplayTextsAreLiteral(t *testing.T) {
	const literal = "INTEGRATION_APPROVAL_POLICY_HUMAN_SCOPED"
	projection, err := messageMap(&cp.IntegrationConfigurationField{
		Key: "scope_kind", Label: "Scope", ValueType: "TEXT", AllowedValues: []string{literal},
		Localized: map[string]*cp.IntegrationFieldDisplay{
			"ru": {Label: "Область доступа", Help: literal, OptionLabels: map[string]string{literal: "Особый доступ"}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	languages, _ := projection["localized"].(map[string]any)
	ru, _ := languages["ru"].(map[string]any)
	labels, _ := ru["optionLabels"].(map[string]any)
	options, _ := projection["allowedValues"].([]any)
	if len(options) != 1 || options[0] != literal || labels[literal] != "Особый доступ" || ru["help"] != literal {
		t.Fatal("form's display text or canonical option was rewritten")
	}
}

// TestIntegrationRejectsUnknownEnumsAndContradictoryRisk checks that unknown risk, approval,
// resource kind or origin and conflicting typed/legacy risk return bad gateway.
// TestIntegrationRejectsUnknownEnumsAndContradictoryRisk проверяет ответ bad gateway для
// неизвестных риска, согласования, вида ресурса либо происхождения и конфликтующего typed и legacy
// риска.
func TestIntegrationRejectsUnknownEnumsAndContradictoryRisk(t *testing.T) {
	for _, capability := range []*cp.IntegrationCapability{
		{TypedRisk: cp.IntegrationRisk(999)},
		{TypedRisk: cp.IntegrationRisk_INTEGRATION_RISK_WRITE, Risk: "READ"},
		{Risk: "FUTURE_RISK"},
		{ApprovalPolicy: cp.IntegrationApprovalPolicy(999)},
		{ResourceKind: cp.IntegrationResourceKind(999)},
	} {
		w := httptest.NewRecorder()
		writeMessage(w, 200, &cp.ListIntegrationDefinitionsResponse{Definitions: []*cp.IntegrationDefinition{{Version: 3, Capabilities: []*cp.IntegrationCapability{capability}}}}, "", "definitions")
		if w.Code != 502 {
			t.Fatalf("invalid integration contract accepted: %d", w.Code)
		}
	}
	w := httptest.NewRecorder()
	writeMessage(w, 200, &cp.IntegrationDefinition{Version: 3, Origin: cp.IntegrationDefinitionOrigin(999)}, "", "")
	if w.Code != 502 {
		t.Fatal("unknown definition origin accepted")
	}
}

// TestIntegrationOptionalZeroBoundsRemainExplicit checks optional zero minimum/maximum presence
// independently of value, hides internal presence flags and preserves required=false.
// TestIntegrationOptionalZeroBoundsRemainExplicit проверяет наличие необязательных нулевых minimum
// и maximum независимо от значения, скрывает внутренние флаги присутствия и сохраняет
// required=false.
func TestIntegrationOptionalZeroBoundsRemainExplicit(t *testing.T) {
	for _, present := range []bool{false, true} {
		value, err := messageMap(&cp.IntegrationConfigurationField{Key: "limit", ValueType: "INTEGER", HasMinimum: present, HasMaximum: present})
		if err != nil {
			t.Fatal(err)
		}
		for _, key := range []string{"minimum", "maximum"} {
			v, exists := value[key]
			if exists != present || exists && v != float64(0) {
				t.Fatal("optional zero bound lost")
			}
		}
		for _, key := range []string{"hasMinimum", "hasMaximum"} {
			if _, exists := value[key]; exists {
				t.Fatal("internal presence flag leaked")
			}
		}
		if value["required"] != false {
			t.Fatal("optional field became missing boolean")
		}
	}
	value, err := messageMap(&cp.IntegrationConfigurationField{HasMinimum: true, Minimum: -7, HasMaximum: true, Maximum: 21})
	if err != nil || value["minimum"] != float64(-7) || value["maximum"] != float64(21) {
		t.Fatal("numeric bounds changed")
	}
}

// TestIntegrationInputSchemaRequiresExactDigest checks exact schema bytes and SHA-256 projection
// and rejects incomplete pairs, mismatched digests, invalid JSON and oversized schema.
// TestIntegrationInputSchemaRequiresExactDigest проверяет точные байты схемы и проекцию SHA-256 с
// отказом неполным парам, несовпадающим дайджестам, некорректному JSON и чрезмерной схеме.
func TestIntegrationInputSchemaRequiresExactDigest(t *testing.T) {
	schema := `{"type":"object","properties":{"value":{"type":"string"}}}`
	sum := sha256.Sum256([]byte(schema))
	digest := hex.EncodeToString(sum[:])
	for _, invalid := range []string{"", "mismatch", "missing_schema", "missing_digest", "syntax", "oversize"} {
		capability := &cp.IntegrationCapability{InputSchema: schema, InputSchemaSha256: digest}
		switch invalid {
		case "mismatch":
			capability.InputSchemaSha256 = strings.Repeat("0", 64)
		case "missing_schema":
			capability.InputSchema = ""
		case "missing_digest":
			capability.InputSchemaSha256 = ""
		case "syntax":
			capability.InputSchema = "{"
		case "oversize":
			capability.InputSchema = `{"description":"` + strings.Repeat("x", 256<<10) + `"}`
		}
		w := httptest.NewRecorder()
		writeMessage(w, 200, &cp.ListIntegrationDefinitionsResponse{Definitions: []*cp.IntegrationDefinition{{Version: 3, Capabilities: []*cp.IntegrationCapability{capability}}}}, "", "definitions")
		if invalid != "" {
			if w.Code != 502 {
				t.Fatal("invalid schema digest returned")
			}
			continue
		}
		value, err := messageMap(capability)
		if w.Code != 200 || err != nil || value["inputSchema"] != schema || value["inputSchemaSha256"] != digest {
			t.Fatal("canonical schema changed")
		}
	}
}

// TestIntegrationConnectionDoesNotExposeInternalCredentialDescriptor checks public credential
// readiness and hint survive projection while the internal revision and secret storage descriptor
// remain hidden.
// TestIntegrationConnectionDoesNotExposeInternalCredentialDescriptor проверяет сохранение
// публичных готовности и подсказки учётных данных в проекции со скрытием внутреннего описателя
// ревизии и хранения секрета.
func TestIntegrationConnectionDoesNotExposeInternalCredentialDescriptor(t *testing.T) {
	value, err := messageMap(&cp.IntegrationConnection{CredentialPolicy: cp.IntegrationCredentialPolicy_INTEGRATION_CREDENTIAL_POLICY_PROJECT_SHARED, Ref: "conn_fixture01", CredentialsConfigured: true, CredentialsHint: "configured", CredentialRevision: &cp.IntegrationCredentialRevision{Ref: "cred_fixture01", SecretRef: "internal-secret", SecretUid: "internal-uid", SecretResourceVersion: "123", ContentSha256: strings.Repeat("a", 64)}})
	if err != nil || value["credentialsConfigured"] != true || value["credentialsHint"] != "configured" {
		t.Fatal("public credential readiness lost")
	}
	if _, exists := value["credentialRevision"]; exists {
		t.Fatal("internal credential descriptor leaked")
	}
}
