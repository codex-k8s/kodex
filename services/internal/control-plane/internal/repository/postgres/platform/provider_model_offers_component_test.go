package platform

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	platformrepo "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	platformservice "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/query"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// TestProviderModelOfferRevisionComponent checks durable owner receipts and estimates an actual execution revision after the active tariff has changed.
// TestProviderModelOfferRevisionComponent проверяет квитанции владельца и оценку фактической ревизии исполнения после смены действующего тарифа.
func TestProviderModelOfferRevisionComponent(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	pool := newIsolatedAssistantComponentPool(t, ctx)
	defer pool.Close()
	repository := newSyntheticRuntimeComponentRepository(t, ctx, pool)
	seedObservedCatalogFixture(t, ctx, repository)
	service, err := platformservice.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	principal := func(workload, operation, actor, tenant string) value.Principal {
		return resolvedTestPrincipal(t, ctx, repository, platformrepo.ProofPrincipalInput{ExternalActorID: actor, ExternalTenantID: tenant, CallerWorkload: workload, Operation: operation}, workload)
	}
	owner := principal("control-api-gateway", "platform.query.provider-accounts.list", "20000000-0000-4000-8000-000000000001", "20000000-0000-4000-8000-000000000002")
	worker := principal("runtime-controller", "platform.runtime.execution.claim", "kodex-system-subject", "kodex-installation")
	completion := principal("runtime-controller", "platform.runtime.execution.complete", "kodex-system-subject", "kodex-installation")
	accounts, _, _, err := service.ListProviderAccounts(ctx, owner, query.Filter{})
	if err != nil || len(accounts) != 1 {
		t.Fatalf("fixture account lookup: count=%d err=%v", len(accounts), err)
	}
	account := accounts[0]
	spec := entity.ProviderModelOfferSpec{Title: "Synthetic text tariff", PricingKind: "METERED", Currency: "USD", Tools: "UNKNOWN", StructuredOutput: "UNKNOWN", Streaming: "UNKNOWN",
		Family: "manual", ContextTokens: new(int64(8100)), OutputTokens: new(int64(3100)),
		ReasoningEfforts: []string{"custom", "high"}, ReasoningBudgetMin: new(int64(15)), ReasoningBudgetMax: new(int64(65)),
		Tariffs: []entity.ModelDiscoveryTariff{
			{Direction: "INPUT", Modality: "text", Unit: "MILLION_TOKENS", Amount: "2"},
			{Direction: "OUTPUT", Modality: "text", Unit: "MILLION_TOKENS", Amount: "8"},
		}}
	input := entity.ProviderModelOfferCreate{ModelID: "gpt-5", Plan: "standard", Spec: spec}
	create := value.Mutation{IdempotencyKey: "offer-component-create"}
	first, err := service.CreateProviderModelOffer(ctx, owner, account.Ref, create, input)
	if err != nil || first.Ref == "" || first.Version != 1 || first.AccountRef != account.Ref {
		t.Fatalf("create tariff revision: %v", err)
	}
	replay, err := service.CreateProviderModelOffer(ctx, owner, account.Ref, create, input)
	if err != nil || replay.Ref != first.Ref || replay.Version != 1 {
		t.Fatalf("exact create replay: %v", err)
	}
	verifyManualOfferAfterRefresh(t, ctx, repository, service, owner, account, first)
	other := owner
	other.AuthorityTenant = "20000000-0000-4000-8000-000000000099"
	if result, outErr := service.ListProviderModelOffers(ctx, other, account.Ref); outErr == nil || len(result.Items) != 0 {
		t.Fatal("foreign tenant received tariff metadata")
	}
	execute := func(kind command.Kind, actor value.Principal, key string, payload any) command.Result {
		t.Helper()
		result, executeErr := service.Execute(ctx, command.Command{Kind: kind, Principal: actor, Mutation: value.Mutation{IdempotencyKey: key}, Payload: payload})
		if executeErr != nil {
			t.Fatalf("execute %s: %v", kind, executeErr)
		}
		return result
	}
	project := execute(command.CreateProject, owner, "offer-component-project", command.ProjectInput{Name: "Cost fixture", Language: "en"}).Project
	agent := createLifecycleAgent(t, ctx, service, owner, project.Ref, "model-cost-operator", "Model cost operator")

	// Each new execution receives the tariff active at claim time, before the optional change.
	// Каждый запуск получает ставку на момент выдачи работы, до возможной смены тарифа.
	runWithTariff := func(suffix string, afterClaim func()) string {
		t.Helper()
		run := execute(command.LaunchRun, owner, "offer-component-run-"+suffix, command.LaunchRunInput{ProjectRef: project.Ref, Task: "Return synthetic confirmation.", Target: entity.RunTarget{Type: "AGENT", Ref: agent.Ref}}).Run
		claims := execute(command.ClaimExecution, worker, "offer-component-claim-"+suffix, command.LeaseInput{WorkloadInstance: "offer-runtime", Limit: 1}).RuntimeItems
		if len(claims) != 1 || stringMap(claims[0], "runRef") != run.Ref || stringMap(claims[0], "runtimeModel") != "gpt-5" || claims[0]["modelTariffPin"] != nil {
			t.Fatal("exact claim missing or exposed owner pricing pin")
		}

		if afterClaim != nil {
			afterClaim()
		}
		usage := entity.TokenUsage{Completeness: runtimecontract.UsagePartial, TotalTokens: 120, InputTokens: 100, OutputTokens: 20}
		claim := claims[0]
		execute(command.CompleteExecution, completion, "offer-component-complete-"+suffix, command.CompleteExecutionInput{
			LeaseRef: stringMap(claim, "leaseRef"), Fence: stringMap(claim, "fence"), Generation: runtimeRevisionMapInt64(claim, "generation"),
			Success: true, ResultSummary: "Synthetic response", Usage: usage, NativeSession: nativeCheckpointForClaimFixture(claim),
		})

		return run.Ref
	}
	initial := runWithTariff("initial", func() {
		spec.Tariffs[0].Amount = "3"
		update := value.Mutation{IdempotencyKey: "offer-component-update", ExpectedVersion: new(int64(1))}
		second, err := service.UpdateProviderModelOffer(ctx, owner, account.Ref, first.Ref, update, spec, true)
		if err != nil || second.Version != 2 || !second.Archived {
			t.Fatalf("archive newer tariff: %v", err)
		}
		if _, err := service.UpdateProviderModelOffer(ctx, owner, account.Ref, first.Ref, value.Mutation{IdempotencyKey: "offer-component-stale", ExpectedVersion: new(int64(1))}, spec, false); !errors.Is(err, errs.ErrVersionMismatch) {
			t.Fatalf("stale update outcome: %v", err)
		}
	})
	unknown := runWithTariff("archived", nil)
	restore := value.Mutation{IdempotencyKey: "offer-component-restore", ExpectedVersion: new(int64(2))}
	third, err := service.UpdateProviderModelOffer(ctx, owner, account.Ref, first.Ref, restore, spec, false)
	if err != nil || third.Version != 3 || third.Archived {
		t.Fatalf("restore offer with the new tariff: %v", err)
	}
	latest := runWithTariff("latest", nil)
	// Read all histories after the final change to detect retroactive repricing.
	// Читаем все истории после последней правки, чтобы выявить пересчёт прошлых сумм.
	checkEstimate := func(ref, state, amount, currency string) {
		t.Helper()
		events, _, _, err := service.ListRunEvents(ctx, owner, query.Filter{ResourceRef: ref, Limit: 100})
		if err != nil {
			t.Fatal(err)
		}
		count := 0
		for _, event := range events {
			if cost := event.Delta.ModelCostEstimate; cost != nil {
				if event.Type != "TURN_COMPLETED" || event.MessageKind != "FINAL_MESSAGE" || event.Delta.Execution == nil || event.Delta.Execution.RunRef != ref || cost.State != state || cost.Amount != amount || cost.Currency != currency {
					t.Fatalf("estimate was not bound to the selected tariff: %+v", cost)
				}
				count++
			}
		}
		if count != 1 {
			t.Fatalf("expected one terminal estimate, got %d", count)
		}
	}
	checkEstimate(initial, "ESTIMATED", "0.00036", "USD")
	checkEstimate(unknown, "UNKNOWN", "", "")
	checkEstimate(latest, "ESTIMATED", "0.00046", "USD")
	page, err := service.ListProviderModelOffers(ctx, owner, account.Ref)
	if err != nil || !page.CanEdit || len(page.Items) != 1 || page.Items[0].Version != 3 {
		t.Fatalf("owner did not read the latest offer revision: %v", err)
	}
	verifyPersonalOfferBoundary(t, ctx, repository, service, owner, account, third, input)
}

// verifyPersonalOfferBoundary checks both directions of isolation within the same organization.
// An organization owner cannot inspect another user's metadata or infer its version by updating it.
// verifyPersonalOfferBoundary проверяет изоляцию в обе стороны внутри одной организации.
// Владелец организации не видит чужие личные настройки и не узнаёт их версию при попытке изменить.
func verifyPersonalOfferBoundary(t *testing.T, ctx context.Context, repository *Repository, service *platformservice.Service, owner value.Principal, shared entity.ProviderAccount, sharedOffer entity.ProviderModelOffer, input entity.ProviderModelOfferCreate) {
	t.Helper()
	member, _ := previewAuthorityActor(t, ctx, repository, service, owner, "offer-personal-member", []string{"organization.view"}, entity.AccessScope{Kind: "ORGANIZATION"})
	created, err := service.Execute(ctx, command.Command{Kind: command.CreateProviderAccount, Principal: member, Mutation: value.Mutation{IdempotencyKey: "offer-personal-create"}, Payload: command.ProviderAccountInput{DefinitionKey: shared.DefinitionKey, Personal: true, Name: "Private model fixture"}})
	if err != nil || created.ProviderAccount == nil || !created.ProviderAccount.Personal {
		t.Fatal("missing member's personal account", err)
	}
	ref := created.ProviderAccount.Ref
	offer, err := service.CreateProviderModelOffer(ctx, member, ref, value.Mutation{IdempotencyKey: "offer-personal-plan"}, input)
	if err != nil || offer.Ref == "" || offer.AccountRef != ref || offer.Ref == sharedOffer.Ref {
		t.Fatal("personal offer identity crossed account scope", err)
	}
	page, err := service.ListProviderModelOffers(ctx, member, ref)
	if err != nil || !page.CanEdit || len(page.Items) != 1 || page.Items[0].Ref != offer.Ref {
		t.Fatal("member could not read personal offer", err)
	}
	if result, err := service.ListProviderModelOffers(ctx, owner, ref); !errors.Is(err, errs.ErrNotFound) || len(result.Items) != 0 {
		t.Fatal("organization owner saw personal offer", err)
	}
	stale := value.Mutation{IdempotencyKey: "offer-personal-denied", ExpectedVersion: new(int64(11))}
	if _, err := service.UpdateProviderModelOffer(ctx, owner, ref, offer.Ref, stale, input.Spec, true); !errors.Is(err, errs.ErrNotFound) {
		t.Fatal("organization owner resolved personal offer version", err)
	}
	if _, err := service.UpdateProviderModelOffer(ctx, member, shared.Ref, sharedOffer.Ref, stale, input.Spec, true); !errors.Is(err, errs.ErrNotFound) && !errors.Is(err, errs.ErrForbidden) {
		t.Fatal("member resolved shared offer version", err)
	}
}

// verifyManualOfferAfterRefresh forces a fresh catalog observation and reads back both sources.
// Manual metadata stays attached to the account without authorizing additional reasoning modes.
// verifyManualOfferAfterRefresh запрашивает новое наблюдение каталога и перечитывает оба источника.
// Ручные свойства остаются у аккаунта и не разрешают модели дополнительные режимы рассуждения.
func verifyManualOfferAfterRefresh(t *testing.T, ctx context.Context, repository *Repository, service *platformservice.Service, owner value.Principal, account entity.ProviderAccount, offer entity.ProviderModelOffer) {
	t.Helper()
	filter := query.Filter{Query: offer.ModelID}
	before, err := service.ListModelCatalog(ctx, owner, account.DefinitionKey, account.Ref, filter)
	if err != nil || len(before.Models) != 1 || before.Models[0].ID != offer.ModelID || before.Models[0].DefaultReasoningEffort != "high" {
		t.Fatal("missing initial catalog qualification", err)
	}
	refresh, err := service.Execute(ctx, command.Command{Kind: command.VerifyProviderAuthorization, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "offer-component-refresh", ExpectedVersion: &account.Version},
		Payload:  command.ProviderAccountInput{AccountRef: account.Ref}})
	if err != nil || refresh.ProviderAccount == nil || refresh.ProviderAccount.Verification == nil || refresh.ProviderAccount.Verification.State != "PENDING" {
		t.Fatal("manual catalog refresh was not scheduled", err)
	}
	seedObservedCatalogFixture(t, ctx, repository, func(observation *platformrepo.ProviderModelCatalogObservation) {
		observation.Models[0].DefaultReasoningEffort = "low"
	})
	after, err := service.ListModelCatalog(ctx, owner, account.DefinitionKey, account.Ref, filter)
	if err != nil || after.Status == nil || after.Status.State != "READY" || after.Digest == before.Digest || len(after.Models) != 1 ||
		after.Models[0].ID != offer.ModelID || after.Models[0].DefaultReasoningEffort != "low" || slices.Contains(after.Models[0].ReasoningEfforts, "custom") {
		t.Fatal("refreshed catalog did not preserve the provider's reasoning scope", err)
	}
	page, err := service.ListProviderModelOffers(ctx, owner, account.Ref)
	if err != nil || len(page.Items) != 1 || page.Items[0].Ref != offer.Ref || page.Items[0].Version != offer.Version ||
		!reflect.DeepEqual(page.Items[0].Spec, offer.Spec) {
		t.Fatal("catalog refresh changed a manual offer", err)
	}
}
