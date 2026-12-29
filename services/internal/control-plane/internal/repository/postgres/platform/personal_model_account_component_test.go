package platform

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	platformrepo "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	platformservice "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/query"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/providercredentialclient"
)

// TestPersonalModelAccountLaunchComponent verifies ownership before launch and at claim on disposable PostgreSQL using synthetic provider metadata.
// TestPersonalModelAccountLaunchComponent проверяет владение перед запуском и при выдаче исполнения на временной PostgreSQL с синтетическим провайдером.
func TestPersonalModelAccountLaunchComponent(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	pool := newIsolatedAssistantComponentPool(t, ctx)
	defer pool.Close()
	repository, catalog := newTwoRouteProviderFixture(t, ctx, pool, "vendor/alternate")
	provider := catalog.Providers[0]
	model := provider.Models[0].ID
	service, err := platformservice.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	owner := resolvedTestPrincipal(t, ctx, repository, platformrepo.ProofPrincipalInput{
		ExternalActorID: "20000000-0000-4000-8000-000000000001", ExternalTenantID: "20000000-0000-4000-8000-000000000002",
		CallerWorkload: "control-api-gateway", Operation: "platform.command.provider-accounts.create",
	}, "control-api-gateway")
	peer := owner
	if err := pool.QueryRow(ctx, `
		INSERT INTO control_plane.subjects(organization_id,ref,issuer,external_subject_digest,display_name)
		VALUES ($1::uuid,'usr_personal_model_peer','https://identity.example.invalid',repeat('d',64),'Second fixture user')
		RETURNING id::text`, owner.AuthorityTenant).Scan(&peer.ActorID); err != nil {
		t.Fatal(err)
	}
	execute := newComponentCommandExecutor(t, ctx, service, "personal-model-account")
	create := func(principal value.Principal, id string) entity.ProviderAccount {
		t.Helper()
		return *execute(command.CreateProviderAccount, principal, id, nil, command.ProviderAccountInput{
			Name: "Personal model key", Personal: true, DefinitionKey: provider.DefinitionKey(),
		}).ProviderAccount
	}
	self := create(owner, "own")
	other := create(peer, "peer")
	if !self.Personal || !other.Personal || self.Ref == other.Ref {
		t.Fatal("personal account ownership was lost or merged")
	}
	list, _, actions, err := service.ListProviderAccounts(ctx, peer, query.Filter{PersonalProviderAccounts: true})
	if err != nil || len(list) != 1 || list[0].Ref != other.Ref || !slices.Contains(actions, "CREATE_CONNECTION") {
		t.Fatal("personal account collection exposed another subject or refused self-service", err)
	}
	shared, _, _, err := service.ListProviderAccounts(ctx, owner, query.Filter{})
	if err != nil || slices.ContainsFunc(shared, func(item entity.ProviderAccount) bool { return item.Personal }) {
		t.Fatal("shared account collection exposed a personal account", err)
	}
	if _, err := service.GetProviderAccount(ctx, owner, other.Ref); !errors.Is(err, errs.ErrNotFound) {
		t.Fatal("owner saw another user's personal account", err)
	}
	if _, err := service.Execute(ctx, command.Command{
		Kind: command.RevokeProviderAccount, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "account-owner-revoke-peer", ExpectedVersion: &other.Version},
		Payload:  command.ProviderAccountInput{AccountRef: other.Ref},
	}); !errors.Is(err, errs.ErrNotFound) {
		t.Fatal("owner could revoke another user's personal account", err)
	}
	// The fixture records credential metadata only. Model discovery uses the normal owner task path.
	// Оснастка сохраняет только метаданные реквизитов. Каталог заполняют штатные задачи владельца.
	if _, err := pool.Exec(ctx, `
		INSERT INTO control_plane.provider_credential_revisions
		 (ref,organization_id,provider_account_id,revision_number,secret_name,secret_uid,secret_resource_version,content_sha256,observed_at)
		SELECT 'pcred_personal_model_fixture',organization_id,id,1,'fixture-model',gen_random_uuid(),'1',repeat('b',64),clock_timestamp()
		FROM control_plane.provider_accounts WHERE ref=$1`, self.Ref); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		UPDATE control_plane.provider_accounts SET enabled=true, state='AUTHORIZED',
		 current_credential_revision_id=(SELECT id FROM control_plane.provider_credential_revisions WHERE ref='pcred_personal_model_fixture')
		WHERE ref=$1`, self.Ref); err != nil {
		t.Fatal(err)
	}
	tasks, err := repository.ClaimProviderModelCatalogTasks(ctx, "personal-catalog-fixture", 16, &providercredentialclient.Client{})
	if err != nil || len(tasks) != 3 {
		t.Fatalf("expected shared and personal catalog tasks, got %d: %v", len(tasks), err)
	}
	for _, task := range tasks {
		selectedModel := model
		if task.ProviderDefinitionKey != provider.DefinitionKey() {
			selectedModel = catalog.Providers[1].Models[0].ID
		}
		err := repository.CompleteProviderModelCatalogTask(ctx, task, platformrepo.ProviderModelCatalogObservation{
			AccountRef: task.AccountRef, CredentialRef: task.CredentialRef, Source: "REMOTE_API",
			Failure: "NONE", ObservedAt: time.Now(), Models: []platformrepo.ProviderModelCatalogRecord{{ID: selectedModel}},
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	project := execute(command.CreateProject, owner, "project", nil, command.ProjectInput{Name: "Personal model routing", Language: "en"}).Project
	agent := createLifecycleAgent(t, ctx, service, owner, project.Ref, "personal-model-agent", "Fixture worker")
	view, err := service.GetAgentRuntimeConfiguration(ctx, owner, agent.Ref)
	if err != nil {
		t.Fatal(err)
	}
	selected := execute(command.PublishAgentRuntimeConfig, owner, "policy", &view.AgentVersion, command.AgentRuntimeConfigurationInput{
		AgentRef: agent.Ref, RuntimeProfileRef: modelProviderProfileKey(provider, model), Model: model, ProviderPolicyMode: "PERSONAL",
	})
	if selected.RuntimeConfiguration.Configuration.ProviderPolicy.Mode != "PERSONAL" {
		t.Fatal("personal policy not materialized")
	}
	input := command.LaunchRunInput{ProjectRef: project.Ref, Task: "Return a synthetic result.", Target: entity.RunTarget{Type: "AGENT", Ref: agent.Ref}}
	launch := execute(command.LaunchRun, owner, "launch", nil, input).Run
	worker := resolvedTestPrincipal(t, ctx, repository, platformrepo.ProofPrincipalInput{
		ExternalActorID: "kodex-system-subject", ExternalTenantID: "kodex-installation",
		CallerWorkload: "runtime-controller", Operation: "platform.runtime.execution.claim",
	}, "runtime-controller")
	items := execute(command.ClaimExecution, worker, "claim", nil, command.LeaseInput{WorkloadInstance: "runtime-model-owner-fixture", Limit: 1}).RuntimeItems
	if len(items) != 1 || stringMap(items[0], "runRef") != launch.Ref || stringMap(items[0], "providerAccountRef") != self.Ref {
		t.Fatalf("claim did not retain the launching owner's selected account: %d", len(items))
	}
	diff, err := service.GetRuntimeRevisionDiff(ctx, owner, launch.Ref, "")
	if err != nil || diff.Current.Selection == nil || diff.Current.Selection.AccountRef != self.Ref || diff.Current.Selection.Reason != "PERSONAL" || diff.Current.Selection.Model != model || diff.Current.Selection.ProviderDefinitionKey != provider.DefinitionKey() {
		t.Fatal("missing personal account in the owner's history", err)
	}
	verifyDelegatedPersonalModelAccount(t, ctx, service, owner, worker, project.Ref, agent.Ref, self.Ref)
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	for _, selection := range []entity.RuntimeModelSelection{{AccountRef: other.Ref, Reason: "PERSONAL"}, {AccountRef: other.Ref, Reason: "PRIMARY"}, {AccountRef: self.Ref, Reason: "PRIMARY"}} {
		if _, err := repository.authorizeModelSelection(ctx, tx, scope{organizationID: owner.AuthorityTenant, actorID: owner.ActorID}, owner.CallerWorkload, selection); !errors.Is(err, errs.ErrNotFound) {
			t.Fatal("personal account history bypassed owner or policy check", err)
		}
	}
	_, err = repository.selectReadyProviderAccountForAgent(ctx, tx, owner.AuthorityTenant, agent.Ref, peer.ActorID)
	if !errors.Is(err, errs.ErrPersonalModelAccountRequired) {
		t.Fatal("user without a ready account borrowed a shared or peer account", err)
	}
	_, err = repository.selectReadyProviderAccountForAgent(ctx, tx, owner.AuthorityTenant, agent.Ref, "")
	if !errors.Is(err, errs.ErrPersonalModelAccountRequired) {
		t.Fatal("unattended launch borrowed a personal account", err)
	}
}

// verifyDelegatedPersonalModelAccount starts a shared-account parent and delegates to a personal-account child.
// The child must resolve its own policy against the root user without inheriting the parent account or using the worker identity.
// verifyDelegatedPersonalModelAccount запускает родителя с общим аккаунтом и делегирует работу сотруднику с личным аккаунтом.
// Дочерняя сессия применяет свою политику к исходному пользователю без наследования общего аккаунта или подстановки системного исполнителя.
func verifyDelegatedPersonalModelAccount(t *testing.T, ctx context.Context, service *platformservice.Service, owner, worker value.Principal, projectRef, childRef, accountRef string) {
	t.Helper()
	execute := newComponentCommandExecutor(t, ctx, service, "personal-model-delegation-")
	parent := createLifecycleAgent(t, ctx, service, owner, projectRef, "model-account-parent", "Delegating fixture worker")
	execute(command.ChangeAgentCapability, owner, "enable", &parent.Version, command.AgentBindingInput{
		AgentRef: parent.Ref, BindingRef: "platform.run.delegate", Enabled: true,
	})
	root := execute(command.LaunchRun, owner, "launch", nil, command.LaunchRunInput{
		ProjectRef: projectRef, Task: "Delegate a synthetic request.", Target: entity.RunTarget{Type: "AGENT", Ref: parent.Ref},
	}).Run
	claim := func(key string, run *entity.Run) map[string]any {
		t.Helper()
		leases := execute(command.ClaimExecution, worker, key, nil, command.LeaseInput{WorkloadInstance: "runtime-delegation-fixture", Limit: 1}).RuntimeItems
		if run == nil || len(leases) != 1 || stringMap(leases[0], "runRef") != run.Ref {
			t.Fatalf("missing exact lease for %s", key)
		}
		return leases[0]
	}
	lease := claim("parent", root)
	if ref := stringMap(lease, "providerAccountRef"); ref == "" || ref == accountRef {
		t.Fatal("delegating parent did not use a distinct shared account")
	}
	child := execute(command.DelegateExecution, worker, "delegate", nil, command.DelegateInput{
		LeaseRef: stringMap(lease, "leaseRef"), Fence: stringMap(lease, "fence"), Generation: runtimeRevisionMapInt64(lease, "generation"),
		TargetAgentRef: childRef, Task: "Return only a synthetic result.",
	}).Run
	if stringMap(claim("child", child), "providerAccountRef") != accountRef {
		t.Fatal("delegated execution did not use the root user's personal account")
	}
	diff, err := service.GetRuntimeRevisionDiff(ctx, owner, child.Ref, "")
	if err != nil || diff.Current.Selection == nil || diff.Current.Selection.AccountRef != accountRef || diff.Current.Selection.Reason != "PERSONAL" {
		t.Fatal("delegated account not reflected in the root user's diagnostics", err)
	}
}
