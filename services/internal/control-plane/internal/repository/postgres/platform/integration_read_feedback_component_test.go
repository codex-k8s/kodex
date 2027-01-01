package platform

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
)

// testApprovedIntegrationRead finishes the native turn before the first approval of a read.
// The gateway must receive only the approved invocation, and replaying its synthetic receipt
// must make exactly one continuation available without contacting Jira.
// testApprovedIntegrationRead завершает ход до первого согласования чтения. Шлюз должен получить
// только разрешённый вызов. Повтор тестовой квитанции должен допустить ровно одно продолжение
// без обращения к Jira.
func testApprovedIntegrationRead(t *testing.T, policy string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	pool := newIsolatedAssistantComponentPool(t, ctx)
	defer pool.Close()
	repository, service, _, _, err := newRunComponentFixture(t, ctx, pool, true)
	if err != nil {
		t.Fatal(err)
	}
	owner, worker, gateway := resolveIntegrationEffectTestPrincipals(t, ctx, repository)
	execute := newComponentCommandExecutor(t, ctx, service, "read-feedback-")
	project := execute(command.CreateProject, owner, "project", nil, command.ProjectInput{Name: "Read feedback", Language: "en"}).Project
	agent := createLifecycleAgent(t, ctx, service, owner, project.Ref, "feedback-reader", "Feedback reader")
	connection := execute(command.CreateConnection, owner, "connection", nil, command.ConnectionInput{
		DefinitionKey: "jira-server-dc", Name: "Read feedback", PublicConfiguration: map[string]any{
			"base_url": "https://jira.example.invalid", "context_path": "/", "auth_scheme": "BEARER", "project_key": "DEMO", "issue_type": "Task",
		},
	}).Connection
	if _, err := pool.Exec(ctx, queryIntegrationGrantPolicyCredentialFixture, connection.Ref); err != nil {
		t.Fatal("prepare synthetic Jira credential metadata")
	}
	current, err := service.GetIntegrationConnection(ctx, owner, connection.Ref)
	if err != nil {
		t.Fatal(err)
	}
	const capability = "jira.identity.read"
	execute(command.ChangeIntegrationGrant, owner, "grant", &current.Version, command.IntegrationGrantInput{
		ConnectionRef: connection.Ref, CapabilityKey: capability, AgentRef: agent.Ref, Enabled: true, ApprovalPolicy: policy,
	})
	run := execute(command.LaunchRun, owner, "run", nil, command.LaunchRunInput{
		ProjectRef: project.Ref, Title: "Check current identity", Task: "Read the current Jira identity once.", Target: entity.RunTarget{Type: "AGENT", Ref: agent.Ref},
	}).Run
	origin := claimComponentExecution(t, ctx, service, worker, run.Ref, "origin")
	pending, err := service.ResolveIntegrationInvocation(ctx, worker, map[string]string{
		"run_ref": run.Ref, "node_ref": stringMap(origin, "nodeRef"), "connection_ref": connection.Ref,
		"capability_key": capability, "idempotency_key": "approved-read",
	}, map[string]any{})
	if err != nil || stringMap(pending, "state") != "WAITING_APPROVAL" {
		t.Fatal("read did not wait for approval", err)
	}
	completeClaimedExecution(t, ctx, service, worker, origin, "origin", false)
	claim := func(instance string, count int) []map[string]any {
		t.Helper()
		work, err := service.ClaimIntegrationInvocations(ctx, gateway, instance, 2)
		if err != nil || len(work) != count {
			t.Fatalf("claim approved integration read at %s: count=%d err=%v", instance, len(work), err)
		}
		return work
	}
	claim("before-approval", 0)
	gate, err := service.GetOwnerGate(ctx, owner, stringMap(pending, "gateRef"))
	if err != nil || gate.State != "OPEN" {
		t.Fatal("read approval is unavailable", err)
	}
	resolution := command.GateResolutionInput{GateRef: gate.Ref, Decision: "APPROVE"}
	if policy == "HUMAN_SCOPED" {
		resolution.IntegrationApproval = &command.IntegrationApprovalSelection{DurationSeconds: 600, MaxEffects: 2, Lifetime: "ROOT_RUN"}
	}
	execute(command.ResolveOwnerGate, owner, "approve", &gate.Version, resolution)
	read := claim("approved", 1)[0]
	if stringMap(read, "invocationRef") != stringMap(pending, "invocationRef") {
		t.Fatal("read claim changed invocation")
	}
	claim("claimed", 0)
	summary := `{"id":"test-reader"}`
	digest := sha256.Sum256([]byte(summary))
	completion := command.IntegrationInvocationInput{
		InvocationRef: stringMap(read, "invocationRef"), LeaseRef: stringMap(read, "leaseRef"), Fence: stringMap(read, "fence"),
		Generation: read["generation"].(int64), Success: true, ResultSummary: summary,
		EffectKey: stringMap(read, "effectKey"), InputDigest: stringMap(read, "inputDigest"), ProviderEffectRef: "jira-identity:test-reader",
		ResponseDigest: hex.EncodeToString(digest[:]),
	}
	for range 2 {
		execute(command.CompleteIntegrationInvocation, gateway, "receipt", nil, completion)
	}
	claim("completed", 0)
	next := claimComponentExecution(t, ctx, service, worker, run.Ref, "continued")
	if stringMap(next, "nodeRef") == stringMap(origin, "nodeRef") {
		t.Fatal("read reused the completed node")
	}
	completeClaimedExecution(t, ctx, service, worker, next, "continued", false)
	finished, graph, err := service.GetRunGraph(ctx, owner, run.Ref)
	if err != nil || finished.State != "SUCCEEDED" {
		t.Fatal("approved read did not finish its direct run", err)
	}
	continuations := 0
	for _, edge := range graph.Edges {
		if edge.Type == "CONTINUES" {
			continuations++
		}
	}
	if continuations != 1 {
		t.Fatalf("approved read delivery count=%d", continuations)
	}
}
