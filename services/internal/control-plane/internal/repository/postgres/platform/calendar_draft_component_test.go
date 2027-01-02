package platform

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	platformservice "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// TestCalendarDraftComponent proves that saving cannot switch an active task and restoring cannot queue work.
// TestCalendarDraftComponent проверяет сохранение без смены активной задачи и восстановление без выдачи работы.
func TestCalendarDraftComponent(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 70*time.Second)
	defer cancel()
	pool := newIsolatedAssistantComponentPool(t, ctx)
	defer pool.Close()
	r := newSyntheticRuntimeComponentRepository(t, ctx, pool, currentGitHubComponent(t))
	prepareObservedWarmFixture(t, ctx, r)
	svc, err := platformservice.New(r)
	if err != nil {
		t.Fatal(err)
	}
	owner, _, _ := resolveIntegrationEffectTestPrincipals(t, ctx, r)
	reportReadySystemAssistantFixture(t, ctx, r, svc, owner)
	run := newComponentCommandExecutor(t, ctx, svc, "calendar-draft-")
	project := run(command.CreateProject, owner, "project", nil, command.ProjectInput{Name: "Calendar", Language: "ru"}).Project
	agent := createLifecycleAgent(t, ctx, svc, owner, project.Ref, "calendar-agent", "Планировщик")
	actor := owner
	current, tx := openComponentScopeTransaction(t, ctx, r, actor)
	actor.ProjectRef = mustProjectID(ctx, tx, current.organizationID, project.Ref)
	if tx.Rollback(ctx) != nil || actor.ProjectRef == "" {
		t.Fatal("missing verified project")
	}
	input := command.ScheduleInput{ProjectRef: project.Ref, Name: "Еженедельный отчёт", Target: entity.RunTarget{Type: "AGENT", Ref: agent.Ref}, Preset: "WEEKLY", DayOfWeek: "MONDAY", TimeOfDay: "09:30", Timezone: "Europe/Saratov", Input: map[string]any{}, AutomationText: "Выполни план", PromptInputs: map[string]any{}, SessionPolicy: "NEW_EACH_RUN", NotificationPolicy: "CONTROL_CENTER_ONLY"}
	created := run(command.CreateSchedule, owner, "create", nil, input).Schedule
	input.Ref = created.Ref
	input.AutomationText = "Проверь данные"
	input.TimeOfDay = "10:45"
	actor.Permission = "platform.command.automations.calendar.save"
	wrong := actor
	wrong.ProjectRef = "20000000-0000-4000-8000-000000000003"
	_, err = svc.Execute(ctx, command.Command{Kind: command.SaveScheduleDraft, Principal: wrong, Mutation: value.Mutation{ExpectedVersion: &created.Version, IdempotencyKey: "calendar-wrong-project"}, Payload: input})
	if !errors.Is(err, errs.ErrNotFound) {
		t.Fatal("cross-project draft", err)
	}
	draft := run(command.SaveScheduleDraft, actor, "edit", &created.Version, input).Schedule
	loaded, err := svc.GetSchedule(ctx, actor, created.Ref)
	if err != nil || draft.Version != created.Version+1 || loaded.Draft == nil || loaded.Draft.AutomationText != input.AutomationText || loaded.CurrentRevision.Digest != created.CurrentRevision.Digest || loaded.AutomationText != created.AutomationText || !loaded.NextRunAt.Equal(*created.NextRunAt) || !contains(loaded.NextActions, "PUBLISH") {
		t.Fatal("draft affected current schedule", err)
	}
	actor.Permission = "platform.command.automations.calendar.publish"
	_, err = svc.Execute(ctx, command.Command{Kind: command.PublishScheduleDraft, Principal: actor, Mutation: value.Mutation{ExpectedVersion: &created.Version, IdempotencyKey: "calendar-stale-publish"}, Payload: input})
	if !errors.Is(err, errs.ErrVersionMismatch) {
		t.Fatal("stale publication", err)
	}
	pin := command.ScheduleInput{ProjectRef: project.Ref, Ref: created.Ref}
	pub := run(command.PublishScheduleDraft, actor, "publish", &draft.Version, pin).Schedule
	if pub.Draft != nil || pub.CurrentRevision.Revision != 2 || pub.AutomationText != input.AutomationText || pub.TimeOfDay != input.TimeOfDay {
		t.Fatal("draft not published")
	}
	archived := run(command.ArchiveSchedule, owner, "archive", &pub.Version, pin).Schedule
	actor.Permission = "platform.command.automations.calendar.restore"
	pin.Name = "Копия"
	restored := run(command.RestoreSchedule, actor, "restore", &archived.Version, pin).Schedule
	retry := run(command.RestoreSchedule, actor, "restore", &archived.Version, pin).Schedule
	original, err := svc.GetSchedule(ctx, actor, created.Ref)
	if err != nil || original.State != "ARCHIVED" || !contains(original.NextActions, "RESTORE") || restored.Ref == original.Ref || restored.Ref != retry.Ref || restored.Enabled || restored.NextRunAt != nil || restored.CurrentRevision.Revision != 1 || restored.AutomationText != input.AutomationText || restored.Name != pin.Name {
		t.Fatal("unsafe restoration", err)
	}
}
