package platform

import (
	"context"
	"errors"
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
	run := execute(command.LaunchRun, owner, "offer-component-run", command.LaunchRunInput{ProjectRef: project.Ref, Task: "Return synthetic confirmation.", Target: entity.RunTarget{Type: "AGENT", Ref: agent.Ref}}).Run
	claims := execute(command.ClaimExecution, worker, "offer-component-claim", command.LeaseInput{WorkloadInstance: "offer-runtime", Limit: 1}).RuntimeItems
	if len(claims) != 1 || stringMap(claims[0], "runtimeModel") != "gpt-5" || claims[0]["modelTariffPin"] != nil {
		t.Fatal("exact claim missing or exposed owner pricing pin")
	}
	spec.Tariffs[0].Amount = "3"
	update := value.Mutation{IdempotencyKey: "offer-component-update", ExpectedVersion: new(int64(1))}
	second, err := service.UpdateProviderModelOffer(ctx, owner, account.Ref, first.Ref, update, spec, true)
	if err != nil || second.Version != 2 || !second.Archived {
		t.Fatalf("archive newer tariff: %v", err)
	}
	if _, err := service.UpdateProviderModelOffer(ctx, owner, account.Ref, first.Ref, value.Mutation{IdempotencyKey: "offer-component-stale", ExpectedVersion: new(int64(1))}, spec, false); !errors.Is(err, errs.ErrVersionMismatch) {
		t.Fatalf("stale update outcome: %v", err)
	}
	usage := entity.TokenUsage{Completeness: runtimecontract.UsagePartial, TotalTokens: 120, InputTokens: 100, OutputTokens: 20}
	claim := claims[0]
	execute(command.CompleteExecution, completion, "offer-component-complete", command.CompleteExecutionInput{
		LeaseRef: stringMap(claim, "leaseRef"), Fence: stringMap(claim, "fence"), Generation: runtimeRevisionMapInt64(claim, "generation"),
		Success: true, ResultSummary: "Synthetic response", Usage: usage, NativeSession: nativeCheckpointForClaimFixture(claim),
	})
	events, _, _, err := service.ListRunEvents(ctx, owner, query.Filter{ResourceRef: run.Ref, Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, event := range events {
		if cost := event.Delta.ModelCostEstimate; cost != nil {
			if cost.State != "ESTIMATED" || cost.Amount != "0.00036" || cost.Currency != "USD" || event.Delta.Execution == nil {
				t.Fatalf("estimate was not bound to the old tariff: %+v", cost)
			}
			count++
		}
	}
	if count != 1 {
		t.Fatalf("expected one terminal estimate, got %d", count)
	}
	page, err := service.ListProviderModelOffers(ctx, owner, account.Ref)
	if err != nil || !page.CanEdit || len(page.Items) != 1 || page.Items[0].Version != 2 {
		t.Fatalf("owner did not read the latest offer revision: %v", err)
	}
}
