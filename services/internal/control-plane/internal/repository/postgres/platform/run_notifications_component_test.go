package platform

import (
	"context"
	_ "embed"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/libs/go/integrationpackage"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	port "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	serviceplatform "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/query"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// runNotificationSourceFixture seeds a terminal Run with an immutable test selection without executing a model.
// runNotificationSourceFixture создаёт терминальный запуск с неизменяемым тестовым выбором без исполнения модели.
//
//go:embed testdata/sql/run_notification_source_fixture.sql
var runNotificationSourceFixture string

// TestRunNotificationSelectionComponent exercises project-scoped channel discovery and exact owner
// enqueuing with no external delivery. A valid selection queues once, and empty or stale pins do not queue.
// TestRunNotificationSelectionComponent проверяет проектную видимость и точную постановку в очередь
// без внешней доставки. Верный выбор ставится в очередь один раз, пустой и устаревший пропускаются.
func TestRunNotificationSelectionComponent(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, isolatedAssistantComponentDSN(t))
	if err != nil {
		t.Fatal("open run notification database", err)
	}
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
	project, err := service.Execute(ctx, command.Command{Kind: command.CreateProject, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "run-notifications-project"},
		Payload:  command.ProjectInput{Name: "Notification selection", Purpose: "Synthetic project", Language: "ru"}})
	if err != nil || project.Project == nil {
		t.Fatal("create notification selection project", err)
	}
	projectRef := project.Project.Ref
	agent := createLifecycleAgent(t, ctx, service, owner, projectRef, "run-notifications-agent", "Notification selection agent")
	connection := telegramCreateFixtureConnection(t, ctx, repository, service, map[string]any{
		"base_url": integrationpackage.TelegramAPIOrigin, "bot_id": float64(123456), "chat_id": "123456", "topic": "NONE",
	}, "run-notification-choice")
	owner = telegramFixturePrincipal(t, ctx, repository, "platform.command.telegram-subscription.configure", projectRef, false)
	subscription, err := service.ConfigureTelegramSubscription(ctx, owner, value.Mutation{IdempotencyKey: "run-notification-subscribe"}, port.TelegramSubscriptionConfigure{
		ProjectRef: projectRef, ConnectionRef: connection.Ref, Enabled: true, EventTypes: []string{"FINISHED"}, DurationSeconds: 3600, MaxEffects: 10,
	})
	if err != nil {
		t.Fatal("configure test subscription", err)
	}
	viewer := telegramFixturePrincipal(t, ctx, repository, "platform.query.telegram-subscription.get", projectRef, false)
	if ref, err := service.TelegramLaunchChannel(ctx, viewer, projectRef); err != nil || ref != subscription.Ref {
		t.Fatal("shared channel launch projection", err)
	}
	if ref, err := service.TelegramLaunchChannel(ctx, viewer, "prj_hidden_fixture"); !errors.Is(err, errs.ErrNotFound) || ref != "" {
		t.Fatal("foreign project channel selection was exposed", err)
	}
	resolved, err := repository.ResolvePrincipal(ctx, owner)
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
	empty, err := repository.launchNotificationChannels(ctx, tx, current, projectRef, "CONTROL_CENTER", &command.RunNotificationSelection{})
	if err != nil || string(empty) != "[]" {
		t.Fatal("explicit Control Center-only selection was lost", err)
	}
	if _, err := repository.launchNotificationChannels(ctx, tx, current, projectRef, "CONTROL_CENTER", &command.RunNotificationSelection{ChannelRefs: []string{"tgs_foreign_fixture"}}); !errors.Is(err, errs.ErrConflict) {
		t.Fatal("foreign channel accepted at launch", err)
	}
	if _, err := repository.launchNotificationChannels(ctx, tx, current, projectRef, "INTEGRATION", &command.RunNotificationSelection{ChannelRefs: []string{subscription.Ref}}); !errors.Is(err, errs.ErrInvalid) {
		t.Fatal("non-browser producer obtained new notification authority", err)
	}
	selected, err := repository.launchNotificationChannels(ctx, tx, current, projectRef, "CONTROL_CENTER", &command.RunNotificationSelection{ChannelRefs: []string{subscription.Ref}})
	if err != nil || string(selected) != string(asJSON([]runNotificationPin{{Ref: subscription.Ref, ScopeDigest: subscription.ScopeDigest}})) {
		t.Fatal("launch missed the server-derived subscription pin", err)
	}
	for _, fixture := range []struct {
		ref           string
		notifications []byte
	}{
		{"run_no_channel_fixture", empty},
		{"run_stale_channel_fixture", asJSON([]runNotificationPin{{Ref: subscription.Ref, ScopeDigest: strings.Repeat("a", 64)}})},
		{"run_exact_channel_fixture", selected},
	} {
		var runID, projectID string
		if err := tx.QueryRow(ctx, runNotificationSourceFixture, pgx.StrictNamedArgs{
			"organization_id": current.organizationID, "actor_id": current.actorID,
			"project_ref": projectRef, "agent_ref": agent.Ref, "run_ref": fixture.ref, "notifications": fixture.notifications,
		}).Scan(&runID, &projectID); err != nil {
			t.Fatal("seed exact notification source", err)
		}
		for range 2 {
			if err := repository.enqueueTerminalInteractionDeliveries(ctx, tx, current, projectID, runID); err != nil {
				t.Fatal("enqueue exact notification source", err)
			}
		}
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	viewer = telegramFixturePrincipal(t, ctx, repository, "platform.query.interaction-deliveries.list", projectRef, false)
	deliveries, _, err := service.ListInteractionDeliveries(ctx, viewer, query.Filter{ProjectRef: projectRef, Page: query.Page{Size: 20}})
	if err != nil || len(deliveries) != 1 || deliveries[0].RunRef != "run_exact_channel_fixture" {
		t.Fatalf("selection and deduplication: got %d deliveries: %v", len(deliveries), err)
	}
}
