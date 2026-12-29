package platform

import (
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/query"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/jackc/pgx/v5/pgxpool"
)

// TestChatTextReviewComponent pins two long revisions, a line range and all three decisions.
// It checks replays, current visibility and the absence of an external invocation.
// TestChatTextReviewComponent закрепляет две длинные редакции, диапазон строк и все три решения.
// Тест проверяет повторы, текущую видимость и отсутствие внешней операции.
func TestChatTextReviewComponent(t *testing.T) {
	ctx := t.Context()
	pool, err := pgxpool.New(ctx, isolatedAssistantComponentDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	repository, service, owner, worker, _ := newReadyAssistantComponentService(t, ctx, pool)
	execute := newComponentCommandExecutor(t, ctx, service, "review-")
	project := execute(command.CreateProject, owner, "project", nil, command.ProjectInput{Name: "Review", Language: "ru"}).Project
	agent := createLifecycleAgent(t, ctx, service, owner, project.Ref, "review-writer", "Writer")
	agent = *execute(command.ChangeAgentCapability, owner, "allow", &agent.Version, command.AgentBindingInput{AgentRef: agent.Ref, BindingRef: runtimecontract.TextReviewCapability, Enabled: true}).Agent
	access := entity.AccessScope{Kind: "PROJECT", ProjectRef: project.Ref}
	author, subject := previewAuthorityActor(t, ctx, repository, service, owner, "review-author", []string{"project.view", "agent.view", "agent.launch"}, access)
	view := previewAuthorityGrant(t, ctx, service, owner, "review-view", subject, []string{"run.view"}, access)
	approval := previewAuthorityGrant(t, ctx, service, owner, "review-resolve", subject, []string{"gate.resolve"}, access)
	run := execute(command.LaunchRun, author, "run", nil, command.LaunchRunInput{ProjectRef: project.Ref, Target: entity.RunTarget{Type: "AGENT", Ref: agent.Ref}, Task: "Передать на согласование только описание задачи"}).Run
	claim := func(key string) []map[string]any {
		return execute(command.ClaimExecution, worker, key, nil, command.LeaseInput{WorkloadInstance: "review-runtime", Limit: 2}).RuntimeItems
	}
	leases := claim("start")
	first := "# Описание\r\n\r\n| Поле | Пример |\r\n| --- | --- |\r\n| ссылка | [документ](https://example.invalid) |\r\n" + strings.Repeat("длинный текст ", 700) + "конец первого варианта\r\n"
	second := strings.Replace(first, "первого", "второго", 1)
	var previousGate, previousRevision string
	for index, decision := range []string{"REQUEST_CHANGES", "APPROVE", "REJECT", "DONE", "APPROVE"} {
		key := strconv.Itoa(index)
		if len(leases) != 1 || stringMap(leases[0], "sessionRef") != run.SessionRef || stringMap(leases[0], "runtimeRevisionRef") == previousRevision {
			t.Fatalf("expected one fresh turn in original session at %s: %d", decision, len(leases))
		}
		lease := leases[0]
		previousRevision = stringMap(lease, "runtimeRevisionRef")
		claimInput := command.LeaseInput{LeaseRef: stringMap(lease, "leaseRef"), Fence: stringMap(lease, "fence"), Generation: runtimeRevisionMapInt64(lease, "generation")}
		answer, expected := first+"## Рекомендации\n- Дополнительно", first
		params := map[string]any{"purpose": "Описание задачи", "source": "CURRENT_FINAL", "first_line": "1", "last_line": "6"}
		if index == 1 {
			answer, expected = second, second
			delete(params, "first_line")
			delete(params, "last_line")
		}
		if index == 2 {
			answer, expected = "На решение вынесена только таблица.", strings.Join(strings.SplitAfter(second, "\n")[2:5], "")
			params["source"] = "PREVIOUS_FINAL"
			params["first_line"] = "3"
			params["last_line"] = "5"
		}
		if index == 4 {
			answer, expected = "Согласование предыдущего ответа.", "Готово."
			params = map[string]any{"purpose": "Предыдущий ответ", "source": "PREVIOUS_FINAL"}
		}
		if decision != "DONE" {
			call := command.RunToolCallInput{LeaseRef: claimInput.LeaseRef, Fence: claimInput.Fence, Generation: claimInput.Generation, Tool: runtimecontract.TextReviewTool, CapabilityRef: runtimecontract.TextReviewCapability, CallRef: "tcl_review_" + key, SafeParameters: params, State: "RUNNING", Revision: 1}
			execute(command.RecordRunToolCall, worker, "select-start-"+key, nil, call)
			call.Revision, call.State, call.SafeResult = 2, "SUCCEEDED", "PENDING_FINAL"
			execute(command.RecordRunToolCall, worker, "select-end-"+key, nil, call)
			execute(command.RecordRunToolCall, worker, "select-end-"+key, nil, call)
		} else {
			answer = "Готово."
		}
		claimInput.Message = &entity.RunMessage{Ref: "msg_review_" + key, Revision: 1, Text: answer, Phase: "FINAL"}
		execute(command.ReportExecutionProgress, worker, "reply-"+key, nil, claimInput)
		done := command.CompleteExecutionInput{LeaseRef: claimInput.LeaseRef, Fence: claimInput.Fence, Generation: claimInput.Generation, NativeSession: nativeCheckpointForClaimFixture(lease), Usage: turnUsageFixture(), Success: true, ResultSummary: answer}
		outcome := execute(command.CompleteExecution, worker, "complete-"+key, nil, done).Run
		execute(command.CompleteExecution, worker, "complete-"+key, nil, done)
		if decision == "DONE" {
			if outcome.State != "SUCCEEDED" {
				t.Fatalf("chat completion: %s", outcome.State)
			}
			next := execute(command.AddSessionTurn, author, "next", nil, command.SessionTurnInput{SessionRef: run.SessionRef, RunRef: run.Ref, Task: "Передать предыдущий ответ на согласование"}).Run
			if next.Ref == run.Ref || next.SessionRef != run.SessionRef {
				t.Fatal("expected a new physical run in the same session")
			}
			leases = claim("continue")
			continue
		}
		if outcome.State != "WAITING_HUMAN" || len(claim("paused-"+key)) != 0 {
			t.Fatalf("review did not suspend chat at %s: %s", decision, outcome.State)
		}
		gates, _, _, err := service.ListOwnerGates(ctx, author, query.Filter{ProjectRef: project.Ref, State: "OPEN"})
		if err != nil || len(gates) != 1 || gates[0].TextReview == nil || gates[0].TextReview.Markdown != "" || gates[0].Ref == previousGate {
			t.Fatalf("expected one compact private gate: count=%d err=%v", len(gates), err)
		}
		if index == 0 {
			execute(command.RevokeAccessBinding, owner, "revoke", &approval.Version, command.AccessBindingInput{BindingRef: approval.Ref})
			if redacted, err := service.GetOwnerGate(ctx, author, gates[0].Ref); (err != nil && !errors.Is(err, errs.ErrNotFound)) || redacted.TextReview != nil || len(redacted.NextActions) != 0 {
				t.Fatal("revocation exposed the proposal or resolution action", err)
			}
			if _, err := service.Execute(ctx, command.Command{Kind: command.ResolveOwnerGate, Principal: author, Mutation: value.Mutation{IdempotencyKey: "revoked-decision", ExpectedVersion: &gates[0].Version}, Payload: command.GateResolutionInput{GateRef: gates[0].Ref, Decision: "APPROVE"}}); !errors.Is(err, errs.ErrNotFound) && !errors.Is(err, errs.ErrForbidden) {
				t.Fatal("revoked approver resolved a gate", err)
			}
			previewAuthorityGrant(t, ctx, service, owner, "review-restored", subject, []string{"gate.resolve"}, access)
		}
		gate, err := service.GetOwnerGate(ctx, author, gates[0].Ref)
		if err != nil || gate.TextReview == nil || gate.TextReview.Markdown != expected || gate.TextReview.SHA256 != textReviewDigest(expected) || gate.IntegrationIntent != nil || gate.ExpiresAt != nil {
			t.Fatalf("wrong proposal for %s: %v", decision, err)
		}
		previousGate = gate.Ref
		if _, err := service.GetOwnerGate(ctx, owner, gate.Ref); !errors.Is(err, errs.ErrNotFound) {
			t.Fatal("private proposal visible to another approver", err)
		}
		comment := strings.Repeat("я📝", 1999) + "ж!"
		if index == 1 {
			comment = strings.Repeat("п", 1899) + "!"
		}
		payload := command.GateResolutionInput{GateRef: gate.Ref, Decision: decision, Comment: comment}
		if index == 0 {
			oversized := payload
			oversized.Comment += "?"
			if _, err := service.Execute(ctx, command.Command{Kind: command.ResolveOwnerGate, Principal: author, Mutation: value.Mutation{IdempotencyKey: "too-long-" + key, ExpectedVersion: &gate.Version}, Payload: oversized}); !errors.Is(err, errs.ErrInvalid) {
				t.Fatal("oversized decision comment accepted", err)
			}
		}
		if _, err := service.Execute(ctx, command.Command{Kind: command.ResolveOwnerGate, Principal: owner, Mutation: value.Mutation{IdempotencyKey: "foreign-" + key, ExpectedVersion: &gate.Version}, Payload: payload}); !errors.Is(err, errs.ErrNotFound) {
			t.Fatal("another approver resolved a private chat", err)
		}
		if index == 4 {
			// Доступ к новому запуску остаётся. Согласуемый ответ принадлежит предыдущему.
			exactView := func(name, ref string) *entity.AccessBinding {
				return previewAuthorityGrant(t, ctx, service, owner, name, subject, []string{"run.view"}, entity.AccessScope{Kind: "RESOURCE_INSTANCE", ResourceKind: "RUN", ResourceRef: ref, ProjectRef: project.Ref})
			}
			exactView("review-current", gate.RunRef)
			execute(command.RevokeAccessBinding, owner, "drop-project-view", &view.Version, command.AccessBindingInput{BindingRef: view.Ref})
			if _, err := service.GetRun(ctx, author, run.Ref); !errors.Is(err, errs.ErrNotFound) {
				t.Fatal("source run remains visible", err)
			}
			if _, err := service.GetRun(ctx, author, gate.RunRef); err != nil {
				t.Fatal("request run unavailable", err)
			}
			assertRedacted := func(item entity.OwnerGate, err error) {
				t.Helper()
				if err != nil || item.TextReview != nil || len(item.NextActions) != 0 {
					t.Error("source revocation exposed the proposal or resolution action", err)
				}
			}
			assertRedacted(service.GetOwnerGate(ctx, author, gate.Ref))
			items, _, _, err := service.ListOwnerGates(ctx, author, query.Filter{ProjectRef: project.Ref, State: "OPEN"})
			if err != nil || len(items) != 1 || items[0].Ref != gate.Ref {
				t.Fatal("expected current gate", err)
			}
			assertRedacted(items[0], nil)
			events, _, _, err := service.ListRunEvents(ctx, author, query.Filter{ResourceRef: gate.RunRef, Limit: 100})
			if err != nil {
				t.Fatal(err)
			}
			var found bool
			for _, event := range events {
				if g := event.Delta.Gate; g != nil && g.Ref == gate.Ref {
					found = true
					assertRedacted(*g, nil)
				}
			}
			if !found {
				t.Fatal("missing gate event")
			}
			if _, err := service.Execute(ctx, command.Command{Kind: command.ResolveOwnerGate, Principal: author, Mutation: value.Mutation{IdempotencyKey: "revoked-source", ExpectedVersion: &gate.Version}, Payload: payload}); !errors.Is(err, errs.ErrNotFound) {
				t.Fatal("gate resolved after source access revocation", err)
			}
			view = exactView("review-source", run.Ref)
		}
		execute(command.ResolveOwnerGate, author, "decide-"+key, &gate.Version, payload)
		execute(command.ResolveOwnerGate, author, "decide-"+key, &gate.Version, payload)
		historical, err := service.GetOwnerGate(ctx, author, gate.Ref)
		if err != nil || historical.Decision != decision || historical.DecisionComment != comment || historical.TextReview == nil || historical.TextReview.Markdown != expected {
			t.Fatal("history did not retain the approved revision", err)
		}
		if index == 4 {
			execute(command.RevokeAccessBinding, owner, "drop-source", &view.Version, command.AccessBindingInput{BindingRef: view.Ref})
			if _, err := service.Execute(ctx, command.Command{Kind: command.ResolveOwnerGate, Principal: author, Mutation: value.Mutation{IdempotencyKey: "review-decide-" + key, ExpectedVersion: &gate.Version}, Payload: payload}); !errors.Is(err, errs.ErrNotFound) {
				t.Fatal("decision replay returned a receipt after source access revocation", err)
			}
			if hidden, err := service.GetOwnerGate(ctx, author, gate.Ref); err != nil || hidden.TextReview != nil {
				t.Fatal("closed gate exposed the revoked source", err)
			}
		}
		leases = claim("resume-" + key)
		if len(leases) != 1 || stringMap(leases[0], "task") != chatTextReviewFeedback(gate.Ref, decision, gate.TextReview, comment) {
			t.Fatal("resumed turn lost the decision or truncated the full comment")
		}
		if len(claim("no-duplicate-"+key)) != 0 {
			t.Fatal("duplicate continuation")
		}
	}
	_, _, gateway := resolveIntegrationEffectTestPrincipals(t, ctx, repository)
	if claims, err := service.ClaimIntegrationInvocations(ctx, gateway, "review-gateway", 1); err != nil || len(claims) != 0 {
		t.Fatal("text review authorized external work", err)
	}
}
