package platform

import (
	"context"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value/automation"
)

// authorizeAutomation checks project ownership before receipt lookup and requires the exact operation.
// authorizeAutomation проверяет принадлежность проекта до чтения квитанции и требует точную операцию.
func (r *Repository) authorizeAutomation(ctx context.Context, tx pgx.Tx, s scope, cmd command.Command, in command.AutomationInput) error {
	op := command.AutomationPermission(cmd.Kind)
	if op == "" || cmd.Principal.Permission != op || cmd.Principal.CallerWorkload != "control-api-gateway" {
		return errs.ErrForbidden
	}
	if (cmd.Kind == command.CreateAutomationRule || cmd.Kind == command.CreateAutomationReceiver) != (cmd.Mutation.ExpectedVersion == nil) {
		return errs.ErrInvalid
	}
	return r.automationAccess(ctx, tx, s, in.ProjectRef, strings.HasPrefix(op, "platform.command.automations.receivers."))
}

// lockAutomationGraph serializes publication, admission and revocation without blocking another project.
// lockAutomationGraph сериализует публикацию, допуск и отзыв в одном проекте, не блокируя остальные.
func lockAutomationGraph(ctx context.Context, tx pgx.Tx, s scope, project string) error {
	var held bool
	if err := tx.QueryRow(ctx, automationLockGraph, s.organizationID, s.authorityProjectID, project).Scan(&held); err != nil {
		return automationReadError(err)
	}
	return nil
}

// changeAutomation dispatches a typed mutation after obtaining the graph lock in the owner transaction.
// changeAutomation направляет типизированную команду после блокировки графа в транзакции владельца.
func (r *Repository) changeAutomation(ctx context.Context, tx pgx.Tx, s scope, cmd command.Command, in command.AutomationInput) (commandOutcome, error) {
	if err := lockAutomationGraph(ctx, tx, s, in.ProjectRef); err != nil {
		return commandOutcome{}, err
	}
	out := commandOutcome{projectID: s.authorityProjectID, projectRef: in.ProjectRef, summary: "i18n:SCHEDULE_UPDATED"}
	if in.ReceiverRef != "" || in.RuleRef != "" {
		var busy bool
		if err := tx.QueryRow(ctx, automationActiveDelivery, s.organizationID, s.authorityProjectID, in.RuleRef, in.ReceiverRef).Scan(&busy); err != nil {
			return commandOutcome{}, errs.ErrUnavailable
		}
		if busy && cmd.Kind != command.SaveAutomationDraft && cmd.Kind != command.TestAutomationReceiver {
			return commandOutcome{}, errs.ErrConflict
		}
	}
	switch cmd.Kind {
	case command.CreateAutomationReceiver, command.UpdateAutomationReceiver, command.SetAutomationReceiverEnabled:
		c, err := r.changeReceiver(ctx, tx, s, cmd, in)
		if err != nil {
			return commandOutcome{}, err
		}
		out.result.AutomationReceiver = &c
		out.resourceKind, out.resourceRef = "AUTOMATION_RECEIVER", c.Ref
	case command.CancelAutomationEvent, command.ReprocessAutomationEvent, command.TestAutomationReceiver, command.RetryAutomationAction:
		e, err := r.changeAutomationEvent(ctx, tx, s, cmd, in)
		if err != nil {
			return commandOutcome{}, err
		}
		out.result.AutomationEvent = &e
		out.resourceKind, out.resourceRef = "AUTOMATION_EVENT", e.Ref
	default:
		rule, err := r.changeRule(ctx, tx, s, cmd, in)
		if err != nil {
			return commandOutcome{}, err
		}
		out.result.AutomationRule = &rule
		out.resourceKind, out.resourceRef = "AUTOMATION_RULE", rule.Ref
	}
	return out, nil
}

// writeAutomation requires a single successful transition; no row is an optimistic conflict.
// writeAutomation требует единственного перехода. Отсутствие строки означает конфликт версий.
func writeAutomation(ctx context.Context, tx pgx.Tx, stmt string, args ...any) error {
	tag, err := tx.Exec(ctx, stmt, args...)
	if err != nil {
		return mapWriteError(err)
	}
	if tag.RowsAffected() != 1 {
		return errs.ErrVersionMismatch
	}
	return nil
}

// changeReceiver pins new keys to the receiver version. Existing rules require explicit republication.
// changeReceiver закрепляет новые ключи за версией получателя. Прежние правила требуют явной публикации.
func (r *Repository) changeReceiver(ctx context.Context, tx pgx.Tx, s scope, cmd command.Command, in command.AutomationInput) (entity.AutomationReceiver, error) {
	ref := in.ReceiverRef
	var err error
	if cmd.Kind != command.CreateAutomationReceiver {
		current, e := readAutomationReceiver(tx.QueryRow(ctx, automationReceivers, s.organizationID, s.authorityProjectID, ref, "", 1))
		if ref == "" || e != nil {
			return entity.AutomationReceiver{}, errs.ErrNotFound
		}
		if *cmd.Mutation.ExpectedVersion != current.Version {
			return entity.AutomationReceiver{}, errs.ErrVersionMismatch
		}
	}
	if cmd.Kind == command.SetAutomationReceiverEnabled {
		err = writeAutomation(ctx, tx, automationToggleReceiver, s.organizationID, s.authorityProjectID, ref, in.Enabled, *cmd.Mutation.ExpectedVersion)
	} else {
		c := in.Receiver
		if c == nil || in.Signing == nil || (c.AuthScheme == "HMAC_SHA256_BEARER") != (in.Bearer != nil) {
			return entity.AutomationReceiver{}, errs.ErrInvalid
		}
		var bearer []byte
		if in.Bearer != nil {
			bearer = asJSON(in.Bearer)
		}
		if cmd.Kind == command.CreateAutomationReceiver {
			ref, err = newRef("arc")
			if err != nil {
				return entity.AutomationReceiver{}, errs.ErrUnavailable
			}
			err = writeAutomation(ctx, tx, automationCreateReceiver, s.organizationID, s.authorityProjectID, ref, c.Name, c.Origin, c.Path, c.AuthScheme, c.Idempotent, asJSON(in.Signing), bearer, s.actorID)
		} else {
			err = writeAutomation(ctx, tx, automationUpdateReceiver, s.organizationID, s.authorityProjectID, ref, c.Name, c.Origin, c.Path, c.AuthScheme, c.Idempotent, asJSON(in.Signing), bearer, *cmd.Mutation.ExpectedVersion)
		}
	}
	if err != nil {
		return entity.AutomationReceiver{}, err
	}
	return readAutomationReceiver(tx.QueryRow(ctx, automationReceivers, s.organizationID, s.authorityProjectID, ref, "", 1))
}

// newAutomationRule persists a complete but inactive draft. Only publication admits work.
// newAutomationRule записывает полное, но неактивное правило. Работу разрешает только публикация.
func (r *Repository) newAutomationRule(ctx context.Context, tx pgx.Tx, s scope, d *automation.Definition) (entity.AutomationRule, error) {
	if d == nil || d.Validate() != nil {
		return entity.AutomationRule{}, errs.ErrInvalid
	}
	ref, err := newRef("arl")
	if err != nil {
		return entity.AutomationRule{}, errs.ErrUnavailable
	}
	if err = writeAutomation(ctx, tx, automationCreateRule, s.organizationID, s.authorityProjectID, ref, d.Name, asJSON(d), s.actorID); err != nil {
		return entity.AutomationRule{}, err
	}
	return r.automationRuleTx(ctx, tx, s, ref)
}

// changeRule checks the exact state and revision before publishing, restoring or stopping admission.
// changeRule проверяет состояние и ревизию до публикации, восстановления или остановки приёма.
func (r *Repository) changeRule(ctx context.Context, tx pgx.Tx, s scope, cmd command.Command, in command.AutomationInput) (entity.AutomationRule, error) {
	if cmd.Kind == command.CreateAutomationRule {
		return r.newAutomationRule(ctx, tx, s, in.Definition)
	}
	var id string
	if err := tx.QueryRow(ctx, automationLockRule, s.organizationID, s.authorityProjectID, in.RuleRef).Scan(&id); err != nil {
		return entity.AutomationRule{}, automationReadError(err)
	}
	v, err := r.automationRuleTx(ctx, tx, s, in.RuleRef)
	if err != nil {
		return v, err
	}
	if cmd.Mutation.ExpectedVersion == nil || v.Version != *cmd.Mutation.ExpectedVersion {
		return v, errs.ErrVersionMismatch
	}
	if v.State == "ARCHIVED" {
		if cmd.Kind != command.RestoreAutomationRule {
			return v, errs.ErrConflict
		}
		d := v.Draft
		if d == nil && v.CurrentRevision != nil {
			d = &v.CurrentRevision.Rule
		}
		if d == nil {
			return v, errs.ErrUnavailable
		}
		d.Name = in.Name
		return r.newAutomationRule(ctx, tx, s, d)
	}
	switch cmd.Kind {
	case command.SaveAutomationDraft:
		if in.Definition == nil || in.Definition.Validate() != nil {
			return v, errs.ErrInvalid
		}
		err = writeAutomation(ctx, tx, automationSaveRule, id, v.Version, asJSON(in.Definition), in.Definition.Name)
	case command.RotateAutomationKey:
		if in.Signing == nil || !contains(v.NextActions, "ROTATE_KEY") {
			return v, errs.ErrConflict
		}
		endpoint, e := newRef("aep")
		if e != nil {
			return v, errs.ErrUnavailable
		}
		err = writeAutomation(ctx, tx, automationRotateKey, id, v.Version, asJSON(in.Signing), endpoint)
	case command.PublishAutomationRule:
		if !contains(v.NextActions, "PUBLISH") {
			return v, errs.ErrConflict
		}
		if err = r.validatePublication(ctx, tx, s, v, *v.Draft); err != nil {
			return v, err
		}
		err = writeAutomation(ctx, tx, automationPublishRule, id, v.Version, s.actorID)
	case command.PauseAutomationRule, command.ResumeAutomationRule, command.ArchiveAutomationRule:
		next := "ARCHIVED"
		if cmd.Kind == command.PauseAutomationRule {
			if v.State != "ACTIVE" {
				return v, errs.ErrConflict
			}
			next = "PAUSED"
		} else if cmd.Kind == command.ResumeAutomationRule {
			if v.State != "PAUSED" || v.CurrentRevision == nil {
				return v, errs.ErrConflict
			}
			if err = r.validatePublication(ctx, tx, s, v, v.CurrentRevision.Rule); err != nil {
				return v, err
			}
			next = "ACTIVE"
		}
		err = writeAutomation(ctx, tx, automationChangeState, id, v.Version, next)
	default:
		return v, errs.ErrInvalid
	}
	if err != nil {
		return v, err
	}
	return r.automationRuleTx(ctx, tx, s, in.RuleRef)
}
