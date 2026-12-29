package platform

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	platformrepo "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	platformservice "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/platform"
	promptservice "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/prompt"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// queryTaskMessageLegacy simulates an old initial version in an isolated component database.
// queryTaskMessageLegacy имитирует старую начальную версию в изолированной базе теста.
//
//go:embed testdata/sql/task_message_legacy.sql
var queryTaskMessageLegacy string

// queryTaskMessageSession opens a session that must keep its initial instruction pin.
// queryTaskMessageSession открывает сессию, которая должна сохранить начальную привязку.
//
//go:embed testdata/sql/task_message_session.sql
var queryTaskMessageSession string

// queryTaskMessageReadback observes assignment, immutable history and installer audit together.
// queryTaskMessageReadback совместно проверяет назначение, неизменную историю и аудит установки.
//
//go:embed testdata/sql/task_message_readback.sql
var queryTaskMessageReadback string

// testBootstrapTaskMessage verifies the default on creation and ensures repeated bootstrap
// does not rewrite existing instructions, bindings, drafts or active-session history.
// testBootstrapTaskMessage проверяет исходник при создании и сохранение инструкций,
// привязок, черновиков и истории активной сессии после повторной установки.
func testBootstrapTaskMessage(t *testing.T) {
	t.Run("active_session_legacy_projection", testActiveSessionLegacyTask)
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	pool := newIsolatedAssistantComponentPool(t, ctx)
	defer pool.Close()
	repository := newSyntheticRuntimeComponentRepository(t, ctx, pool)
	seedObservedCatalogFixture(t, ctx, repository)
	owner := resolvedTestPrincipal(t, ctx, repository, platformrepo.ProofPrincipalInput{
		ExternalActorID: "20000000-0000-4000-8000-000000000001", ExternalTenantID: "20000000-0000-4000-8000-000000000002",
		CallerWorkload: "control-api-gateway", Operation: "platform.command.agents.create",
	}, "control-api-gateway")
	service, err := platformservice.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	project, err := service.Execute(ctx, command.Command{Kind: command.CreateProject, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "task-message-project"}, Payload: command.ProjectInput{
			Name: "Task messages", Purpose: "Verify instruction upgrades", Language: "en",
		}})
	if err != nil || project.Project == nil {
		t.Fatal("create task project", err)
	}
	create := command.Command{Kind: command.CreateAgent, Principal: owner, Mutation: value.Mutation{IdempotencyKey: "task-message-seed"},
		Payload: command.AgentInput{ProjectRef: project.Project.Ref, Name: "Legacy task role", Purpose: "Example role", RoleDescription: "Example description"}}
	created, err := service.Execute(ctx, create)
	if err != nil || created.Agent == nil || created.Agent.PublishedInstructions == nil || created.Agent.PublishedInstructions.Content != promptservice.EmployeeTemplate("en") {
		t.Fatal("missing initial instructions did not create an editable project template", err)
	}
	missing := create
	missing.Mutation.IdempotencyKey = "task-message-required"
	missing.Payload = command.AgentInput{ProjectRef: project.Project.Ref, Name: "Missing placeholder", Purpose: "Check initial task", RoleDescription: "Test role", Instructions: "Only the user controls this template."}
	if _, err := service.Execute(ctx, missing); !errors.Is(err, errs.ErrInvalid) {
		t.Fatal("missing task slot was silently supplied", err)
	}
	seed := *created.Agent
	replayed, err := service.Execute(ctx, create)
	if err != nil || replayed.Agent == nil || replayed.Agent.Ref != seed.Ref || replayed.Agent.PublishedInstructions == nil || replayed.Agent.PublishedInstructions.Ref != seed.PublishedInstructions.Ref {
		t.Fatal("creation replay changed the initial template", err)
	}
	const original = "Complete only the assigned task: {{.task}}"
	for _, mode := range []string{"initial", "ambiguous", "session", "draft", "rollback", "revoked"} {
		t.Run(mode, func(t *testing.T) {

			before := original
			if mode == "ambiguous" {
				before += " {{.task}}"
			}
			agentRef := "agt_task_legacy_" + mode
			seedLegacyTaskMessage(t, ctx, repository, seed.Ref, agentRef, before, mode == "revoked")
			agent, err := service.GetAgent(ctx, owner, agentRef)
			if err != nil || agent.PublishedInstructions == nil {
				t.Fatal("read original legacy instructions", err)
			}
			expected, count := agent.Version, 1
			want, binding, audit := before, 1, 0
			switch mode {
			case "ambiguous":
				events := instructionRealtimeEventCount(t, ctx, repository, agent.Ref)
				_, err := service.Execute(ctx, command.Command{Kind: command.RollbackInstructions, Principal: owner,
					Mutation: value.Mutation{IdempotencyKey: "task-rollback-ambiguous", ExpectedVersion: &agent.Version},
					Payload:  command.AgentInput{Ref: agent.Ref, Instructions: agent.PublishedInstructions.Ref}})
				if !errors.Is(err, errs.ErrInvalid) || instructionRealtimeEventCount(t, ctx, repository, agent.Ref) != events {
					t.Fatal("ambiguous rollback did not fail atomically", err)
				}
			case "session":
				if tag, err := pool.Exec(ctx, queryTaskMessageSession, agent.Ref); err != nil || tag.RowsAffected() != 1 {
					t.Fatal("open active fixture session", err)
				}
			case "draft", "rollback":
				kind, content := command.CreateInstructions, "Keep this manually authored draft unchanged."
				if mode == "rollback" {
					kind, content, binding = command.RollbackInstructions, agent.PublishedInstructions.Ref, 2
				}
				_, err := service.Execute(ctx, command.Command{Kind: kind, Principal: owner,
					Mutation: value.Mutation{IdempotencyKey: "task-change-" + mode, ExpectedVersion: &agent.Version},
					Payload:  command.AgentInput{Ref: agent.Ref, Instructions: content}})
				if err != nil {
					t.Fatal("prepare manual revision", err)
				}
				expected, count = expected+1, 2
			}
			events := instructionRealtimeEventCount(t, ctx, repository, agent.Ref)
			for range 2 {
				if err := repository.Bootstrap(ctx); err != nil {
					t.Fatal("repeat bootstrap", err)
				}
				var version int64
				var assigned, revisions, audits int
				var active, history string
				var parent bool
				err := pool.QueryRow(ctx, queryTaskMessageReadback, agent.Ref).Scan(&version, &assigned, &active, &history, &parent, &revisions, &audits)
				if err != nil || version != expected || assigned != binding || active != want || history != before || parent != (binding == 2) || revisions != count || audits != audit || instructionRealtimeEventCount(t, ctx, repository, agent.Ref) != events+audit {
					t.Fatalf("unexpected migration version=%d binding=%d revisions=%d audits=%d error=%v", version, assigned, revisions, audits, err)
				}
			}
		})
	}
}

// seedLegacyTaskMessage reproduces the original creation transaction with an old template,
// keeping the production immutability trigger and the real environment binding in effect.
// seedLegacyTaskMessage воспроизводит создание со старым шаблоном, сохраняя штатную
// защиту опубликованной версии и реальную привязку окружения.
func seedLegacyTaskMessage(t *testing.T, ctx context.Context, repository *Repository, seedRef, agentRef, content string, revoked bool) {
	t.Helper()
	tx, err := repository.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	var id, organizationID, projectID, runtimeKey, authorID string
	if err := tx.QueryRow(ctx, queryTaskMessageLegacy, seedRef, agentRef, revoked).Scan(&id, &organizationID, &projectID, &runtimeKey, &authorID); err != nil {
		t.Fatal("create legacy employee", err)
	}
	runtime, err := resolveEnabledRuntime(ctx, tx, organizationID, authorID, runtimeKey)
	if err != nil {
		t.Fatal(err)
	}
	if err := repository.bootstrapAgentRuntime(ctx, tx, organizationID, id, projectID, runtime, authorID); err != nil {
		t.Fatal("bind legacy runtime", err)
	}
	digest := sha256.Sum256([]byte(content))
	ref := "ins_" + agentRef
	if _, err := tx.Exec(ctx, queryCommandsCreateagentInsertInstructionVersionsRefAgentIdState, ref, organizationID, id, content, hex.EncodeToString(digest[:]), authorID, time.Now().UTC()); err != nil {
		t.Fatal("create original instructions", err)
	}
	if _, _, err := assignInstructionBinding(ctx, tx, organizationID, id, ref); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
}

// testActiveSessionLegacyTask runs a legacy assignment across bootstrap and a new turn.
// Each new prompt must put the task in its own slot without changing the historical binding.
// testActiveSessionLegacyTask проводит первое задание и продолжение со старой привязкой
// через повторную установку. Каждая задача занимает один слот, прежняя привязка неизменна.
func testActiveSessionLegacyTask(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	pool := newIsolatedAssistantComponentPool(t, ctx)
	defer pool.Close()
	repository, service, owner, worker, err := newRunComponentFixture(t, ctx, pool, true)
	if err != nil {
		t.Fatal(err)
	}
	reportReadyUsingWorkerFixture(t, ctx, service, owner, worker)
	project, err := service.Execute(ctx, command.Command{Kind: command.CreateProject, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "legacy-task-project"}, Payload: command.ProjectInput{Name: "Legacy task", Language: "en"}})
	if err != nil || project.Project == nil {
		t.Fatal("create legacy project", err)
	}
	seed := createLifecycleAgent(t, ctx, service, owner, project.Project.Ref, "legacy-task-seed", "Legacy task")
	const agentRef = "agt_task_projection"
	const source = "Complete only the assigned task: {{.task}}."
	const initial = "SYNTHETIC_1 {{.project.name}}"
	const next = "SYNTHETIC_2 {{task_message}}"
	seedLegacyTaskMessage(t, ctx, repository, seed.Ref, agentRef, source, false)
	first, err := service.Execute(ctx, command.Command{Kind: command.LaunchRun, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "legacy-task-first"}, Payload: command.LaunchRunInput{
			ProjectRef: project.Project.Ref, Task: initial, Target: entity.RunTarget{Type: "AGENT", Ref: agentRef}}})
	if err != nil || first.Run == nil {
		t.Fatal("launch first legacy task", err)
	}
	resolved, err := repository.ResolvePrincipal(ctx, owner)
	if err != nil {
		t.Fatal("resolve session owner", err)
	}
	pin := sha256.Sum256([]byte(source))
	check := func(runRef, task string) string {
		t.Helper()
		snapshot, err := repository.GetPromptMaterializationSnapshot(ctx, resolved, "RUN", runRef)
		if err != nil || snapshot.TemplateRef != "ins_"+agentRef || snapshot.TemplateDigest != hex.EncodeToString(pin[:]) ||
			snapshot.TemplateContent != "Complete only the assigned task: {{task_message}}." {
			t.Fatal("fresh task lost the original instruction pin or task projection", err)
		}
		prompt, err := promptservice.Materialize(snapshot.TemplateContent, promptservice.FromSnapshot(snapshot))
		purposes := 0
		for _, section := range prompt.FullSections {
			if section.Slot == promptservice.SlotPurpose && section.Content == task {
				purposes++
			}
		}
		if err != nil || !prompt.Complete || strings.Count(prompt.Prompt, task) != 1 || purposes != 1 {
			t.Fatalf("unexpected task projection complete=%t occurrences=%d purposes=%d error=%v", prompt.Complete, strings.Count(prompt.Prompt, task), purposes, err)
		}
		return prompt.Digest
	}
	lease := claimComponentExecution(t, ctx, service, worker, first.Run.Ref, "legacy-task-first")
	original := check(first.Run.Ref, initial)
	completeClaimedExecution(t, ctx, service, worker, lease, "legacy-task-first", false)
	if err := repository.Bootstrap(ctx); err != nil {
		t.Fatal("repeat bootstrap", err)
	}
	continued, err := service.Execute(ctx, command.Command{Kind: command.AddSessionTurn, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "legacy-task-second"}, Payload: command.SessionTurnInput{
			RunRef: first.Run.Ref, SessionRef: first.Run.SessionRef, Task: next}})
	if err != nil || continued.Run == nil || continued.Run.SessionRef != first.Run.SessionRef {
		t.Fatal("continue active session", err)
	}
	second := claimComponentExecution(t, ctx, service, worker, continued.Run.Ref, "legacy-task-second")
	check(continued.Run.Ref, next)
	completeClaimedExecution(t, ctx, service, worker, second, "legacy-task-second", false)
	if check(first.Run.Ref, initial) != original {
		t.Fatal("historical prompt changed during continuation")
	}
	agent, err := service.GetAgent(ctx, owner, agentRef)
	if err != nil || agent.PublishedInstructions == nil || agent.PublishedInstructions.Ref != "ins_"+agentRef || agent.PublishedInstructions.Content != source {
		t.Fatal("active legacy binding was rewritten", err)
	}
}
