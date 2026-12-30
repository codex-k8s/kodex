package platform

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	_ "embed"
	"strconv"
	"strings"
	"testing"
	"time"

	platformrepo "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/query"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value/automation"
)

// automationLaunchExpire advances one pending action beyond its queue deadline only in the isolated clone.
// automationLaunchExpire переводит одну ожидающую ветку за срок ожидания только в изолированной копии.
//
//go:embed testdata/sql/automation_launch_expire.sql
var automationLaunchExpire string

// TestAutomationLaunchComponent races two workers on signed webhooks and verifies the exact
// runtime projection, concurrent admission limit, atomic terminal attempt and queue expiration.
// TestAutomationLaunchComponent сталкивает два обработчика подписанных событий, сверяет точный
// ввод исполнения, предел параллельности, атомарное завершение попытки и срок ожидания.
func TestAutomationLaunchComponent(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	r, svc, actor, agent := setupAutomationComponent(t, ctx)
	owner, worker, _ := resolveIntegrationEffectTestPrincipals(t, ctx, r)
	scheduler := resolvedTestPrincipal(t, ctx, r, platformrepo.ProofPrincipalInput{
		ExternalActorID: "kodex-system-subject", ExternalTenantID: "kodex-installation", CallerWorkload: "automation-scheduler", Operation: "platform.runtime.schedules.claim",
	}, "automation-scheduler")
	execute := newComponentCommandExecutor(t, ctx, svc, "local-launch-")
	version := entity.WorkflowVersion{Ref: "draft", Name: "Проверка", Purpose: "Проверить итог", CoordinatorAgentRef: agent.Ref, VersionNumber: 1, Concurrency: 1, TimeoutSeconds: 3600,
		CompletionCriteria: "Результат проверен", ResultSchema: map[string]any{},
		Inputs: []entity.WorkflowInputField{{Key: "amount", Label: "Сумма", Type: "NUMBER", Required: true}},
		Steps:  []entity.WorkflowStep{{Key: "report", Position: 1, Name: "Отчёт", AgentRef: agent.Ref, Instructions: "Проверь сумму.", TimeoutSeconds: 900, ExpectedResult: "Итоговый отчёт"}}}
	workflow := execute(command.CreateWorkflow, owner, "workflow", nil, command.WorkflowInput{ProjectRef: agent.ProjectRef, Name: version.Name, Purpose: version.Purpose, CoordinatorAgentRef: agent.Ref, Draft: &version}).Workflow
	workflow = execute(command.ValidateWorkflow, owner, "validate", &workflow.Version, command.WorkflowInput{Ref: workflow.Ref}).Workflow
	workflow = execute(command.PublishWorkflow, owner, "release", &workflow.Version, command.WorkflowInput{Ref: workflow.Ref}).Workflow
	chain := automation.Definition{Name: "Сверка", MaxConcurrent: 1, MaxAttempts: 1, Source: automation.Source{Kind: "RUN_FINISHED", TargetType: "AGENT", TargetRef: agent.Ref, TargetVersion: agent.Version, Outcomes: []string{"SUCCEEDED"}},
		Routing: automation.Routing{Mode: "ALL", Branches: []automation.Branch{{Key: "check", Fields: []automation.Field{{Key: "amount", Path: "/result/data/amount", Kind: "NUMBER", Required: true}}}}},
		Targets: []automation.Target{{Kind: "WORKFLOW", Key: "check", TargetRef: workflow.Ref, TargetVersion: int64(workflow.Published.VersionNumber)}}}
	actor.Permission = command.AutomationPermission(command.CreateAutomationRule)
	preview := execute(command.CreateAutomationRule, actor, "chain-draft", nil, command.AutomationInput{ProjectRef: agent.ProjectRef, Definition: &chain}).AutomationRule
	actor.Permission = command.AutomationPermission(command.PublishAutomationRule)
	execute(command.PublishAutomationRule, actor, "chain-publish", &preview.Version, command.AutomationInput{ProjectRef: agent.ProjectRef, RuleRef: preview.Ref})
	key := componentSigningKey(strings.Repeat("x", 36))
	r.ConfigureAutomationVerifier(key)
	d := automation.Definition{Name: "Заявка", MaxConcurrent: 1, MaxAttempts: 3, Source: automation.Source{Kind: "WEBHOOK", EventTypes: []string{"ticket"}},
		Routing: automation.Routing{Mode: "ALL", Branches: []automation.Branch{{Key: "support", Fields: []automation.Field{{Key: "summary", Path: "/summary", Kind: "STRING", Required: true}, {Key: "amount", Path: "/amount", Kind: "NUMBER"}}}}},
		Targets: []automation.Target{{Kind: "AGENT", Key: "support", TargetRef: agent.Ref, TargetVersion: agent.Version, AutomationText: "Проверь обращение"}}}
	actor.Permission = command.AutomationPermission(command.CreateAutomationRule)
	input := command.AutomationInput{ProjectRef: agent.ProjectRef, Definition: &d}
	draft := execute(command.CreateAutomationRule, actor, "draft", nil, input).AutomationRule
	input.RuleRef, input.Definition = draft.Ref, nil
	actor.Permission = command.AutomationPermission(command.RotateAutomationKey)
	rotated, err := svc.ConfigureAutomationCredential(ctx, actor, command.RotateAutomationKey, value.Mutation{ExpectedVersion: &draft.Version, IdempotencyKey: "launch-rotate"}, input, key, nil)
	if err != nil {
		t.Fatal(err)
	}
	actor.Permission = command.AutomationPermission(command.PublishAutomationRule)
	pub := execute(command.PublishAutomationRule, actor, "publish", &rotated.AutomationRule.Version, input).AutomationRule
	gateway := actor
	gateway.CallerWorkload, gateway.Permission, gateway.ProjectRef = "interaction-gateway", "platform.interactions.automations.receive", ""
	ordinary := []byte(`{"eventType":"ticket","summary":"{{.task}}","role":"OWNER","task":"unselected"}`)
	receive := func(id string, body []byte) string {
		sig := value.AutomationSignature{DeliveryID: id, TimestampSeconds: time.Now().Unix(), Origin: "https://control.example.org"}
		mac := hmac.New(sha256.New, key)
		mac.Write([]byte("v1\n" + strconv.FormatInt(sig.TimestampSeconds, 10) + "\n" + id + "\n" + pub.Endpoint + "\n"))
		mac.Write(body)
		sig.Signature = mac.Sum(nil)
		got, e := svc.ReceiveAutomationEvent(ctx, gateway, strings.TrimPrefix(pub.Endpoint, sig.Origin+"/api/v1/hooks/"), sig, body)
		if e != nil || got.Ref == "" {
			t.Fatal("receive", e)
		}
		return got.Ref
	}
	actor.Permission = "platform.query.automations.events.list"
	action := func(ref string) entity.AutomationAction {
		rows, _, e := svc.ListAutomationEvents(ctx, actor, query.Filter{ProjectRef: agent.ProjectRef, ResourceRef: draft.Ref, Page: query.Page{Size: 20}})
		if e != nil {
			t.Fatal(e)
		}
		for _, row := range rows {
			if row.Ref == ref && len(row.Actions) == 1 {
				return row.Actions[0]
			}
		}
		t.Fatal("missing action")
		return entity.AutomationAction{}
	}
	first := receive("launch_001", ordinary)
	second := receive("launch_002", ordinary)
	advance := func(instance string) error {
		_, e := svc.ClaimDueSchedules(ctx, scheduler, instance, 1)
		return e
	}
	results := make(chan error, 2)
	for i := range 2 {
		go func() { results <- advance("scheduler-" + strconv.Itoa(i)) }()
	}
	for range 2 {
		if e := <-results; e != nil {
			t.Fatal("launch", e)
		}
	}
	started, queued := action(first), action(second)
	if started.State != "STARTED" || started.Attempt != 1 || started.RunRef == "" || queued.State != "PENDING" || queued.Reason != "CONCURRENCY_LIMIT" || queued.Attempt != 0 {
		t.Fatalf("first %s %s second %s %s", started.State, started.Reason, queued.State, queued.Reason)
	}
	leases := execute(command.ClaimExecution, worker, "claim", nil, command.LeaseInput{WorkloadInstance: "automation-launch", Limit: 2}).RuntimeItems
	if len(leases) != 1 || stringMap(leases[0], "runRef") != started.RunRef {
		t.Fatal("wrong execution count or run")
	}
	lease := leases[0]
	mapped, _ := lease["input"].(map[string]any)
	instructions := stringMap(lease, "instructions")
	if len(mapped) != 1 || mapped["summary"] != "{{.task}}" || !strings.Contains(instructions, "{{.task}}") || strings.Contains(instructions, "unselected") || !strings.Contains(instructions, d.Targets[0].AutomationText) {
		t.Fatal("prompt substituted or exposed unselected values")
	}
	execute(command.CompleteExecution, worker, "complete", nil, command.CompleteExecutionInput{NativeSession: nativeCheckpointForClaimFixture(lease), LeaseRef: stringMap(lease, "leaseRef"), Fence: stringMap(lease, "fence"), Generation: runtimeRevisionMapInt64(lease, "generation"), Success: true, Usage: turnUsageFixture(), ResultSummary: `{"amount":17.10,"internal":true}`})
	if done := action(first); done.State != "SUCCEEDED" || len(done.Attempts) != 1 || done.Attempts[0].Outcome != "SUCCEEDED" || done.Attempts[0].CompletedAt == nil {
		t.Fatal("terminal receipt missing")
	}
	if receive("launch_001", ordinary) != first {
		t.Fatal("duplicate webhook")
	}
	admin := evidenceRetentionAdministrator(t, ctx, r.pool.Config().ConnConfig)
	if tag, e := admin.Exec(ctx, automationLaunchExpire, queued.Ref); e != nil || tag.RowsAffected() != 1 {
		t.Fatal("advance fixture clock", e)
	}
	if err = advance("expire"); err != nil {
		t.Fatal("expire", err)
	}
	if expired := action(second); expired.State != "REJECTED" || expired.Reason != "QUEUE_EXPIRED" || expired.RunRef != "" || expired.Attempt != 1 {
		t.Fatal("wrong expiration", expired.State, expired.Reason)
	}

	if err = advance("process"); err != nil {
		t.Fatal("workflow launch", err)
	}
	rows, _, err := svc.ListAutomationEvents(ctx, actor, query.Filter{ProjectRef: agent.ProjectRef, ResourceRef: preview.Ref, Page: query.Page{Size: 5}})
	if err != nil || len(rows) != 1 || rows[0].Depth != 1 || rows[0].ParentRunRef != started.RunRef || len(rows[0].Actions) != 1 {
		t.Fatal("wrong workflow ancestry", err)
	}
	child := rows[0].Actions[0]
	if child.RunRef == "" || child.State != "STARTED" {
		t.Fatal("workflow admission", child.State, child.Reason)
	}
	work := execute(command.ClaimExecution, worker, "claim-process", nil, command.LeaseInput{WorkloadInstance: "automation-launch", Limit: 2}).RuntimeItems
	if len(work) != 1 || stringMap(work[0], "runRef") != child.RunRef {
		t.Fatal("workflow execution count or run")
	}
	fields, _ := work[0]["input"].(map[string]any)
	if len(fields) != 1 || fields["amount"] != 17.1 {
		t.Fatal("workflow input changed")
	}

	precision := receive("launch_003", []byte(`{"eventType":"ticket","summary":"exact","amount":9007199254740993}`))
	if err = advance("number"); err != nil {
		t.Fatal("precision check", err)
	}
	if got := action(precision); got.Reason != "NUMBER_PRECISION" || got.State != "REJECTED" || got.RunRef != "" || got.Attempt != 1 {
		t.Fatal("lossy number", got.State, got.Reason)
	}
	stale := receive("launch_004", ordinary)
	change := actor
	change.Permission = command.AutomationPermission(command.PauseAutomationRule)
	paused := execute(command.PauseAutomationRule, change, "pause", &pub.Version, input).AutomationRule
	if err = advance("paused"); err != nil {
		t.Fatal("pause", err)
	}
	if got := action(stale); got.State != "PENDING" || got.Attempt != 0 || got.RunRef != "" {
		t.Fatal("paused action spent an attempt")
	}
	change.Permission = command.AutomationPermission(command.ResumeAutomationRule)
	execute(command.ResumeAutomationRule, change, "resume", &paused.Version, input)
	execute(command.UpdateAgent, owner, "change-agent", &agent.Version, command.AgentInput{Ref: agent.Ref, ProjectRef: agent.ProjectRef, Name: "Новая версия", Purpose: agent.Purpose, RoleDescription: agent.RoleDescription, AvatarURL: agent.AvatarURL, RoleDefinitionRef: agent.RoleDefinitionRef})
	if err = advance("stale"); err != nil {
		t.Fatal("version change", err)
	}
	if got := action(stale); got.State != "REJECTED" || got.Reason != "TARGET_UNAVAILABLE" || got.RunRef != "" || got.Attempt != 1 {
		t.Fatal("stale target", got.State, got.Reason)
	}
}
