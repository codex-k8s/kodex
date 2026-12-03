package platform

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/libs/go/integrationpackage"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	platformservice "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// TestSharedGitHubScopeComponent exercises owner test paging, administrator and connection isolation, selection, and closed readiness through disposable PostgreSQL.
// TestSharedGitHubScopeComponent проверяет страницы, изоляцию администратора и подключения, выбор и закрытую готовность на временной PostgreSQL.
func TestSharedGitHubScopeComponent(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	pool := newIsolatedAssistantComponentPool(t, ctx)
	defer pool.Close()
	repository := newSyntheticRuntimeComponentRepository(t, ctx, pool, currentGitHubComponent(t))
	service, err := platformservice.New(repository, platformservice.WithCredentialMaterializer(&personalCredentialComponentMaterializer{}))
	if err != nil {
		t.Fatal(err)
	}
	owner, _, gateway := resolveIntegrationEffectTestPrincipals(t, ctx, repository)
	execute := newComponentCommandExecutor(t, ctx, service, "shared-github-")
	create := func(name string) *entity.IntegrationConnection {
		t.Helper()
		connection := execute(command.CreateConnection, owner, name, nil, command.ConnectionInput{DefinitionKey: "github", Name: name,
			CredentialPolicy: entity.IntegrationCredentialProjectShared, PublicConfiguration: map[string]any{"scope_kind": "ALL_ACCESSIBLE", "service_identity": "synthetic-service"}}).Connection
		configurer := owner
		configurer.Permission = "platform.command.integrations.configure-credential"
		configured, err := service.ConfigureIntegrationCredential(ctx, configurer, value.Mutation{IdempotencyKey: "shared-github-token-" + name, ExpectedVersion: &connection.Version}, connection.Ref, []byte("synthetic-key-"+name))
		if err != nil || configured.CredentialPolicy != entity.IntegrationCredentialProjectShared {
			t.Fatalf("configure separate service credential: %v", err)
		}
		return &configured
	}
	first := create("First service connection")
	second := create("Second service connection")
	probe := func(connection *entity.IntegrationConnection, key string, pageNumber int32, page *integrationpackage.GitHubDiscoveryPage, digest string) *entity.IntegrationConnection {
		t.Helper()
		tester := owner
		tester.Permission = "platform.command.integrations.test"
		testing := execute(command.TestConnection, tester, key+"-start", &connection.Version,
			command.ConnectionInput{Ref: connection.Ref, GitHubDiscoveryPage: pageNumber}).Connection
		if testing.State != "TESTING" || testing.Version != connection.Version+1 {
			t.Fatal("test did not advance exact owner version")
		}
		worker := gateway
		worker.Permission = "platform.runtime.integration-tests.claim"
		claims, err := service.ClaimIntegrationConnectionTests(ctx, worker, "shared-github-fixture", 1)
		if err != nil || len(claims) != 1 || stringMap(claims[0], "connectionRef") != connection.Ref || pageNumber != 0 && claims[0]["githubDiscoveryPage"] != int(pageNumber) {
			t.Fatalf("missing exact discovery claim: %v", err)
		}
		claim := claims[0]
		worker.Permission = "platform.runtime.integration-tests.complete"
		result := execute(command.CompleteConnectionTest, worker, key+"-finish", nil, command.IntegrationConnectionTestInput{
			TestRef: stringMap(claim, "testRef"), LeaseRef: stringMap(claim, "leaseRef"), Fence: stringMap(claim, "fence"), Generation: claim["generation"].(int64),
			Success: true, GitHubDiscovery: page, GitHubSelectionDigest: digest,
		}).Connection
		if result.Version != testing.Version+1 {
			t.Fatal("test completion did not advance exact owner version")
		}
		return result
	}
	first = probe(first, "missing-page", 1, nil, "")
	if first.State != "DEGRADED" {
		t.Fatal("successful worker without page marked connection ready")
	}
	page1 := &integrationpackage.GitHubDiscoveryPage{IdentityID: 11, Login: "synthetic-service", Page: 1, NextPage: 2,
		Items: []integrationpackage.GitHubDiscoveredRepository{{ID: 17, FullName: "synthetic-service/personal", OwnerKind: "User", CanRead: true}}}
	page2 := &integrationpackage.GitHubDiscoveryPage{IdentityID: 11, Login: "synthetic-service", Page: 2,
		Items: []integrationpackage.GitHubDiscoveredRepository{{ID: 27, FullName: "team/repository", OwnerKind: "Organization", CanRead: true}}}
	first = probe(first, "page-one", 1, page1, "")
	first = probe(first, "page-two", 2, page2, "")
	read, err := service.GetIntegrationConnection(ctx, owner, first.Ref)
	if err != nil || read.GitHubDiscovery == nil || read.GitHubDiscovery.Page != 2 || read.GitHubDiscovery.Items[0].FullName != "team/repository" {
		t.Fatalf("current administrator cannot read current page: %v", err)
	}
	var otherID string
	if err := pool.QueryRow(ctx, `INSERT INTO control_plane.subjects(organization_id,ref,issuer,external_subject_digest,display_name)
	  VALUES($1::uuid,'usr_shared_github_other','https://identity.example.invalid',repeat('c',64),'Second fixture manager') RETURNING id::text`, owner.AuthorityTenant).Scan(&otherID); err != nil {
		t.Fatal(err)
	}
	role := execute(command.CreateAccessRole, owner, "separate-manager-role", nil, command.AccessRoleInput{
		Name: "Second GitHub manager", PermissionKeys: []string{"integration.view", "integration.manage"}, AllowedScopes: []string{"RESOURCE_INSTANCE"},
		ChangeComment: "Synthetic shared credential fixture",
	}).AccessRole
	execute(command.CreateAccessBinding, owner, "separate-manager-binding", nil, command.AccessBindingInput{
		SubjectKind: "USER", SubjectRef: "usr_shared_github_other", RoleVersionRef: role.CurrentVersion.Ref,
		Scope: entity.AccessScope{Kind: "RESOURCE_INSTANCE", ResourceKind: "INTEGRATION", ResourceRef: first.Ref},
	})
	other := owner
	other.ActorID = otherID
	ot, err := service.GetIntegrationConnection(ctx, other, first.Ref)
	if err != nil || ot.GitHubDiscovery != nil {
		t.Fatalf("discovery crossed initiating administrator: %v", err)
	}
	const selected = `[{"id":17,"full_name":"synthetic-service/personal"},{"id":27,"full_name":"team/repository"}]`
	save := func(principal value.Principal, connection *entity.IntegrationConnection, key, selection string) (command.Result, error) {
		principal.Permission = "platform.command.integrations.update"
		return service.Execute(ctx, command.Command{Kind: command.UpdateConnection, Principal: principal,
			Mutation: value.Mutation{IdempotencyKey: "shared-github-select-" + key, ExpectedVersion: &connection.Version},
			Payload: command.ConnectionInput{Ref: connection.Ref, Name: connection.Name,
				PublicConfiguration: map[string]any{"scope_kind": "SELECTED", "repositories": selection, "service_identity": "synthetic-service"}},
		})
	}
	if _, err := save(other, first, "other-admin", selected); !errors.Is(err, errs.ErrForbidden) {
		t.Fatalf("selection reused another administrator's page: %v", err)
	}
	if _, err := save(owner, second, "other-connection", selected); !errors.Is(err, errs.ErrForbidden) {
		t.Fatalf("selection reused another connection's page: %v", err)
	}
	if _, err := save(owner, first, "forged", `[{"id":27,"full_name":"foreign/repository"}]`); !errors.Is(err, errs.ErrForbidden) {
		t.Fatalf("accepted invented repository coordinate: %v", err)
	}
	selection, err := save(owner, first, "current", selected)
	if err != nil || selection.Connection.State != "NOT_CONNECTED" {
		t.Fatalf("scope save did not require a separate validation: %v", err)
	}
	first = selection.Connection
	first = probe(first, "missing-selection-proof", 0, nil, "")
	if first.State != "DEGRADED" {
		t.Fatal("old worker certified a selected scope without observing it")
	}
	picked, _ := integrationpackage.ParseGitHubResourceScope(map[string]string{"scope_kind": "SELECTED", "repositories": selected})
	first = probe(first, "confirmed-selection", 0, nil, picked.SelectionDigest())
	read, err = service.GetIntegrationConnection(ctx, owner, first.Ref)
	if err != nil || first.State != "CONNECTED" || read.GitHubDiscovery != nil {
		t.Fatalf("fresh scope check failed or prior configuration page leaked: %v", err)
	}
}
