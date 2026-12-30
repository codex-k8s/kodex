package platform

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/query"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value/automation"
)

// TestAutomationDeliveryComponent captures the actual terminal transition, checks the exact lease,
// spends the grant once and refuses a revoked destination. The external POST is represented by its receipt.
// TestAutomationDeliveryComponent проверяет событие завершения, точную аренду, однократное разрешение
// и отказ отозванному получателю. Внешний POST представлен его квитанцией.
func TestAutomationDeliveryComponent(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	r, svc, actor, agent := setupAutomationComponent(t, ctx)
	owner, worker, gateway := resolveIntegrationEffectTestPrincipals(t, ctx, r)
	execute := newComponentCommandExecutor(t, ctx, svc, "outbound-")
	actor.Permission = command.AutomationPermission(command.CreateAutomationReceiver)
	receiver := entity.AutomationReceiver{Name: "Результаты", Origin: "https://delivery.example.org", Path: "/hook", AuthScheme: "HMAC_SHA256_BEARER"}
	create, err := svc.ConfigureAutomationCredential(ctx, actor, command.CreateAutomationReceiver, value.Mutation{IdempotencyKey: "outbound-address"}, command.AutomationInput{ProjectRef: agent.ProjectRef, Receiver: &receiver}, []byte(strings.Repeat("x", 36)), []byte(strings.Repeat("a", 36)))
	if err != nil {
		t.Fatal("create receiver", err)
	}
	c := create.AutomationReceiver
	d := automation.Definition{Name: "Итог", MaxAttempts: 3, MaxConcurrent: 1, Source: automation.Source{Kind: "RUN_FINISHED", Outcomes: []string{"SUCCEEDED"}, TargetType: "AGENT", TargetRef: agent.Ref, TargetVersion: agent.Version},
		Routing: automation.Routing{Mode: "ALL", Branches: []automation.Branch{{Key: "notify", Fields: []automation.Field{{Key: "sum", Kind: "NUMBER", Path: "/result/data/amount", Required: true}}}}},
		Targets: []automation.Target{{Key: "notify", Kind: "WEBHOOK", ConnectionRef: c.Ref, ConnectionVersion: c.Version}}}
	actor.Permission = command.AutomationPermission(command.CreateAutomationRule)
	draft := execute(command.CreateAutomationRule, actor, "draft", nil, command.AutomationInput{ProjectRef: agent.ProjectRef, Definition: &d}).AutomationRule
	actor.Permission = command.AutomationPermission(command.PublishAutomationRule)
	pub := execute(command.PublishAutomationRule, actor, "publish", &draft.Version, command.AutomationInput{ProjectRef: agent.ProjectRef, RuleRef: draft.Ref}).AutomationRule
	instance := "integration-instance-1"
	claim := func() *entity.WorkflowDeliveryWork {
		gateway.Permission = "platform.workflow-deliveries.work.claim"
		w, e := svc.ClaimWorkflowDelivery(ctx, gateway, instance, 1)
		if e != nil {
			t.Fatal("claim", e)
		}
		return w
	}
	execute(command.LaunchRun, owner, "start", nil, command.LaunchRunInput{ProjectRef: agent.ProjectRef, Task: "Produce public results", Target: entity.RunTarget{Type: "AGENT", Ref: agent.Ref}})
	lease := execute(command.ClaimExecution, worker, "claim", nil, command.LeaseInput{WorkloadInstance: "automation-producer", Limit: 1}).RuntimeItems[0]
	if claim() != nil {
		t.Fatal("sent intermediate result")
	}
	execute(command.CompleteExecution, worker, "complete", nil, command.CompleteExecutionInput{NativeSession: nativeCheckpointForClaimFixture(lease), LeaseRef: stringMap(lease, "leaseRef"), Fence: stringMap(lease, "fence"), Generation: runtimeRevisionMapInt64(lease, "generation"), Success: true, Usage: turnUsageFixture(), ResultSummary: `{"amount":17,"internal":"not selected"}`})
	resolved, err := r.ResolvePrincipal(ctx, worker)
	if err != nil {
		t.Fatal(err)
	}
	if err = r.advanceAutomation(ctx, resolved, r.dispatchAutomationResult); err != nil {
		t.Fatal("resolve terminal", err)
	}
	w := claim()
	if w == nil || string(w.Body) != `{"sum":17}` || w.Attempt.Attempt != 1 || claim() != nil {
		t.Fatal("wrong claim or duplicate")
	}
	gateway.Permission = "platform.workflow-deliveries.work.begin"
	stale := w.Attempt
	stale.Fence += "x"
	if _, err = svc.BeginWorkflowDelivery(ctx, gateway, stale); !errors.Is(err, errs.ErrConflict) {
		t.Fatal("wrong fence", err)
	}
	permit, err := svc.BeginWorkflowDelivery(ctx, gateway, w.Attempt)
	if err != nil || permit == nil || permit.Origin != c.Origin || permit.Path != c.Path || permit.Bearer == nil || permit.Signing.Ref == permit.Bearer.Ref || permit.Until.After(w.Attempt.ExpiresAt) {
		t.Fatal("permit", err)
	}
	if _, err = svc.BeginWorkflowDelivery(ctx, gateway, w.Attempt); !errors.Is(err, errs.ErrConflict) {
		t.Fatal("permit reused", err)
	}
	gateway.Permission = "platform.workflow-deliveries.work.complete"
	result := value.WorkflowDeliveryResult{Key: "receipt-1", Outcome: "DELIVERED", HTTPStatus: 202}
	for range 2 {
		if err = svc.CompleteWorkflowDelivery(ctx, gateway, w.Attempt, result); err != nil {
			t.Fatal("confirm", err)
		}
	}
	result.HTTPStatus = 200
	if err = svc.CompleteWorkflowDelivery(ctx, gateway, w.Attempt, result); !errors.Is(err, errs.ErrIdempotencyReuse) {
		t.Fatal("receipt changed", err)
	}
	reader := contextProjectReader(t, ctx, r, svc, owner, agent.ProjectRef, "AUTOMATION_PRIVATE")
	member, err := r.ResolvePrincipal(ctx, reader)
	if err != nil {
		t.Fatal(err)
	}
	receiptAccessBinding(t, ctx, svc, owner, member.ActorID, "private-source", []string{"agent.launch", "agent.view", "run.view"}, entity.AccessScope{Kind: "PROJECT", ProjectRef: agent.ProjectRef})
	execute(command.LaunchRun, reader, "private", nil, command.LaunchRunInput{ProjectRef: agent.ProjectRef, Task: "Private result", Target: entity.RunTarget{Type: "AGENT", Ref: agent.Ref}})
	lease = execute(command.ClaimExecution, worker, "private-claim", nil, command.LeaseInput{WorkloadInstance: "automation-producer", Limit: 1}).RuntimeItems[0]
	execute(command.CompleteExecution, worker, "private-complete", nil, command.CompleteExecutionInput{NativeSession: nativeCheckpointForClaimFixture(lease), LeaseRef: stringMap(lease, "leaseRef"), Fence: stringMap(lease, "fence"), Generation: runtimeRevisionMapInt64(lease, "generation"), Success: true, Usage: turnUsageFixture(), ResultSummary: `{"amount":30}`})
	if err = r.advanceAutomation(ctx, resolved, r.dispatchAutomationResult); err != nil || claim() != nil {
		t.Fatal("private result routed", err)
	}
	actor.Permission = "platform.query.automations.events.list"
	events, _, err := svc.ListAutomationEvents(ctx, actor, query.Filter{ProjectRef: agent.ProjectRef, ResourceRef: draft.Ref})
	if err != nil || len(events) != 1 || events[0].Actions[0].State != "SUCCEEDED" {
		t.Fatal("private history disclosed", err)
	}
	actor.Permission = command.AutomationPermission(command.TestAutomationReceiver)
	e := execute(command.TestAutomationReceiver, actor, "sample", &c.Version, command.AutomationInput{ProjectRef: agent.ProjectRef, RuleRef: pub.Ref, ReceiverRef: c.Ref, BranchKey: "notify", SampleJSON: `{"result":{"data":{"amount":53}}}`}).AutomationEvent
	if len(e.Actions) != 1 || e.Actions[0].State != "QUEUED" {
		t.Fatal("sample not queued")
	}
	w = claim()
	if w == nil || string(w.Body) != `{"sum":53}` {
		t.Fatal("invalid sample")
	}
	actor.Permission = command.AutomationPermission(command.SetAutomationReceiverEnabled)
	execute(command.SetAutomationReceiverEnabled, actor, "disable", &c.Version, command.AutomationInput{ProjectRef: agent.ProjectRef, ReceiverRef: c.Ref, Enabled: false})
	gateway.Permission = "platform.workflow-deliveries.work.begin"
	if permit, err = svc.BeginWorkflowDelivery(ctx, gateway, w.Attempt); err != nil || permit != nil || claim() != nil {
		t.Fatal("revocation", err)
	}
}

// TestDeliveryRecovery separates known non-delivery from a possibly completed external write.
// TestDeliveryRecovery разделяет отсутствие отправки и возможную внешнюю запись.
func TestDeliveryRecovery(t *testing.T) {
	b := deliveryBinding{active: true, definition: automation.Definition{MaxAttempts: 3}, attempt: value.WorkflowDeliveryAttempt{Attempt: 1}}
	for _, outcome := range []string{"EXPIRED", "RATE_LIMITED", "NOT_SENT"} {
		if b.deliveryState(outcome) != "RETRY_WAIT" {
			t.Fatal(outcome)
		}
	}
	if b.deliveryState("UNKNOWN") != "UNKNOWN" {
		t.Fatal("unsafe retry")
	}
	b.idempotent = true
	if b.deliveryState("UNKNOWN") != "RETRY_WAIT" {
		t.Fatal("missing deduplicated retry")
	}
	b.attempt.Attempt = 3
	if b.deliveryState("UNKNOWN") != "UNKNOWN" || b.deliveryState("RATE_LIMITED") != "DEAD_LETTER" {
		t.Fatal("exhausted")
	}
}
