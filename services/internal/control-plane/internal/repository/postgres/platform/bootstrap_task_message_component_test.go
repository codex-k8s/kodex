package platform

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"testing"
	"time"

	platformrepo "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	platformservice "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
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

// testBootstrapTaskMessage checks one forward migration, idempotency, active-session
// protection, draft isolation and rejection of an ambiguous legacy expression in PostgreSQL.
// testBootstrapTaskMessage проверяет однократный перенос, идемпотентность, защиту активной
// сессии, сохранение черновика и отказ от неоднозначного старого выражения в PostgreSQL.
func testBootstrapTaskMessage(t *testing.T) {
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
	seed := createLifecycleAgent(t, ctx, service, owner, project.Project.Ref, "task-message-seed", "Legacy task role")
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
			case "initial":
				want, binding, audit, expected, count = "Complete only the assigned task: {{task_message}}", 2, 1, expected+1, 2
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
	runtime, err := resolveEnabledRuntime(ctx, tx, runtimeKey)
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
