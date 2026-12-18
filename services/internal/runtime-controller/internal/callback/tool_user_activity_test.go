package callback

import (
	"strings"
	"testing"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
)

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
