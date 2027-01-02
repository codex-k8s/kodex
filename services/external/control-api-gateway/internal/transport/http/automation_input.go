package httptransport

import (
	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/services/external/control-api-gateway/internal/transport/http/generated"
)

// automationValue unwraps optional transport fields without parsing literal JSON in the browser gateway.
// automationValue раскрывает необязательные поля без разбора литералов JSON на браузерном шлюзе.
func automationValue[T any](v *T) T {
	if v != nil {
		return *v
	}
	var zero T
	return zero
}

// automationCondition rejects excess recursion even before the authoritative policy check.
// automationCondition ограничивает рекурсию до авторитетной проверки правила.
func automationCondition(in *generated.AutomationCondition, depth int) *cp.AutomationCondition {
	if in == nil {
		return nil
	}
	if depth > 4 {
		return &cp.AutomationCondition{}
	}
	out := &cp.AutomationCondition{Op: string(in.Op), Path: stringValue(in.Path), ValueJson: stringValue(in.ValueJson)}
	for _, term := range automationValue(in.Terms) {
		out.Terms = append(out.Terms, automationCondition(&term, depth+1))
	}
	return out
}

// automationDefinition preserves the supplied order and literal values. The owner resolves version pins.
// automationDefinition сохраняет порядок и точные литералы. Версии разрешает владелец.
func automationDefinition(in generated.AutomationDefinition) *cp.AutomationDefinition {
	s := in.Source
	out := &cp.AutomationDefinition{Name: in.Name, MaxConcurrent: in.MaxConcurrent, MaxAttempts: in.MaxAttempts,
		Source:  &cp.AutomationSource{Kind: string(s.Kind), EventTypes: automationValue(s.EventTypes), Outcomes: automationValue(s.Outcomes), TargetType: stringValue(s.TargetType), TargetRef: stringValue(s.TargetRef), TargetVersion: automationValue(s.TargetVersion)},
		Routing: &cp.AutomationRouting{Mode: string(in.Routing.Mode)}}
	for _, b := range in.Routing.Branches {
		branch := &cp.AutomationBranch{Key: b.Key, Default: boolValue(b.Default), When: automationCondition(b.When, 0)}
		for _, f := range automationValue(b.Fields) {
			branch.Fields = append(branch.Fields, &cp.AutomationField{Key: f.Key, Path: stringValue(f.Path), Entire: boolValue(f.Entire), Kind: string(f.Kind), Required: boolValue(f.Required), FallbackJson: stringValue(f.FallbackJson)})
		}
		out.Routing.Branches = append(out.Routing.Branches, branch)
	}
	for _, v := range in.Targets {
		target := &cp.AutomationTarget{Key: v.Key, Kind: string(v.Kind), TargetRef: stringValue(v.TargetRef), TargetVersion: automationValue(v.TargetVersion), AutomationText: stringValue(v.AutomationText), ConnectionRef: stringValue(v.ConnectionRef), ConnectionVersion: automationValue(v.ConnectionVersion)}
		for _, f := range automationValue(v.Files) {
			target.Files = append(target.Files, &cp.AutomationFile{Path: f.Path, Mode: string(f.Mode), Required: f.Required})
		}
		out.Targets = append(out.Targets, target)
	}
	return out
}

// automationReceiver sends write-only material to the owner, separate from the public receiver projection.
// automationReceiver передаёт ключи владельцу отдельно от публичного представления получателя.
func automationReceiver(b generated.AutomationReceiverInput) *cp.AutomationReceiverInput {
	return &cp.AutomationReceiverInput{Name: b.Name, Origin: b.Origin, Path: b.Path, AuthScheme: string(b.AuthScheme), Idempotent: b.Idempotent, SigningKey: []byte(stringValue(b.SigningKey)), BearerToken: []byte(stringValue(b.BearerToken))}
}

// automationCalendarDraft preserves the same time and execution settings as calendar publication.
// automationCalendarDraft сохраняет те же настройки времени и исполнения, что у публикации календаря.
func automationCalendarDraft(body generated.ScheduleInput) *cp.ScheduleDraft {
	_, input, promptInputs := scheduleInput(body)
	return &cp.ScheduleDraft{Name: body.Name, TargetType: string(body.TargetType), TargetRef: body.TargetRef, Preset: string(body.Preset), CronExpression: stringValue(body.CronExpression), TimeOfDay: stringValue(body.TimeOfDay), DayOfWeek: stringValue(body.DayOfWeek), Timezone: body.Timezone, Input: input, SessionPolicy: string(body.SessionPolicy), NotificationPolicy: string(body.NotificationPolicy), DstGapPolicy: string(body.DstGapPolicy), DstFoldPolicy: string(body.DstFoldPolicy), MisfirePolicy: string(body.MisfirePolicy), OverlapPolicy: string(body.OverlapPolicy), AutomationText: body.AutomationText, PromptInputs: promptInputs}
}
