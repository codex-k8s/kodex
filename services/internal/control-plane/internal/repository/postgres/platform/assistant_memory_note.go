package platform

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/jackc/pgx/v5"
)

// createProjectAssistantMemoryNote identifies one owner-approved creation and binding of a note.
// createProjectAssistantMemoryNote обозначает создание и привязку записи по согласованию владельца.
const createProjectAssistantMemoryNote = "CREATE_PROJECT_ASSISTANT_MEMORY_NOTE"

// assistantMemoryNoteSpecification parses explicit note text and retention without accepting provenance or scope.
// assistantMemoryNoteSpecification разбирает текст и срок хранения записи без входных полномочий или provenance.
func assistantMemoryNoteSpecification(fields map[string]any) (entity.MemoryRecordSpecification, error) {
	title := assistantString(fields, "noteTitle")
	note := assistantString(fields, "note")
	until, err := time.Parse(time.RFC3339, assistantString(fields, "retentionUntil"))
	if err != nil || title == "" || utf8.RuneCountInString(title) > 160 || note == "" || len(note) > 8000 ||
		!utf8.ValidString(title) || !utf8.ValidString(note) || strings.ContainsRune(title+note, 0) {
		return entity.MemoryRecordSpecification{}, errs.ErrInvalid
	}
	return entity.MemoryRecordSpecification{Title: title, Summary: note, RetentionUntil: until.UTC()}, nil
}

// assistantMemoryNoteSpecCurrent checks that a confirmed deadline is still within the memory retention bounds.
// assistantMemoryNoteSpecCurrent проверяет, что подтверждённый срок по-прежнему входит в пределы хранения памяти.
func assistantMemoryNoteSpecCurrent(spec entity.MemoryRecordSpecification, now time.Time) bool {
	return spec.RetentionUntil.After(now) && !spec.RetentionUntil.After(now.Add(366*24*time.Hour))
}

// hydrateAssistantMemoryNote pins the verified project target and version before any approval.
// hydrateAssistantMemoryNote фиксирует проверенную цель проекта и её версию до согласования.
func (repository *Repository) hydrateAssistantMemoryNote(ctx context.Context, tx pgx.Tx, current scope, projectRef string, operation entity.AssistantPlanOperation) (entity.AssistantPlanOperation, error) {
	fields := operation.Parameters
	if !onlyAssistantFields(fields, "agentRef", "noteTitle", "note", "retentionUntil") {
		return entity.AssistantPlanOperation{}, errs.ErrInvalid
	}
	agentRef := assistantString(fields, "agentRef")
	if projectRef == "" || agentRef == "" {
		return entity.AssistantPlanOperation{}, errs.ErrForbidden
	}
	spec, err := assistantMemoryNoteSpecification(fields)
	if err != nil || !assistantMemoryNoteSpecCurrent(spec, time.Now()) {
		return entity.AssistantPlanOperation{}, errs.ErrInvalid
	}
	var name, purpose, roleDescription, avatarURL string
	var version int64
	if err := tx.QueryRow(ctx, queryConfigurationHydrateassistantoperationSelectAgent, current.organizationID, projectRef, agentRef).
		Scan(&name, &purpose, &roleDescription, &avatarURL, &version); errors.Is(err, pgx.ErrNoRows) {
		return entity.AssistantPlanOperation{}, errs.ErrNotFound
	} else if err != nil {
		return entity.AssistantPlanOperation{}, errs.ErrUnavailable
	}
	operation.Parameters = map[string]any{"agentRef": agentRef, "projectRef": projectRef,
		"noteTitle": spec.Title, "note": spec.Summary, "retentionUntil": spec.RetentionUntil.Format(time.RFC3339Nano)}
	operation.Target = entity.AssistantPlanTarget{Kind: "AGENT", Ref: agentRef, Name: name, Version: &version}
	operation.ExpectedVersion = &version
	operation.Before, operation.After = map[string]any{}, cloneAssistantFields(operation.Parameters)
	operation.Action, operation.Selected = "CREATE", true
	return operation, nil
}

// assistantMemoryNoteCommand decodes the reviewed shape into the existing memory owner command.
// assistantMemoryNoteCommand преобразует согласуемую структуру в существующую команду владельца памяти.
func assistantMemoryNoteCommand(operation entity.AssistantPlanOperation) (command.Command, error) {
	fields := operation.Parameters
	agentRef, projectRef := assistantString(fields, "agentRef"), assistantString(fields, "projectRef")
	if !onlyAssistantFields(fields, "agentRef", "projectRef", "noteTitle", "note", "retentionUntil") || agentRef == "" || projectRef == "" ||
		operation.Target.Kind != "AGENT" || operation.Target.Ref != agentRef || operation.Target.Version == nil ||
		operation.ExpectedVersion == nil || *operation.ExpectedVersion < 1 || *operation.ExpectedVersion != *operation.Target.Version {
		return command.Command{}, errs.ErrInvalid
	}
	spec, err := assistantMemoryNoteSpecification(fields)
	if err != nil || strings.TrimSpace(operation.Target.Name) == "" {
		return command.Command{}, errs.ErrInvalid
	}
	return command.Command{Kind: command.CreateMemoryRecord,
		Payload: command.MemoryRecordInput{ProjectRef: projectRef, AgentRef: agentRef, Specification: spec}}, nil
}

// applyAssistantMemoryNote creates and binds the exact new memory revision in the existing plan savepoint.
// A rejected binding rolls back the new record, both audits, and the binding event with the parent operation.
// applyAssistantMemoryNote создаёт запись и привязывает точную новую ревизию в savepoint плана.
// Отказ привязки откатывает запись, оба аудита и событие вместе с операцией плана.
func (repository *Repository) applyAssistantMemoryNote(ctx context.Context, tx pgx.Tx, current scope, conversationRef string, operation entity.AssistantPlanOperation, planned command.Command) (commandOutcome, error) {
	created, err := repository.applyCommand(ctx, tx, current, planned)
	if err != nil {
		return commandOutcome{}, err
	}
	record := created.result.MemoryRecord
	if record == nil || record.CurrentRevision == nil {
		return commandOutcome{}, errs.ErrConflict
	}
	bind := command.Command{Kind: command.BindAgentMemoryRecord,
		Mutation: value.Mutation{ExpectedVersion: operation.ExpectedVersion},
		Payload:  command.AgentContextBindingInput{AgentRef: record.AgentRef, ResourceRef: record.Ref, RevisionRef: record.CurrentRevision.Ref}}
	if err := repository.authorizeCommand(ctx, tx, current, bind); err != nil {
		return commandOutcome{}, err
	}
	bound, err := repository.applyCommand(ctx, tx, current, bind)
	if err != nil {
		return commandOutcome{}, err
	}
	if _, err := repository.auditAssistantOperation(ctx, tx, current, conversationRef, bound, string(command.BindAgentMemoryRecord)); err != nil {
		return commandOutcome{}, err
	}
	if err := repository.emitCommandOutcomePlatformEvent(ctx, tx, current, bound); err != nil {
		return commandOutcome{}, err
	}
	return created, nil
}
