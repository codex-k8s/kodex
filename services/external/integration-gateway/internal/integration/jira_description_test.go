package integration

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/codex-k8s/kodex/libs/go/integrationpackage"
)

// jiraBeforeTime pins the initial version of a synthetic issue.
// jiraBeforeTime закрепляет исходную версию тестовой задачи.
const jiraBeforeTime = "2026-12-29T11:00:00.000+0400"

// jiraAfterTime represents a later provider revision, independent of the client clock.
// jiraAfterTime обозначает следующую версию провайдера без привязки к часам клиента.
const jiraAfterTime = "2026-12-29T11:03:00.000+0400"

// jiraWikiFixture preserves exact Wiki text including a table, a list and a link.
// jiraWikiFixture сохраняет точную разметку Wiki с таблицей, списком и ссылкой.
const jiraWikiFixture = "h2. Описание\n||Поле||Значение||\n|ссылка|[Документ|https://example.invalid]|\n* Пункт\n"

// jiraDescriptionFixture covers the maximum source and proposal after JSON escaping, preserving ordinary Wiki scenarios.
// jiraDescriptionFixture покрывает максимальные размеры после экранирования JSON и обычные сценарии с разметкой Wiki.
func jiraDescriptionFixture(scenario string) (string, string) {
	if scenario == "lost-empty" {
		return "", jiraWikiFixture
	}
	if scenario == "prepare-overflow" {
		return strings.Repeat("\"", 32768), jiraWikiFixture
	}
	if strings.HasSuffix(scenario, "-large") {
		return strings.Repeat("A&", 16384), strings.Repeat("&", 16384)
	}
	return "body", jiraWikiFixture
}

// jiraDescriptionSession validates real HTTP requests and limits the mock mutation to one description.
// jiraDescriptionSession проверяет настоящие HTTP-запросы и разрешает тестовую запись только одного описания.
func jiraDescriptionSession(t *testing.T, invocation Request, scenario string, writes *int) func(*http.Request) *http.Response {
	t.Helper()
	before, after := jiraDescriptionFixture(scenario)
	return func(r *http.Request) *http.Response {
		t.Helper()
		path := strings.TrimPrefix(r.URL.Path, "/tracker/rest/api/2/")
		if r.Method == http.MethodPut {
			if path != "issue/1" || *writes != 0 {
				t.Fatal("description edit moved or was repeated")
			}
			input := validateAtlassianWireRequest(t, invocation, r)
			var body struct {
				Fields          map[string]string
				HistoryMetadata struct {
					Type      string
					ExtraData map[string]string
				}
			}
			decoder := json.NewDecoder(r.Body)
			decoder.DisallowUnknownFields()
			if decoder.Decode(&body) != nil || decoder.Decode(new(any)) != io.EOF || len(body.Fields) != 1 || body.Fields["description"] != after || body.HistoryMetadata.Type != jiraDescriptionHistoryType || len(body.HistoryMetadata.ExtraData) != 1 || body.HistoryMetadata.ExtraData["effectKey"] != invocation.EffectKey {
				t.Fatal("description changed other fields or content")
			}
			*writes++
			resp := &http.Response{StatusCode: 204, Body: io.NopCloser(strings.NewReader("")), Header: http.Header{}, Request: r}
			validateAtlassianWireResponse(t, input, resp)
			if strings.HasPrefix(scenario, "lost") {
				return nil
			}
			return resp
		}
		if r.Method != http.MethodGet {
			t.Fatal("unapproved Jira method")
		}
		var out any
		switch path {
		case "myself":
			out = map[string]any{"key": "actor-1", "name": "fixture", "displayName": "Fixture", "active": true}
		case "mypermissions":
			if r.URL.Query().Get("issueKey") != "DEMO-1" || len(r.URL.Query()) != 1 {
				t.Fatal("permission proof was not issue scoped")
			}
			out = map[string]any{"permissions": map[string]any{"EDIT_ISSUES": map[string]any{"key": "EDIT_ISSUES", "type": "PROJECT", "havePermission": scenario != "denied"}}}
		case "issue/DEMO-1/editmeta":
			field := map[string]any{"schema": map[string]string{"type": "string", "system": "description"}, "operations": []string{"set"}}
			if scenario == "readonly" {
				field["operations"] = []string{"read"}
			}
			if scenario == "renderer" {
				field["renderer"] = "unknown"
			}
			if scenario == "limit" || scenario == "prepare-limit" {
				field["maxLength"] = 10
			}
			out = map[string]any{"fields": map[string]any{"description": field}}
		case "issue/DEMO-1":
			issue := jiraServerIssueFixture()
			fields := issue["fields"].(map[string]any)
			fields["description"], fields["updated"] = before, jiraBeforeTime
			if scenario == "stale" {
				fields["updated"] = jiraAfterTime
			}
			if scenario == "substitute" {
				fields["description"] = "different"
			}
			if scenario == "foreign" {
				fields["project"] = map[string]string{"key": "OTHER"}
			}
			if scenario == "moved" {
				issue["id"] = "3"
			}
			if *writes != 0 {
				fields["updated"], fields["description"] = jiraAfterTime, after
				if scenario == "mismatch" {
					fields["description"] = "partial"
				}
				if r.URL.Query().Get("expand") == "changelog" && scenario != "missing-marker" {
					item := map[string]any{"field": "description", "fieldtype": "jira", "fromString": before, "toString": after}
					change := map[string]any{
						"author": map[string]string{"key": "actor-1"}, "created": jiraAfterTime, "items": []any{item},
						"historyMetadata": map[string]any{"type": jiraDescriptionHistoryType, "extraData": map[string]string{"effectKey": invocation.EffectKey}},
					}
					log := map[string]any{"startAt": 0, "total": 1, "maxResults": 10, "histories": []any{change}}
					switch scenario {
					case "wrong-actor":
						change["author"] = map[string]string{"key": "actor-2"}
					case "lost-empty":
						item["fromString"] = nil
					case "missing-from":
						delete(item, "fromString")
					case "missing-to":
						delete(item, "toString")
					case "small-page":
						log["maxResults"] = 0
					case "wrong-from":
						item["fromString"] = "another source"
					case "wrong-to":
						item["toString"] = "another result"
					case "later-entry":
						change["created"] = "2026-12-29T11:04:00.000+0400"
					case "partial-page":
						log["total"] = 2
					case "offset":
						log["startAt"] = 1
					case "truncated":
						delete(log, "total")
					case "duplicate":
						log["total"], log["histories"] = 2, []any{change, change}
					case "unrelated-fields":
						change["items"] = []any{item, map[string]string{"field": "summary", "fieldtype": "jira"}}
					}
					issue["changelog"] = log
				}
			}
			out = issue
		default:
			t.Fatalf("unexpected Jira resource %s", path)
		}
		return serverFixtureJSONResponse(t, invocation, r, out)
	}
}

// TestJiraDescriptionUpdate verifies the exact source, edit authority, readback and recovery without another PUT.
// TestJiraDescriptionUpdate сверяет исходник, права редактирования, результат и восстановление без второго PUT.
func TestJiraDescriptionUpdate(t *testing.T) {
	for _, scenario := range []string{"prepare", "prepare-limit", "prepare-large", "prepare-overflow", "success", "success-large", "denied", "readonly", "renderer", "limit", "stale", "substitute", "foreign", "moved", "lost", "mismatch", "missing-marker", "wrong-actor", "wrong-from", "wrong-to", "missing-from", "missing-to", "later-entry", "partial-page", "small-page", "offset", "truncated", "duplicate", "unrelated-fields", "markdown", "no-profile"} {
		t.Run(scenario, func(t *testing.T) {
			adapter := testAdapter(t)
			credential := testCredential(t, adapter, "synthetic-server-token")
			operation := integrationpackage.JiraDescriptionUpdate
			input := atlassianServerInput(operation)
			before, after := jiraDescriptionFixture(scenario)
			hash := sha256.Sum256([]byte(before))
			input["current_description"], input["description_wiki"], input["description_sha256"] = before, after, hex.EncodeToString(hash[:])
			if strings.HasPrefix(scenario, "prepare") {
				operation = "jira.issue.read"
				input = map[string]any{"issue_key": "DEMO-1", "for_description_update": true}
			}
			if scenario == "markdown" {
				input["description_wiki"] = "[Документ](https://example.invalid)"
			}
			req := atlassianServerInvocation(t, adapter, jiraServerDefinition, operation, input, credential)
			req.PersonalCredentialAdmission = true
			req.ResourcePermissionProfile = integrationpackage.CredentialResourcePermissionJiraDescriptionV1
			if strings.HasPrefix(scenario, "prepare") {
				req.ResourcePermissionProfile = integrationpackage.CredentialResourcePermissionJiraObjectReadV1
			}
			if scenario == "no-profile" {
				req.ResourcePermissionProfile = ""
			}
			writes := 0
			send := jiraDescriptionSession(t, req, scenario, &writes)
			adapter.providerHTTPClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				response := send(r)
				if response == nil {
					return nil, context.DeadlineExceeded
				}
				return response, nil
			})}
			switch scenario {
			case "missing-marker", "wrong-actor", "wrong-from", "wrong-to", "missing-from", "missing-to", "later-entry", "partial-page", "small-page", "offset", "truncated", "duplicate", "unrelated-fields":
				writes = 1
				if _, err := adapter.Recover(t.Context(), req); !IsUnknownOutcome(err) || writes != 1 {
					t.Fatal("unproven recovery reported success", err)
				}
				return
			}
			result, err := adapter.Execute(t.Context(), req)
			switch scenario {
			case "prepare", "prepare-limit", "prepare-large":
				providerRef := "jira-description-source:DEMO-1:32767"
				if scenario == "prepare-limit" {
					providerRef = "jira-description-source:DEMO-1:10"
				}
				digest := sha256.Sum256([]byte(result.Summary))
				if err != nil || result.Receipt.ProviderEffectRef != providerRef || len(result.Summary) > maximumResponseBytes || result.Receipt.ResponseDigest != hex.EncodeToString(digest[:]) {
					t.Fatal("read receipt lost its editor limit or exact result digest", err)
				}
				var read map[string]string
				if err != nil || writes != 0 || json.Unmarshal([]byte(result.Summary), &read) != nil || read["description"] != before || read["updated"] != jiraBeforeTime || read["issue_id"] != "1" || read["description_sha256"] != hex.EncodeToString(hash[:]) {
					t.Fatal("read receipt lost exact source", err)
				}
			case "success", "success-large", "lost", "lost-empty":
				if strings.HasPrefix(scenario, "lost") {
					if !IsUnknownOutcome(err) {
						t.Fatal("lost PUT response became a known result", err)
					}
					result, err = adapter.Recover(t.Context(), req)
				}
				if err != nil || result.Receipt.ProviderEffectRef != "jira-description:1" || result.Receipt.EffectKey != req.EffectKey || writes != 1 {
					t.Fatal("update receipt was not bound to the single effect", err)
				}
			case "mismatch":
				if !IsUnknownOutcome(err) || writes != 1 {
					t.Fatal("wrong readback reported success", err)
				}
			default:
				if err == nil || writes != 0 || IsUnknownOutcome(err) {
					t.Fatal("invalid source reached a write or became unknown", err)
				}
			}
		})
	}
}
