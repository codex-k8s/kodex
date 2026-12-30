package callback

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// TestIntegrationCatalogIsPagedAndBoundToExactGrant checks twenty synthetic grants
// yield bounded index/final pages, expose a schema only on exact grant or exact pair
// selection and reject malformed/mixed/unavailable selectors with InvalidArgument.
// It does not contact an integration or verify a live grant receipt.
// TestIntegrationCatalogIsPagedAndBoundToExactGrant проверяет bounded index/final pages
// двадцати synthetic grants,выдачу schema лишь exact grant/pair selection и отказ
// malformed/mixed/unavailable selectors с InvalidArgument. Integration не вызывается,
// live grant receipt не проверяется.
func TestIntegrationCatalogIsPagedAndBoundToExactGrant(t *testing.T) {
	input := runtimecontract.RunnerInput{}
	for index := range 20 {
		input.IntegrationGrants = append(input.IntegrationGrants, runtimecontract.RunnerIntegrationGrant{
			Ref:          fmt.Sprintf("igr_%08d", index),
			GrantVersion: 1, ConnectionVersion: 1, ApprovalPolicy: "NONE",
			ConnectionRef: fmt.Sprintf("int_%08d", index), ConnectionName: fmt.Sprintf("Connection %02d", index),
			DefinitionKey: "test", DefinitionVersion: "1.0.0", DefinitionDigest: strings.Repeat("a", 64),
			CapabilityKey: "test.read", CapabilityName: "Read", CapabilityDescription: "Read test data",
			Operation: "READ", Risk: "READ", InputSchemaSHA256: strings.Repeat("b", 64),
			InputSchema: `{"type":"object","additionalProperties":false,"properties":{"id":{"type":"string"}}}`,
		})
	}
	listed, err := integrationCatalog(input, map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	first := listed.(map[string]any)
	if len(first["grants"].([]map[string]any)) != maximumIntegrationCatalogPage || first["next_offset"] != maximumIntegrationCatalogPage {
		t.Fatalf("integration catalog first page is invalid: %#v", first)
	}
	if _, exposed := first["grants"].([]map[string]any)[0]["input_schema"]; exposed {
		t.Fatal("integration index exposed a full input schema")
	}
	page, err := integrationCatalog(input, map[string]any{"offset": float64(16)})
	if err != nil || len(page.(map[string]any)["grants"].([]map[string]any)) != 4 {
		t.Fatalf("integration catalog last page is invalid: %v", err)
	}
	selected, err := integrationCatalog(input, map[string]any{"grant_ref": "igr_00000003"})
	if err != nil || len(selected.(map[string]any)["grants"].([]map[string]any)) != 1 ||
		selected.(map[string]any)["grants"].([]map[string]any)[0]["input_schema"] == nil ||
		selected.(map[string]any)["grants"].([]map[string]any)[0]["grant_ref"] != "igr_00000003" {
		t.Fatalf("exact integration schema is unavailable: %v", err)
	}
	if _, err := integrationCatalog(input, map[string]any{"connection_ref": "int_00000003", "capability_key": "test.read"}); err != nil {
		t.Fatalf("legacy exact selection stopped working: %v", err)
	}
	for _, invalid := range []map[string]any{
		{"grant_ref": "igr_missing"}, {"grant_ref": "igr_00000003", "offset": 0},
		{"grant_ref": "igr_00000003", "connection_ref": "int_00000003", "capability_key": "test.read"},
		{"connection_ref": "int_00000003"}, {"connection_ref": "int_00000003", "capability_key": "other"},
		{"connection_ref": 123, "capability_key": "test.read"}, {"offset": 257}, {"offset": 1.5},
		{"connection_ref": "int_00000003", "capability_key": "test.read", "offset": 1},
		{"connection_ref": "int_00000003", "capability_key": "test.read", "offset": 0},
		{"connection_ref": "int_00000003", "capability_key": "test.read", "query": ""},
		{"query": strings.Repeat("x", 81)}, {"other": "untrusted"},
	} {
		if _, err := integrationCatalog(input, invalid); err == nil || status.Code(err) != codes.InvalidArgument {
			t.Fatalf("integration catalog accepted invalid selection: %#v", invalid)
		}
	}
	if _, err := integrationCatalog(runtimecontract.RunnerInput{}, nil); err == nil {
		t.Fatal("integration catalog accepted a runtime without grants")
	}
}

// TestIntegrationCatalogSchemaSeparatesSearchAndExactSelection checks the closed
// input advertises exactly three disjoint index/grant/pair branches.
// TestIntegrationCatalogSchemaSeparatesSearchAndExactSelection проверяет closed input
// с ровно тремя отдельными index/grant/pair branches.
func TestIntegrationCatalogSchemaSeparatesSearchAndExactSelection(t *testing.T) {
	schema := integrationCatalogTool()["inputSchema"].(map[string]any)
	branches, ok := schema["oneOf"].([]map[string]any)
	if !ok || len(branches) != 3 || schema["additionalProperties"] != false {
		t.Fatalf("integration catalog schema does not separate call modes: %#v", schema)
	}
}

// TestIntegrationToolListDoesNotEmbedGrantSchemas checks compact tools/list omits
// private schema markers and safe catalog activity logs no query or invocation grant.
// TestIntegrationToolListDoesNotEmbedGrantSchemas проверяет compact tools/list без
// private schema markers и safe catalog activity без query/invocation grant.
func TestIntegrationToolListDoesNotEmbedGrantSchemas(t *testing.T) {
	input := runtimecontract.RunnerInput{IntegrationGrants: []runtimecontract.RunnerIntegrationGrant{{
		GrantVersion: 1, ConnectionVersion: 1, ApprovalPolicy: "NONE", ConnectionRef: "int_12345678", CapabilityKey: "test.read", InputSchema: `{"type":"object","additionalProperties":false,"properties":{"secret-marker":{"type":"string"}}}`,
	}}}
	encoded, err := json.Marshal(tools(input))
	if err != nil || strings.Contains(string(encoded), "secret-marker") || len(encoded) > 6000 {
		t.Fatalf("integration tools/list leaked a grant schema: bytes=%d err=%v", len(encoded), err)
	}
	parameters, capability, grant, ok := safeToolCallParameters(input, "get_integration_catalog", map[string]any{"query": "secret-marker"})
	if !ok || len(parameters) != 0 || capability != "platform.integration.catalog" || grant != "" {
		t.Fatal("integration discovery leaked input or gained invocation authority")
	}
}

// TestWorkspaceGitVisibility excludes private transfers from discovery and activity but keeps the original grant for trusted requests.
// TestWorkspaceGitVisibility исключает передачу пакета из каталога и истории, сохраняя разрешение для внутреннего вызова.
func TestWorkspaceGitVisibility(t *testing.T) {
	for _, op := range []string{"github.git.fetch", "github.git.push", "github.git.propose", "gitlab.git.fetch", "gitlab.git.push", "gitlab.git.propose"} {
		grant := runtimecontract.RunnerIntegrationGrant{Ref: "grt_git", CapabilityKey: op, ConnectionRef: "icn_git", Operation: op, GrantVersion: 2, ConnectionVersion: 3, InputSchema: "{}"}
		input := runtimecontract.RunnerInput{IntegrationGrants: []runtimecontract.RunnerIntegrationGrant{grant, {Ref: "grt_read", CapabilityKey: "github.issue.read", Operation: "github.issue.read"}}}
		out, err := integrationCatalog(input, map[string]any{})
		if err != nil {
			t.Fatal(err)
		}
		rows := out.(map[string]any)["grants"].([]map[string]any)
		if len(rows) != 1 || rows[0]["grant_ref"] != "grt_read" {
			t.Fatal("wrong catalog")
		}
		for _, selector := range []map[string]any{{"grant_ref": grant.Ref}, {"connection_ref": grant.ConnectionRef, "capability_key": op}} {
			if _, err := integrationCatalog(input, selector); err == nil {
				t.Fatal("reserved transfer visible")
			}
		}
		params := map[string]any{"connection_ref": grant.ConnectionRef, "capability_key": op}
		args := map[string]any{"grant_ref": grant.Ref, "input": map[string]any{"branch": "kodex/cart", "bundle_base64": "PRIVATE"}}
		if _, ok := integrationGrantForCall(input, args); !ok {
			t.Fatal("lost workspace grant")
		}
		value := integrationToolResult{OK: true, state: "SUCCEEDED", Result: `{"head_sha":"exact-head","bundle_base64":"PRIVATE"}`}
		attachUserActivity(input, "invoke_integration", grant.Ref, params, args, value, nil, "SUCCEEDED", 2)
		raw, _ := json.Marshal(params)
		if strings.Contains(string(raw), "PRIVATE") || !strings.Contains(string(raw), "kodex/cart") || !strings.Contains(string(raw), "exact-head") {
			t.Fatal("invalid git activity")
		}
	}
}
