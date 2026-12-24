package platform

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/codex-k8s/kodex/libs/go/integrationpackage"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	port "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	platformservice "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/query"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/jackc/pgx/v5"
)

// testMattermostNotificationSubscriptions proves shared and personal authority, exact one-time provider admission,
// safe receipt history, and owner-backed terminal enqueue. No external operation is sent by this fixture.
// testMattermostNotificationSubscriptions проверяет общие и личные права, однократный допуск, безопасную историю
// и постановку уведомления о завершении владельцем. Оснастка не выполняет внешнюю отправку.
func testMattermostNotificationSubscriptions(t *testing.T, ctx context.Context, repository *Repository, service *platformservice.Service, owner value.Principal, connectionRef, originalRunRef string) {
	t.Helper()
	if err := repository.ConfigureInteractionPublicOrigin("https://kodex.example.test"); err != nil {
		t.Fatal(err)
	}
	run, err := service.GetRun(ctx, owner, originalRunRef)
	if err != nil {
		t.Fatal("read original fixture Run", err)
	}
	connection, err := service.GetIntegrationConnection(ctx, owner, connectionRef)
	if err != nil {
		t.Fatal("read exact fixture connection", err)
	}
	resolved, err := repository.ResolvePrincipal(ctx, owner)
	if err != nil {
		t.Fatal("resolve fixture principal", err)
	}
	current, err := repository.resolveScope(ctx, resolved)
	if err != nil {
		t.Fatal("resolve fixture owner scope", err)
	}
	userID, botID, teamID, sharedID, directID := strings.Repeat("u", 26), strings.Repeat("b", 26), strings.Repeat("t", 26), strings.Repeat("c", 26), strings.Repeat("d", 26)
	if _, err := service.Execute(ctx, command.Command{Kind: command.BindInteractionIdentity, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "mattermost-fixture-bind", ExpectedVersion: &connection.Version},
		Payload: command.InteractionIdentityInput{ConnectionRef: connectionRef, SubjectRef: current.actorRef,
			ExternalTeamRef: teamID, ExternalChannelRef: sharedID, ExternalUserDigest: fmt.Sprintf("%x", sha256.Sum256([]byte(userID)))},
	}); err != nil {
		t.Fatal("bind notification identity", err)
	}
	operator := telegramFixturePrincipal(t, ctx, repository, configureMattermostSubscriptionOperation, run.ProjectRef, false)
	reader := telegramFixturePrincipal(t, ctx, repository, readMattermostSubscriptionOperation, run.ProjectRef, false)
	historyReader := telegramFixturePrincipal(t, ctx, repository, "platform.query.interaction-deliveries.list", run.ProjectRef, false)
	claimer := interactionDeliveryFixturePrincipal(t, ctx, repository, "platform.interactions.deliveries.claim")
	beginner := interactionDeliveryFixturePrincipal(t, ctx, repository, "platform.interactions.deliveries.begin")
	completer := interactionDeliveryFixturePrincipal(t, ctx, repository, "platform.interactions.deliveries.complete")
	for _, fixture := range []struct {
		name, recipientID, targetChannel string
		personal                         bool
	}{
		{name: "project", targetChannel: sharedID},
		{name: "personal", recipientID: userID, targetChannel: directID, personal: true},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			project := run.ProjectRef
			payload := port.MattermostSubscriptionConfigure{ProjectRef: project, Action: "SAVE", Personal: fixture.personal,
				ConnectionRef: connectionRef, RecipientUserID: fixture.recipientID, EventTypes: []string{"FINISHED", "FAILED", "HUMAN_GATE"}}
			if fixture.personal {
				unbound := payload
				unbound.RecipientUserID = strings.Repeat("x", 26)
				if _, err := service.ConfigureMattermostSubscription(ctx, operator, value.Mutation{IdempotencyKey: "mattermost-fixture-unbound"}, unbound); !errors.Is(err, errs.ErrConflict) {
					t.Fatalf("unbound external user accepted: %v", err)
				}
			}
			before, err := service.ConfigureMattermostSubscription(ctx, operator, value.Mutation{IdempotencyKey: "mattermost-fixture-save-" + fixture.name}, payload)
			if err != nil || before.State != "CHECK_REQUIRED" {
				t.Fatalf("save: state=%q error=%v", before.State, err)
			}
			testMutation := value.Mutation{IdempotencyKey: "mattermost-fixture-test-" + fixture.name, ExpectedVersion: &before.Version}
			testInput := port.MattermostSubscriptionConfigure{ProjectRef: project, Personal: fixture.personal, Action: "TEST"}
			for attempt := range 2 {
				checking, err := service.ConfigureMattermostSubscription(ctx, operator, testMutation, testInput)
				if err != nil || checking.State != "CHECKING" || checking.Version != before.Version {
					t.Fatalf("test intent repetition %d: state=%q error=%v", attempt, checking.State, err)
				}
			}
			items, err := service.ClaimInteractionDeliveries(ctx, claimer, "mattermost-fixture-worker", 8)
			if err != nil || len(items) != 1 {
				t.Fatalf("lease claim count=%d error=%v", len(items), err)
			}
			claim := items[0]
			pin, ok := claim["mattermostNotification"].(integrationpackage.MattermostNotificationSnapshot)
			if !ok || pin.RunRef != "" || pin.EventType != "TEST" || pin.RecipientUserID != fixture.recipientID {
				t.Fatal("TEST lease changed its scope or depended on a Run")
			}
			observedChannel := sharedID
			if fixture.personal {
				observedChannel = ""
			}
			observation := entity.MattermostNotificationObservation{BotUserID: botID, TeamID: teamID, ProjectChannelID: sharedID, ChannelID: observedChannel}
			input := port.InteractionDeliveryBeginInput{DeliveryRef: stringMap(claim, "deliveryRef"), LeaseRef: stringMap(claim, "leaseRef"),
				Fence: stringMap(claim, "fence"), Generation: claim["generation"].(int64), InputDigest: stringMap(claim, "mattermostInputDigest"),
				MattermostNotification: &observation}
			admission, err := service.BeginInteractionDelivery(ctx, beginner, input)
			if err != nil || !admission.Allowed || admission.AlreadyStarted {
				t.Fatalf("initial admission was refused: %v", err)
			}
			replay, err := service.BeginInteractionDelivery(ctx, beginner, input)
			if err != nil || replay.Allowed || !replay.AlreadyStarted {
				t.Fatalf("replayed admission allowed another write: %v", err)
			}
			res, err := service.Execute(ctx, command.Command{Kind: command.CompleteInteractionDelivery, Principal: completer,
				Mutation: value.Mutation{IdempotencyKey: "mattermost-fixture-complete-" + fixture.name},
				Payload: command.InteractionDeliveryInput{DeliveryRef: input.DeliveryRef, LeaseRef: input.LeaseRef, Fence: input.Fence,
					Generation: input.Generation, InputDigest: input.InputDigest, Success: true,
					MattermostNotificationReceipt: &entity.MattermostNotificationReceipt{
						MattermostNotificationObservation: entity.MattermostNotificationObservation{BotUserID: botID, TeamID: teamID, ChannelID: fixture.targetChannel},
						PostID:                            strings.Repeat("p", 26)}}})
			if err != nil || stringMap(res.Runtime, "state") != "SUCCEEDED" {
				t.Fatalf("complete test intent: %v", err)
			}
			active, _, err := service.GetMattermostSubscription(ctx, reader, project, fixture.personal)
			if err != nil || active == nil || active.State != "ACTIVE" {
				t.Fatalf("test receipt did not activate exact subscription: %v", err)
			}
			history, _, err := service.ListInteractionDeliveries(ctx, historyReader, query.Filter{
				ProjectRef: project, InteractionDeliveryProvider: "MATTERMOST", PersonalTelegram: fixture.personal, Page: query.Page{Size: 20}})
			if err != nil || len(history) != 1 || history[0].EventType != "TEST" || history[0].RunRef != "" || history[0].ReceiptRef != input.DeliveryRef {
				t.Fatalf("safe TEST history count=%d error=%v", len(history), err)
			}
		})
	}
	tx, err := repository.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var runID, projectID string
	if err := tx.QueryRow(ctx, interactionApprovalFixture, pgx.StrictNamedArgs{"run_ref": "mattermost_fixture_terminal",
		"node_ref": "mattermost_fixture_terminal_node", "grant_ref": "mattermost_fixture_existing_grant", "capability": "mattermost.notifications",
		"original_run_ref": originalRunRef, "connection_ref": connectionRef}).Scan(&runID, &projectID); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, interactionApprovalRoot, runID); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := repository.enqueueMattermostNotificationsTx(ctx, tx, current, projectID, runID, ""); err != nil {
			t.Fatal("terminal notification enqueue", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	items, err := service.ClaimInteractionDeliveries(ctx, claimer, "mattermost-terminal-fixture", 8)
	if err != nil || len(items) != 2 {
		t.Fatalf("both consented audiences did not receive one terminal intent each: count=%d error=%v", len(items), err)
	}
	for _, item := range items {
		pin, ok := item["mattermostNotification"].(integrationpackage.MattermostNotificationSnapshot)
		if !ok || pin.RunRef != "mattermost_fixture_terminal" || pin.EventType != "FINISHED" {
			t.Fatal("terminal intent is missing its exact source")
		}
		payload := command.InteractionDeliveryInput{DeliveryRef: stringMap(item, "deliveryRef"), LeaseRef: stringMap(item, "leaseRef"),
			Fence: stringMap(item, "fence"), Generation: item["generation"].(int64), ConfirmedNoEffect: true,
			SafeErrorCode: "INTERACTION_FORBIDDEN"}
		key := "mattermost-definite-failure-" + payload.DeliveryRef
		completion := command.Command{Kind: command.CompleteInteractionDelivery, Principal: completer,
			Mutation: value.Mutation{IdempotencyKey: key + "-legacy"}, Payload: payload}
		if _, err := service.Execute(ctx, completion); !errors.Is(err, errs.ErrConflict) {
			t.Fatalf("legacy completion accepted a notifier lease: %v", err)
		}
		payload.InputDigest = stringMap(item, "mattermostInputDigest")
		payload.MattermostNotificationReceipt = &entity.MattermostNotificationReceipt{}
		completion.Mutation.IdempotencyKey = key
		completion.Payload = payload
		res, err := service.Execute(ctx, completion)
		if err != nil || stringMap(res.Runtime, "state") != "FAILED" || res.Runtime["coreRunAffected"] != false {
			t.Fatalf("typed failure did not leave the original Run unchanged: %v", err)
		}
	}
	if repeated, err := service.ClaimInteractionDeliveries(ctx, claimer, "mattermost-fixture-no-retry", 8); err != nil || len(repeated) != 0 {
		t.Fatalf("non-retryable terminal delivery reentered the queue: count=%d error=%v", len(repeated), err)
	}
}
