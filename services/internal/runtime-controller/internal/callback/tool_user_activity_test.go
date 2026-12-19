package callback

import (
	"strings"
	"testing"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
)

// TestOwnReadHistory retains useful policy and process fields only from the actual response.
// TestOwnReadHistory оставляет сведения о политике и процессе только из фактического ответа.
func TestOwnReadHistory(t *testing.T) {
	for tool, marker := range map[string]string{runtimecontract.WorkspacePolicyTool: "YOLO", runtimecontract.ExecutionSnapshotTool: "OBSERVED"} {
		params := map[string]any{}
		result := map[string]any{
			"command_policy": map[string]any{"mode": "YOLO"}, "maximum_bytes": 1000, "input_digest": "NEVER",
			"image_reference": "NEVER", "provider_process": map[string]any{"status": "OBSERVED", "other": "NEVER"},
		}
		attachUserActivity(runtimecontract.RunnerInput{}, tool, "", params, nil, result, nil, "", 1)
		if len(params) != 0 {
			t.Fatal("premature result")
		}
		attachUserActivity(runtimecontract.RunnerInput{}, tool, "", params, nil, result, nil, "", 2)
		detail, _ := params[runtimecontract.UserActivityKey].(map[string]any)
		response, _ := detail["response"].(string)
		if !runtimecontract.ValidUserActivity(detail, false, false, false) || detail["request"] != "{}" || !strings.Contains(response, marker) || strings.Contains(response, "NEVER") {
			t.Fatalf("invalid own read history for %s", tool)
		}
	}
}

// TestIntegrationCatalogActivity exposes the returned operation keys without connection identities.
// TestIntegrationCatalogActivity проверяет состав ответа без имён подключений и закрытых ссылок.
func TestIntegrationCatalogActivity(t *testing.T) {
	params := make(map[string]any)
	page := map[string]any{"next_offset": 2, "grants": []map[string]any{
		{"capability_key": "web.search", "operation": "search", "risk": "READ", "connection_ref": "NEVER", "connection_name": "NEVER"},
		{"capability_key": "web.crawl", "operation": "crawl", "input_schema": "NEVER", "grant_ref": "NEVER"},
	}}
	attachUserActivity(runtimecontract.RunnerInput{}, "get_integration_catalog", "", params,
		map[string]any{"query": "web", "offset": 0}, page, nil, "", 2)
	detail, _ := params[runtimecontract.UserActivityKey].(map[string]any)
	response, _ := detail["response"].(string)
	request, _ := detail["request"].(string)
	if !runtimecontract.ValidUserActivity(detail, false, false, false) || !strings.Contains(request, "web") || strings.Contains(response, "NEVER") {
		t.Fatal("invalid catalog activity projection")
	}
	for _, field := range []string{"web.search", "web.crawl", "next_offset", "operations"} {
		if !strings.Contains(response, field) {
			t.Errorf("missing catalog result %s", field)
		}
	}
	attachUserActivity(runtimecontract.RunnerInput{}, "get_integration_catalog", "", params,
		map[string]any{"capability_key": "web.search", "connection_ref": "NEVER"}, nil, nil, "", 1)
	detail, _ = params[runtimecontract.UserActivityKey].(map[string]any)
	request, _ = detail["request"].(string)
	if !strings.Contains(request, "web.search") || strings.Contains(request, "NEVER") {
		t.Fatal("invalid catalog selection")
	}
}

// TestPublicWebHistory checks visible document text and links without scripts or credentials.
// TestPublicWebHistory проверяет текст и ссылки документа без скриптов и реквизитов.
func TestPublicWebHistory(t *testing.T) {
	page := publicWebText{MediaType: "text/html", Content: `<!doctype html><title>Страница</title>
	<script>var token = 'NEVER'</script><p>События &amp; материалы</p><p hidden>NEVER</p>
	<form><input value="NEVER"><textarea>NEVER</textarea></form>
	<a href="http://example.org/info?signature=NEVER">Подробности</a>`}
	params := runtimecontract.PublicWebParameters("http://example.org")
	attachUserActivity(runtimecontract.RunnerInput{}, runtimecontract.PublicWebReadTool, "", params, nil, page, nil, "", 2)
	detail := params[runtimecontract.UserActivityKey].(map[string]any)
	if detail["response"] != "Страница\nСобытия & материалы\nПодробности\nhttp://example.org/info" || !runtimecontract.ValidUserActivity(detail, false, false, false) {
		t.Fatal("invalid HTML activity projection")
	}
}

// TestGenericIntegrationHistory covers an ordinary non-search response and its authorization generation.
// TestGenericIntegrationHistory проверяет ответ обычной интеграции и версию разрешения.
func TestGenericIntegrationHistory(t *testing.T) {
	grant := runtimecontract.RunnerIntegrationGrant{Ref: "grt_example", CapabilityKey: "op.sample", ConnectionRef: "icn_sample", Operation: "catalog.lookup", GrantVersion: 2, ConnectionVersion: 3}
	params := map[string]any{"connection_ref": grant.ConnectionRef, "capability_key": grant.CapabilityKey}
	arguments := map[string]any{"input": map[string]any{"query": "notes", "headers": map[string]any{"Authorization": "NEVER"}}}
	result := integrationToolResult{OK: true, state: "SUCCEEDED", Result: `{"body_json":"{\"title\":\"Запись\",\"password\":\"NEVER\"}"}`}
	attachUserActivity(runtimecontract.RunnerInput{IntegrationGrants: []runtimecontract.RunnerIntegrationGrant{grant}}, "invoke_integration", grant.Ref, params, arguments, result, nil, "SUCCEEDED", 2)
	detail := params[runtimecontract.UserActivityKey].(map[string]any)
	request := detail["request"].(string)
	response := detail["response"].(string)
	if !runtimecontract.ValidUserActivity(detail, false, false, true) || !strings.Contains(request, "catalog.lookup") || !strings.Contains(request, "notes") || !strings.Contains(response, "Запись") || strings.Contains(request+response, "NEVER") {
		t.Fatal("invalid integration projection")
	}
}

// TestImageSourceProjection keeps the image address distinct from its source page and excludes incidental data.
// TestImageSourceProjection различает адреса результата и страницы-источника, исключая посторонние данные.
func TestImageSourceProjection(t *testing.T) {
	out := integrationActivityOutput(`{"results":[{"engine":"bing images","url":"https://example.org/page","img_src":"https://example.org/photo.jpg","extra":"NEVER"}]}`, true)
	if !strings.Contains(out, "photo.jpg") || !strings.Contains(out, "/page") || strings.Contains(out, "NEVER") {
		t.Fatal("invalid image projection")
	}
}
