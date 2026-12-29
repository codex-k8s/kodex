package platform

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	platformservice "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/jackc/pgx/v5/pgxpool"
)

// testMattermostWorkflowGate grants only gate decisions for one workflow, completes a
// simulated delivery and submits a wrong-thread reply and a replay through the gateway
// commands. The exact human mapping must resolve one real result gate and one callback.
// testMattermostWorkflowGate разрешает только согласование одного процесса. После имитации
// доставки проверяет ответ из другой ветки и повтор через команды шлюза. Только ответ
// привязанного пользователя должен закрыть одно согласование и запустить один обратный вызов.
func testMattermostWorkflowGate(t *testing.T, ctx context.Context, repository *Repository, pool *pgxpool.Pool, service *platformservice.Service, owner, worker value.Principal, projectRef, workflowRef string, openGate func(string, string) command.Result) {
	t.Helper()
	resolved, err := repository.ResolvePrincipal(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	current, err := repository.resolveScope(ctx, resolved)
	if err != nil {
		t.Fatal(err)
	}
	const connectionRef = "interaction_decisions_only"
	_, err = pool.Exec(ctx, `INSERT INTO control_plane.integration_connections
(ref,organization_id,definition_key,name,state,masked_credentials_state,created_by,definition_version,definition_digest,public_configuration)
SELECT $1,$2::uuid,'mattermost','Workflow decisions only','CONNECTED','CONFIGURED',$3::uuid,definition_version,digest,
'{"base_url":"https://mattermost.example.test","team_name":"test-team","channel_name":"test-channel"}'::jsonb
FROM control_plane.integration_definitions WHERE stable_key='mattermost'`, connectionRef, current.organizationID, current.actorID)
	if err != nil {
		t.Fatal(err)
	}
	seedInteractionCredential(t, ctx, pool, connectionRef, "decision")
	version := int64(1)
	_, err = service.Execute(ctx, command.Command{Kind: command.ChangeIntegrationGrant, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "mm-workflow-grant", ExpectedVersion: &version}, Payload: command.IntegrationGrantInput{ApprovalPolicy: "HUMAN_EACH_EFFECT", ConnectionRef: connectionRef, CapabilityKey: "mattermost.gate_decisions", WorkflowRef: workflowRef, Enabled: true}})
	if err != nil {
		t.Fatalf("grant decisions: %v", err)
	}
	connection, err := service.GetIntegrationConnection(ctx, owner, connectionRef)
	if err != nil {
		t.Fatal(err)
	}
	digest := strings.Repeat("c", 64)
	_, err = service.Execute(ctx, command.Command{Kind: command.BindInteractionIdentity, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "mm-workflow-bind", ExpectedVersion: &connection.Version},
		Payload:  command.InteractionIdentityInput{ConnectionRef: connectionRef, SubjectRef: current.actorRef, ExternalTeamRef: "team-ref", ExternalChannelRef: "channel-ref", ExternalUserDigest: digest}})
	if err != nil {
		t.Fatalf("bind workflow actor: %v", err)
	}
	launched, err := service.Execute(ctx, command.Command{Kind: command.LaunchRun, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "mm-workflow-run"}, Payload: command.LaunchRunInput{
			ProjectRef: projectRef, Title: "Workflow decision", Task: "Review the supplier terms.",
			Target: entity.RunTarget{Type: "WORKFLOW", Ref: workflowRef}, Input: map[string]any{"contract": "terms"}}})
	if err != nil || launched.Run == nil {
		t.Fatalf("launch workflow: %v", err)
	}
	runRef := launched.Run.Ref
	waiting := openGate(runRef, "mm-gate")
	if waiting.Run == nil || waiting.Run.State != "WAITING_HUMAN" || len(waiting.Run.GateRefs) != 1 {
		t.Fatal("missing workflow gate")
	}
	gateRef := waiting.Run.GateRefs[0]
	claimant := interactionDeliveryFixturePrincipal(t, ctx, repository, "platform.interactions.deliveries.claim")
	claims, err := service.ClaimInteractionDeliveries(ctx, claimant, "mm-decision-worker", 32)
	if err != nil {
		t.Fatal(err)
	}
	var claim map[string]any
	for _, item := range claims {
		if stringMap(item, "runRef") != runRef {
			continue
		}
		if claim != nil || stringMap(item, "gateRef") != gateRef || stringMap(item, "capabilityKey") != "mattermost.gate_decisions" {
			t.Fatal("unexpected delivery for gate-only grant")
		}
		claim = item
	}
	if claim == nil {
		t.Fatal("missing decision delivery")
	}
	completer := interactionDeliveryFixturePrincipal(t, ctx, repository, "platform.interactions.deliveries.complete")
	_, err = service.Execute(ctx, command.Command{Kind: command.CompleteInteractionDelivery, Principal: completer, Mutation: value.Mutation{IdempotencyKey: "mm-workflow-post"}, Payload: command.InteractionDeliveryInput{
		DeliveryRef: stringMap(claim, "deliveryRef"), LeaseRef: stringMap(claim, "leaseRef"), Fence: stringMap(claim, "fence"), Generation: claim["generation"].(int64),
		Success: true, ExternalTeamRef: "team-ref", ExternalChannelRef: "channel-ref", ExternalPostRef: "question", ExternalThreadRef: "question"}})
	if err != nil {
		t.Fatalf("gate post: %v", err)
	}
	acceptor := interactionDeliveryFixturePrincipal(t, ctx, repository, "platform.interactions.messages.accept")
	reply := command.InteractionMessageInput{
		ConnectionRef: connectionRef, ExternalTeamRef: "team-ref", ExternalChannelRef: "channel-ref", ExternalUserDigest: digest,
		ExternalEventRef: "wrong-event", ExternalPostRef: "wrong-reply", ExternalRootPostRef: "another-question",
		GateRef: gateRef, RunRef: runRef, ExpectedGateVersion: 1, Decision: "APPROVE", Message: "Approved"}
	send := func(key string, sourceVersion int64) (command.Result, error) {
		return service.Execute(ctx, command.Command{Kind: command.AcceptInteractionMessage, Principal: acceptor, Mutation: value.Mutation{IdempotencyKey: key, ExpectedVersion: &sourceVersion}, Payload: reply})
	}
	if _, err := send("mm-workflow-wrong-thread", connection.Version); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("expected no gate for another thread, got %v", err)
	}
	gate, err := service.GetOwnerGate(ctx, owner, gateRef)
	if err != nil || gate.State != "OPEN" || gate.Version != 1 {
		t.Fatal("unmatched reply changed gate")
	}
	reply.ExternalEventRef, reply.ExternalPostRef, reply.ExternalRootPostRef = "correct-event", "correct-reply", "question"
	if _, err := send("mm-workflow-stale-listener", version); !errors.Is(err, errs.ErrForbidden) {
		t.Fatalf("stale listener resolved current gate: %v", err)
	}
	gate, err = service.GetOwnerGate(ctx, owner, gateRef)
	if err != nil || gate.State != "OPEN" || gate.Version != 1 {
		t.Fatal("stale listener changed gate")
	}
	reply.ExpectedGateVersion = 2
	if _, err := send("mm-workflow-future-open", connection.Version); !errors.Is(err, errs.ErrVersionMismatch) {
		t.Fatalf("expected a version mismatch for an open gate, got %v", err)
	}
	reply.ExpectedGateVersion = 1
	for _, key := range []string{"mm-workflow-approve", "mm-workflow-replay"} {
		if _, err := send(key, connection.Version); err != nil {
			t.Fatalf("gate decision %s: %v", key, err)
		}
	}
	gate, err = service.GetOwnerGate(ctx, owner, gateRef)
	if err != nil || gate.State != "APPROVED" || gate.Version != 2 {
		t.Fatal("expected one approved transition")
	}
	if _, err := send("mm-workflow-approve", version); !errors.Is(err, errs.ErrForbidden) {
		t.Fatalf("stale listener replayed an accepted event: %v", err)
	}

	// Новое сообщение относится к той же ветке. Версия хранится в исходном вопросе бота.
	reply.ExternalEventRef, reply.ExternalPostRef = "late-event", "late-reply"
	reply.RunRef = "another-run"
	if _, err := send("mm-workflow-other-run", connection.Version); !errors.Is(err, errs.ErrVersionMismatch) {
		t.Fatalf("expected rejection for a different run, got %v", err)
	}
	reply.RunRef = runRef
	reply.ExpectedGateVersion = 0
	if _, err := send("mm-workflow-missing-version", connection.Version); !errors.Is(err, errs.ErrVersionMismatch) {
		t.Fatalf("expected rejection for a missing gate version, got %v", err)
	}
	reply.ExpectedGateVersion = 3
	if _, err := send("mm-workflow-future-closed", connection.Version); !errors.Is(err, errs.ErrVersionMismatch) {
		t.Fatalf("expected rejection for a future gate version, got %v", err)
	}
	reply.ExpectedGateVersion = 1
	if _, err := send("mm-workflow-old-source", version); !errors.Is(err, errs.ErrForbidden) {
		t.Fatalf("stale listener acknowledged a late reply: %v", err)
	}
	for _, attempt := range []struct{ key, outcome string }{
		{"mm-workflow-late", "STALE"},
		{"mm-workflow-late", "STALE"},
		{"mm-workflow-late-replay", "DUPLICATE"},
	} {
		result, err := send(attempt.key, connection.Version)
		if got := stringMap(result.Runtime, "outcome"); err != nil || got != attempt.outcome {
			t.Fatalf("expected %s for late reply, got %s: %v", attempt.outcome, got, err)
		}
	}
	var receipts, acknowledgements int
	err = pool.QueryRow(ctx, `SELECT count(DISTINCT r.id), count(d.id)
FROM control_plane.interaction_message_receipts r
LEFT JOIN control_plane.interaction_deliveries d ON d.acceptance_receipt_id=r.id
    AND d.capability_key='mattermost.acknowledgements' AND d.message_key='MATTERMOST_GATE_STALE'
    AND d.target_root_post_ref='question'
WHERE r.organization_id=$1::uuid AND r.external_event_digest=$2 AND r.outcome='STALE'`,
		current.organizationID, interactionDigest(connectionRef, reply.ExternalEventRef)).Scan(&receipts, &acknowledgements)
	if err != nil || receipts != 1 || acknowledgements != 1 {
		t.Fatalf("expected one stale reply and acknowledgement, got %d/%d: %v", receipts, acknowledgements, err)
	}
	gate, err = service.GetOwnerGate(ctx, owner, gateRef)
	if err != nil || gate.State != "APPROVED" || gate.Version != 2 {
		t.Fatal("late reply changed the resolved gate")
	}
	result := claimAndCompleteRun(t, ctx, service, worker, runRef, "mm-workflow-callback", false)
	if result.Run == nil || result.Run.State != "SUCCEEDED" {
		t.Fatal("approved workflow did not finish")
	}
}
