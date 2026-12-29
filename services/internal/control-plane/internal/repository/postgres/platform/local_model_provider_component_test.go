package platform

import (
	"context"
	"errors"
	"slices"
	"strings"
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

// testLocalModelObservation uses synthetic broker evidence to check local model selection, manual probes and revocation.
// testLocalModelObservation проверяет выбор локальной модели, ручную проверку и отзыв с синтетическими данными брокера.
func testLocalModelObservation(t *testing.T, ctx context.Context, repository *Repository, service *platformservice.Service, create command.Command, owner func(string) value.Principal) {
	t.Helper()
	payload := create.Payload.(command.ProviderAccountInput)
	for _, change := range []func(*command.ProviderAccountInput){
		func(p *command.ProviderAccountInput) { p.Personal = true },
		func(p *command.ProviderAccountInput) { p.ExpectedRegistrationSHA256 = "" },
	} {
		invalid, changed := create, payload
		change(&changed)
		invalid.Payload = changed
		if _, err := service.Execute(ctx, invalid); !errors.Is(err, errs.ErrForbidden) {
			t.Fatalf("local authorization boundary: %v", err)
		}
	}
	created, err := service.Execute(ctx, create)
	if err != nil || created.ProviderAccount == nil {
		t.Fatalf("create local account: %v", err)
	}
	account := created.ProviderAccount
	authorized, err := service.Execute(ctx, command.Command{
		Kind: command.AuthorizeProviderAPIKey, Principal: owner("platform.command.provider-accounts.api-key-authorize"),
		Mutation: value.Mutation{IdempotencyKey: "local-key", ExpectedVersion: &account.Version},
		Payload: command.ProviderAccountInput{AccountRef: account.Ref, AuthorizationRef: "pauth_local_fixture", AuthorizationMethod: "API_KEY",
			AuthorizationState: "AUTHORIZED", ExternalAccountMasked: "Local fixture", Credential: &entity.ProviderCredentialDescriptor{
				SecretName: "runtime-provider-local-fixture", SecretUID: "63000000-0000-4000-8000-000000000057", SecretResourceVersion: "1", ContentSHA256: strings.Repeat("6", 64),
			}},
	})
	if err != nil || authorized.ProviderAccount == nil || authorized.ProviderAccount.State != "AUTHORIZED" {
		t.Fatalf("authorize local account: %v", err)
	}
	account = authorized.ProviderAccount
	user := owner("platform.command.provider-accounts.authorization.verify")
	checkRuntime := func(model string, expected bool) {
		t.Helper()
		runtimes, err := service.ListRuntimes(ctx, user)
		if err != nil || slices.ContainsFunc(runtimes, func(runtime entity.RuntimeSelection) bool {
			return runtime.Provider == account.DefinitionKey && runtime.Model == model && runtime.Ready
		}) != expected {
			t.Fatalf("runtime %s expected %t: %v", model, expected, err)
		}
	}
	verify := func(id, manual string, observation platformrepo.ProviderModelCatalogObservation) {
		t.Helper()
		_, err := service.Execute(ctx, command.Command{Kind: command.VerifyProviderAuthorization, Principal: user,
			Mutation: value.Mutation{IdempotencyKey: id, ExpectedVersion: &account.Version},
			Payload:  command.ProviderAccountInput{AccountRef: account.Ref, ProbeModelID: manual}})
		if err != nil {
			t.Fatalf("request local verification: %v", err)
		}
		tasks, err := repository.ClaimProviderModelCatalogTasks(ctx, "local-observer", 16, &providercredentialclient.Client{})
		if err != nil {
			t.Fatal(err)
		}
		index := slices.IndexFunc(tasks, func(task platformrepo.ProviderModelCatalogTask) bool { return task.AccountRef == account.Ref })
		if index < 0 || tasks[index].ProbeModelID != manual {
			t.Fatal("missing local model task")
		}
		task := tasks[index]
		observation.AccountRef, observation.CredentialRef, observation.ObservedAt = task.AccountRef, task.CredentialRef, time.Now()
		if err := repository.CompleteProviderModelCatalogTask(ctx, task, observation); err != nil {
			t.Fatalf("complete local verification: %v", err)
		}
	}
	checkRuntime("lan-model", false)
	contextTokens, outputTokens := int32(65536), int32(8192)
	verify("local-listed", "", platformrepo.ProviderModelCatalogObservation{Source: "REMOTE_API", Failure: "NONE", Models: []platformrepo.ProviderModelCatalogRecord{
		{ID: "lan-model", ContextWindowTokens: &contextTokens, MaximumOutputTokens: &outputTokens, InputModalities: []string{"text", "image"}, OutputModalities: []string{"text"}},
	}})
	if err := repository.Bootstrap(ctx); err != nil {
		t.Fatal(err)
	}
	models, err := service.ListModelCatalog(ctx, user, account.DefinitionKey, account.Ref, query.Filter{})
	if err != nil || len(models.Models) != 1 || !models.Models[0].Available || !sameTokenLimit(models.Models[0].ContextWindowTokens, &contextTokens) ||
		!sameTokenLimit(models.Models[0].MaximumOutputTokens, &outputTokens) || !slices.Equal(models.Models[0].InputModalities, []string{"image", "text"}) {
		t.Fatalf("local catalog metadata after bootstrap: %v", err)
	}
	checkRuntime("lan-model", true)
	hidden, _ := previewAuthorityActor(t, ctx, repository, service, user, "local-model-visitor", []string{"organization.view"}, entity.AccessScope{Kind: "ORGANIZATION"})
	hiddenCatalog, err := service.ListModelCatalog(ctx, hidden, account.DefinitionKey, "", query.Filter{})
	if err != nil || len(hiddenCatalog.Models) != 0 {
		t.Fatalf("hidden local model in aggregate: %v", err)
	}
	if _, err := service.ListModelCatalog(ctx, hidden, account.DefinitionKey, account.Ref, query.Filter{}); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("hidden local model by account: %v", err)
	}
	hiddenRuntimes, err := service.ListRuntimes(ctx, hidden)
	if err != nil || slices.ContainsFunc(hiddenRuntimes, func(runtime entity.RuntimeSelection) bool { return runtime.Provider == account.DefinitionKey }) {
		t.Fatalf("hidden local model in runtime profiles: %v", err)
	}

	checkStale := testLocalModelLaunch(t, ctx, service, owner("platform.command.projects.create"), account.DefinitionKey, account.Ref, models)

	verify("local-no-list", "", platformrepo.ProviderModelCatalogObservation{Failure: "UNVERIFIED_SOURCE"})
	checkRuntime("lan-model", false)
	checkStale()
	verify("local-network", "manual-id", platformrepo.ProviderModelCatalogObservation{Failure: "UNVERIFIED_SOURCE", ProbeFailure: "NETWORK"})
	checkRuntime("manual-id", false)
	current, err := service.GetProviderAccount(ctx, user, account.Ref)
	if err != nil || current.Verification == nil || current.Verification.SafeReason != "MODEL_PROBE_NETWORK" {
		t.Fatalf("local probe network reason: %v", err)
	}
	verify("local-manual", "manual-id", platformrepo.ProviderModelCatalogObservation{Source: "MODEL_PROBE", Failure: "NONE", Models: []platformrepo.ProviderModelCatalogRecord{{ID: "manual-id"}}})
	checkRuntime("manual-id", true)
	verify("local-no-list-again", "", platformrepo.ProviderModelCatalogObservation{Failure: "UNVERIFIED_SOURCE"})
	checkRuntime("manual-id", true)
	models, err = service.ListModelCatalog(ctx, user, account.DefinitionKey, account.Ref, query.Filter{})
	if err != nil || len(models.Models) != 1 || !models.Models[0].Available || models.Models[0].ID != "manual-id" || models.Models[0].ContextWindowTokens != nil {
		t.Fatalf("local manual model admission: %v", err)
	}
	checkManualStale := testLocalModelLaunch(t, ctx, service, owner("platform.command.projects.create"), account.DefinitionKey, account.Ref, models)
	if _, err := service.Execute(ctx, command.Command{Kind: command.SetProviderAccountEnabled, Principal: user,
		Mutation: value.Mutation{IdempotencyKey: "disable-local", ExpectedVersion: &account.Version},
		Payload:  command.ProviderAccountInput{AccountRef: account.Ref, Enabled: false}}); err != nil {
		t.Fatal(err)
	}
	checkRuntime("manual-id", false)
	checkManualStale()
}

// testLocalModelLaunch starts a synthetic run pinned to an observed local model and returns checks for withdrawn evidence.
// testLocalModelLaunch запускает синтетическое задание на подтверждённой локальной модели и возвращает проверки на случай отзыва допуска.
func testLocalModelLaunch(t *testing.T, ctx context.Context, service *platformservice.Service, actor value.Principal, provider, account string, catalog entity.ModelCatalog) func() {
	t.Helper()
	runtimes, err := service.ListRuntimes(ctx, actor)
	index := slices.IndexFunc(runtimes, func(runtime entity.RuntimeSelection) bool {
		return runtime.Provider == provider && runtime.Model == catalog.Models[0].ID && runtime.Ready
	})
	if err != nil || index < 0 {
		t.Fatalf("find verified local runtime: %v", err)
	}
	runtime := runtimes[index]
	project, err := service.Execute(ctx, command.Command{Kind: command.CreateProject, Principal: actor,
		Mutation: value.Mutation{IdempotencyKey: "local-project-" + runtime.Model},
		Payload:  command.ProjectInput{Name: "Local runtime lifecycle " + runtime.Model, Language: "en"}})
	if err != nil || project.Project == nil {
		t.Fatal("create local project", err)
	}
	create := command.Command{Kind: command.CreateAgent, Principal: actor, Mutation: value.Mutation{IdempotencyKey: "local-agent-" + runtime.Model},
		Payload: command.AgentInput{ProjectRef: project.Project.Ref, Name: "Local reviewer", Purpose: "Review synthetic fixtures", RoleDescription: "Reviewer",
			RuntimeRef: runtime.Ref, Instructions: "Review the synthetic fixture.\n\n{{task_message}}"}}
	created, err := service.Execute(ctx, create)
	if err != nil || created.Agent == nil {
		t.Fatal("create local agent", err)
	}
	view, err := service.GetAgentRuntimeConfiguration(ctx, actor, created.Agent.Ref)
	if err != nil {
		t.Fatal("read local agent configuration", err)
	}
	candidate := entity.ProviderAccountCandidate{AccountRef: account, Weight: 1, ProviderDefinitionKey: provider, CatalogRevision: catalog.Revision, CatalogDigest: catalog.Digest}
	payload := command.AgentRuntimeConfigurationInput{AgentRef: created.Agent.Ref, RuntimeProfileRef: runtime.Ref, Model: runtime.Model, ProviderPolicyMode: "FIXED", ProviderAccounts: []entity.ProviderAccountCandidate{candidate}}
	publish := func(key string, input command.AgentRuntimeConfigurationInput) (command.Result, error) {
		return service.Execute(ctx, command.Command{Kind: command.PublishAgentRuntimeConfig, Principal: actor, Mutation: value.Mutation{IdempotencyKey: key, ExpectedVersion: &view.AgentVersion}, Payload: input})
	}
	invalid := payload
	invalid.ProviderPolicyMode, invalid.ProviderAccounts = "PERSONAL", nil
	if _, err := publish("local-personal-"+runtime.Model, invalid); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("personal policy accepted a local route: %v", err)
	}
	invalid = payload
	invalid.Model = "unverified-model"
	if _, err := publish("local-missing-"+runtime.Model, invalid); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("unverified local model was accepted: %v", err)
	}
	configured, err := publish("local-policy-"+runtime.Model, payload)
	if err != nil || configured.RuntimeConfiguration == nil {
		t.Fatal("publish local agent configuration", err)
	}
	launch := command.Command{Kind: command.LaunchRun, Principal: actor, Mutation: value.Mutation{IdempotencyKey: "local-trial-" + runtime.Model}, Payload: command.LaunchRunInput{
		ProjectRef: project.Project.Ref, Task: "Return a synthetic result.", Target: entity.RunTarget{Type: "AGENT", Ref: created.Agent.Ref},
		ExpectedAgentRuntimeConfigurationRef: configured.RuntimeConfiguration.Configuration.Ref,
	}}
	trial, err := service.Execute(ctx, launch)
	if err != nil || trial.Run == nil {
		t.Fatal("launch local agent", err)
	}
	if _, err := service.Execute(ctx, command.Command{Kind: command.CancelRun, Principal: actor,
		Mutation: value.Mutation{IdempotencyKey: "local-cancel-" + runtime.Model, ExpectedVersion: &trial.Run.Version},
		Payload:  command.RunCommandInput{RunRef: trial.Run.Ref, Reason: "End the synthetic test before claiming its execution."}}); err != nil {
		t.Fatal("cancel local agent", err)
	}
	return func() {
		t.Helper()
		launch.Mutation.IdempotencyKey = "stale-local-trial-" + runtime.Model
		if result, err := service.Execute(ctx, launch); !errors.Is(err, errs.ErrConflict) || result.Run != nil {
			t.Fatalf("stale local agent launched: %v", err)
		}
		create.Mutation.IdempotencyKey = "stale-local-agent-" + runtime.Model
		if result, err := service.Execute(ctx, create); !errors.Is(err, errs.ErrNotFound) || result.Agent != nil {
			t.Fatalf("stale local agent created: %v", err)
		}
	}
}
