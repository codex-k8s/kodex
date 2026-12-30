package platform

import (
	"errors"
	"testing"

	"github.com/codex-k8s/kodex/libs/go/integrationpackage"
	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	port "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/query"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// telegramWorkflowGates completes two parallel steps using the owner service. Only the requested
// event types may produce notifications when the gates open or the workflow terminates.
// telegramWorkflowGates завершает два параллельных шага через сервис владельца. При открытии
// согласований и завершении процесса подписка допускает только заданные типы уведомлений.
func telegramWorkflowGates(t *testing.T, events ...string) (*workflowRecoveryRegression, entity.TelegramSubscription, entity.Run) {
	t.Helper()
	f := newWorkflowGateRegression(t, false, true)
	if err := f.repository.ConfigureInteractionPublicOrigin("https://kodex.example.test"); err != nil {
		t.Fatal(err)
	}
	connection := telegramCreateFixtureConnection(t, f.ctx, f.repository, f.service, map[string]any{"base_url": integrationpackage.TelegramAPIOrigin, "bot_id": float64(123456), "chat_id": "-1001234", "topic": "77", "quiet_enabled": false}, "telegram-workflow-gate-fixture")
	owner := telegramFixturePrincipal(t, f.ctx, f.repository, "platform.command.telegram-subscription.configure", f.projectRef, false)
	subscription, err := f.service.ConfigureTelegramSubscription(f.ctx, owner, value.Mutation{IdempotencyKey: "telegram-workflow-gates-enable"}, port.TelegramSubscriptionConfigure{ProjectRef: f.projectRef, ConnectionRef: connection.Ref, Enabled: true, EventTypes: events, DurationSeconds: 3600, MaxEffects: 10})
	if err != nil {
		t.Fatal("enable native workflow Gate subscription", err)
	}
	leases := f.claims("telegram-result-gates-initial")
	if len(leases) != 2 {
		t.Fatal("native Gate workflow did not admit two branches")
	}
	for index, lease := range leases {
		file := "a.md"
		if stringMap(lease, "agentRef") == f.agents["b"] {
			file = "b.md"
		}
		f.complete([]string{"telegram-result-gates-a", "telegram-result-gates-b"}[index], lease, file, true)
	}
	root, _, err := f.service.GetRunGraph(f.ctx, f.owner, f.runRef)
	if err != nil || root.State != "WAITING_HUMAN" || len(root.GateRefs) != 2 {
		t.Fatal("native workflow did not open two result Gates", err)
	}
	return f, subscription, root
}

// testTelegramNativeGateComponent creates actual workflow result Gates through owner execution/completion, then proves closing one Gate cancels its unsent notification while closing an already admitted one preserves unknown history and creates a separate terminal source.
// testTelegramNativeGateComponent создаёт настоящие workflow result Gates через owner execution/completion и проверяет, что закрытие Gate отменяет неотправленное уведомление, а закрытие уже допущенного сохраняет unknown history и создаёт отдельный terminal source.
func testTelegramNativeGateComponent(t *testing.T) {
	t.Helper()
	f, subscription, root := telegramWorkflowGates(t, "HUMAN_GATE", "FINISHED")
	worker := telegramFixturePrincipal(t, f.ctx, f.repository, "platform.interactions.deliveries.claim", "", true)
	claims, err := f.service.ClaimInteractionDeliveries(f.ctx, worker, "telegram-native-gate-fixture", 2)
	if err != nil || len(claims) != 2 {
		t.Fatalf("claim actual Gate notifications: count=%d error=%v", len(claims), err)
	}
	snapshots := make([]integrationpackage.TelegramDeliverySnapshot, 0, 2)
	begins := make([]port.InteractionDeliveryBeginInput, 0, 2)
	for _, claim := range claims {
		snapshot, ok := claim["telegram"].(integrationpackage.TelegramDeliverySnapshot)
		if !ok || snapshot.EventType != "HUMAN_GATE" || snapshot.TemplateKey != "TELEGRAM_HUMAN_GATE_V1" || snapshot.GateVersion != 1 || snapshot.RunRef != f.runRef || snapshot.SubscriptionRef != subscription.Ref {
			t.Fatal("actual Gate notification lost its owner event pins")
		}
		snapshots = append(snapshots, snapshot)
		begins = append(begins, port.InteractionDeliveryBeginInput{DeliveryRef: stringMap(claim, "deliveryRef"), LeaseRef: stringMap(claim, "leaseRef"), Fence: stringMap(claim, "fence"), Generation: claim["generation"].(int64), InputDigest: stringMap(claim, "inputDigest")})
	}
	if snapshots[0].GateRef == snapshots[1].GateRef {
		t.Fatal("different native Gates reused one source event")
	}
	firstGate, err := f.service.GetOwnerGate(f.ctx, f.owner, snapshots[0].GateRef)
	if err != nil {
		t.Fatal(err)
	}
	f.execute(command.ResolveOwnerGate, "telegram-gate-before-begin", &firstGate.Version, command.GateResolutionInput{GateRef: firstGate.Ref, Decision: "APPROVE"})
	worker = telegramFixturePrincipal(t, f.ctx, f.repository, "platform.interactions.deliveries.begin", "", true)
	if admission, err := f.service.BeginInteractionDelivery(f.ctx, worker, begins[0]); !errors.Is(err, errs.ErrConflict) || admission.Allowed {
		t.Fatal("resolved Gate retained an unsent lease", err)
	}
	if admission, err := f.service.BeginInteractionDelivery(f.ctx, worker, begins[1]); err != nil || !admission.Allowed {
		t.Fatal("open sibling Gate lost its exact admission", err)
	}
	secondGate, err := f.service.GetOwnerGate(f.ctx, f.owner, snapshots[1].GateRef)
	if err != nil {
		t.Fatal(err)
	}
	f.execute(command.ResolveOwnerGate, "telegram-gate-after-begin", &secondGate.Version, command.GateResolutionInput{GateRef: secondGate.Ref, Decision: "APPROVE"})
	if admission, err := f.service.BeginInteractionDelivery(f.ctx, worker, begins[1]); !errors.Is(err, errs.ErrConflict) || admission.Allowed {
		t.Fatal("Gate resolution retained an already admitted lease", err)
	}
	root, err = f.service.GetRun(f.ctx, f.owner, f.runRef)
	if err != nil || root.State != "SUCCEEDED" {
		t.Fatal("optional Telegram notification blocked native workflow completion", err)
	}
	viewer := telegramFixturePrincipal(t, f.ctx, f.repository, "platform.query.interaction-deliveries.list", f.projectRef, false)
	history, _, err := f.service.ListInteractionDeliveries(f.ctx, viewer, query.Filter{ProjectRef: f.projectRef, Page: query.Page{Size: 20}})
	if err != nil || len(history) != 3 {
		t.Fatal("Gate and terminal native events did not retain separate owner history", err)
	}
	for _, delivery := range history {
		switch delivery.Ref {
		case begins[0].DeliveryRef:
			if delivery.State != "CANCELLED" {
				t.Fatal("unsent resolved Gate was not cancelled")
			}
		case begins[1].DeliveryRef:
			if delivery.State != "UNKNOWN_OUTCOME" {
				t.Fatal("possibly sent Gate was rewritten as no-effect")
			}
		default:
			if delivery.EventType != "FINISHED" || delivery.State != "DUE" {
				t.Fatal("native terminal source lost its distinct queued notification")
			}
		}
	}
	owner := telegramFixturePrincipal(t, f.ctx, f.repository, "platform.command.telegram-subscription.configure", f.projectRef, false)
	if _, err := f.service.ConfigureTelegramSubscription(f.ctx, owner, value.Mutation{IdempotencyKey: "telegram-workflow-gates-revoke", ExpectedVersion: &subscription.Version}, port.TelegramSubscriptionConfigure{ProjectRef: f.projectRef}); err != nil {
		t.Fatal("close native Gate fixture subscription", err)
	}
}

// testTelegramFailedRunComponent rejects a real workflow result and verifies that a failure-only
// subscription retains exactly one synthetic receipt without changing the failed Run.
// testTelegramFailedRunComponent отклоняет результат процесса и проверяет, что подписка только
// на ошибки сохраняет одну синтетическую квитанцию и оставляет запуск в состоянии ошибки.
func testTelegramFailedRunComponent(t *testing.T) {
	f, subscription, root := telegramWorkflowGates(t, "FAILED")
	worker := telegramFixturePrincipal(t, f.ctx, f.repository, "platform.interactions.deliveries.claim", "", true)
	if claims, err := f.service.ClaimInteractionDeliveries(f.ctx, worker, "telegram-failure-fixture", 2); err != nil || len(claims) != 0 {
		t.Fatal("failure-only subscription admitted a gate notification", err)
	}
	gate, err := f.service.GetOwnerGate(f.ctx, f.owner, root.GateRefs[0])
	if err != nil {
		t.Fatal("read workflow result gate", err)
	}
	for range 2 {
		f.execute(command.ResolveOwnerGate, "telegram-gate-reject", &gate.Version, command.GateResolutionInput{GateRef: gate.Ref, Decision: "REJECT"})
	}
	failed, err := f.service.GetRun(f.ctx, f.owner, f.runRef)
	if err != nil || failed.State != "FAILED" || failed.SafeErrorCode != "WORKFLOW_REJECTED" {
		t.Fatal("rejection did not fail the workflow", err)
	}
	claims, err := f.service.ClaimInteractionDeliveries(f.ctx, worker, "telegram-failure-fixture", 2)
	if err != nil || len(claims) != 1 {
		t.Fatalf("expected one failure notification, got %d: %v", len(claims), err)
	}
	claim := claims[0]
	snapshot, ok := claim["telegram"].(integrationpackage.TelegramDeliverySnapshot)
	if !ok || snapshot.SubscriptionRef != subscription.Ref || snapshot.RunRef != f.runRef || snapshot.SourceRunVersion != failed.Version ||
		snapshot.EventType != "FAILED" || snapshot.TemplateKey != "TELEGRAM_FAILED_V1" || snapshot.GateRef != "" {
		t.Fatal("failure notification lost its terminal source")
	}
	text, err := integrationpackage.TelegramNotificationText(snapshot, "ru")
	if err != nil || text != "Запуск завершился с ошибкой.\nhttps://kodex.example.test/projects/"+f.projectRef+"/runs/"+f.runRef {
		t.Fatal("unexpected failure notification text", err)
	}
	begin := port.InteractionDeliveryBeginInput{DeliveryRef: stringMap(claim, "deliveryRef"), LeaseRef: stringMap(claim, "leaseRef"),
		Fence: stringMap(claim, "fence"), Generation: claim["generation"].(int64), InputDigest: stringMap(claim, "inputDigest")}
	worker = telegramFixturePrincipal(t, f.ctx, f.repository, "platform.interactions.deliveries.begin", "", true)
	if admission, err := f.service.BeginInteractionDelivery(f.ctx, worker, begin); err != nil || !admission.Allowed {
		t.Fatal("failure notification was not admitted", err)
	}
	worker = telegramFixturePrincipal(t, f.ctx, f.repository, "platform.interactions.deliveries.complete", "", true)
	_, err = f.service.Execute(f.ctx, command.Command{Kind: command.CompleteInteractionDelivery, Principal: worker,
		Mutation: value.Mutation{IdempotencyKey: "telegram-failure-receipt"}, Payload: command.InteractionDeliveryInput{
			DeliveryRef: begin.DeliveryRef, LeaseRef: begin.LeaseRef, Fence: begin.Fence, Generation: begin.Generation, InputDigest: begin.InputDigest, Success: true,
			TelegramReceipt: &entity.TelegramDeliveryReceipt{BotID: 123456, ChatID: -1001234, TopicID: 77, MessageID: 124}}})
	if err != nil {
		t.Fatal("record failure notification receipt", err)
	}
	viewer := telegramFixturePrincipal(t, f.ctx, f.repository, "platform.query.interaction-deliveries.list", f.projectRef, false)
	history, _, err := f.service.ListInteractionDeliveries(f.ctx, viewer, query.Filter{ProjectRef: f.projectRef, Page: query.Page{Size: 20}})
	if err != nil || len(history) != 1 || history[0].Ref != begin.DeliveryRef || history[0].ReceiptRef == "" ||
		history[0].EventType != "FAILED" || history[0].State != "SUCCEEDED" || history[0].Attempt != 1 || history[0].Retryable {
		t.Fatal("failure notification did not retain a single terminal receipt", err)
	}
	after, err := f.service.GetRun(f.ctx, f.owner, f.runRef)
	if err != nil || after.State != failed.State || after.Version != failed.Version || after.SafeErrorCode != failed.SafeErrorCode {
		t.Fatal("successful notification changed the failed workflow", err)
	}
}

// TestTelegramTextReviewGateComponent opens a private proposal with a separate status subscription.
// A replay must retain one generic link, with no external decision, Markdown or integration invocation.
// TestTelegramTextReviewGateComponent открывает личное предложение с отдельной подпиской на статус.
// Повтор оставляет одну общую ссылку без внешнего решения, текста предложения или вызова интеграции.
func TestTelegramTextReviewGateComponent(t *testing.T) {
	ctx := t.Context()
	pool := newIsolatedAssistantComponentPool(t, ctx)
	defer pool.Close()
	repository, service, owner, worker, _ := newReadyAssistantComponentService(t, ctx, pool)
	if err := repository.ConfigureInteractionPublicOrigin("https://kodex.example.test"); err != nil {
		t.Fatal(err)
	}
	execute := newComponentCommandExecutor(t, ctx, service, "telegram-review-")
	project := execute(command.CreateProject, owner, "project", nil, command.ProjectInput{Name: "Review", Language: "ru"}).Project
	agent := createLifecycleAgent(t, ctx, service, owner, project.Ref, "telegram-review-writer", "Writer")
	execute(command.ChangeAgentCapability, owner, "allow", &agent.Version, command.AgentBindingInput{AgentRef: agent.Ref, BindingRef: runtimecontract.TextReviewCapability, Enabled: true})
	connection := telegramCreateFixtureConnection(t, ctx, repository, service, map[string]any{"base_url": integrationpackage.TelegramAPIOrigin, "bot_id": float64(123456), "chat_id": "-1001234", "topic": "77", "quiet_enabled": false}, "telegram-text-review")
	subscriber := telegramFixturePrincipal(t, ctx, repository, "platform.command.telegram-subscription.configure", project.Ref, false)
	subscription, err := service.ConfigureTelegramSubscription(ctx, subscriber, value.Mutation{IdempotencyKey: "telegram-review-subscribe"}, port.TelegramSubscriptionConfigure{ProjectRef: project.Ref, ConnectionRef: connection.Ref, Enabled: true, EventTypes: []string{"HUMAN_GATE"}, DurationSeconds: 3600, MaxEffects: 3})
	if err != nil {
		t.Fatal(err)
	}
	launch := command.LaunchRunInput{ProjectRef: project.Ref, Target: entity.RunTarget{Type: "AGENT", Ref: agent.Ref}, Task: "Передать текст на согласование", Notifications: &command.RunNotificationSelection{ChannelRefs: []string{subscription.Ref}, ExplicitPersonal: true}}
	run := execute(command.LaunchRun, owner, "launch", nil, launch).Run
	lease := claimComponentExecution(t, ctx, service, worker, run.Ref, "telegram-review")
	input := command.LeaseInput{LeaseRef: stringMap(lease, "leaseRef"), Fence: stringMap(lease, "fence"), Generation: runtimeRevisionMapInt64(lease, "generation")}
	call := command.RunToolCallInput{LeaseRef: input.LeaseRef, Fence: input.Fence, Generation: input.Generation, Tool: runtimecontract.TextReviewTool, CapabilityRef: runtimecontract.TextReviewCapability, CallRef: "tcl_telegram_review", SafeParameters: map[string]any{"purpose": "Внутреннее решение", "source": "CURRENT_FINAL"}, State: "RUNNING", Revision: 1}
	execute(command.RecordRunToolCall, worker, "select-start", nil, call)
	call.Revision, call.State, call.SafeResult = 2, "SUCCEEDED", "PENDING_FINAL"
	execute(command.RecordRunToolCall, worker, "select-end", nil, call)
	proposal := "# Внутренняя редакция\nМатериалы для владельца"
	input.Message = &entity.RunMessage{Ref: "msg_telegram_review", Revision: 1, Text: proposal, Phase: "FINAL"}
	execute(command.ReportExecutionProgress, worker, "message", nil, input)
	done := command.CompleteExecutionInput{LeaseRef: input.LeaseRef, Fence: input.Fence, Generation: input.Generation, NativeSession: nativeCheckpointForClaimFixture(lease), Usage: turnUsageFixture(), Success: true, ResultSummary: proposal}
	for range 2 {
		if result := execute(command.CompleteExecution, worker, "complete", nil, done).Run; result.State != "WAITING_HUMAN" {
			t.Fatal("proposal is not waiting for a decision")
		}
	}
	deliveryWorker := telegramFixturePrincipal(t, ctx, repository, "platform.interactions.deliveries.claim", "", true)
	claims, err := service.ClaimInteractionDeliveries(ctx, deliveryWorker, "telegram-review", 2)
	if err != nil || len(claims) != 1 {
		t.Fatalf("expected one Telegram delivery after replay, got %d: %v", len(claims), err)
	}
	claim := claims[0]
	snapshot, ok := claim["telegram"].(integrationpackage.TelegramDeliverySnapshot)
	if !ok || snapshot.EventType != "HUMAN_GATE" || snapshot.SubscriptionRef != subscription.Ref || snapshot.RunRef != run.Ref || snapshot.GateVersion != 1 {
		t.Fatal("unexpected subscription or source")
	}
	text, err := integrationpackage.TelegramNotificationText(snapshot, "ru")
	if err != nil || text != "Запуск ожидает решения владельца.\nhttps://kodex.example.test/projects/"+project.Ref+"/runs/"+run.Ref {
		t.Fatal("unexpected text review notification", err)
	}
	gate, err := service.GetOwnerGate(ctx, owner, snapshot.GateRef)
	if err != nil || gate.TextReview == nil || gate.TextReview.Markdown != proposal || gate.IntegrationIntent != nil {
		t.Fatal("notification changed the proposal", err)
	}
	_, _, gateway := resolveIntegrationEffectTestPrincipals(t, ctx, repository)
	if effects, err := service.ClaimIntegrationInvocations(ctx, gateway, "review-gateway", 1); err != nil || len(effects) != 0 {
		t.Fatal("status notification authorized external work", err)
	}
	execute(command.ResolveOwnerGate, owner, "approve", &gate.Version, command.GateResolutionInput{GateRef: gate.Ref, Decision: "APPROVE"})
	deliveryWorker = telegramFixturePrincipal(t, ctx, repository, "platform.interactions.deliveries.begin", "", true)
	begin := port.InteractionDeliveryBeginInput{DeliveryRef: stringMap(claim, "deliveryRef"), LeaseRef: stringMap(claim, "leaseRef"), Fence: stringMap(claim, "fence"), Generation: claim["generation"].(int64), InputDigest: stringMap(claim, "inputDigest")}
	if result, err := service.BeginInteractionDelivery(ctx, deliveryWorker, begin); !errors.Is(err, errs.ErrConflict) || result.Allowed {
		t.Fatal("resolved proposal retained an unsent status", err)
	}
}
