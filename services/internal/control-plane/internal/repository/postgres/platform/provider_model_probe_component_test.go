package platform

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	platformrepo "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	platformservice "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/query"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/providercredentialclient"
)

// storePreviousProviderCatalogFixture writes the immutable result of a prior catalog generation
// through the owner SQL, allowing tests to represent retired route inputs without reopening them.
// storePreviousProviderCatalogFixture записывает неизменяемый результат прежней редакции каталога
// через SQL владельца, чтобы представить снятые настройки без восстановления их допуска.
func storePreviousProviderCatalogFixture(t *testing.T, ctx context.Context, repository *Repository, accountRef, source string, models []platformrepo.ProviderModelCatalogRecord) {
	t.Helper()
	claims, err := repository.ClaimProviderModelCatalogTasks(ctx, "previous-model-observation", 16, &providercredentialclient.Client{})
	if err != nil || len(claims) != 1 || claims[0].AccountRef != accountRef {
		t.Fatalf("claim fixture catalog observation: %d %v", len(claims), err)
	}
	var taskID string
	if err := repository.pool.QueryRow(ctx, "SELECT id::text FROM control_plane.provider_model_catalog_tasks WHERE ref = $1", claims[0].Ref).Scan(&taskID); err != nil {
		t.Fatal(err)
	}
	if _, err := repository.pool.Exec(ctx, queryModelCatalogComplete, taskID, strings.Repeat("a", 64),
		source, "NONE", asJSON(models), strings.Repeat("b", 64), time.Now(), ""); err != nil {
		t.Fatal(err)
	}
}

// TestProviderModelCatalogRetainsLegacyObservationComponent preserves the last-known catalog
// after a current credentialed-listing failure without admitting the legacy model to execution.
// TestProviderModelCatalogRetainsLegacyObservationComponent сохраняет последний известный каталог
// после ошибки текущего списка моделей и не допускает прежнюю модель к исполнению.
func TestProviderModelCatalogRetainsLegacyObservationComponent(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	pool := newIsolatedAssistantComponentPool(t, ctx)
	defer pool.Close()
	repository := newSyntheticRuntimeComponentRepository(t, ctx, pool)
	owner := resolvedTestPrincipal(t, ctx, repository, platformrepo.ProofPrincipalInput{
		ExternalActorID: "20000000-0000-4000-8000-000000000001", ExternalTenantID: "20000000-0000-4000-8000-000000000002",
		CallerWorkload: "control-api-gateway", Operation: "platform.query.provider-accounts.list",
	}, "control-api-gateway")
	service, err := platformservice.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	accounts, _, _, err := service.ListProviderAccounts(ctx, owner, query.Filter{})
	if err != nil || len(accounts) != 1 {
		t.Fatalf("read fixture account: %d %v", len(accounts), err)
	}
	account := accounts[0]
	storePreviousProviderCatalogFixture(t, ctx, repository, account.Ref, "REMOTE_CODEX", []platformrepo.ProviderModelCatalogRecord{{ID: "gpt-5"}})
	if _, err := service.Execute(ctx, command.Command{
		Kind: command.VerifyProviderAuthorization, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "legacy-catalog-current-failure", ExpectedVersion: &account.Version},
		Payload:  command.ProviderAccountInput{AccountRef: account.Ref},
	}); err != nil {
		t.Fatal(err)
	}
	seedObservedCatalogFixture(t, ctx, repository, func(observation *platformrepo.ProviderModelCatalogObservation) {
		observation.Source = ""
		observation.Failure = "UNAVAILABLE"
		observation.Models = nil
	})
	catalog, err := service.ListModelCatalog(ctx, owner, account.DefinitionKey, account.Ref, query.Filter{})
	if err != nil || catalog.Status == nil || catalog.Status.State != "FAILED" ||
		len(catalog.Models) != 1 || catalog.Models[0].ID != "gpt-5" || catalog.Models[0].Available {
		t.Fatalf("account read hid the last-known model or admitted it without current evidence: %#v %v", catalog, err)
	}
}

// TestProviderModelProbeComponent checks that a confirmed probe qualifies only its fixed model
// and leaves the independent listing intact. A lost paid claim never triggers an automatic probe again.
// TestProviderModelProbeComponent проверяет, что подтверждённый вызов допускает только свою
// закреплённую модель и сохраняет независимый список. Потеря запроса не вызывает автоматический повтор.
func TestProviderModelProbeComponent(t *testing.T) {
	for _, listing := range []bool{false, true} {
		t.Run("listing-"+strconv.FormatBool(listing), func(t *testing.T) { exerciseProviderProbe(t, listing) })
	}
}

// exerciseProviderProbe publishes a fixed selection with and without a remote listing and
// completes the resulting turn through a synthetic runtime on a fresh PostgreSQL schema.
// exerciseProviderProbe публикует назначение со списком моделей и без него, затем завершает
// полученный ход тестовым исполнителем на чистой схеме PostgreSQL.
func exerciseProviderProbe(t *testing.T, listing bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	pool := newIsolatedAssistantComponentPool(t, ctx)
	defer pool.Close()
	repository := newSyntheticRuntimeComponentRepository(t, ctx, pool, func(repository *Repository) {
		profile := *repository.defaultModelProvider()
		if !listing {
			profile.ProviderID = "warehouse-responses"
			profile.RouteKind = "DIRECT"
			profile.API = runtimecontract.ModelAPIResponses
			profile.BaseURL = "https://warehouse.example.invalid/compatible/v1"
			if profile.ModelProbeLimitField() != "max_output_tokens" {
				t.Fatal("custom Responses registration did not enable the targeted probe")
			}
		}
		profile.Models = append(slices.Clone(profile.Models), runtimecontract.ModelProviderModel{
			ID: "kept-model", ContextWindowTokens: 32768, MaximumOutputTokens: 1024,
		})
		if err := repository.ConfigureModelProvider(profile, "gpt-5"); err != nil {
			t.Fatal(err)
		}
	})
	owner := resolvedTestPrincipal(t, ctx, repository, platformrepo.ProofPrincipalInput{
		ExternalActorID: "20000000-0000-4000-8000-000000000001", ExternalTenantID: "20000000-0000-4000-8000-000000000002",
		CallerWorkload: "control-api-gateway", Operation: "platform.command.provider-accounts.authorization.verify",
	}, "control-api-gateway")
	service, err := platformservice.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	accounts, _, _, err := service.ListProviderAccounts(ctx, owner, query.Filter{})
	if err != nil || len(accounts) != 1 {
		t.Fatalf("read fixture account: %d %v", len(accounts), err)
	}
	account := accounts[0]
	if listing {
		previousModels := []platformrepo.ProviderModelCatalogRecord{
			{ID: "kept-model"},
			{ID: "gpt-5", ReasoningQualificationSHA256: strings.Repeat("c", 64)},
		}
		for index := len(previousModels); index < 128; index++ {
			previousModels = append(previousModels, platformrepo.ProviderModelCatalogRecord{ID: "retired-model-" + strconv.Itoa(index)})
		}
		storePreviousProviderCatalogFixture(t, ctx, repository, account.Ref, "REMOTE_API", previousModels)
	} else {
		seedObservedCatalogFixture(t, ctx, repository, func(o *platformrepo.ProviderModelCatalogObservation) {
			o.Models, o.Source, o.Failure = nil, "", "UNVERIFIED_SOURCE"
		})
	}
	baseline, err := service.ListModelCatalog(ctx, owner, account.DefinitionKey, account.Ref, query.Filter{})
	if err != nil || baseline.Status == nil || (!listing && baseline.Status.State != "FAILED") {
		t.Fatalf("unexpected initial listing: %v %v", baseline.Status, err)
	}
	if listing && (baseline.Status.Source != "REMOTE_API" || slices.ContainsFunc(baseline.Models, func(item entity.ModelCapability) bool { return item.ID == "gpt-5" })) {
		t.Fatal("old listing qualified the model with an obsolete digest")
	}
	probe := command.Command{Kind: command.VerifyProviderAuthorization, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "probe-uninstalled", ExpectedVersion: &account.Version},
		Payload:  command.ProviderAccountInput{AccountRef: account.Ref, ProbeModelID: "uninstalled-model"}}
	if _, err := service.Execute(ctx, probe); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("uninstalled model probe should be rejected: %v", err)
	}
	probe.Mutation.IdempotencyKey = "probe-exact"
	probe.Payload = command.ProviderAccountInput{AccountRef: account.Ref, ProbeModelID: "gpt-5"}
	pending, err := service.Execute(ctx, probe)
	if err != nil || pending.ProviderAccount == nil || pending.ProviderAccount.Verification == nil ||
		pending.ProviderAccount.Verification.ModelID != "gpt-5" || pending.ProviderAccount.Verification.Scope != "MODEL_EXECUTION_PROBE" ||
		pending.ProviderAccount.Verification.State != "PENDING" || pending.ProviderAccount.Version != account.Version {
		t.Fatalf("expected exact pending verification: %#v %v", pending.ProviderAccount, err)
	}
	claim := func(expectedModelID string) platformrepo.ProviderModelCatalogTask {
		t.Helper()
		tasks, err := repository.ClaimProviderModelCatalogTasks(ctx, "probe-model-fixture", 16, &providercredentialclient.Client{})
		if err != nil || len(tasks) != 1 || tasks[0].AccountRef != account.Ref || tasks[0].ProbeModelID != expectedModelID {
			t.Fatalf("unexpected probe task count or target: %d %v", len(tasks), err)
		}
		return tasks[0]
	}
	task := claim("gpt-5")
	if task.ProviderDefinitionKey != repository.defaultModelProvider().DefinitionKey() || task.CredentialRef == "" || task.CredentialRevision <= 0 {
		t.Fatal("registered route or pinned credential lost before the probe")
	}
	if !validModelCatalogDigest(task.ProbeConfigurationDigest) || task.AccountVersion != account.Version {
		t.Fatal("probe claim lost exact route or account version")
	}
	observation := platformrepo.ProviderModelCatalogObservation{AccountRef: task.AccountRef, CredentialRef: task.CredentialRef,
		Source: "MODEL_PROBE", Failure: "NONE", ObservedAt: time.Now(),
		Models: []platformrepo.ProviderModelCatalogRecord{{ID: "different-model"}}}
	if err := repository.CompleteProviderModelCatalogTask(ctx, task, observation); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("a receipt for another model was accepted: %v", err)
	}
	observation.Models[0].ID = "gpt-5"
	if err := repository.CompleteProviderModelCatalogTask(ctx, task, observation); err != nil {
		t.Fatal(err)
	}
	confirmed, err := service.Execute(ctx, probe)
	if err != nil || confirmed.ProviderAccount == nil || confirmed.ProviderAccount.Verification == nil ||
		confirmed.ProviderAccount.Verification.State != "VERIFIED" ||
		confirmed.ProviderAccount.Verification.Ref != pending.ProviderAccount.Verification.Ref ||
		confirmed.ProviderAccount.Version != account.Version {
		t.Fatalf("verification completion changed owner version or receipt: %#v %v", confirmed.ProviderAccount, err)
	}
	catalog, err := service.ListModelCatalog(ctx, owner, account.DefinitionKey, account.Ref, query.Filter{})
	if err != nil || catalog.Status == nil || catalog.Status.State != "READY" || len(catalog.Models) == 0 || catalog.Models[0].ID != "gpt-5" || !catalog.Models[0].Available || catalog.Digest == baseline.Digest {
		t.Fatalf("missing current model probe: %v %v", catalog.Status, err)
	}
	if listing && (catalog.Status.Source != "COMBINED" || len(catalog.Models) != 2 || catalog.Models[1].ID != "kept-model" || !catalog.Models[1].Available) {
		t.Fatal("probe replaced the independently listed model")
	}
	if !listing && (catalog.Status.Source != "MODEL_PROBE" || len(catalog.Models) != 1) {
		t.Fatal("probe admitted an unverified model without a remote listing")
	}
	prepareProbeLaunch(t, ctx, repository, service, owner, account, catalog)("initial")
	if !listing {
		return
	}
	for _, failure := range []string{"BUDGET", "INVALID_REPLY", "TIMEOUT", "AUTHORIZATION_REJECTED", "UNAVAILABLE"} {
		probe.Mutation.IdempotencyKey = "probe-failure-" + strings.ToLower(failure)
		if _, err := service.Execute(ctx, probe); err != nil {
			t.Fatal(err)
		}
		failed := claim("gpt-5")
		receipt := platformrepo.ProviderModelCatalogObservation{AccountRef: failed.AccountRef, CredentialRef: failed.CredentialRef, ObservedAt: time.Now(), Failure: failure}
		if failure != "AUTHORIZATION_REJECTED" && failure != "UNAVAILABLE" {
			receipt.Failure = "UNVERIFIED_SOURCE"
			receipt.ProbeFailure = failure
		}
		if err := repository.CompleteProviderModelCatalogTask(ctx, failed, receipt); err != nil {
			t.Fatal(err)
		}
		verified, err := service.Execute(ctx, probe)
		if err != nil || verified.ProviderAccount == nil || verified.ProviderAccount.Verification == nil || verified.ProviderAccount.Verification.SafeReason != "MODEL_PROBE_"+failure {
			t.Fatalf("missing safe failure %s: %v", failure, err)
		}
	}
	probe.Mutation.IdempotencyKey = "probe-unknown-outcome"
	if _, err := service.Execute(ctx, probe); err != nil {
		t.Fatal(err)
	}
	lost := claim("gpt-5")
	timer := time.NewTimer(time.Until(lost.ExpiresAt) + 100*time.Millisecond)
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	tasks, err := repository.ClaimProviderModelCatalogTasks(ctx, "probe-after-lost-response", 16, &providercredentialclient.Client{})
	if err != nil {
		t.Fatal(err)
	}
	for _, task := range tasks {
		if task.ProbeModelID != "" {
			t.Fatal("a lost paid request was automatically created again")
		}
	}
	final, err := service.Execute(ctx, probe)
	if err != nil || final.ProviderAccount == nil || final.ProviderAccount.Verification == nil ||
		final.ProviderAccount.Verification.SafeReason != "MODEL_PROBE_FAILED" ||
		final.ProviderAccount.Verification.State != "FAILED" {
		t.Fatalf("lost response has no terminal outcome: %#v %v", final.ProviderAccount, err)
	}
}

// prepareProbeLaunch fixes the model once and returns a fresh launch for each observation window.
// prepareProbeLaunch один раз закрепляет модель и позволяет запускать того же сотрудника в разные периоды наблюдения.
func prepareProbeLaunch(t *testing.T, ctx context.Context, repository *Repository, service *platformservice.Service, owner value.Principal, account entity.ProviderAccount, catalog entity.ModelCatalog) func(string) {
	t.Helper()
	project, err := service.Execute(ctx, command.Command{Kind: command.CreateProject, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "probe-project"},
		Payload:  command.ProjectInput{Name: "Model probe fixture", Language: "en"}})
	if err != nil || project.Project == nil {
		t.Fatalf("create probe fixture project: %v", err)
	}
	agent := createLifecycleAgent(t, ctx, service, owner, project.Project.Ref, "model-probe-agent", "Model probe agent")
	view, err := service.GetAgentRuntimeConfiguration(ctx, owner, agent.Ref)
	if err != nil {
		t.Fatal(err)
	}
	configuration, err := service.Execute(ctx, command.Command{Kind: command.PublishAgentRuntimeConfig, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "probe-derived-runtime", ExpectedVersion: &view.AgentVersion},
		Payload: command.AgentRuntimeConfigurationInput{
			AgentRef: agent.Ref, RuntimeProfileRef: view.Configuration.RuntimeProfileRef, Model: "gpt-5",
			ProviderPolicyMode: "FIXED", ProviderAccounts: []entity.ProviderAccountCandidate{{
				AccountRef: account.Ref, Weight: 1, CatalogRevision: catalog.Revision, CatalogDigest: catalog.Digest,
				ProviderDefinitionKey: account.DefinitionKey,
			}},
		}})
	if err != nil || configuration.RuntimeConfiguration == nil {
		t.Fatalf("probe-derived exact runtime could not be published: %v", err)
	}

	return func(key string) {
		t.Helper()
		launched, err := service.Execute(ctx, command.Command{Kind: command.LaunchRun, Principal: owner,
			Mutation: value.Mutation{IdempotencyKey: "probe-derived-run-" + key},
			Payload: command.LaunchRunInput{
				ProjectRef: project.Project.Ref, Task: "Use the fixture model.",
				Target: entity.RunTarget{Type: "AGENT", Ref: agent.Ref},
			}})
		if err != nil || launched.Run == nil {
			t.Fatalf("probe-derived exact runtime could not launch: %v", err)
		}
		_, worker := resolveRunLaunchComponentPrincipals(t, ctx, repository)
		pin := claimComponentExecution(t, ctx, service, worker, launched.Run.Ref, "probe-start-"+key)
		if result := completeClaimedExecution(t, ctx, service, worker, pin, "probe-finish-"+key, false); result.Run.State != "SUCCEEDED" {
			t.Fatalf("probe-based execution failed: %s", result.Run.State)
		}

	}
}

// TestProviderModelCatalogExpiryComponent checks both expiration orders in a real isolated
// database. Only the fixture insertion uses a short TTL. The reader and refresh path use database time.
// TestProviderModelCatalogExpiryComponent проверяет оба порядка истечения сроков в отдельной БД.
// Короткий срок задаётся только при вставке примера. Чтение и обновление используют время базы.
func TestProviderModelCatalogExpiryComponent(t *testing.T) {
	for _, first := range []string{"REMOTE_API", "MODEL_PROBE"} {
		t.Run(first, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
			defer cancel()
			pool := newIsolatedAssistantComponentPool(t, ctx)
			defer pool.Close()
			repository := newSyntheticRuntimeComponentRepository(t, ctx, pool)
			owner := resolvedTestPrincipal(t, ctx, repository, platformrepo.ProofPrincipalInput{
				ExternalActorID: "20000000-0000-4000-8000-000000000001", ExternalTenantID: "20000000-0000-4000-8000-000000000002",
				CallerWorkload: "control-api-gateway", Operation: "platform.command.provider-accounts.authorization.verify",
			}, "control-api-gateway")
			service, err := platformservice.New(repository)
			if err != nil {
				t.Fatal(err)
			}
			accounts, _, _, err := service.ListProviderAccounts(ctx, owner, query.Filter{})
			if err != nil || len(accounts) != 1 {
				t.Fatalf("fixture account: %v", err)
			}
			account := accounts[0]
			check := func(expected string) {
				t.Helper()
				catalog, err := service.ListModelCatalog(ctx, owner, account.DefinitionKey, account.Ref, query.Filter{})
				if err != nil || catalog.Status == nil || catalog.Status.State != "READY" || catalog.Status.Source != expected || len(catalog.Models) != 1 || catalog.Models[0].ID != "gpt-5" || !catalog.Models[0].Available {
					t.Fatalf("expected one available model via %s, got %v (%d models): %v", expected, catalog.Status, len(catalog.Models), err)
				}
				accounts, _, _, err = service.ListProviderAccounts(ctx, owner, query.Filter{})
				if err != nil || len(accounts) != 1 {
					t.Fatalf("account list during %s: %v", expected, err)
				}
				detail, err := service.GetProviderAccount(ctx, owner, account.Ref)
				if err != nil || detail.Ref != account.Ref || accounts[0].Ref != account.Ref {
					t.Fatalf("account detail during %s: %v", expected, err)
				}
			}
			request := func(key, model string) {
				t.Helper()
				if _, err := service.Execute(ctx, command.Command{Kind: command.VerifyProviderAuthorization, Principal: owner,
					Mutation: value.Mutation{IdempotencyKey: key, ExpectedVersion: &account.Version},
					Payload:  command.ProviderAccountInput{AccountRef: account.Ref, ProbeModelID: model}}); err != nil {
					t.Fatal(err)
				}
			}
			var expiry time.Time
			// Первое наблюдение получаем из начального задания аккаунта. Второе привязано к разовой проверке.
			for _, source := range []string{"REMOTE_API", "MODEL_PROBE"} {
				if source == "MODEL_PROBE" {
					request("expiry-explicit-probe", "gpt-5")
				}
				claims, err := repository.ClaimProviderModelCatalogTasks(ctx, "expiry-test", 16, &providercredentialclient.Client{})
				if err != nil || len(claims) != 1 || claims[0].AccountRef != account.Ref {
					t.Fatalf("claim %s: %v", source, err)
				}
				var id string
				if err := pool.QueryRow(ctx, "SELECT id::text FROM control_plane.provider_model_catalog_tasks WHERE ref = $1", claims[0].Ref).Scan(&id); err != nil {
					t.Fatal(err)
				}
				insertion := queryModelCatalogComplete
				observed := time.Now()
				if source == first {
					insertion = strings.Replace(insertion, "interval '15 minutes'", "interval '12 seconds'", 1)
					expiry = observed.Add(12 * time.Second)
				}
				if _, err := pool.Exec(ctx, insertion, id, strings.Repeat("a", 64), source, "NONE", asJSON([]platformrepo.ProviderModelCatalogRecord{{ID: "gpt-5"}}), strings.Repeat("b", 64), observed, ""); err != nil {
					t.Fatal(err)
				}
				if source == "MODEL_PROBE" {
					if _, err := pool.Exec(ctx, queryProviderVerificationComplete, pgx.StrictNamedArgs{"task_id": id, "probe_failure": ""}); err != nil {
						t.Fatal(err)
					}
					check("COMBINED")
				} else {
					check(source)
				}
			}
			catalog, err := service.ListModelCatalog(ctx, owner, account.DefinitionKey, account.Ref, query.Filter{})
			if err != nil {
				t.Fatal(err)
			}
			launch := prepareProbeLaunch(t, ctx, repository, service, owner, account, catalog)
			launch("combined")
			check("COMBINED")
			select {
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			case <-time.After(time.Until(expiry) + 100*time.Millisecond):
			}
			active := "REMOTE_API"
			if first == "REMOTE_API" {
				active = "MODEL_PROBE"
			}
			check(active)
			for i := 0; i < 2; i++ {
				request("expiry-catalog-"+strconv.Itoa(i), "")
				seedObservedCatalogFixture(t, ctx, repository, func(o *platformrepo.ProviderModelCatalogObservation) {
					o.Models = []platformrepo.ProviderModelCatalogRecord{{ID: "gpt-5"}}
				})
				if active == "MODEL_PROBE" {
					check("COMBINED")
				} else {
					check("REMOTE_API")
				}
			}
			launch("refreshed")
			if _, err := service.Execute(ctx, command.Command{Kind: command.SetProviderAccountEnabled, Principal: owner,
				Mutation: value.Mutation{IdempotencyKey: "disable-after-refresh", ExpectedVersion: &account.Version},
				Payload:  command.ProviderAccountInput{AccountRef: account.Ref, Enabled: false}}); err != nil {
				t.Fatalf("disable refreshed account: %v", err)
			}
			disabled, err := service.ListModelCatalog(ctx, owner, account.DefinitionKey, account.Ref, query.Filter{})
			if err != nil {
				t.Fatal(err)
			}
			for _, model := range disabled.Models {
				if len(model.EligibleProviderAccountRefs) > 0 || !slices.Contains(model.ReadinessBlockers, "PROVIDER_ACCOUNT_DISABLED") {
					t.Fatal("refreshed model retained eligibility after account was disabled")
				}
			}
		})
	}
}
