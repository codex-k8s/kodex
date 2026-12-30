package platform

import (
	"context"
	_ "embed"
	"testing"

	platformservice "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// instructionRealtimeEvents reads only the count and latest metadata for one agent across both producer versions.
// instructionRealtimeEvents читает только число и последние метаданные событий сотрудника для обеих версий производителя.
//
//go:embed testdata/sql/instruction__realtime_events.sql
var instructionRealtimeEvents string

// instructionRealtimeEventCount measures committed events without requiring delivery by the broker.
// instructionRealtimeEventCount считает зафиксированные события без ожидания доставки брокером.
func instructionRealtimeEventCount(t *testing.T, ctx context.Context, repository *Repository, agentRef string) int {
	t.Helper()
	var count int
	if err := repository.pool.QueryRow(ctx, instructionRealtimeEvents, agentRef).Scan(&count, nil, nil, nil, nil); err != nil {
		t.Fatal("read instruction realtime event count", err)
	}
	return count
}

// assertInstructionRealtimeEvent requires one new persisted instruction event with the expected
// name, projected kind, project and agent version.
// assertInstructionRealtimeEvent требует одно новое сохранённое событие инструкции с ожидаемым
// именем, проецируемым видом, проектом и версией агента.
func assertInstructionRealtimeEvent(t *testing.T, ctx context.Context, repository *Repository, agent entity.Agent, before int, name string) {
	t.Helper()
	var count int
	var eventName, kind, projectRef string
	var version int64
	if err := repository.pool.QueryRow(ctx, instructionRealtimeEvents, agent.Ref).Scan(&count, &eventName, &kind, &projectRef, &version); err != nil {
		t.Fatal("read instruction realtime event", err)
	}
	if count != before+1 {
		t.Fatalf("instruction change emitted %d events, want one", count-before)
	}
	if eventName != name || kind != platformEventKind(name) || projectRef != agent.ProjectRef || version != agent.Version {
		t.Fatalf("instruction realtime event lost exact target: name=%s kind=%s project=%s version=%d", eventName, kind, projectRef, version)
	}
}

// testAssistantInstructionRealtime proposes, validates and applies an exact agent instruction
// draft, verifies durable draft/event readback and rejects duplicate event emission on idempotent
// replay.
// testAssistantInstructionRealtime предлагает, валидирует и применяет точный черновик инструкции
// агента, проверяет устойчивый результат черновика и события и отсутствие повторного события при
// идемпотентном воспроизведении.
func testAssistantInstructionRealtime(t *testing.T, ctx context.Context, repository *Repository, service *platformservice.Service, owner, worker value.Principal, lease map[string]any, agentRef, key string) entity.Agent {
	t.Helper()
	const instructions = "Prepare intake from Issue, scope, acceptance and available base SHA. Inspect PR and diff when they exist.\n\n{{task_message}}"
	proposed := executeWorkerAssistantPlan(t, ctx, service, worker, lease, key, entity.AssistantPlanOperation{
		Key: "instructions", Type: "CREATE_INSTRUCTION_DRAFT", Title: "Prepare intake instructions", Summary: "Prepare a native draft for owner publication",
		Parameters: map[string]any{"agentRef": agentRef, "instructions": instructions},
	})
	if proposed.Plan == nil || len(proposed.Plan.Operations) != 1 || proposed.Plan.Operations[0].Target.Ref != agentRef {
		t.Fatal("instruction plan lost exact Agent target")
	}
	plan := proposed.Plan
	validated, err := service.Execute(ctx, command.Command{Kind: command.ValidateAssistantPlan, Principal: owner, Mutation: value.Mutation{IdempotencyKey: key + "-validate", ExpectedVersion: &plan.Version}, Payload: command.AssistantPlanInput{PlanRef: plan.Ref, Revision: plan.Revision}})
	if err != nil || validated.Plan == nil || validated.Plan.State != "VALID" {
		t.Fatal("validate instruction plan", err)
	}
	before := instructionRealtimeEventCount(t, ctx, repository, agentRef)
	apply := command.Command{Kind: command.ApplyAssistantPlan, Principal: owner, Mutation: value.Mutation{IdempotencyKey: key + "-apply", ExpectedVersion: &validated.Plan.Version}, Payload: command.AssistantPlanInput{PlanRef: plan.Ref, Revision: plan.Revision}}
	result, err := service.Execute(ctx, apply)
	if err != nil || result.PlanReceipt == nil || result.PlanReceipt.Outcome != "APPLIED" {
		t.Fatal("apply instruction plan", err)
	}
	agent, err := service.GetAgent(ctx, owner, agentRef)
	if err != nil || agent.DraftInstructions == nil || agent.DraftInstructions.Content != instructions || agent.DraftInstructions.State != "DRAFT" {
		t.Fatal("instruction plan authoritative readback", err)
	}
	assertInstructionRealtimeEvent(t, ctx, repository, agent, before, "AGENT_INSTRUCTIONS_DRAFT_CHANGED")
	if _, err := service.Execute(ctx, apply); err != nil {
		t.Fatal("replay instruction plan", err)
	}
	if count := instructionRealtimeEventCount(t, ctx, repository, agentRef); count != before+1 {
		t.Fatal("instruction plan replay emitted a duplicate Agent event")
	}
	return agent
}
