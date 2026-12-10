package platform

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	platformrepo "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/modelcatalog"
	platformservice "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// TestProviderRegistrationAccountComponent covers exact published definitions, contention, stale
// receipts and account/receipt/event cardinality with an isolated PostgreSQL installation.
// TestProviderRegistrationAccountComponent проверяет точные опубликованные определения,
// конкуренцию, повтор квитанции и число аккаунтов, квитанций и событий в одноразовой PostgreSQL.
func TestProviderRegistrationAccountComponent(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	pool := newIsolatedAssistantComponentPool(t, ctx)
	defer pool.Close()

	original := runtimecontract.ModelProviderConfiguration{
		Schema: runtimecontract.ModelProviderConfigurationSchema, ManagedBy: "git", SourceRevision: strings.Repeat("a", 40),
		Engine: "opencode", EngineVersion: runtimecontract.OpenCodeVersion, ToolMode: "managed_mcp",
		ProviderID: "registration-fixture", BaseURL: "https://models.example.com/v1", AddressCIDRs: []string{"8.8.8.8/32"},
		API: runtimecontract.ModelAPIResponses, RouteKind: "DIRECT",
		Models: []runtimecontract.ModelProviderModel{{
			ID: "gpt-5", ContextWindowTokens: 32768, MaximumOutputTokens: 4096,
			ReasoningEffort: &runtimecontract.ModelReasoningEffortPolicy{AllowedEfforts: []string{"low", "high"}, DefaultEffort: "low"},
		}},
	}
	publish := func(profile runtimecontract.ModelProviderConfiguration) (*Repository, *platformservice.Service) {
		t.Helper()
		repository := newConfiguredAssistantComponentRepository(t, pool, "gpt-5")
		if err := repository.ConfigureModelProvider(profile, "gpt-5"); err != nil {
			t.Fatal("configure the registered provider", err)
		}
		if err := repository.Bootstrap(ctx); err != nil {
			t.Fatal("publish the installed provider definition", err)
		}
		service, err := platformservice.New(repository)
		if err != nil {
			t.Fatal(err)
		}
		return repository, service
	}
	repository, firstService := publish(original)
	owner := resolvedTestPrincipal(t, ctx, repository, platformrepo.ProofPrincipalInput{
		ExternalActorID: "20000000-0000-4000-8000-000000000001", ExternalTenantID: "20000000-0000-4000-8000-000000000002",
		CallerWorkload: "control-api-gateway", Operation: "platform.command.provider-accounts.create",
	}, "control-api-gateway")
	fingerprint := modelcatalog.RegistrationSHA256(original)
	if fingerprint == "" {
		t.Fatal("the installed public profile did not produce a registration fingerprint")
	}

	newAccount := func(key, definition, expected string) command.Command {
		return command.Command{Kind: command.CreateProviderAccount, Principal: owner, Mutation: value.Mutation{IdempotencyKey: key},
			Payload: command.ProviderAccountInput{Name: key, DefinitionKey: definition, ExpectedRegistrationSHA256: expected}}
	}
	assertRejected := func(service *platformservice.Service, input command.Command, want error) {
		t.Helper()
		var before, after struct{ accounts, receipts, audit, events int64 }
		readCounts := func() (int64, int64, int64, int64) {
			t.Helper()
			var accounts, receipts, audit, events int64
			if err := pool.QueryRow(ctx, `SELECT
				(SELECT count(*) FROM control_plane.provider_accounts WHERE name=$1),
				(SELECT count(*) FROM control_plane.idempotency_receipts WHERE idempotency_key=$1),
				(SELECT count(*) FROM control_plane.audit_events WHERE action='controlplane.create_provider_account'),
				(SELECT count(*) FROM control_plane.outbox_events WHERE convert_from(payload,'UTF8')::jsonb->>'eventName'='PROVIDER_ACCOUNT_CHANGED')`,
				input.Mutation.IdempotencyKey).Scan(&accounts, &receipts, &audit, &events); err != nil {
				t.Fatal("read durable effect counts", err)
			}
			return accounts, receipts, audit, events
		}
		before.accounts, before.receipts, before.audit, before.events = readCounts()
		if result, err := service.Execute(ctx, input); !errors.Is(err, want) || result.ProviderAccount != nil {
			t.Fatalf("registration gate expected %v, got %v", want, err)
		}
		after.accounts, after.receipts, after.audit, after.events = readCounts()
		if before != after {
			t.Fatal("rejected registration request changed durable account state, receipt, audit or outbox")
		}
	}
	assertRejected(firstService, newAccount("registration-malformed", original.DefinitionKey(), strings.ToUpper(fingerprint)), errs.ErrInvalid)
	assertRejected(firstService, newAccount("registration-other-fingerprint", original.DefinitionKey(), strings.Repeat("0", 64)), errs.ErrConflict)
	assertRejected(firstService, newAccount("registration-no-definition", "opencode-unavailable", fingerprint), errs.ErrConflict)

	accepted := newAccount("registration-replay", original.DefinitionKey(), fingerprint)
	lock, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lock.Rollback(ctx) }()
	var locked string
	if err := lock.QueryRow(ctx, "SELECT stable_key FROM control_plane.provider_definitions WHERE stable_key=$1 FOR NO KEY UPDATE",
		original.DefinitionKey()).Scan(&locked); err != nil || locked != original.DefinitionKey() {
		t.Fatal("hold a competing publication lock", err)
	}
	assertRejected(firstService, accepted, errs.ErrUnavailable)
	if err := lock.Rollback(ctx); err != nil {
		t.Fatal("release publication lock", err)
	}
	created, err := firstService.Execute(ctx, accepted)
	if err != nil || created.ProviderAccount == nil || created.ProviderAccount.DefinitionKey != original.DefinitionKey() ||
		created.ProviderAccount.State != "PENDING_AUTHORIZATION" {
		t.Fatalf("exact registration create did not use the installed definition: %v", err)
	}

	current, err := original.Clone()
	if err != nil {
		t.Fatal(err)
	}
	current.SourceRevision = strings.Repeat("b", 40)
	current.Models[0].ReasoningEffort.DefaultEffort = "high"
	currentFingerprint := modelcatalog.RegistrationSHA256(current)
	if currentFingerprint == "" || currentFingerprint == fingerprint {
		t.Fatal("fixture publication did not change the registration fingerprint")
	}
	_, currentService := publish(current)
	assertRejected(currentService, newAccount("registration-stale", current.DefinitionKey(), fingerprint), errs.ErrConflict)
	assertRejected(firstService, newAccount("registration-stale-worker", current.DefinitionKey(), currentFingerprint), errs.ErrConflict)
	assertRejected(currentService, newAccount("registration-replay", current.DefinitionKey(), currentFingerprint), errs.ErrIdempotencyReuse)

	replayed, err := currentService.Execute(ctx, accepted)
	if err != nil || replayed.ProviderAccount == nil || replayed.ProviderAccount.Ref != created.ProviderAccount.Ref {
		t.Fatalf("publication changed the successful idempotent receipt: %v", err)
	}
	var accounts, audits, events int
	if err := pool.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM control_plane.provider_accounts WHERE name='registration-replay'),
		(SELECT count(*) FROM control_plane.audit_events WHERE resource_ref=$1 AND action='controlplane.create_provider_account'),
		(SELECT count(*) FROM control_plane.outbox_events WHERE convert_from(payload,'UTF8')::jsonb->>'aggregateRef'=$1
		 AND convert_from(payload,'UTF8')::jsonb->>'eventName'='PROVIDER_ACCOUNT_CHANGED')`, created.ProviderAccount.Ref).Scan(&accounts, &audits, &events); err != nil ||
		accounts != 1 || audits != 1 || events != 1 {
		t.Fatalf("replay changed durable counts: accounts=%d audits=%d events=%d err=%v", accounts, audits, events, err)
	}
	for _, request := range []command.Command{
		newAccount("registration-current", current.DefinitionKey(), currentFingerprint),
		newAccount("registration-unpinned", current.DefinitionKey(), ""),
	} {
		if result, err := currentService.Execute(ctx, request); err != nil || result.ProviderAccount == nil {
			t.Fatalf("current or ordinary create failed: %v", err)
		}
	}
}
