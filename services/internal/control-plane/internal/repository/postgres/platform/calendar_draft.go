package platform

import (
	"context"
	_ "embed"
	"time"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/jackc/pgx/v5"
)

// calendarDraftSave updates only the draft and optimistic version under the locked schedule.
// calendarDraftSave меняет только черновик и версию под блокировкой расписания.
//
//go:embed sql/calendar_draft_save.sql
var calendarDraftSave string

// saveCalendarDraft leaves the next occurrence, active revision and claimed work unchanged.
// saveCalendarDraft сохраняет ближайшее срабатывание, действующую ревизию и выданные задания.
func (r *Repository) saveCalendarDraft(ctx context.Context, tx pgx.Tx, s scope, id, projectID string, version int64, d command.ScheduleInput) (commandOutcome, error) {
	if _, err := normalizeScheduleInput(d, time.Now().UTC()); err != nil {
		return commandOutcome{}, err
	}
	if !validBoundedRunInput(d.Input) {
		return commandOutcome{}, errs.ErrInvalid
	}
	v, digest, err := r.validateScheduleTarget(ctx, tx, s.organizationID, projectID, d.Target)
	if err != nil {
		return commandOutcome{}, err
	}
	d.TargetVersion, d.TargetDigest = v, digest
	b := asJSON(d)
	if len(b) > 480<<10 {
		return commandOutcome{}, errs.ErrInvalid
	}
	tag, err := tx.Exec(ctx, calendarDraftSave, s.organizationID, id, version, b)
	if err != nil {
		return commandOutcome{}, mapWriteError(err)
	}
	if tag.RowsAffected() != 1 {
		return commandOutcome{}, errs.ErrVersionMismatch
	}
	item, err := scanSchedule(tx.QueryRow(ctx, queryQueriesGetscheduleSelectSchedulesOrganizationIdRef, pgx.StrictNamedArgs{"organization_id": s.organizationID, "schedule_ref": d.Ref, "role": s.role, "actor_id": s.actorID}))
	if err != nil {
		return commandOutcome{}, err
	}
	item.Draft = &d
	return scheduleCommandOutcome(item, projectID, d.ProjectRef, "i18n:SCHEDULE_UPDATED"), nil
}

// archivedCalendar copies the published definition only, with no inherited session, activation or draft.
// archivedCalendar копирует лишь опубликованное задание без прежней сессии, активации и черновика.
func archivedCalendar(name, project string, v entity.ScheduleRevision) (command.ScheduleInput, error) {
	item := entity.Schedule{Preset: v.Preset, CronExpression: v.CronExpression}
	if attachScheduleDisplay(&item) != nil {
		return command.ScheduleInput{}, errs.ErrUnavailable
	}
	return command.ScheduleInput{Name: name, ProjectRef: project, Target: v.Target, Preset: v.Preset, CronExpression: v.CronExpression, TimeOfDay: item.TimeOfDay, DayOfWeek: item.DayOfWeek, Timezone: v.Timezone, Input: v.Input, SessionPolicy: v.SessionPolicy, NotificationPolicy: v.NotificationPolicy, DSTGapPolicy: v.DSTGapPolicy, DSTFoldPolicy: v.DSTFoldPolicy, MisfirePolicy: v.MisfirePolicy, OverlapPolicy: v.OverlapPolicy, AutomationText: v.AutomationText, PromptInputs: v.PromptInputs}, nil
}
