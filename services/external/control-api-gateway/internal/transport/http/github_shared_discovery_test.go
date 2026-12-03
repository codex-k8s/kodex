package httptransport

import (
	"testing"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"google.golang.org/protobuf/types/known/structpb"
)

// TestSharedGitHubDiscoveryProjection checks the real public JSON mapper preserves safe coordinates and rejects a different identity or connection state.
// TestSharedGitHubDiscoveryProjection проверяет сохранение безопасных координат и отказ другой identity либо состояния в публичном JSON.
func TestSharedGitHubDiscoveryProjection(t *testing.T) {
	configuration, err := structpb.NewStruct(map[string]any{"scope_kind": "ALL_ACCESSIBLE", "service_identity": "synthetic-service"})
	if err != nil {
		t.Fatal(err)
	}
	view := &cp.IntegrationConnection{CredentialPolicy: cp.IntegrationCredentialPolicy_INTEGRATION_CREDENTIAL_POLICY_PROJECT_SHARED,
		DefinitionKey: "github", State: cp.ConnectionState_CONNECTION_STATE_CONNECTED, PublicConfiguration: configuration,
		GithubDiscovery: &cp.GitHubRepositoryDiscoveryPage{IdentityId: 7, Login: "synthetic-service", Page: 2,
			Items: []*cp.GitHubDiscoveredRepository{{Id: 17, FullName: "team/repo", OwnerKind: "Organization", CanRead: true}}},
	}
	result, err := messageMap(view)
	if err != nil {
		t.Fatal(err)
	}
	page, ok := result["githubDiscovery"].(map[string]any)
	if !ok || page["page"] != float64(2) || page["nextPage"] != float64(0) {
		t.Fatal("requested discovery page lost its bounded numeric projection")
	}
	view.GithubDiscovery.Login = "wrong-service"
	if _, err := messageMap(view); err == nil {
		t.Fatal("wrong service account page reached public response")
	}
	view.GithubDiscovery.Login = "synthetic-service"
	view.State = cp.ConnectionState_CONNECTION_STATE_TESTING
	if _, err := messageMap(view); err == nil {
		t.Fatal("unconfirmed discovery page reached public response")
	}
}
