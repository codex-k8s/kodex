package platform

import (
	"testing"

	"github.com/codex-k8s/kodex/libs/go/integrationpackage"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/query"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// selectedGitHub completes both discovery and selection validation on the current service connection before any SRE grants.
// selectedGitHub проходит обнаружение репозитория и проверку выбора на текущем служебном подключении до выдачи разрешений SRE.
func (f *sshComposeComponentFixture) selectedGitHub(t *testing.T, sre string) entity.IntegrationConnection {
	t.Helper()
	actor := f.owner
	execute := newComponentCommandExecutor(t, f.ctx, f.service, "ssh-scope-")
	actor.Permission = "platform.command.integrations.create"
	c := execute(command.CreateConnection, actor, "create", nil, command.ConnectionInput{DefinitionKey: "github", Name: "SSH immutable source", CredentialPolicy: entity.IntegrationCredentialProjectShared, PublicConfiguration: map[string]any{"scope_kind": "ALL_ACCESSIBLE", "service_identity": "synthetic-service"}}).Connection
	actor.Permission = "platform.command.integrations.configure-credential"
	cfg, err := f.service.ConfigureIntegrationCredential(f.ctx, actor, value.Mutation{IdempotencyKey: "ssh-service-fixture", ExpectedVersion: &c.Version}, c.Ref, []byte("synthetic-access"))
	if err != nil {
		t.Fatal(err)
	}
	c = &cfg
	verify := func(key string, page *integrationpackage.GitHubDiscoveryPage, digest string) {
		t.Helper()
		actor.Permission = "platform.command.integrations.test"
		test := command.ConnectionInput{Ref: c.Ref}
		if page != nil {
			test.GitHubDiscoveryPage = 1
		}
		execute(command.TestConnection, actor, key, &c.Version, test)
		worker := f.principal(t, "integration-gateway", "platform.runtime.integration-tests.claim")
		claims, err := f.service.ClaimIntegrationConnectionTests(f.ctx, worker, "ssh-github-fixture", 1)
		if err != nil || len(claims) != 1 || stringMap(claims[0], "connectionRef") != c.Ref {
			t.Fatal("missing service profile test claim", err)
		}
		claim := claims[0]
		worker.Permission = "platform.runtime.integration-tests.complete"
		c = execute(command.CompleteConnectionTest, worker, key+"-complete", nil, command.IntegrationConnectionTestInput{TestRef: stringMap(claim, "testRef"), LeaseRef: stringMap(claim, "leaseRef"), Fence: stringMap(claim, "fence"), Generation: runtimeRevisionMapInt64(claim, "generation"), Success: true, GitHubDiscovery: page, GitHubSelectionDigest: digest}).Connection
		if c.State != "CONNECTED" {
			t.Fatal("service scope was not verified")
		}
	}
	verify("discover", &integrationpackage.GitHubDiscoveryPage{IdentityID: 11, Login: "synthetic-service", Page: 1, Items: []integrationpackage.GitHubDiscoveredRepository{{ID: 17, FullName: "example/project", OwnerKind: "Organization", CanRead: true}}}, "")
	const selected = `[{"id":17,"full_name":"example/project"}]`
	actor.Permission = "platform.command.integrations.update"
	c = execute(command.UpdateConnection, actor, "select", &c.Version, command.ConnectionInput{Ref: c.Ref, Name: c.Name, PublicConfiguration: map[string]any{"scope_kind": "SELECTED", "repositories": selected, "service_identity": "synthetic-service"}}).Connection
	scope, err := integrationpackage.ParseGitHubResourceScope(map[string]string{"scope_kind": "SELECTED", "repositories": selected})
	if err != nil {
		t.Fatal(err)
	}
	verify("confirm", nil, scope.SelectionDigest())
	candidates, err := f.service.ListIntegrationGrantCapabilityCandidates(f.ctx, f.owner, query.IntegrationCandidates{
		Purpose: "GRANT", Context: query.IntegrationCandidateContext{ConnectionRef: c.Ref, ProjectRef: f.projectRef, RecipientKind: "AGENT", RecipientRef: sre},
		Filter: query.Filter{Page: query.Page{Size: 100}},
	})
	if err != nil {
		t.Fatal("cannot read source grant candidates", err)
	}
	for _, key := range []string{"github.commit.read", "github.repository.content.list", "github.repository.content.read"} {
		found := false
		for _, item := range candidates.Items {
			if item.Capability.Key == key && item.Grantable && item.Pins.ConnectionVersion == c.Version && item.Capability.ApprovalPolicy == "NONE" &&
				item.ResourceScope["scope_kind"] == "SELECTED" && item.ResourceScope["repositories"] == selected {
				found = true
			}
		}
		if !found {
			t.Fatal("selected source is absent from the SRE grant catalog", key)
		}
	}

	return *c
}

// TestSSHComposeGitHubSelection rejects changes in the owner configuration, sealed invocation scope or stored repository coordinates.
// TestSSHComposeGitHubSelection отклоняет изменения настроек владельца, сохранённой области вызова или координат репозитория.
func TestSSHComposeGitHubSelection(t *testing.T) {
	definitions, err := integrationpackage.LoadShipped()
	if err != nil {
		t.Fatal(err)
	}
	const repo = "example/project"
	const selected = `[{"id":17,"full_name":"example/project"}]`
	for _, change := range []string{"valid", "login", "all", "multiple", "scope", "id", "name", "kind", "legacy", "target"} {
		t.Run(change, func(t *testing.T) {
			config := map[string]string{"scope_kind": "SELECTED", "repositories": selected, "service_identity": "synthetic-service"}
			scope := map[string]string{"scope_kind": "SELECTED", "repositories": selected}
			bounded := map[string]any{"repository_id": 17, "repository_full_name": repo}
			kind, target := "GITHUB_SCOPE", repo
			switch change {
			case "login":
				delete(config, "service_identity")
			case "all":
				config["scope_kind"], scope["scope_kind"] = "ALL_ACCESSIBLE", "ALL_ACCESSIBLE"
				delete(config, "repositories")
				delete(scope, "repositories")
			case "multiple":
				config["repositories"] = `[{"id":17,"full_name":"example/project"},{"id":18,"full_name":"example/other"}]`
				scope["repositories"] = config["repositories"]
			case "scope":
				scope["repositories"] = `[{"id":18,"full_name":"example/project"}]`
			case "id":
				bounded["repository_id"] = 18
			case "name":
				bounded["repository_full_name"] = "example/other"
			case "kind":
				kind = "GITHUB_REPOSITORY"
			case "legacy":
				config = map[string]string{"owner": "example", "repository": "project"}
			case "target":
				target = "example/other"
			}
			pin, err := sshComposeGitHubSelection(definitions["github"], 3, target, kind, asJSON(config), asJSON(scope), asJSON(bounded))
			if change == "valid" {
				if err != nil || pin == nil || pin.RepositoryID != 17 || pin.ServiceIdentity != "synthetic-service" || pin.ConnectionVersion != 3 {
					t.Fatal("valid selected repository was not pinned", err)
				}
			} else if err == nil || pin != nil {
				t.Fatal("unconfirmed GitHub selection was accepted")
			}
		})
	}
}
