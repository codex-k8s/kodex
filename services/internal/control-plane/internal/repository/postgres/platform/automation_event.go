package platform

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/query"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value/automation"
)

// routeSource carries only the owner-resolved identity and project data for a routing step.
// routeSource передаёт только разрешённую владельцем личность и данные проекта для выбора веток.
type routeSource struct {
	eventID, project, sourceRun, onlyBranch string
	data                                    []byte
}

// automationBranch returns an exact branch binding, never a fallback destination.
// automationBranch возвращает точную привязку ветки без подмены назначения.
func automationBranch(d automation.Definition, key string) (automation.Target, error) {
	for _, t := range d.Targets {
		if t.Key == key {
			return t, nil
		}
	}
	return automation.Target{}, errs.ErrInvalid
}

// addAutomationEvent records input in the active immutable revision before acknowledging a sender.
// addAutomationEvent сохраняет ввод действующей неизменяемой ревизии до ответа отправителю.
func addAutomationEvent(ctx context.Context, tx pgx.Tx, s scope, rule string, rev int64, key, kind, reason string, data []byte) (string, string, error) {
	ref, err := newRef("aev")
	if err != nil {
		return "", "", errs.ErrUnavailable
	}
	hash := sha256.Sum256(data)
	var id string
	if err = tx.QueryRow(ctx, automationAddEvent, s.organizationID, s.authorityProjectID, rule, ref, key, kind, hex.EncodeToString(hash[:]), reason, data, rev, s.actorID).Scan(&id); err != nil {
		return "", "", automationReadError(err)
	}
	return id, ref, nil
}

// routeAutomation uses the same decision engine as preview and commits every branch in the event transaction.
// routeAutomation использует тот же выбор, что предпросмотр, и фиксирует все ветки в транзакции события.
func (r *Repository) routeAutomation(ctx context.Context, tx pgx.Tx, s scope, d automation.Definition, src routeSource) error {
	decisions, err := d.Routing.Evaluate(src.data)
	if err != nil {
		return errs.ErrInvalid
	}
	state, reason := "FILTERED", "NO_MATCH"
	for _, decision := range decisions {
		if src.onlyBranch != "" && src.onlyBranch != decision.Key {
			continue
		}
		t, err := automationBranch(d, decision.Key)
		if err != nil {
			return err
		}
		if src.onlyBranch != "" && decision.Reason != "SELECTED" {
			return errs.ErrInvalid
		}
		if decision.Reason == "SELECTED" {
			state, reason = "ROUTED", ""
		}
		if state != "ROUTED" && decision.Reason != "NO_MATCH" && decision.Reason != "PREVIOUS_MATCH" {
			state, reason = "REJECTED", decision.Reason
		}
		if err = r.persistBranch(ctx, tx, s, t, decision, src); err != nil {
			return err
		}
	}
	return writeAutomation(ctx, tx, automationRouteEvent, src.eventID, state, reason)
}

// persistBranch stores exact selected bytes and never falls back to the full input on a mapping failure.
// persistBranch сохраняет точные выбранные байты и не подставляет полный ввод при ошибке сопоставления.
func (r *Repository) persistBranch(ctx context.Context, tx pgx.Tx, s scope, t automation.Target, d automation.Decision, src routeSource) error {
	ref, err := newRef("aac")
	if err != nil {
		return errs.ErrUnavailable
	}
	state, reason := "SKIPPED", d.Reason
	target, version := t.TargetRef, t.TargetVersion
	var delivery *string
	var input []byte
	files := []byte("[]")
	if t.Kind == "WEBHOOK" {
		target, version = t.ConnectionRef, t.ConnectionVersion
	}
	if d.Reason == "SELECTED" {
		state, reason = "PENDING", ""
		if err = r.checkAutomationBranch(ctx, tx, s, src.project, t); err != nil {
			if errors.Is(err, errs.ErrUnavailable) {
				return err
			}
			state, reason = "REJECTED", "TARGET_UNAVAILABLE"
		} else {
			input = d.Input
			if t.Kind == "WEBHOOK" {
				id, e := newRef("adl")
				if e != nil {
					return errs.ErrUnavailable
				}
				delivery = &id
				state = "QUEUED"
			}
			if len(t.Files) > 0 && src.onlyBranch == "" {
				deliveryID := ""
				if delivery != nil {
					deliveryID = *delivery
				}
				input, files, err = r.prepareAutomationFiles(ctx, tx, s, src.project, src.sourceRun, deliveryID, t, input)
				if errors.Is(err, errs.ErrUnavailable) {
					return err
				}
				if err != nil {
					state, reason, input = "REJECTED", "FILES_UNAVAILABLE", nil
				}
			}
		}
	}
	return writeAutomation(ctx, tx, automationAddBranch, ref, src.eventID, t.Key, t.Kind, target, version, state, reason, delivery, input, files)
}

// changeAutomationEvent limits a control operation to one locked event or one selected branch.
// changeAutomationEvent ограничивает команду одним заблокированным событием или одной выбранной веткой.
func (r *Repository) changeAutomationEvent(ctx context.Context, tx pgx.Tx, s scope, cmd command.Command, in command.AutomationInput) (entity.AutomationEvent, error) {
	var ref string
	var err error
	if cmd.Kind == command.TestAutomationReceiver {
		ref, err = r.testReceiver(ctx, tx, s, in, *cmd.Mutation.ExpectedVersion)
	} else {
		ref, err = r.controlEvent(ctx, tx, s, cmd, in)
	}
	if err != nil {
		return entity.AutomationEvent{}, err
	}
	events, _, err := r.automationHistory(ctx, tx, s, query.Filter{ProjectRef: in.ProjectRef}, ref)
	if err != nil {
		return entity.AutomationEvent{}, err
	}
	if len(events) != 1 {
		return entity.AutomationEvent{}, errs.ErrUnavailable
	}
	return events[0], nil
}

// testReceiver uses only the explicit sample and never reads a real run or file.
// testReceiver использует только переданный образец и не читает реальный запуск или файл.
func (r *Repository) testReceiver(ctx context.Context, tx pgx.Tx, s scope, in command.AutomationInput, version int64) (string, error) {
	rule, err := r.automationRuleTx(ctx, tx, s, in.RuleRef)
	if err != nil {
		return "", err
	}
	if rule.State != "ACTIVE" || rule.CurrentRevision == nil {
		return "", errs.ErrConflict
	}
	rev := rule.CurrentRevision
	t, err := automationBranch(rev.Rule, in.BranchKey)
	if err != nil || t.Kind != "WEBHOOK" || t.ConnectionRef != in.ReceiverRef || t.ConnectionVersion != version {
		return "", errs.ErrVersionMismatch
	}
	if err = r.checkAutomationBranch(ctx, tx, s, in.ProjectRef, t); err != nil {
		return "", err
	}
	sample := []byte(in.SampleJSON)
	if _, err = rev.Rule.Routing.Evaluate(sample); err != nil {
		return "", errs.ErrInvalid
	}
	key, err := newRef("test")
	if err != nil {
		return "", errs.ErrUnavailable
	}
	id, ref, err := addAutomationEvent(ctx, tx, s, rule.Ref, rev.Revision, key, "TEST", "TEST", []byte("{}"))
	if err != nil {
		return "", err
	}
	return ref, r.routeAutomation(ctx, tx, s, rev.Rule, routeSource{eventID: id, project: in.ProjectRef, onlyBranch: t.Key, data: sample})
}

// controlEvent separates a retry of existing work from intentional replay of an external input.
// controlEvent отличает повтор существующей работы от намеренной новой обработки внешнего ввода.
func (r *Repository) controlEvent(ctx context.Context, tx pgx.Tx, s scope, cmd command.Command, in command.AutomationInput) (string, error) {
	var id, ref, rule, kind, state, reason, status string
	var version, revision, active int64
	var source bool
	var data, raw []byte
	err := tx.QueryRow(ctx, automationLockEvent, s.organizationID, s.authorityProjectID, in.EventRef, in.ActionRef, s.actorID).Scan(&id, &ref, &rule, &version, &revision, &kind, &state, &reason, &data, &source, &status, &active, &raw)
	if err != nil {
		return "", automationReadError(err)
	}
	expected := *cmd.Mutation.ExpectedVersion
	if cmd.Kind != command.RetryAutomationAction && version != expected {
		return "", errs.ErrVersionMismatch
	}
	if cmd.Kind == command.CancelAutomationEvent {
		return ref, writeAutomation(ctx, tx, automationCancelEvent, id, version)
	}
	if status != "ACTIVE" || revision != active {
		return "", errs.ErrConflict
	}
	if cmd.Kind == command.RetryAutomationAction {
		if state != "ROUTED" {
			return "", errs.ErrConflict
		}
		return ref, writeAutomation(ctx, tx, automationRetryBranch, id, in.ActionRef, expected)
	}
	if source || state == "PENDING" || len(data) == 0 {
		return "", errs.ErrConflict
	}
	var ready bool
	if err = tx.QueryRow(ctx, automationCanReplay, id).Scan(&ready); err != nil {
		return "", errs.ErrUnavailable
	}
	if !ready {
		return "", errs.ErrConflict
	}
	var d automation.Definition
	if json.Unmarshal(raw, &d) != nil || d.Source.Kind != "WEBHOOK" {
		return "", errs.ErrUnavailable
	}
	key, err := newRef("repeat")
	if err != nil {
		return "", errs.ErrUnavailable
	}
	id, next, err := addAutomationEvent(ctx, tx, s, rule, revision, key, kind, "REPROCESS", data)
	if err != nil {
		return "", err
	}
	return next, r.routeAutomation(ctx, tx, s, d, routeSource{eventID: id, project: in.ProjectRef, data: data})
}
