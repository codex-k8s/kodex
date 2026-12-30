package platform

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/query"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// TestAutomationProjectAccessComponent compares project detail and catalog actions after each
// real role assignment and revocation. Neither a different project nor a generic management
// permission can grant a project-wide schedule or delivery action.
// TestAutomationProjectAccessComponent сравнивает действия в карточке и списке проектов после
// каждого штатного назначения и отзыва роли. Ни другой проект, ни общие права управления
// не дают разрешения на расписания или доставку в этом проекте.
func TestAutomationProjectAccessComponent(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 70*time.Second)
	defer cancel()
	pool := newIsolatedAssistantComponentPool(t, ctx)
	defer pool.Close()
	repository, service, owner, _, _ := newReadyAssistantComponentService(t, ctx, pool)
	execute := newComponentCommandExecutor(t, ctx, service, "automation-card-")
	project := execute(command.CreateProject, owner, "project", nil, command.ProjectInput{Name: "Automation cards", Language: "ru"}).Project
	other := execute(command.CreateProject, owner, "other", nil, command.ProjectInput{Name: "Another scope", Language: "ru"}).Project
	reader := contextProjectReader(t, ctx, repository, service, owner, project.Ref, "AUTOMATION_CARDS")
	actor, err := repository.ResolvePrincipal(ctx, reader)
	if err != nil {
		t.Fatal(err)
	}
	check := func(stage string, user value.Principal, schedule, receiver bool) {
		t.Helper()
		current, tx := openComponentScopeTransaction(t, ctx, repository, user)
		createErr := repository.authorizeCommand(ctx, tx, current, command.Command{
			Kind: command.CreateSchedule, Principal: user, Payload: command.ScheduleInput{ProjectRef: project.Ref},
		})
		if tx.Rollback(ctx) != nil || (createErr == nil) != schedule {
			t.Fatalf("%s: schedule command authorization: %v", stage, createErr)
		}
		detail, err := service.GetProject(ctx, user, project.Ref)
		if err != nil {
			t.Fatalf("%s: project unavailable: %v", stage, err)
		}
		cards, _, _, err := service.ListProjects(ctx, user, query.Filter{Query: project.Name, Page: query.Page{Size: 10}})
		if err != nil || len(cards) != 1 || cards[0].Ref != project.Ref || !slices.Equal(cards[0].NextActions, detail.NextActions) {
			t.Fatalf("%s: inconsistent project actions: %v", stage, err)
		}
		if contains(detail.NextActions, "CREATE_SCHEDULE") != schedule || contains(detail.NextActions, "MANAGE_INTEGRATIONS") != receiver {
			t.Fatalf("%s: unexpected project actions: %v", stage, detail.NextActions)
		}
	}
	check("owner", owner, true, true)
	check("reader", reader, false, false)
	receiptAccessBinding(t, ctx, service, owner, actor.ActorID, "foreign-actions", []string{"schedule.manage", "integration.manage"}, entity.AccessScope{Kind: "PROJECT", ProjectRef: other.Ref})
	check("foreign", reader, false, false)
	schedules := receiptAccessBinding(t, ctx, service, owner, actor.ActorID, "schedules-only", []string{"schedule.manage"}, entity.AccessScope{Kind: "RESOURCE_KIND", ResourceKind: "SCHEDULE", ProjectRef: project.Ref})
	check("schedules", reader, true, false)
	deliveries := receiptAccessBinding(t, ctx, service, owner, actor.ActorID, "delivery-only", []string{"integration.manage"}, entity.AccessScope{Kind: "PROJECT", ProjectRef: project.Ref})
	check("both", reader, true, true)
	execute(command.RevokeAccessBinding, owner, "schedule-revoke", &schedules.Version, command.AccessBindingInput{BindingRef: schedules.Ref})
	check("integrations", reader, false, true)
	execute(command.RevokeAccessBinding, owner, "delivery-revoke", &deliveries.Version, command.AccessBindingInput{BindingRef: deliveries.Ref})
	check("revoked", reader, false, false)
	receiptAccessBinding(t, ctx, service, owner, actor.ActorID, "generic-manager", []string{"project.manage"}, entity.AccessScope{Kind: "PROJECT", ProjectRef: project.Ref})
	check("generic", reader, false, false)
}
