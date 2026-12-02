package integration

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/codex-k8s/kodex/libs/go/integrationpackage"
)

// TestSharedGitHubHealthDiscoversAndVerifiesOnlyAuthenticatedReadMembership uses a fixture transport and projected fake key.
// TestSharedGitHubHealthDiscoversAndVerifiesOnlyAuthenticatedReadMembership использует тестовый транспорт и подставной спроецированный ключ.
func TestSharedGitHubHealthDiscoversAndVerifiesOnlyAuthenticatedReadMembership(t *testing.T) {
	adapter := testAdapter(t)
	credential := testCredential(t, adapter, "synthetic-service-token")
	first := `[{"id":17,"name":"owned","full_name":"synthetic-service/owned","owner":{"id":7,"login":"synthetic-service","type":"User"},"permissions":{"pull":true,"push":false}}]`
	second := `[{"id":37,"name":"shared","full_name":"team/shared","owner":{"id":8,"login":"team","type":"Organization"},"permissions":{"pull":true,"push":false}}]`
	paths := []string{}
	adapter.githubHTTPClient.Transport = roundTripFunc(func(request *http.Request) (*http.Response, error) {
		paths = append(paths, request.URL.Path)
		if request.Method != http.MethodGet || request.URL.Host != "api.github.com" || request.Header.Get("Authorization") == "" {
			t.Fatal("test attempted an unauthenticated or non-read request")
		}
		result := &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}}
		var data string
		switch request.URL.Path {
		case "/user":
			data = `{"id":7,"login":"synthetic-service","email":"omitted@example.invalid"}`
		case "/user/repos":
			if request.URL.Query().Get("affiliation") != "owner,collaborator,organization_member" {
				t.Fatal("test used general public repository discovery")
			}
			switch request.URL.Query().Get("page") {
			case "1":
				data = first
				result.Header.Set("Link", `<https://api.github.com/user/repos?page=2>; rel="next"`)
			case "2":
				data = second
			default:
				t.Fatal("unexpected numeric page")
			}
		default:
			t.Fatal("test queried outside authenticated account catalog")
		}
		result.Body = io.NopCloser(strings.NewReader(data))
		return result, nil
	})
	definition := adapter.definitions["github"]
	request := invocationRequest(t, definition, "github.identity.read", map[string]any{}, credential)
	request.GitHubDiscoveryPage = 2
	request.Configuration["service_identity"] = "synthetic-service"
	_, observation, err := adapter.TestSharedGitHubConnection(t.Context(), request)
	if err != nil || observation.SelectionDigest != "" || observation.Discovery == nil || observation.Discovery.Page != 2 || observation.Discovery.Items[0].FullName != "team/shared" {
		t.Fatalf("shared token did not discover requested organization page: %v", err)
	}
	request.GitHubDiscoveryPage = 0
	request.Configuration["scope_kind"] = "SELECTED"
	const selected = `[{"id":17,"full_name":"synthetic-service/owned"},{"id":37,"full_name":"team/shared"}]`
	request.Configuration["repositories"] = selected
	scope, _ := integrationpackage.ParseGitHubResourceScope(map[string]string{"scope_kind": "SELECTED", "repositories": selected})
	_, observation, err = adapter.TestSharedGitHubConnection(t.Context(), request)
	if err != nil || observation.SelectionDigest != scope.SelectionDigest() || observation.Discovery != nil {
		t.Fatalf("selected scope not independently reverified: %v", err)
	}
	request.Configuration["repositories"] = `[{"id":37,"full_name":"team/renamed"}]`
	_, observation, err = adapter.TestSharedGitHubConnection(t.Context(), request)
	if success, code := Outcome(err); success || code != "INTEGRATION_REQUEST_REJECTED" || observation.SelectionDigest != "" {
		t.Fatal("renamed or foreign selection remained ready")
	}
	request.Configuration["service_identity"] = "different-service"
	before := len(paths)
	_, observation, err = adapter.TestSharedGitHubConnection(t.Context(), request)
	if err == nil || len(paths) != before+1 || paths[before] != "/user" || observation.Discovery != nil {
		t.Fatal("wrong configured service login reached repository discovery")
	}
}
