package grpc

import (
	"encoding/json"

	pb "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value/automation"
)

// readAutomationCondition bounds RPC recursion and leaves an invalid term on overflow so no filter disappears.
// readAutomationCondition ограничивает рекурсию и при превышении оставляет неверный узел, чтобы не потерять фильтр.
func readAutomationCondition(c *pb.AutomationCondition, depth int) *automation.Condition {
	if c == nil {
		return nil
	}
	if depth > 4 {
		return &automation.Condition{}
	}
	v := automation.Condition{Op: c.Op, Path: c.Path, Value: json.RawMessage(c.ValueJson)}
	for _, t := range c.Terms {
		if t == nil {
			return &automation.Condition{}
		}
		v.Terms = append(v.Terms, *readAutomationCondition(t, depth+1))
	}
	return &v
}

// readAutomationDefinition preserves branch order and exact JSON literals without accepting identity fields.
// readAutomationDefinition сохраняет порядок веток и точные литералы JSON без приёма полей личности.
func readAutomationDefinition(in *pb.AutomationDefinition) automation.Definition {
	s := in.GetSource()
	v := automation.Definition{Name: in.GetName(), MaxConcurrent: in.GetMaxConcurrent(), MaxAttempts: in.GetMaxAttempts(), Source: automation.Source{Kind: s.GetKind(), EventTypes: s.GetEventTypes(), Outcomes: s.GetOutcomes(), TargetType: s.GetTargetType(), TargetRef: s.GetTargetRef(), TargetVersion: s.GetTargetVersion()}}
	v.Routing.Mode = in.GetRouting().GetMode()
	for _, b := range in.GetRouting().GetBranches() {
		branch := automation.Branch{Key: b.GetKey(), Default: b.GetDefault(), When: readAutomationCondition(b.GetWhen(), 0)}
		for _, f := range b.GetFields() {
			branch.Fields = append(branch.Fields, automation.Field{Key: f.GetKey(), Path: f.GetPath(), Entire: f.GetEntire(), Kind: f.GetKind(), Required: f.GetRequired(), Fallback: json.RawMessage(f.GetFallbackJson())})
		}
		v.Routing.Branches = append(v.Routing.Branches, branch)
	}
	for _, t := range in.GetTargets() {
		target := automation.Target{Key: t.GetKey(), Kind: t.GetKind(), TargetRef: t.GetTargetRef(), TargetVersion: t.GetTargetVersion(), AutomationText: t.GetAutomationText(), ConnectionRef: t.GetConnectionRef(), ConnectionVersion: t.GetConnectionVersion()}
		for _, f := range t.GetFiles() {
			target.Files = append(target.Files, automation.File{Path: f.GetPath(), Mode: f.GetMode(), Required: f.GetRequired()})
		}
		v.Targets = append(v.Targets, target)
	}
	return v
}

// castCondition preserves an absent condition as distinct from a comparison with null.
// castCondition отличает отсутствие условия от сравнения с null.
func castCondition(c *automation.Condition) *pb.AutomationCondition {
	if c == nil {
		return nil
	}
	v := &pb.AutomationCondition{Op: c.Op, Path: c.Path, ValueJson: string(c.Value)}
	for i := range c.Terms {
		v.Terms = append(v.Terms, castCondition(&c.Terms[i]))
	}
	return v
}

// castAutomationDefinition projects approved configuration without runtime identities or keys.
// castAutomationDefinition возвращает разрешённую конфигурацию без служебных идентификаторов и ключей.
func castAutomationDefinition(v *automation.Definition) *pb.AutomationDefinition {
	if v == nil {
		return nil
	}
	s := v.Source
	d := &pb.AutomationDefinition{Name: v.Name, MaxConcurrent: v.MaxConcurrent, MaxAttempts: v.MaxAttempts, Source: &pb.AutomationSource{Kind: s.Kind, EventTypes: s.EventTypes, Outcomes: s.Outcomes, TargetType: s.TargetType, TargetRef: s.TargetRef, TargetVersion: s.TargetVersion}, Routing: &pb.AutomationRouting{Mode: v.Routing.Mode}}
	for _, b := range v.Routing.Branches {
		branch := &pb.AutomationBranch{Key: b.Key, Default: b.Default, When: castCondition(b.When)}
		for _, f := range b.Fields {
			branch.Fields = append(branch.Fields, &pb.AutomationField{Key: f.Key, Path: f.Path, Entire: f.Entire, Kind: f.Kind, Required: f.Required, FallbackJson: string(f.Fallback)})
		}
		d.Routing.Branches = append(d.Routing.Branches, branch)
	}
	for _, t := range v.Targets {
		target := &pb.AutomationTarget{Key: t.Key, Kind: t.Kind, TargetRef: t.TargetRef, TargetVersion: t.TargetVersion, AutomationText: t.AutomationText, ConnectionRef: t.ConnectionRef, ConnectionVersion: t.ConnectionVersion}
		for _, f := range t.Files {
			target.Files = append(target.Files, &pb.AutomationFile{Path: f.Path, Mode: f.Mode, Required: f.Required})
		}
		d.Targets = append(d.Targets, target)
	}
	return d
}

// castAutomationRule keeps editing separate from the revision used by new events.
// castAutomationRule показывает правки отдельно от ревизии для новых событий.
func castAutomationRule(v entity.AutomationRule) *pb.AutomationRule {
	out := &pb.AutomationRule{Ref: v.Ref, ProjectRef: v.ProjectRef, Version: v.Version, Name: v.Name, State: v.State, NextActions: v.NextActions, Draft: castAutomationDefinition(v.Draft), Endpoint: v.Endpoint, UpdatedAt: timestamp(v.UpdatedAt)}
	if v.CurrentRevision != nil {
		out.CurrentRevision = castAutomationRevision(*v.CurrentRevision)
	}
	return out
}

// castAutomationRevision preserves the immutable publication digest.
// castAutomationRevision сохраняет неизменяемый хеш публикации.
func castAutomationRevision(v entity.AutomationRevision) *pb.AutomationRevision {
	return &pb.AutomationRevision{Revision: v.Revision, Digest: v.Digest, Rule: castAutomationDefinition(&v.Rule), CreatedAt: timestamp(v.CreatedAt)}
}

// castAutomationReceiver omits all materialized credential details.
// castAutomationReceiver исключает сведения о размещённых ключах.
func castAutomationReceiver(v entity.AutomationReceiver) *pb.AutomationReceiver {
	return &pb.AutomationReceiver{Ref: v.Ref, ProjectRef: v.ProjectRef, Version: v.Version, Name: v.Name, Origin: v.Origin, Path: v.Path, AuthScheme: v.AuthScheme, Idempotent: v.Idempotent, Enabled: v.Enabled, NextActions: v.NextActions}
}

// castAutomationEvent renders only safe attempt outcomes and links checked by the repository.
// castAutomationEvent выводит только безопасные исходы попыток и проверенные репозиторием ссылки.
func castAutomationEvent(v entity.AutomationEvent) *pb.AutomationEvent {
	e := &pb.AutomationEvent{Ref: v.Ref, Version: v.Version, RuleRef: v.RuleRef, Revision: v.Revision, EventType: v.EventType, State: v.State, Reason: v.Reason, ParentRunRef: v.ParentRunRef, NextActions: v.NextActions, CreatedAt: timestamp(v.CreatedAt), ChainRef: v.ChainRef, Depth: v.Depth}
	for _, a := range v.Actions {
		act := &pb.AutomationAction{Ref: a.Ref, Version: a.Version, BranchKey: a.BranchKey, Reason: a.Reason, State: a.State, RunRef: a.RunRef, Attempt: a.Attempt, DeliveryRef: a.DeliveryRef, NextActions: a.NextActions, NextAttemptAt: optionalTimestamp(a.NextAttemptAt)}
		for _, w := range a.Attempts {
			act.Attempts = append(act.Attempts, &pb.AutomationAttempt{Attempt: w.Attempt, Outcome: w.Outcome, Code: w.Code, HttpStatus: w.HTTPStatus, CreatedAt: timestamp(w.CreatedAt), CompletedAt: optionalTimestamp(w.CompletedAt)})
		}
		e.Actions = append(e.Actions, act)
	}
	return e
}
