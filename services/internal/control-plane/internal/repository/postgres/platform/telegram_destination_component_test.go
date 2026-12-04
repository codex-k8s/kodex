package platform

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/libs/go/controlplaneclient"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	port "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	serviceplatform "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/query"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// telegramDestinationMaterializer returns an exact synthetic descriptor and counts writes without accessing Kubernetes.
// telegramDestinationMaterializer выдаёт точный синтетический дескриптор, считая записи без обращения к Kubernetes.
type telegramDestinationMaterializer struct {
	refWrites []string
}

// Materialize keeps only a digest of fixture bytes and returns a fresh synthetic resource version.
// Materialize оставляет только digest тестовых байтов и выдаёт синтетическую версию ресурса.
func (fixture *telegramDestinationMaterializer) Materialize(_ context.Context, key string, secret []byte) (serviceplatform.MaterializedCredential, error) {
	fixture.refWrites = append(fixture.refWrites, key)
	digest := sha256.Sum256(secret)
	return serviceplatform.MaterializedCredential{
		SecretRef: "kodex-system/kodex-integration-credentials#" + key,
		SecretUID: "11111111-1111-4111-8111-111111111111", SecretResourceVersion: "1",
		ContentSHA256: hex.EncodeToString(digest[:]),
	}, nil
}

// TestPersonalTelegramDestinationComponent checks ordinary-member setup, the real leased verification,
// private subscription isolation and rotation, and stale completion after revoke in disposable PostgreSQL.
// TestPersonalTelegramDestinationComponent проверяет настройку участником, штатную проверку с арендой,
// изоляцию и смену закрытой подписки, устаревшее завершение после отключения во временной PostgreSQL.
func TestPersonalTelegramDestinationComponent(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	pool := newIsolatedAssistantComponentPool(t, ctx)
	defer pool.Close()
	repository := newSyntheticRuntimeComponentRepository(t, ctx, pool)
	if err := repository.ConfigureInteractionPublicOrigin("https://kodex.example.test"); err != nil {
		t.Fatal(err)
	}
	seedObservedCatalogFixture(t, ctx, repository)
	materializer := &telegramDestinationMaterializer{}
	service, err := serviceplatform.New(repository, serviceplatform.WithCredentialMaterializer(materializer))
	if err != nil {
		t.Fatal(err)
	}
	owner := telegramFixturePrincipal(t, ctx, repository, "platform.command.projects.create", "", false)
	execute := newComponentCommandExecutor(t, ctx, service, "telegram-destination-")
	project := execute(command.CreateProject, owner, "project", nil,
		command.ProjectInput{Name: "Personal Telegram fixture", Language: "en"}).Project.Ref
	otherProject := execute(command.CreateProject, owner, "other-project", nil,
		command.ProjectInput{Name: "Another Telegram fixture", Language: "en"}).Project.Ref
	contextProjectReader(t, ctx, repository, service, owner, project, "PERSONAL_TELEGRAM")
	principal := func(operation string) value.Principal {
		t.Helper()
		person, err := telegramManagerFixturePrincipal(ctx, repository, project, operation)
		if err != nil {
			t.Fatal("resolve ordinary project member", err)
		}
		return person
	}
	configure := principal(controlplaneclient.ConfigurePersonalTelegramDestinationOperation)
	reader := principal(controlplaneclient.ReadPersonalTelegramDestinationOperation)
	if row, err := service.GetPersonalTelegramDestination(ctx, reader, project); err != nil || row != nil {
		t.Fatal("new personal setup is not empty", err)
	}
	if _, err := service.GetPersonalTelegramDestination(ctx, reader, otherProject); !errors.Is(err, errs.ErrNotFound) {
		t.Fatal("signed project did not constrain read", err)
	}
	ownerConfigure := telegramFixturePrincipal(t, ctx, repository, controlplaneclient.ConfigurePersonalTelegramDestinationOperation, project, false)
	if _, err := service.ConfigurePersonalTelegramDestination(ctx, configure, value.Mutation{IdempotencyKey: "personal-telegram-wrong-scope"},
		otherProject, "1234567", []byte("123999:synthetic_member_bot_token")); !errors.Is(err, errs.ErrNotFound) || len(materializer.refWrites) != 0 {
		t.Fatal("foreign project reached credential storage", err)
	}
	configureToken := func(person value.Principal, name, chat, token string) (entity.PersonalTelegramDestination, error) {
		t.Helper()
		return service.ConfigurePersonalTelegramDestination(ctx, person, value.Mutation{IdempotencyKey: "personal-telegram-" + name},
			project, chat, []byte(token))
	}
	const memberToken = "123999:synthetic_member_bot_token"
	mine, err := configureToken(configure, "alpha", "1234567", memberToken)
	if err != nil || mine.State != "CHECKING" || !mine.CredentialConfigured {
		t.Fatal("ordinary member could not queue the private verification", err)
	}
	replay, err := configureToken(configure, "alpha", "1234567", memberToken)
	if err != nil || replay != mine {
		t.Fatal("identical retry replaced the pending verification", err)
	}
	if _, err := configureToken(configure, "alpha", "1234568", memberToken); !errors.Is(err, errs.ErrIdempotencyReuse) {
		t.Fatal("changed proposal recovered an existing receipt", err)
	}
	other, err := configureToken(ownerConfigure, "beta", "-1001234567", "456999:synthetic_fixture_group_bot")
	if err != nil || mine.ConnectionRef == other.ConnectionRef || len(materializer.refWrites) != 2 || materializer.refWrites[0] == materializer.refWrites[1] {
		t.Fatal("owner and member did not receive independent private connections", err)
	}
	catalog := telegramFixturePrincipal(t, ctx, repository, "platform.query.integration-connections.list", "", false)
	connections, _, err := service.ListIntegrationConnections(ctx, catalog, query.Filter{DefinitionKey: "telegram"})
	if err != nil || len(connections) != 0 {
		t.Fatal("private connection became visible in the owner catalog", err)
	}
	catalog.Permission = "platform.query.integration-connections.get"
	if _, err := service.GetIntegrationConnection(ctx, catalog, mine.ConnectionRef); !errors.Is(err, errs.ErrNotFound) && !errors.Is(err, errs.ErrForbidden) {
		t.Fatal("owner could read another actor's private connection by ref", err)
	}
	worker := telegramFixturePrincipal(t, ctx, repository, "platform.interactions.connection-tests.claim", "", true)
	claims, err := service.ClaimIntegrationConnectionTests(ctx, worker, "private-telegram-fixture", 5)
	if err != nil || len(claims) != 2 {
		t.Fatal("expected one read-only test per destination", len(claims), err)
	}
	complete := func(claim map[string]any) error {
		t.Helper()
		worker := worker
		worker.Permission = "platform.interactions.connection-tests.complete"
		_, err := service.Execute(ctx, command.Command{Kind: command.CompleteConnectionTest, Principal: worker,
			Mutation: value.Mutation{IdempotencyKey: "private-telegram-complete-" + stringMap(claim, "testRef")},
			Payload: command.IntegrationConnectionTestInput{TestRef: stringMap(claim, "testRef"), LeaseRef: stringMap(claim, "leaseRef"),
				Fence: stringMap(claim, "fence"), Generation: claim["generation"].(int64), Success: true, ResultSummary: "TELEGRAM_CONNECTION_VERIFIED"}})
		return err
	}
	for _, claim := range claims {
		if err := complete(claim); err != nil {
			t.Fatal("complete private Telegram probe", err)
		}
	}
	latest, err := service.GetPersonalTelegramDestination(ctx, reader, project)
	if err != nil || latest == nil || latest.State != "READY" || latest.ChatID != mine.ChatID {
		t.Fatal("ordinary user could not read verified destination", err)
	}
	ownerReader := telegramFixturePrincipal(t, ctx, repository, controlplaneclient.ReadPersonalTelegramDestinationOperation, project, false)
	ownerLatest, err := service.GetPersonalTelegramDestination(ctx, ownerReader, project)
	if err != nil || ownerLatest == nil || ownerLatest.State != "READY" || ownerLatest.ChatID != other.ChatID {
		t.Fatal("owner did not read only their own group chat", err)
	}
	subscribe := principal("platform.command.telegram-subscription.configure")
	ownerSubscribe := telegramFixturePrincipal(t, ctx, repository, subscribe.Permission, project, false)
	proposal := port.TelegramSubscriptionConfigure{ProjectRef: project, ConnectionRef: mine.ConnectionRef, Personal: true,
		Enabled: true, EventTypes: []string{"FINISHED"}}
	if _, err := service.ConfigureTelegramSubscription(ctx, ownerSubscribe, value.Mutation{IdempotencyKey: "foreign-private-subscription"}, proposal); !errors.Is(err, errs.ErrForbidden) {
		t.Fatal("owner could subscribe using a different actor's private ref", err)
	}
	proposal.Personal = false
	proposal.ConnectionRef = other.ConnectionRef
	if _, err := service.ConfigureTelegramSubscription(ctx, ownerSubscribe, value.Mutation{IdempotencyKey: "private-as-shared-subscription"}, proposal); !errors.Is(err, errs.ErrForbidden) {
		t.Fatal("owner could use a personal bot for everyone's launches", err)
	}
	proposal.Personal = true
	proposal.ConnectionRef = mine.ConnectionRef
	subscription, err := service.ConfigureTelegramSubscription(ctx, subscribe, value.Mutation{IdempotencyKey: "member-private-subscription"}, proposal)
	if err != nil || subscription.State != "ACTIVE" {
		t.Fatal("ordinary user could not subscribe to their own bot", err)
	}
	viewer := subscribe
	viewer.Permission = "platform.query.telegram-subscription.get"
	if channels, err := service.TelegramLaunchChannels(ctx, viewer, project); err != nil || channels.PersonalRef != subscription.Ref || channels.SharedRef != "" {
		t.Fatal("own private subscription was not the only launch choice", err)
	}
	if channels, err := service.TelegramLaunchChannels(ctx, ownerSubscribeWithPermission(ownerSubscribe, viewer.Permission), project); err != nil || channels.PersonalRef != "" {
		t.Fatal("another user could select the member's subscription", err)
	}
	changed, err := service.ConfigurePersonalTelegramDestination(ctx, configure, value.Mutation{IdempotencyKey: "member-private-chat-change",
		ExpectedVersion: &latest.Version}, project, "7654321", nil)
	if err != nil || changed.State != "CHECKING" || changed.ConnectionRef != mine.ConnectionRef {
		t.Fatal("chat change failed to preserve the same protected bot", err)
	}
	if channels, err := service.TelegramLaunchChannels(ctx, viewer, project); err != nil || channels.PersonalRef != "" {
		t.Fatal("old subscription survived a change of destination", err)
	}
	claims, err = service.ClaimIntegrationConnectionTests(ctx, worker, "private-telegram-fixture", 5)
	if err != nil || len(claims) != 1 {
		t.Fatal("changed chat did not create an independent fresh probe", err)
	}
	revoke := principal(controlplaneclient.RevokePersonalTelegramDestinationOperation)
	revoked, err := service.RevokePersonalTelegramDestination(ctx, revoke, value.Mutation{IdempotencyKey: "member-private-revoke",
		ExpectedVersion: &changed.Version}, project)
	if err != nil || revoked.State != "DISABLED" || revoked.CredentialConfigured {
		t.Fatal("revocation retained an active credential or pending eligibility", err)
	}
	if err := complete(claims[0]); !errors.Is(err, errs.ErrNotFound) && !errors.Is(err, errs.ErrForbidden) {
		t.Fatal("stale verified probe restored a revoked destination", err)
	}
	projectCommand := telegramFixturePrincipal(t, ctx, repository, "platform.command.projects.trash", project, false)
	readProject := telegramFixturePrincipal(t, ctx, repository, "platform.query.projects.get", project, false)
	currentProject, err := service.GetProject(ctx, readProject, project)
	if err != nil {
		t.Fatal(err)
	}
	trashed := execute(command.TrashProject, projectCommand, "trash", &currentProject.Version, command.ProjectLifecycleInput{Ref: project}).Project
	projectCommand = telegramFixturePrincipal(t, ctx, repository, "platform.command.projects.purge", "", false)
	execute(command.PurgeProject, projectCommand, "purge", &trashed.Version, command.ProjectLifecycleInput{Ref: project})
	candidates, err := repository.ListPendingProjectPurges(ctx, 4)
	if err != nil || len(candidates) != 1 || candidates[0].ProjectRef != project {
		t.Fatal("private Telegram project purge lost its exact parent", err)
	}
	inventory, err := repository.ProjectPurgeInventory(ctx, candidates[0])
	if err != nil || len(inventory) != 0 {
		t.Fatal("private Telegram project reports unexpected cleanup objects", err)
	}
	if err := repository.FinalizeProjectPurge(ctx, candidates[0], inventory); err != nil {
		t.Fatal("purge did not close the private Telegram project scope", err)
	}
	if _, err := service.GetPersonalTelegramDestination(ctx, reader, project); !errors.Is(err, errs.ErrNotFound) {
		t.Fatal("purged project still exposes the personal destination", err)
	}
}

// ownerSubscribeWithPermission keeps the verified actor and project while exercising a different registered read operation.
// ownerSubscribeWithPermission сохраняет проверенных пользователя и проект при проверке другой операции чтения.
func ownerSubscribeWithPermission(principal value.Principal, permission string) value.Principal {
	principal.Permission = permission
	return principal
}
