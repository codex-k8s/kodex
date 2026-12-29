package integration

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/codex-k8s/kodex/libs/go/integrationpackage"
)

// atlassianServerInput supplies only synthetic operation inputs for the complete declared Server/DC surface.
// atlassianServerInput задаёт только synthetic inputs для всей объявленной Server/DC поверхности.
func atlassianServerInput(operation string) map[string]any {
	switch operation {
	case "jira.issue.search":
		return map[string]any{"text": "fixture", "limit": 2}
	case "jira.issue.read", "jira.issue.transition.list":
		return map[string]any{"issue_key": "DEMO-1"}
	case "jira.issue.create":
		return map[string]any{"summary": "Fixture", "description": "body"}
	case "jira.issue.comment.write":
		return map[string]any{"issue_key": "DEMO-1", "body": "Comment"}
	case integrationpackage.JiraDescriptionUpdate:
		digest := sha256.Sum256([]byte("body"))
		return map[string]any{"issue_key": "DEMO-1", "issue_id": "1", "source_receipt_ref": "efr_fixture1", "updated": jiraBeforeTime,
			"current_description": "body", "description_sha256": hex.EncodeToString(digest[:]), "description_wiki": jiraWikiFixture}
	case "jira.issue.comment.list":
		return map[string]any{"issue_key": "DEMO-1", "limit": 2}
	case "jira.issue.comment.read":
		return map[string]any{"issue_key": "DEMO-1", "comment_id": "3"}
	case "jira.issue.transition.apply":
		return map[string]any{"issue_key": "DEMO-1", "transition_id": "11"}
	case "confluence.page.search":
		return map[string]any{"title": "Fixture", "limit": 2}
	case "confluence.page.read":
		return map[string]any{"page_id": "101"}
	case "confluence.page.create":
		return map[string]any{"title": "New fixture", "body": "<p>body</p>"}
	case "confluence.page.update":
		return map[string]any{"page_id": "101", "expected_version": 2, "title": "Updated fixture", "body": "<p>new</p>"}
	case "confluence.page.comment.list":
		return map[string]any{"page_id": "101", "limit": 2}
	case confluenceInlineCreate:
		return map[string]any{"page_id": "101", "expected_version": 2, "original_selection": "old", "body": "Comment <not markup>"}
	case confluenceCommentReply:
		return map[string]any{"page_id": "101", "parent_comment_id": "103", "location": "footer", "body": "Reply <not markup>"}
	case "confluence.page.comment.create":
		return map[string]any{"page_id": "101", "body": "Comment <not markup>"}
	default:
		return map[string]any{}
	}
}

// atlassianServerInvocation reuses inert test lineage and derives new exact package/input/scope pins; it grants no live authority.
// atlassianServerInvocation переиспользует неактивную test lineage и выводит exact package/input/scope pins без live authority.
func atlassianServerInvocation(t *testing.T, adapter *Adapter, key, operation string, input map[string]any, credential *CredentialRevision) Request {
	t.Helper()
	definition := serverDefinitionFixture(t, key)
	definitions := make(map[string]integrationpackage.Package, len(adapter.definitions)+1)
	for name, value := range adapter.definitions {
		definitions[name] = value
	}
	definitions[key], adapter.definitions = definition, definitions
	request := invocationRequest(t, adapter.definitions["jira"], "jira.project.read", map[string]any{}, credential)
	capability, ok := definition.Capability(operation)
	if !ok {
		t.Fatal("missing synthetic Server capability")
	}
	configuration := map[string]string{"base_url": "https://jira.example.invalid", "auth_scheme": "BEARER", "context_path": "/tracker", "project_key": "DEMO", "issue_type": "Task"}
	if operation == integrationpackage.JiraDescriptionUpdate || input["for_description_update"] == true {
		configuration["description_renderer"], configuration["description_limit"] = "WIKI", "32767"
	}
	if key == confluenceServerDefinition {
		configuration = map[string]string{"base_url": "https://confluence.example.invalid", "auth_scheme": "BEARER", "context_path": "/docs", "space_key": "DEMO"}
	}
	scope, err := capability.ResourceScopeValues(configuration)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(scope)
	scopeDigest := sha256.Sum256(raw)
	raw, _ = json.Marshal(input)
	canonical, err := capability.ValidateInput(raw)
	if err != nil {
		t.Fatal(err)
	}
	inputDigest := sha256.Sum256(canonical)
	request.DefinitionPackage, _ = json.Marshal(definition)
	request.DefinitionKey, request.DefinitionVersion, request.DefinitionDigest = key, definition.Metadata.Version, definition.Digest
	request.CapabilityKey, request.Operation, request.Risk, request.ApprovalPolicy = capability.Key, capability.Operation, capability.Risk, capability.ApprovalPolicy
	request.ResourceKind, request.ResourceScope, request.ResourceScopeDigest = capability.ResourceScope.Kind, scope, hex.EncodeToString(scopeDigest[:])
	request.Input, request.InputDigest = input, hex.EncodeToString(inputDigest[:])
	request.Configuration = make(map[string]any)
	for name, value := range configuration {
		request.Configuration[name] = value
	}
	return request
}

// jiraServerIssueFixture is a synthetic v2 issue with explicit project eligibility and plaintext fields.
// jiraServerIssueFixture — synthetic v2 issue с явным проектом и plaintext fields.
func jiraServerIssueFixture() map[string]any {
	return map[string]any{"id": "1", "key": "DEMO-1", "fields": map[string]any{"project": map[string]string{"key": "DEMO"},
		"summary": "Fixture", "description": "body", "status": map[string]string{"name": "Open"}, "labels": []string{}}}
}

// confluenceServerPageFixture uses nested Server space/storage metadata without any Cloud spaceId.
// confluenceServerPageFixture содержит вложенные Server space/storage metadata без Cloud spaceId.
func confluenceServerPageFixture(id, title string, version int) map[string]any {
	return map[string]any{"id": id, "type": "page", "title": title, "status": "current", "space": map[string]string{"key": "DEMO"},
		"version": map[string]int{"number": version}, "ancestors": []any{},
		"body": map[string]any{"storage": map[string]string{"value": "<p>old</p>", "representation": "storage"}}}
}

// atlassianServerResponse validates actual wire routes and write payload shapes before returning synthetic versioned responses.
// atlassianServerResponse проверяет wire routes и write payloads перед synthetic versioned responses.
func atlassianServerResponse(t *testing.T, invocation Request, request *http.Request) *http.Response {
	t.Helper()
	if request.Header.Get("Authorization") != "Bearer synthetic-server-token" {
		t.Fatal("credential binding changed")
	}
	contractRequest := validateAtlassianWireRequest(t, invocation, request)
	var value any
	status := http.StatusOK
	if invocation.DefinitionKey == jiraServerDefinition {
		if request.URL.Host != "jira.example.invalid" || !strings.HasPrefix(request.URL.Path, "/tracker/rest/api/2/") {
			t.Fatalf("wrong Jira Server route: %s", request.URL)
		}
		path := strings.TrimPrefix(request.URL.Path, "/tracker/rest/api/2")
		switch {
		case request.Method == http.MethodGet && path == "/myself":
			value = map[string]string{"key": "synthetic-user", "name": "fixture", "displayName": "Synthetic User"}
		case request.Method == http.MethodGet && path == "/project/DEMO":
			value = map[string]string{"id": "1", "key": "DEMO", "name": "Fixture"}
		case request.Method == http.MethodGet && path == "/issue/DEMO-1":
			value = jiraServerIssueFixture()
		case request.Method == http.MethodGet && path == "/search":
			if request.URL.Query().Get("nextPageToken") != "" || request.URL.Query().Get("startAt") != "0" {
				t.Fatal("Cloud cursor reached Server request")
			}
			issues := []any{jiraServerIssueFixture()}
			if invocation.Operation == "jira.issue.create" {
				issues = []any{}
			}
			value = map[string]any{"startAt": 0, "maxResults": 2, "total": len(issues), "issues": issues}
		case request.Method == http.MethodPost && path == "/issue":
			var payload struct{ Fields map[string]any }
			if json.NewDecoder(request.Body).Decode(&payload) != nil || payload.Fields["description"] != "body" {
				t.Fatal("Server create did not use plaintext description")
			}
			value, status = map[string]string{"id": "2", "key": "DEMO-2"}, http.StatusCreated
		case request.Method == http.MethodPost && path == "/issue/DEMO-1/comment":
			var payload struct{ Body string }
			if json.NewDecoder(request.Body).Decode(&payload) != nil || !strings.HasPrefix(payload.Body, "Comment\n\n[kodex-effect:") {
				t.Fatal("Server comment body/effect changed")
			}
			value, status = map[string]string{"id": "3"}, http.StatusCreated
		case request.Method == http.MethodGet && path == "/issue/DEMO-1/comment":
			value = map[string]any{"startAt": 0, "maxResults": 2, "total": 3, "comments": []any{jiraServerCommentFixture("3")}}
		case request.Method == http.MethodGet && path == "/issue/DEMO-1/comment/3":
			value = jiraServerCommentFixture("3")
		case request.Method == http.MethodGet && path == "/issue/DEMO-1/transitions":
			value = map[string]any{"transitions": []any{map[string]any{"id": "11", "name": "Close", "fields": map[string]any{}}}}
		case request.Method == http.MethodPost && path == "/issue/DEMO-1/transitions":
			var payload struct{ Transition struct{ ID string } }
			if json.NewDecoder(request.Body).Decode(&payload) != nil || payload.Transition.ID != "11" {
				t.Fatal("transition ID changed")
			}
			status = http.StatusNoContent
		default:
			t.Fatalf("unsupported Jira Server call: %s %s", request.Method, path)
		}
	} else {
		if request.URL.Host != "confluence.example.invalid" || !strings.HasPrefix(request.URL.Path, "/docs/rest/api/") &&
			invocation.Operation != confluenceCommentReply && !(invocation.Operation == confluenceInlineCreate && request.URL.Path == "/docs/rest/inlinecomments/1.0/comments") {
			t.Fatalf("wrong Confluence Server route: %s", request.URL)
		}
		path := strings.TrimPrefix(request.URL.Path, "/docs/rest/api")
		switch {
		case request.Method == http.MethodGet && path == "/user/current":
			value = map[string]string{"type": "known", "userKey": "synthetic-user", "username": "fixture", "displayName": "Synthetic User"}
		case request.Method == http.MethodGet && path == "/space/DEMO":
			value = map[string]any{"id": 42, "key": "DEMO", "name": "Fixture"}
		case request.Method == http.MethodGet && path == "/content/101":
			value = confluenceServerPageFixture("101", "Fixture", 2)
		case request.Method == http.MethodGet && path == "/content/103" && invocation.Operation == confluenceCommentReply:
			comment := confluenceServerCommentFixture("103", "101", "<p>Existing</p>")
			if invocation.Input["location"] == "inline" {
				comment["extensions"] = map[string]any{"location": "inline", "inlineProperties": map[string]string{"originalSelection": "old", "markerRef": "fixture-marker"}}
			}
			value = comment
		case request.Method == http.MethodPost && path == "/docs/rest/tinymce/1/content/101/comments/103/comment":
			if request.ParseForm() != nil || request.PostForm.Get("html") != "<p>Reply &lt;not markup&gt;</p>" || request.PostForm.Get("watch") != "false" || request.PostForm.Get("uuid") == "" {
				t.Fatal("footer reply lost escaped body or form metadata")
			}
			value = map[string]int{"id": 105, "parentId": 103}
		case request.Method == http.MethodPost && path == "/docs/rest/inlinecomments/1.0/comments/103/replies":
			var reply struct{ Body, CommentID string }
			if request.URL.Query().Get("containerId") != "101" || json.NewDecoder(request.Body).Decode(&reply) != nil || reply.CommentID != "103" || reply.Body != "<p>Reply &lt;not markup&gt;</p>" {
				t.Fatal("inline reply lost exact thread or escaped body")
			}
			value = map[string]int{"id": 105}
		case request.Method == http.MethodGet && path == "/docs/rest/inlinecomments/1.0/comments/replies/105/commentId":
			value = 103
		case request.Method == http.MethodGet && path == "/content/105" && invocation.Operation == confluenceCommentReply:
			value = confluenceServerCommentFixture("105", "101", "<p>Reply &lt;not markup&gt;</p>")
		case request.Method == http.MethodPost && path == "/docs/rest/inlinecomments/1.0/comments":
			var payload struct {
				ContainerID, ContainerVersion, Body, OriginalSelection string
				NumMatches, MatchIndex                                 int
			}
			if json.NewDecoder(request.Body).Decode(&payload) != nil || payload.ContainerID != "101" || payload.ContainerVersion != "2" ||
				payload.OriginalSelection != "old" || payload.NumMatches != 1 || payload.MatchIndex != 0 || payload.Body != "<p>Comment &lt;not markup&gt;</p>" {
				t.Fatal("inline POST lost version, unique text or escaped body")
			}
			value = map[string]any{"id": "104", "markerRef": "fixture-marker"}
		case request.Method == http.MethodGet && path == "/content/104" && invocation.Operation == confluenceInlineCreate:
			comment := confluenceServerCommentFixture("104", "101", "<p>Comment &lt;not markup&gt;</p>")
			comment["extensions"] = map[string]any{"location": "inline", "inlineProperties": map[string]string{"originalSelection": "old", "markerRef": "fixture-marker"}}
			value = comment
		case request.Method == http.MethodGet && path == "/content/101/child/comment":
			value = map[string]any{"start": 0, "limit": 2, "size": 1,
				"results": []any{confluenceServerCommentFixture("103", "101", "<p>Existing</p>")}}
		case request.Method == http.MethodGet && path == "/content":
			if request.URL.Query().Get("spaceKey") != "DEMO" || request.URL.Query().Get("start") != "0" {
				t.Fatal("Server search lost space/offset")
			}
			pages := []any{confluenceServerPageFixture("101", "Fixture", 2)}
			if invocation.Operation == "confluence.page.create" {
				pages = []any{}
			}
			value = map[string]any{"start": 0, "limit": 2, "size": len(pages), "results": pages, "_links": map[string]any{}}
		case request.Method == http.MethodPost && path == "/content" && invocation.Operation == "confluence.page.comment.create":
			var payload confluenceServerComment
			if json.NewDecoder(request.Body).Decode(&payload) != nil || payload.Type != "comment" || payload.Container.ID != "101" || payload.Container.Type != "page" ||
				payload.Body.Storage.Representation != "storage" || payload.Body.Storage.Value != "<p>Comment &lt;not markup&gt;</p>\n"+confluenceServerMarker(invocation) {
				t.Fatal("Server comment lost its exact parent, escaped text or effect marker")
			}
			value, status = confluenceServerCommentFixture("104", "101", payload.Body.Storage.Value), http.StatusCreated
		case request.Method == http.MethodPost && path == "/content", request.Method == http.MethodPut && path == "/content/101":
			var payload confluenceServerPage
			if json.NewDecoder(request.Body).Decode(&payload) != nil || payload.Type != "page" || payload.Body.Storage.Representation != "storage" ||
				!strings.HasSuffix(payload.Body.Storage.Value, "\n"+confluenceServerMarker(invocation)) {
				t.Fatal("Server write did not use nested storage/effect marker")
			}
			if request.Method == http.MethodPost {
				if payload.Space.Key != "DEMO" {
					t.Fatal("create lost space")
				}
				value, status = confluenceServerPageFixture("102", "New fixture", 1), http.StatusCreated
			} else {
				if payload.Version.Number != 3 {
					t.Fatal("update lost next version")
				}
				value = confluenceServerPageFixture("101", "Updated fixture", 3)
			}
		default:
			t.Fatalf("unsupported Confluence Server call: %s %s", request.Method, path)
		}
	}
	raw, _ := json.Marshal(value)
	if status == http.StatusNoContent {
		raw = nil
	}
	response := &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(string(raw))), Request: request}
	validateAtlassianWireResponse(t, contractRequest, response)
	return response
}

// atlassianServerSession keeps the synthetic inline marker across the write and its readback.
// atlassianServerSession сохраняет синтетический маркер между записью и контрольным чтением.
func atlassianServerSession(t *testing.T, invocation Request) func(*http.Request) *http.Response {
	t.Helper()
	if invocation.Operation == integrationpackage.JiraDescriptionUpdate {
		return jiraDescriptionSession(t, invocation, "success", new(int))
	}
	inlineWritten := false
	return func(r *http.Request) *http.Response {
		response := atlassianServerResponse(t, invocation, r)
		if invocation.Operation != confluenceInlineCreate {
			return response
		}
		if r.Method == http.MethodPost {
			inlineWritten = true
		}
		if !inlineWritten || r.URL.Path != "/docs/rest/api/content/101" {
			return response
		}
		_ = response.Body.Close()
		page := confluenceServerPageFixture("101", "Fixture", 2)
		page["body"] = map[string]any{"storage": map[string]string{
			"value": `<p><ac:inline-comment-marker ac:ref="fixture-marker">old</ac:inline-comment-marker></p>`, "representation": "storage"}}
		updated, _ := json.Marshal(page)
		response.Body = io.NopCloser(strings.NewReader(string(updated)))
		return response
	}
}

// jiraServerCommentFixture carries synthetic provider attribution that the ordinary tool result must omit.
// jiraServerCommentFixture содержит синтетические данные автора, которые исключаются из обычного ответа инструмента.
func jiraServerCommentFixture(id string) map[string]any {
	return map[string]any{"id": id, "body": "Fixture body", "author": map[string]string{"key": "synthetic-author"},
		"updateAuthor": map[string]string{"key": "synthetic-author"}}
}

// confluenceServerCommentFixture represents one synthetic Server/DC footer comment and its exact page container.
// confluenceServerCommentFixture представляет синтетический комментарий Server/DC и его точный контейнер-страницу.
func confluenceServerCommentFixture(id, pageID, storage string) map[string]any {
	return map[string]any{"id": id, "type": "comment", "status": "current",
		"container": map[string]string{"id": pageID, "type": "page"}, "version": map[string]int{"number": 1},
		"body": map[string]any{"storage": map[string]string{"value": storage, "representation": "storage"}}}
}

// testAtlassianServerCapabilities executes every advertised operation through normal package/scope/credential validation.
// testAtlassianServerCapabilities исполняет каждую объявленную операцию через штатные package/scope/credential проверки.
func testAtlassianServerCapabilities(t *testing.T, key string) {
	t.Helper()
	definition := serverDefinitionFixture(t, key)
	for _, capability := range definition.Spec.Capabilities {
		t.Run(capability.Key, func(t *testing.T) {
			adapter := testAdapter(t)
			credential := testCredential(t, adapter, "synthetic-server-token")
			request := atlassianServerInvocation(t, adapter, key, capability.Key, atlassianServerInput(capability.Key), credential)
			mutations := 0
			respond := atlassianServerSession(t, request)
			adapter.providerHTTPClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				if r.Method != http.MethodGet {
					mutations++
				}
				return respond(r), nil
			})}
			result, err := adapter.Execute(t.Context(), request)
			if err != nil || result.Receipt.ProviderEffectRef == "" {
				t.Fatalf("Server operation failed: %v", err)
			}
			if capability.Risk == "READ" && mutations != 0 || capability.Risk != "READ" && mutations != 1 {
				t.Fatalf("wrong effect count: %d", mutations)
			}
		})
	}
}

// TestAtlassianServerAllDeclaredOperations covers both new surfaces independently of generated-registry activation.
// TestAtlassianServerAllDeclaredOperations проверяет обе поверхности независимо от активации generated registry.
func TestAtlassianServerAllDeclaredOperations(t *testing.T) {
	for _, key := range []string{jiraServerDefinition, confluenceServerDefinition} {
		t.Run(key, func(t *testing.T) { testAtlassianServerCapabilities(t, key) })
	}
}

// TestConfluenceServerListsSpaceWithoutTitle verifies that the configured space is mandatory while a title is optional.
// TestConfluenceServerListsSpaceWithoutTitle проверяет обязательную область пространства при отсутствии фильтра заголовка.
func TestConfluenceServerListsSpaceWithoutTitle(t *testing.T) {
	adapter := testAdapter(t)
	credential := testCredential(t, adapter, "synthetic-server-token")
	operation := "confluence.page.search"
	request := atlassianServerInvocation(t, adapter, confluenceServerDefinition, operation, map[string]any{"limit": 2}, credential)
	adapter.providerHTTPClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		query := r.URL.Query()
		if query.Has("title") || query.Get("spaceKey") != "DEMO" || query.Get("type") != "page" || query.Get("status") != "current" {
			t.Fatalf("unexpected space selectors: %v", query)
		}
		return atlassianServerResponse(t, request, r), nil
	})}
	if _, err := adapter.Execute(t.Context(), request); err != nil {
		t.Fatal(err)
	}
}
