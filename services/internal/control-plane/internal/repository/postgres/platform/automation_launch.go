package platform

import (
	"context"
	"errors"
	"slices"

	"github.com/jackc/pgx/v5"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value/automation"
)

// automationLaunch holds one locked local branch. Only the publisher may authorize its execution.
// automationLaunch содержит заблокированную местную ветку. Её исполнение разрешает только издатель.
type automationLaunch struct {
	id, ref, key, kind, target string
	version                    int64
	input, files               []byte
	attempt                    int32
	event                      string
	depth                      int32
	eventType, sourceID        string
	sourceVersion              int64
	actor, publisher           string
	definition                 automation.Definition
	active, expired            bool
}

// launchAutomationAction serializes graph admission with publication and cancellation, then locks
// at most one due branch. A failed launch rolls back all runtime and file changes before recording
// an outcome, so retry can never duplicate a committed run.
// launchAutomationAction сериализует допуск с публикацией и отменой и блокирует одну готовую ветку.
// При отказе откатывает изменения запуска и файлов до записи исхода, исключая дубль при повторе.
func (r *Repository) launchAutomationAction(ctx context.Context, tx pgx.Tx, worker scope) error {
	var project string
	err := tx.QueryRow(ctx, automationLaunchProject, worker.organizationID).Scan(&worker.authorityProjectID, &project)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return errs.ErrUnavailable
	}
	if err = lockAutomationGraph(ctx, tx, worker, project); err != nil {
		return err
	}
	var a automationLaunch
	err = tx.QueryRow(ctx, automationLaunchClaim, worker.organizationID, worker.authorityProjectID).Scan(
		&a.id, &a.ref, &a.key, &a.kind, &a.target, &a.version, &a.input, &a.files, &a.attempt,
		&a.event, &a.depth, &a.eventType, &a.sourceID, &a.sourceVersion, &a.actor, &a.publisher, &a.definition, &a.active, &a.expired)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return errs.ErrUnavailable
	}
	switch {
	case a.expired:
		return a.record(ctx, tx, worker, "REJECTED", "QUEUE_EXPIRED", "")
	case !a.active:
		return a.record(ctx, tx, worker, "CANCELLED", "REVISION_RETIRED", "")
	case a.depth >= 8:
		return a.record(ctx, tx, worker, "REJECTED", "DEPTH_LIMIT", "")
	case a.definition.Validate() != nil:
		return a.record(ctx, tx, worker, "REJECTED", "INVALID_RULE", "")
	}
	var reason string
	if err = tx.QueryRow(ctx, automationLaunchLimits, worker.organizationID, worker.authorityProjectID, a.id, a.definition.MaxConcurrent).Scan(&reason); err != nil {
		return errs.ErrUnavailable
	}
	switch reason {
	case "CONCURRENCY_LIMIT", "RATE_LIMIT":
		return writeAutomation(ctx, tx, automationLaunchDefer, worker.organizationID, worker.authorityProjectID, a.id, reason)
	case "":
	default:
		return a.record(ctx, tx, worker, "REJECTED", reason, "")
	}
	save, err := tx.Begin(ctx)
	if err != nil {
		return errs.ErrUnavailable
	}
	reason, err = r.materializeAutomationAction(ctx, save, worker, project, a)
	if err == nil {
		if save.Commit(ctx) != nil {
			return errs.ErrUnavailable
		}
		return nil
	}
	if save.Rollback(ctx) != nil {
		return errs.ErrUnavailable
	}
	if errors.Is(err, errs.ErrUnavailable) {
		state := "PENDING"
		if a.attempt+1 >= a.definition.MaxAttempts {
			state = "DEAD_LETTER"
		}
		return a.record(ctx, tx, worker, state, "LAUNCH_UNAVAILABLE", "")
	}
	return a.record(ctx, tx, worker, "REJECTED", reason, "")
}

// record allocates a generation and one immutable attempt with a matching audit entry.
// A successful launch must also match the exact target version and the entire JSON input.
// record выделяет поколение и одну попытку вместе с записью аудита. Успех требует
// совпадения закреплённой версии назначения и всего ввода JSON.
func (a automationLaunch) record(ctx context.Context, tx pgx.Tx, worker scope, state, reason, run string) error {
	audit, err := newRef("aud")
	if err != nil {
		return errs.ErrUnavailable
	}
	return writeAutomation(ctx, tx, automationLaunchRecord, worker.organizationID, worker.authorityProjectID, a.id, state, reason, run, a.actor, audit, a.event)
}

// materializeAutomationAction rechecks source, publisher, target and files in the launch savepoint.
// Only mapped JSON becomes run input. External strings never enter the title, prompt template or task.
// materializeAutomationAction повторно проверяет источник, издателя, цель и файлы в точке сохранения.
// Выбранный JSON становится вводом запуска. Внешние строки не попадают в заголовок, шаблон или задание.
func (r *Repository) materializeAutomationAction(ctx context.Context, tx pgx.Tx, worker scope, project string, a automationLaunch) (string, error) {
	t, err := automationBranch(a.definition, a.key)
	if err != nil || t.Kind != a.kind || t.TargetRef != a.target || t.TargetVersion != a.version {
		return "INVALID_RULE", errs.ErrInvalid
	}
	var source string
	src := a.definition.Source
	if src.Kind == "RUN_FINISHED" {
		if a.sourceID == "" || !slices.Contains(src.Outcomes, a.eventType) {
			return "SOURCE_CHANGED", errs.ErrInvalid
		}
		err = tx.QueryRow(ctx, automationSourceIdentity, worker.organizationID, worker.authorityProjectID, a.sourceID, a.sourceVersion, a.eventType, src.TargetType, src.TargetRef, src.TargetVersion).Scan(&source)
		if err != nil {
			return "SOURCE_CHANGED", automationReadError(err)
		}
	} else if a.sourceID != "" || a.depth != 0 {
		return "SOURCE_CHANGED", errs.ErrInvalid
	}
	s, err := r.publishedAuthority(ctx, tx, worker, a.publisher, worker.authorityProjectID, project, source, false)
	if err != nil {
		return "SOURCE_UNAVAILABLE", err
	}
	if err = r.checkAutomationBranch(ctx, tx, s, project, t); err != nil {
		return "TARGET_UNAVAILABLE", err
	}
	input, reason := automation.LaunchInput(a.input)
	if reason != "" {
		return reason, errs.ErrInvalid
	}
	if !validBoundedRunInput(input) {
		return "INVALID_INPUT", errs.ErrInvalid
	}
	task := t.AutomationText
	if a.kind == "WORKFLOW" {
		task = "Выполните опубликованный процесс по переданным входным данным."
	}
	set, err := r.automationAttachmentSet(ctx, tx, s, project, source, a.files)
	if err != nil {
		return "FILES_UNAVAILABLE", err
	}
	nested := command.Command{Kind: command.LaunchRun, Principal: value.Principal{ActorID: s.actorRef, AuthorityTenant: s.organizationRef, ProjectRef: s.authorityProjectID, CorrelationRef: a.event},
		Payload: command.LaunchRunInput{ProjectRef: project, Source: "INTEGRATION", Task: task, Title: a.definition.Name, Target: entity.RunTarget{Type: t.Kind, Ref: t.TargetRef}, Input: input, AttachmentSetRef: set}}
	if err = r.authorizeCommand(ctx, tx, s, nested); err != nil {
		return "TARGET_UNAVAILABLE", err
	}
	out, err := r.launchRun(ctx, tx, s, nested)
	if err != nil {
		return "LAUNCH_REJECTED", err
	}
	return "LAUNCH_MISMATCH", a.record(ctx, tx, worker, "STARTED", "", out.resourceRef)
}
