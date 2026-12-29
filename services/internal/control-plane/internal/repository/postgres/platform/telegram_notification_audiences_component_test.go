package platform

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/libs/go/integrationpackage"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	port "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	serviceplatform "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/query"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/jackc/pgx/v5"
)

// TestTelegramNotificationAudiencesComponent verifies independent project and self consent, exact root and history scope, and optional limits on disposable PostgreSQL.
// TestTelegramNotificationAudiencesComponent проверяет независимые согласия проекта и пользователя, точную область запусков и истории и необязательные пределы на временной PostgreSQL.
func TestTelegramNotificationAudiencesComponent(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	pool := newIsolatedAssistantComponentPool(t, ctx)
	defer pool.Close()
	repository := newSyntheticRuntimeComponentRepository(t, ctx, pool)
	if err := repository.ConfigureInteractionPublicOrigin("https://kodex.example.test"); err != nil {
		t.Fatal(err)
	}
	seedObservedCatalogFixture(t, ctx, repository)
	service, err := serviceplatform.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	owner := telegramFixturePrincipal(t, ctx, repository, "platform.command.projects.create", "", false)
	execute := newComponentCommandExecutor(t, ctx, service, "telegram-audiences-")
	project := execute(command.CreateProject, owner, "project", nil, command.ProjectInput{Name: "Telegram audiences fixture", Language: "en"}).Project.Ref
	agent := createLifecycleAgent(t, ctx, service, owner, project, "telegram-notification-audience-agent", "Telegram fixture agent")
	connection := telegramCreateFixtureConnection(t, ctx, repository, service, map[string]any{
		"base_url": integrationpackage.TelegramAPIOrigin, "bot_id": float64(123456), "chat_id": "-1001234", "topic": "NONE",
	}, "telegram-notification-audience-bot")
	reader := contextProjectReader(t, ctx, repository, service, owner, project, "TELEGRAM_AUDIENCES")
	actor, err := repository.ResolvePrincipal(ctx, reader)
	if err != nil {
		t.Fatal(err)
	}
	receiptAccessBinding(t, ctx, service, owner, actor.ActorID, "telegram-audiences-reader-runs", []string{"run.view"}, entity.AccessScope{Kind: "PROJECT", ProjectRef: project})
	readerBot := receiptAccessBinding(t, ctx, service, owner, actor.ActorID, "telegram-audiences-reader-bot", []string{"integration.view", "integration.manage"}, entity.AccessScope{Kind: "RESOURCE_INSTANCE", ResourceKind: "INTEGRATION", ResourceRef: connection.Ref})
	personalOwner, err := telegramManagerFixturePrincipal(ctx, repository, project, "platform.command.telegram-subscription.configure")
	if err != nil {
		t.Fatal(err)
	}
	owner = telegramFixturePrincipal(t, ctx, repository, "platform.command.telegram-subscription.configure", project, false)
	proposal := port.TelegramSubscriptionConfigure{ProjectRef: project, ConnectionRef: connection.Ref, Enabled: true, EventTypes: []string{"FINISHED"}}
	if _, err := service.ConfigureTelegramSubscription(ctx, personalOwner, value.Mutation{IdempotencyKey: "telegram-audiences-reader-shared"}, proposal); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("project reader changed shared consent: %v", err)
	}
	configure := func(principal value.Principal, key string, input port.TelegramSubscriptionConfigure) entity.TelegramSubscription {
		t.Helper()
		subscription, err := service.ConfigureTelegramSubscription(ctx, principal, value.Mutation{IdempotencyKey: "telegram-audiences-" + key}, input)
		if err != nil || subscription.Personal != input.Personal || subscription.State != "ACTIVE" || subscription.Version != 1 {
			t.Fatalf("configure %s: %v", key, err)
		}
		return subscription
	}
	proposal.DurationSeconds = 600
	shared := configure(owner, "shared", proposal)
	proposal.Personal, proposal.DurationSeconds = true, 0
	mine := configure(owner, "owner-personal", proposal)
	proposal.MaxEffects = 1
	theirs := configure(personalOwner, "reader-personal", proposal)
	if shared.ExpiresAt == nil || shared.MaxEffects != 0 || mine.ExpiresAt != nil || mine.MaxEffects != 0 || theirs.ExpiresAt != nil || theirs.MaxEffects != 1 ||
		shared.Ref == mine.Ref || shared.Ref == theirs.Ref || mine.Ref == theirs.Ref {
		t.Fatal("scope or independent optional limits were lost")
	}
	viewer := owner
	viewer.Permission = "platform.query.telegram-subscription.get"
	if channels, err := service.TelegramLaunchChannels(ctx, viewer, project); err != nil || channels.SharedRef != shared.Ref || channels.PersonalRef != mine.Ref {
		t.Fatalf("launch projection showed an incorrect personal scope: %v", err)
	}
	if item, _, err := service.GetTelegramSubscription(ctx, viewer, project, true); err != nil || item == nil || item.Ref != mine.Ref {
		t.Fatalf("administrator read another actor's personal scope: %v", err)
	}
	viewer = personalOwner
	viewer.Permission = "platform.query.telegram-subscription.get"
	if channels, err := service.TelegramLaunchChannels(ctx, viewer, project); err != nil || channels.SharedRef != shared.Ref || channels.PersonalRef != theirs.Ref {
		t.Fatalf("member's launch projection showed another personal scope: %v", err)
	}
	if item, _, err := service.GetTelegramSubscription(ctx, viewer, project, true); err != nil || item == nil || item.Ref != theirs.Ref {
		t.Fatalf("project reader could not read own scope: %v", err)
	}
	seed := func(principal value.Principal, ref string, notifications []byte) {
		t.Helper()
		resolved, err := repository.ResolvePrincipal(ctx, principal)
		if err != nil {
			t.Fatal(err)
		}
		current, err := repository.resolveScope(ctx, resolved)
		if err != nil {
			t.Fatal(err)
		}
		tx, err := pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback(ctx) }()
		var runID, projectID string
		if err := tx.QueryRow(ctx, runNotificationSourceFixture, pgx.StrictNamedArgs{"organization_id": current.organizationID, "actor_id": current.actorID,
			"project_ref": project, "agent_ref": agent.Ref, "run_ref": ref, "notifications": notifications, "explicit_personal": false}).Scan(&runID, &projectID); err != nil {
			t.Fatal(err)
		}
		for range 2 {
			if err := repository.enqueueTerminalInteractionDeliveries(ctx, tx, current, projectID, runID); err != nil {
				t.Fatal(err)
			}
		}
		if err := tx.Commit(ctx); err != nil {
			t.Fatal(err)
		}
	}
	const ownerOne, ownerTwo = "run_telegram_owner_1", "run_telegram_owner_2"
	const readerOne, readerTwo = "run_telegram_reader_1", "run_telegram_reader_2"
	sharedChoice := asJSON([]runNotificationPin{{Ref: shared.Ref, ScopeDigest: shared.ScopeDigest}})
	seed(owner, ownerOne, nil)
	seed(owner, ownerTwo, []byte("[]"))
	seed(personalOwner, readerOne, sharedChoice)
	seed(personalOwner, readerTwo, []byte("[]"))
	readHistory := func(principal value.Principal, personal bool, want ...string) {
		t.Helper()
		principal.Permission = "platform.query.interaction-deliveries.list"
		filter := query.Filter{ProjectRef: project, PersonalTelegram: personal, Page: query.Page{Size: 20}}
		items, _, err := service.ListInteractionDeliveries(ctx, principal, filter)
		if err != nil || len(items) != len(want) {
			t.Fatalf("scoped history returned %d rows instead of %d: %v", len(items), len(want), err)
		}
		refs := make(map[string]bool, len(want))
		for _, ref := range want {
			refs[ref] = true
		}
		for _, item := range items {
			if !refs[item.RunRef] {
				t.Fatalf("history showed a different audience run: %s", item.RunRef)
			}
			delete(refs, item.RunRef)
		}
	}
	// A shared subscription does not grant access to the other initiator's private chat.
	// Общая подписка не открывает историю личного чата другого инициатора.
	readHistory(owner, false, ownerOne)
	readHistory(personalOwner, false)
	readHistory(owner, true, ownerOne, ownerTwo)
	readHistory(personalOwner, true, readerOne, readerTwo)
	historian := owner
	historian.Permission = "platform.query.interaction-deliveries.list"
	_, cursor, err := service.ListInteractionDeliveries(ctx, historian, query.Filter{ProjectRef: project, PersonalTelegram: true, Page: query.Page{Size: 1}})
	if err != nil || cursor == "" {
		t.Fatalf("missing own history cursor: %v", err)
	}
	if _, _, err := service.ListInteractionDeliveries(ctx, historian, query.Filter{ProjectRef: project, Page: query.Page{Size: 1, Token: cursor}}); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("personal history cursor accepted by shared history: %v", err)
	}
	worker := telegramFixturePrincipal(t, ctx, repository, "platform.interactions.deliveries.claim", "", true)
	claims, err := service.ClaimInteractionDeliveries(ctx, worker, "telegram-audience-fixture", 12)
	if err != nil || len(claims) != 5 {
		t.Fatalf("expected five delivery intents without sharing a private run, got %d: %v", len(claims), err)
	}
	worker.Permission = "platform.interactions.deliveries.begin"
	started := map[string]int{}
	for _, claim := range claims {
		snapshot := claim["telegram"].(integrationpackage.TelegramDeliverySnapshot)
		if !snapshot.ExpiresAt.After(time.Now()) || snapshot.SubscriptionRef == mine.Ref && snapshot.RunRef != ownerOne && snapshot.RunRef != ownerTwo ||
			snapshot.SubscriptionRef == theirs.Ref && snapshot.RunRef != readerOne && snapshot.RunRef != readerTwo {
			t.Fatal("claim escaped own root or lost delivery deadline")
		}
		decision, err := service.BeginInteractionDelivery(ctx, worker, port.InteractionDeliveryBeginInput{DeliveryRef: stringMap(claim, "deliveryRef"), LeaseRef: stringMap(claim, "leaseRef"),
			Fence: stringMap(claim, "fence"), Generation: claim["generation"].(int64), InputDigest: stringMap(claim, "inputDigest")})
		wanted := snapshot.SubscriptionRef != theirs.Ref || started[theirs.Ref] == 0
		if err != nil || decision.Allowed != wanted {
			t.Fatalf("independent quota or admission: %v %v", decision, err)
		}
		if decision.Allowed {
			started[snapshot.SubscriptionRef]++
		}
	}
	if started[mine.Ref] != 2 || started[shared.Ref] != 1 || started[theirs.Ref] != 1 {
		t.Fatal("independent quota counters were not enforced")
	}
	if disabled, err := service.ConfigureTelegramSubscription(ctx, owner, value.Mutation{IdempotencyKey: "telegram-audiences-revoke-mine", ExpectedVersion: &mine.Version},
		port.TelegramSubscriptionConfigure{ProjectRef: project, Personal: true}); err != nil || disabled.Enabled {
		t.Fatalf("revoke own scope independently: %v", err)
	}
	viewer = owner
	viewer.Permission = "platform.query.telegram-subscription.get"
	if item, _, err := service.GetTelegramSubscription(ctx, viewer, project); err != nil || item == nil || item.Ref != shared.Ref || item.State != "ACTIVE" || item.UsedEffects != 1 {
		t.Fatalf("personal revoke affected shared scope: %v", err)
	}
	proposal.MaxEffects = 0
	renew := value.Mutation{IdempotencyKey: "telegram-audiences-reader-renew", ExpectedVersion: &theirs.Version}
	if _, err := service.ConfigureTelegramSubscription(ctx, personalOwner, renew, proposal); err != nil {
		t.Fatalf("renew only the member's budget: %v", err)
	}
	seed(personalOwner, "run_telegram_reader_revoked", []byte("[]"))
	waiting := telegramClaimFixture(t, ctx, repository, service)
	revoker := telegramFixturePrincipal(t, ctx, repository, "platform.access.bindings.revoke", "", false)
	execute(command.RevokeAccessBinding, revoker, "reader-bot-revoke", &readerBot.Version, command.AccessBindingInput{BindingRef: readerBot.Ref})
	if decision, err := service.BeginInteractionDelivery(ctx, worker, waiting); err != nil || decision.Allowed || decision.SafeErrorCode != "TELEGRAM_SCOPE_REVOKED" {
		t.Fatalf("revoked personal connection approval issued a delivery: %v %v", decision, err)
	}
	if _, err := service.ConfigureTelegramSubscription(ctx, personalOwner, renew, proposal); !errors.Is(err, errs.ErrNotFound) && !errors.Is(err, errs.ErrForbidden) {
		t.Fatalf("personal receipt replay bypassed revoked connection permission: %v", err)
	}
	readOwner := personalOwner
	readOwner.Permission = "platform.query.telegram-subscription.get"
	prior, canManage, err := service.GetTelegramSubscription(ctx, readOwner, project, true)
	if err != nil || !canManage || prior == nil || prior.Ref != theirs.Ref || prior.State == "ACTIVE" {
		t.Fatal("revoked service connection hid the member's own inactive subscription", err)
	}
	release := value.Mutation{IdempotencyKey: "telegram-audiences-detach-revoked-bot", ExpectedVersion: &prior.Version}
	detached, err := service.ConfigureTelegramSubscription(ctx, personalOwner, release,
		port.TelegramSubscriptionConfigure{ProjectRef: project, Personal: true, Enabled: false})
	if err != nil || detached.Enabled || detached.Ref != theirs.Ref {
		t.Fatal("member could not detach a previously revoked service destination", err)
	}
}
