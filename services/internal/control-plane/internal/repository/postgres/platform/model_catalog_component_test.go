package platform

import (
	"context"
	"errors"
	"testing"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	platformrepo "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	platformservice "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/query"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// testModelCatalogVersion checks synthetic observed catalog paging/content pins survive
// metadata-only changes, reject changed model capabilities or stale cursors and respect
// cancellation.
// testModelCatalogVersion проверяет сохранение пагинации и привязок содержимого искусственно
// наблюдаемого каталога при смене только метаданных, отклонение смены capability модели и
// устаревших курсоров и учёт отмены.
func testModelCatalogVersion(t *testing.T, ctx context.Context, repository *Repository) {
	seedObservedCatalogFixture(t, ctx, repository)
	owner := resolvedTestPrincipal(t, ctx, repository, platformrepo.ProofPrincipalInput{ExternalActorID: "20000000-0000-4000-8000-000000000001", ExternalTenantID: "20000000-0000-4000-8000-000000000002", CallerWorkload: "control-api-gateway", Operation: "platform.query.models.list"}, "control-api-gateway")
	service, err := platformservice.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	first, err := service.ListModelCatalog(ctx, owner, "opencode-synthetic", "", query.Filter{Page: query.Page{Size: 2}})
	if err != nil || first.Total != 3 || len(first.Models) != 2 || first.NextPageToken == "" || len(first.NextPageToken) > 512 ||
		len(first.Digest) != 64 || first.Revision != "mcat_"+first.Digest || first.Models[0].ID != bootstrapCatalogPagingModel ||
		len(first.Models[0].EligibleProviderAccountRefs) != 1 || !first.Models[0].Available || first.Models[1].ID != "gpt-5" {
		t.Fatalf("first effective catalog: items=%d total=%d cursor=%t error=%v", len(first.Models), first.Total, first.NextPageToken != "", err)
	}
	filter := query.Filter{Page: query.Page{Size: 2, Token: first.NextPageToken}, ExpectedCatalogRevision: first.Revision, ExpectedCatalogDigest: first.Digest}
	second, err := service.ListModelCatalog(ctx, owner, "opencode-synthetic", "", filter)
	if err != nil || second.Digest != first.Digest || second.Revision != first.Revision || second.Total != first.Total ||
		len(second.Models) != 1 || second.Models[0].ID != "non-reasoning" || !second.Models[0].Available || second.NextPageToken != "" {
		t.Fatalf("version-bound final page: items=%d total=%d cursor=%t error=%v", len(second.Models), second.Total, second.NextPageToken != "", err)
	}
	empty, err := service.ListModelCatalog(ctx, owner, "opencode-synthetic", "", query.Filter{Query: uninstalledObservedModel})
	if err != nil || empty.Total != 0 || empty.Digest != first.Digest {
		t.Fatalf("empty filtered page: %v", err)
	}
	probeOwner := resolvedTestPrincipal(t, ctx, repository, platformrepo.ProofPrincipalInput{
		ExternalActorID: "20000000-0000-4000-8000-000000000001", ExternalTenantID: "20000000-0000-4000-8000-000000000002",
		CallerWorkload: "control-api-gateway", Operation: "platform.command.provider-accounts.authorization.verify",
	}, "control-api-gateway")
	accounts, _, _, err := service.ListProviderAccounts(ctx, probeOwner, query.Filter{})
	if err != nil || len(accounts) != 1 || accounts[0].Ref != first.Models[0].EligibleProviderAccountRefs[0] {
		t.Fatalf("read the exact eligible fixture account: accounts=%d error=%v", len(accounts), err)
	}
	account := accounts[0]
	if rejected, err := service.Execute(ctx, command.Command{Kind: command.VerifyProviderAuthorization, Principal: probeOwner,
		Mutation: value.Mutation{IdempotencyKey: "catalog-observed-uninstalled-probe", ExpectedVersion: &account.Version},
		Payload:  command.ProviderAccountInput{AccountRef: account.Ref, ProbeModelID: uninstalledObservedModel},
	}); !errors.Is(err, errs.ErrConflict) || rejected.ProviderAccount != nil {
		t.Fatal("an uninstalled model acquired an execution probe through its observation", err)
	}
	filter.ExpectedCatalogDigest = "wrong"
	if _, err := service.ListModelCatalog(ctx, owner, "opencode-synthetic", "", filter); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("mismatched pin: %v", err)
	}
	if _, err := repository.pool.Exec(ctx, `UPDATE control_plane.provider_definitions SET version=version+1 WHERE stable_key='opencode-synthetic'`); err != nil {
		t.Fatal(err)
	}
	filter.ExpectedCatalogDigest = first.Digest
	if _, err := service.ListModelCatalog(ctx, owner, "opencode-synthetic", "", filter); err != nil {
		t.Fatalf("metadata-only update changed capabilities pin: %v", err)
	}
	if _, err := repository.pool.Exec(ctx, queryCatalogFixtureAdvanceAccount, owner.AuthorityTenant, first.Models[0].EligibleProviderAccountRefs[0]); err != nil {
		t.Fatal(err)
	}
	seedObservedCatalogFixture(t, ctx, repository, func(observation *platformrepo.ProviderModelCatalogObservation) {
		observation.Models[0].DefaultReasoningEffort = "low"
	})
	if _, err := service.ListModelCatalog(ctx, owner, "opencode-synthetic", "", filter); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("stale source pin: %v", err)
	}
	filter.ExpectedCatalogRevision, filter.ExpectedCatalogDigest = "", ""
	if _, err := service.ListModelCatalog(ctx, owner, "opencode-synthetic", "", filter); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("stale cursor: %v", err)
	}
	latest, err := service.ListModelCatalog(ctx, owner, "opencode-synthetic", "", query.Filter{})
	if err != nil || latest.Digest == first.Digest {
		t.Fatalf("new source revision: %v", err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := service.ListModelCatalog(canceled, owner, "opencode-synthetic", "", query.Filter{}); err == nil {
		t.Fatal("cancellation accepted")
	}
	if _, err := repository.pool.Exec(ctx, queryCatalogFixtureAdvanceAccount, owner.AuthorityTenant, first.Models[0].EligibleProviderAccountRefs[0]); err != nil {
		t.Fatal(err)
	}
	seedObservedCatalogFixture(t, ctx, repository)
}

// TestModelCatalogCursorBindsAuthority rejects a model catalog cursor under a different tenant,
// actor or signed project filter.
// TestModelCatalogCursorBindsAuthority отклоняет курсор каталога моделей при ином tenant, actor
// либо фильтре подписанного проекта.
func TestModelCatalogCursorBindsAuthority(t *testing.T) {
	first := scope{organizationID: "tenant-a", actorID: "actor-a"}
	token := encodeModelCapabilityCursor("provider", "model", "provider", "", modelCatalogActorFilter(first, "query"), "mcat_revision", "digest")
	for _, current := range []scope{{organizationID: "tenant-b", actorID: "actor-a"}, {organizationID: "tenant-a", actorID: "actor-b"}, {organizationID: "tenant-a", actorID: "actor-a", authorityProjectID: "project-b"}} {
		if _, err := decodeModelCapabilityCursor(token, "provider", "", modelCatalogActorFilter(current, "query")); !errors.Is(err, errs.ErrInvalid) {
			t.Fatal("cursor crossed authority")
		}
	}
}
