package runtimecontract

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestSearchActivityBounds checks reviewed origin variants, URL reduction, missing evidence,
// masked credentials and malformed additions before activity reaches the owner.
// TestSearchActivityBounds проверяет источники пакетов, очистку адресов, отсутствие данных,
// сокрытие реквизитов и отклонение лишних полей перед отправкой события владельцу.
func TestSearchActivityBounds(t *testing.T) {
	grant := RunnerIntegrationGrant{DefinitionKey: "openapi-mcp", DefinitionVersion: "1.0.0", GrantVersion: 1, ConnectionVersion: 2, DefinitionDigest: "c0618006a05e2044c8d041dfe0e2ad42a0a6642b4ba3fa1afef9044b0313c2d5", Risk: "READ", CapabilityKey: searchCapability, Operation: "openapi." + searchCapability}
	q := map[string]any{"q": "Планы на 2026", "language": "ru-RU", "engines": "bing", "pageno": 2, "format": "json", "other": "NEVER"}
	input := map[string]any{"query": q}
	body, _ := json.Marshal(map[string]string{"body_json": `{"results":[{"engine":"bing","url":"https://example.org/news?key=NEVER","title":"NEVER"},{"url":"https://user:NEVER@example.org/"},{"url":"https://example.org/token/NEVER"}],"unresponsive_engines":[["a","NEVER"]]}`})
	fields := SearchActivity(grant, input, string(body), "")
	raw, _ := json.Marshal(fields)
	if fields["resultCount"] != 3 || fields["unresponsiveCount"] != 1 || fields["search"] != q["q"] || fields["engines"] != "bing" || !strings.Contains(string(raw), "https://example.org/news") || strings.Contains(string(raw), "NEVER") {
		t.Fatal("search projection is incomplete or overbroad")
	}
	fields["unexpected"] = "NEVER"
	if ValidSearchActivity(searchCapability, fields) {
		t.Fatal("unknown field accepted")
	}
	grant.DefinitionDigest = "f32b691f0e54742db91b96696f74ddf25612470d794f7ed59368f6973e7159c0"
	for _, query := range []string{"secret NEVER", "login:NEVER", "пароль NEVER", "token=NEVER", "Bearer NEVER", "ghp_NEVER", "NEVER@domain.test"} {
		q["q"] = query
		f := SearchActivity(grant, input, "", "NEVER")
		if f == nil || f["search"] != nil || f["error"] != nil || f["resultCount"] != nil {
			t.Fatal("unsafe or fabricated search projection")
		}
	}
	grant.DefinitionDigest = strings.Repeat("a", 64)
	if SearchActivity(grant, input, "", "") != nil {
		t.Fatal("foreign package projected")
	}
	grant.DefinitionVersion = "1.1.0"
	grant.DefinitionDigest = "ed67ddb5d69378f2997792b572b6042625f1d538e8de657d968b4a6681d6dc29"
	grant.CapabilityKey = readerCapability
	grant.Operation = "openapi." + readerCapability
	input["query"] = map[string]any{"url": "https://example.org/read?token=NEVER", "f": "raw"}
	body, _ = json.Marshal(map[string]string{"body_json": `{"markdown":"NEVER"}`})
	fields = SearchActivity(grant, input, string(body), "")
	raw, _ = json.Marshal(fields)
	if fields["url"] != "https://example.org/read" || fields["bytes"] != 5 || strings.Contains(string(raw), "NEVER") {
		t.Fatal("reader exposed body or query")
	}
	fields["url"] = "https://example.org/read?token=NEVER"
	if ValidSearchActivity(readerCapability, fields) {
		t.Fatal("signed URL accepted")
	}
}

// TestWorkspaceActivityMask preserves argument positions but rejects inline scripts and secrets.
// TestWorkspaceActivityMask сохраняет позиции аргументов и отбрасывает скрипты и реквизиты.
func TestWorkspaceActivityMask(t *testing.T) {
	for _, example := range []string{`["-lc","NEVER"]`, `["--password","NEVER.pdf"]`, `["-pNEVER"]`, `["-H","authorization: NEVER"]`, `["--token=NEVER"]`, `[".env","NEVER"]`} {
		fields := WorkspaceActivityRequest(WorkspaceToolExecute, json.RawMessage(`{"command":"bash","arguments":`+example+`,"directory":"work/.env","timeout_seconds":10}`))
		raw, _ := json.Marshal(fields)
		if !ValidWorkspaceActivity(WorkspaceToolExecute, fields) || fields["directory"] != nil || strings.Contains(string(raw), "NEVER") {
			t.Fatal("sensitive command data in activity")
		}
	}
	if ValidWorkspaceActivity(WorkspaceToolExecute, map[string]any{"argv": []any{"-c", "file.pdf"}}) || ValidWorkspaceActivity(WorkspaceToolRead, map[string]any{"path": "work/../file"}) {
		t.Fatal("unsafe arguments or path accepted")
	}
}

// TestSearchSourceBudget keeps the full normal result page and only a bounded prefix for long addresses.
// TestSearchSourceBudget сохраняет выдачу обычной страницы и ограничивает её начало при длинных адресах.
func TestSearchSourceBudget(t *testing.T) {
	for _, size := range []int{0, 270} {
		fields := map[string]any{"grantVersion": "1", "connectionVersion": "2", "search": "W3C"}
		link := "https://example.org/" + strings.Repeat("data/", size/5)
		row := `{"engine":"bing","url":"` + link + `?key=NEVER"}`
		body := `{"results":[` + strings.Repeat(row+",", 9) + row + `]}`
		appendSearchResponse(fields, searchCapability, body)
		raw, err := json.Marshal(fields)
		if err != nil || len(raw) > searchDetailBudget || !ValidSearchActivity(searchCapability, fields) || strings.Contains(string(raw), "NEVER") || fields["resultCount"] != 10 {
			t.Fatal("invalid search details")
		}
		sources, _ := fields["sources"].([]any)
		if size == 0 && len(sources) != 10 || size > 0 && (len(sources) == 0 || len(sources) >= 10) {
			t.Fatalf("unexpected source count %d for path size %d", len(sources), size)
		}
	}
}
