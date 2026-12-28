package platform

import (
	"context"
	_ "embed"
	"errors"
	"strings"
	"testing"

	"github.com/codex-k8s/kodex/libs/go/integrationpackage"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	platformservice "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// interactionApprovalFixture seeds a succeeded Run, root node and one delivery grant for optional
// delivery approval without executing the external effect.
// interactionApprovalFixture подготавливает успешный Run, корневой узел и одно разрешение доставки
// для подтверждения необязательной доставки без исполнения внешнего эффекта.
//
//go:embed testdata/sql/interaction_approval_fixture.sql
var interactionApprovalFixture string

// interactionApprovalRoot binds the fixture Run to itself as its authoritative execution root.
// interactionApprovalRoot связывает тестовый Run с самим собой как с авторитетным корнем
// исполнения.
//
//go:embed testdata/sql/interaction_approval_root.sql
var interactionApprovalRoot string

// interactionApprovalReadback reads approval, delivery and core Run state/version plus the exact
// delivery count from durable owner tables.
// interactionApprovalReadback читает состояние подтверждения, доставки и основного Run, его версию
// и точное количество доставок из устойчивых таблиц владельца.
//
//go:embed testdata/sql/interaction_approval_readback.sql
var interactionApprovalReadback string

// interactionApprovalTamper advances the fixture delivery connection version to make the approved
// intent stale.
// interactionApprovalTamper увеличивает версию соединения тестовой доставки, чтобы намерение
// подтверждения стало устаревшим.
//
//go:embed testdata/sql/interaction_approval_tamper.sql
var interactionApprovalTamper string

// testInteractionDeliveryApproval checks approval/rejection/cancellation, stale pins, revoked
// grants and idempotent optional-delivery receipts without changing the succeeded core Run;
// external completion is synthetic.
// testInteractionDeliveryApproval проверяет подтверждение, отказ, отмену, устаревшие привязки,
// отзыв разрешений и идемпотентные квитанции необязательной доставки без изменения успешного
// основного Run; внешнее завершение искусственное.
func testInteractionDeliveryApproval(t *testing.T, ctx context.Context, repository *Repository, pool *pgxpool.Pool, owner value.Principal, connectionRef, originalRunRef, capability string) {
	t.Helper()
	service, err := platformservice.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := repository.ResolvePrincipal(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	current, err := repository.resolveScope(ctx, resolved)
	if err != nil {
		t.Fatal(err)
	}
	claimant := interactionDeliveryFixturePrincipal(t, ctx, repository, "platform.interactions.deliveries.claim")
	completer := interactionDeliveryFixturePrincipal(t, ctx, repository, "platform.interactions.deliveries.complete")
	for _, decision := range []string{"APPROVE", "REJECT", "CANCEL", "PIN_STALE", "AGENT_REVOKE_OPEN", "AGENT_REVOKE_DUE", "AGENT_REVOKE_CLAIMED", "AGENT_REVOKE_LEGACY", "OWNER_REVOKE"} {
		t.Run("delivery_gate_"+decision, func(t *testing.T) {
			key := "approval_" + strings.TrimPrefix(capability, "mattermost.") + "_" + strings.ToLower(decision)
			tx, err := pool.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = tx.Rollback(ctx) }()
			var runID, projectID string
			if err := tx.QueryRow(ctx, interactionApprovalFixture, pgx.StrictNamedArgs{
				"run_ref": key + "_run", "node_ref": key + "_node", "grant_ref": "approval_" + strings.TrimPrefix(capability, "mattermost.") + "_grant", "capability": capability,
				"original_run_ref": originalRunRef, "connection_ref": connectionRef,
			}).Scan(&runID, &projectID); err != nil {
				t.Fatal(err)
			}
			if _, err := tx.Exec(ctx, interactionApprovalRoot, runID); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				if err := repository.enqueueTerminalInteractionDeliveries(ctx, tx, current, projectID, runID); err != nil {
					t.Fatalf("enqueue terminal approval: %v", err)
				}
			}
			if err := tx.Commit(ctx); err != nil {
				t.Fatal(err)
			}
			var gateRef, gateState, deliveryRef, deliveryState, runState string
			var runVersion, deliveryCount int64
			readback := func() {
				t.Helper()
				if err := pool.QueryRow(ctx, interactionApprovalReadback, key+"_run", capability).Scan(&gateRef, &gateState, &deliveryRef, &deliveryState, &runState, &runVersion, &deliveryCount); err != nil {
					t.Fatal(err)
				}
				if runState != "SUCCEEDED" || deliveryCount != 1 {
					t.Fatal("optional delivery changed terminal run or duplicated effect")
				}
			}
			readback()
			initialVersion := runVersion
			if gateState != "OPEN" || deliveryState != "WAITING_APPROVAL" {
				t.Fatal("terminal delivery skipped human approval")
			}
			claimForRun := func() map[string]any {
				t.Helper()
				claims, err := service.ClaimInteractionDeliveries(ctx, claimant, "approval-worker", 32)
				if err != nil {
					t.Fatal(err)
				}
				for _, claim := range claims {
					if claim["runRef"] == key+"_run" {
						return claim
					}
				}
				return nil
			}
			if claimForRun() != nil {
				t.Fatal("unapproved terminal delivery was claimed")
			}
			gate, err := service.GetOwnerGate(ctx, owner, gateRef)
			if err != nil || gate.ContextSummary == "" || len(gate.AllowedDecisions) != 3 {
				t.Fatal("optional approval lacks authoritative readback")
			}
			if strings.HasPrefix(decision, "AGENT_REVOKE_") {
				run, err := service.GetRun(ctx, owner, originalRunRef)
				if err != nil {
					t.Fatal(err)
				}
				agent, err := service.GetAgent(ctx, owner, run.Target.Ref)
				if err != nil {
					t.Fatal(err)
				}
				wantGate, wantDelivery := "CANCELLED", "CANCELLED"
				execute := newComponentCommandExecutor(t, ctx, service, key+"-")
				if decision != "AGENT_REVOKE_OPEN" {
					execute(command.ResolveOwnerGate, owner, "approve", &gate.Version, command.GateResolutionInput{GateRef: gateRef, Decision: "APPROVE"})
					wantGate = "APPROVED"
				}
				if decision == "AGENT_REVOKE_CLAIMED" {
					if claim := claimForRun(); claim == nil || claim["deliveryRef"] != deliveryRef {
						t.Fatal("expected approved delivery lease")
					}
					wantDelivery = "UNKNOWN_OUTCOME"
				}
				binding := command.AgentBindingInput{AgentRef: agent.Ref, BindingRef: "approval_" + strings.TrimPrefix(capability, "mattermost.") + "_grant"}
				version := agent.Version
				if decision == "AGENT_REVOKE_LEGACY" {
					// В старой версии отзыв мог оставить уже одобренную отправку в очереди.
					if tag, err := pool.Exec(ctx, queryCommandsChangeagentbindingRevokeIntegrationGrant, current.organizationID, binding.BindingRef, binding.AgentRef); err != nil || tag.RowsAffected() != 1 {
						t.Fatal("could not restore disabled grant fixture", err)
					}
				} else {
					disabled := execute(command.ChangeAgentGrant, owner, "revoke", &version, binding)
					version = disabled.Agent.Version
					readback()
					if gateState != wantGate || deliveryState != wantDelivery || runVersion != initialVersion {
						t.Errorf("agent revocation left gate=%s delivery=%s", gateState, deliveryState)
					}
				}
				binding.Enabled = true
				execute(command.ChangeAgentGrant, owner, "restore", &version, binding)
				readback()
				if claimForRun() != nil || gateState != wantGate || deliveryState != wantDelivery || runVersion != initialVersion {
					t.Fatal("enabling agent grant restored an obsolete delivery")
				}
				return
			}
			if decision == "OWNER_REVOKE" {
				connection, err := service.GetIntegrationConnection(ctx, owner, connectionRef)
				if err != nil {
					t.Fatal(err)
				}
				run, err := service.GetRun(ctx, owner, originalRunRef)
				if err != nil {
					t.Fatal(err)
				}
				_, err = service.Execute(ctx, command.Command{Kind: command.ChangeIntegrationGrant, Principal: owner,
					Mutation: value.Mutation{IdempotencyKey: key + "-withdraw", ExpectedVersion: &connection.Version},
					Payload:  command.IntegrationGrantInput{ApprovalPolicy: "HUMAN_EACH_EFFECT", ConnectionRef: connectionRef, CapabilityKey: capability, AgentRef: run.Target.Ref, Enabled: false}})
				if err != nil {
					t.Fatalf("withdraw delivery authority: %v", err)
				}
				readback()
				if gateState != "CANCELLED" || deliveryState != "CANCELLED" || runVersion != initialVersion || claimForRun() != nil {
					t.Fatal("withdraw grant left a partial optional gate transition")
				}
				return
			}
			version := gate.Version + 1
			requestedDecision := decision
			if decision == "PIN_STALE" {
				requestedDecision = "APPROVE"
			}
			resolve := command.Command{Kind: command.ResolveOwnerGate, Principal: owner,
				Mutation: value.Mutation{IdempotencyKey: key + "-stale", ExpectedVersion: &version},
				Payload:  command.GateResolutionInput{GateRef: gateRef, Decision: requestedDecision}}
			if _, err := service.Execute(ctx, resolve); !errors.Is(err, errs.ErrVersionMismatch) {
				t.Fatalf("stale optional gate: %v", err)
			}
			version = gate.Version
			resolve.Mutation.IdempotencyKey = key + "-decision"
			if decision == "PIN_STALE" {
				if _, err := pool.Exec(ctx, interactionApprovalTamper, deliveryRef); err != nil {
					t.Fatal(err)
				}
				resolve.Payload = command.GateResolutionInput{GateRef: gateRef, Decision: "APPROVE"}
				if _, err := service.Execute(ctx, resolve); !errors.Is(err, errs.ErrConflict) {
					t.Fatalf("invalid intent or revoked grant accepted approval: %v", err)
				}
				resolve.Mutation.IdempotencyKey = key + "-cancel"
				resolve.Payload = command.GateResolutionInput{GateRef: gateRef, Decision: "CANCEL"}
			}
			result, err := service.Execute(ctx, resolve)
			if err != nil || result.Gate == nil || result.Run == nil || result.Run.State != "SUCCEEDED" {
				t.Fatalf("optional gate decision changed core run: %v", err)
			}
			if _, err := service.Execute(ctx, resolve); err != nil {
				t.Fatalf("optional gate receipt replay: %v", err)
			}
			readback()
			if runVersion != initialVersion {
				t.Fatal("optional gate advanced core run version")
			}
			claim := claimForRun()
			if decision != "APPROVE" {
				if claim != nil || deliveryState != "CANCELLED" {
					t.Fatal("rejected optional effect remained executable")
				}
				return
			}
			if claim == nil || claim["approvalGateRef"] != gateRef || claim["approvalGateVersion"] != gate.Version+1 {
				t.Fatal("approved claim lost exact approval receipt")
			}
			definition, err := integrationpackage.Parse(claim["definitionPackage"].([]byte))
			if err != nil || definition.Digest != claim["definitionDigest"] {
				t.Fatal("delivery claim lost exact package")
			}
			_, err = service.Execute(ctx, command.Command{Kind: command.CompleteInteractionDelivery, Principal: completer,
				Mutation: value.Mutation{IdempotencyKey: key + "-complete"}, Payload: command.InteractionDeliveryInput{
					DeliveryRef: deliveryRef, LeaseRef: stringMap(claim, "leaseRef"), Fence: stringMap(claim, "fence"), Generation: claim["generation"].(int64),
					Success: true, ExternalPostRef: key + "-post", ExternalThreadRef: key + "-post", ExternalTeamRef: "team-ref", ExternalChannelRef: "channel-ref",
				}})
			if err != nil {
				t.Fatalf("approved effect completion: %v", err)
			}
			readback()
			if deliveryState != "SUCCEEDED" {
				t.Fatal("approved effect missing success readback")
			}
		})
	}
}

// testInteractionApprovalNotice grants a second channel only decision handling. Neither a
// new notice nor a queued pre-upgrade template may disclose the terminal result to it.
// testInteractionApprovalNotice разрешает второму каналу только принимать решения. Ни новый
// запрос, ни сохранённый до обновления шаблон не должны передавать ему результат запуска.
func testInteractionApprovalNotice(t *testing.T, ctx context.Context, repository *Repository, pool *pgxpool.Pool, service *platformservice.Service, owner value.Principal, current scope, connectionRef, originalRunRef string) {
	t.Helper()
	run, err := service.GetRun(ctx, owner, originalRunRef)
	if err != nil {
		t.Fatal(err)
	}
	execute := newComponentCommandExecutor(t, ctx, service, "notice-")
	destination := execute(command.CreateConnection, owner, "channel", nil, command.ConnectionInput{
		DefinitionKey: "mattermost", Name: "Decision channel", PublicConfiguration: map[string]any{
			"base_url": "https://mattermost.example.test", "team_name": "test-team", "channel_name": "decision-channel",
		}}).Connection
	if _, err := pool.Exec(ctx, `UPDATE control_plane.integration_connections SET state='CONNECTED',masked_credentials_state='CONFIGURED' WHERE ref=$1`, destination.Ref); err != nil {
		t.Fatal(err)
	}
	seedInteractionCredential(t, ctx, pool, destination.Ref, "notice")
	for _, capability := range []string{"mattermost.gate_decisions", "mattermost.notifications", "mattermost.result_mirror"} {
		ref := connectionRef
		if capability == "mattermost.gate_decisions" {
			ref = destination.Ref
		}
		connection, err := service.GetIntegrationConnection(ctx, owner, ref)
		if err != nil {
			t.Fatal(err)
		}
		execute(command.ChangeIntegrationGrant, owner, capability, &connection.Version, command.IntegrationGrantInput{
			ConnectionRef: ref, AgentRef: run.Target.Ref, CapabilityKey: capability, ApprovalPolicy: "HUMAN_EACH_EFFECT", Enabled: true,
		})
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var runID, projectID string
	if err := tx.QueryRow(ctx, interactionApprovalFixture, pgx.StrictNamedArgs{
		"run_ref": "notice_run", "node_ref": "notice_node", "grant_ref": "notice_grant", "capability": "mattermost.notifications",
		"original_run_ref": originalRunRef, "connection_ref": connectionRef,
	}).Scan(&runID, &projectID); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, interactionApprovalRoot, runID); err != nil {
		t.Fatal(err)
	}
	if err := repository.enqueueTerminalInteractionDeliveries(ctx, tx, current, projectID, runID); err != nil {
		t.Fatal(err)
	}
	var clean int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM control_plane.interaction_deliveries d
JOIN control_plane.owner_gates gate ON gate.id=d.gate_id
WHERE d.root_run_id=$1 AND d.state='DUE' AND gate.state='OPEN'
  AND gate.context_summary LIKE '%Synthetic bounded result%'
  AND d.template_data::text NOT LIKE '%Synthetic%' AND d.template_data->>'gateRef'=gate.ref`, runID).Scan(&clean); err != nil || clean != 2 {
		t.Errorf("expected two private approval notices with full details retained by owner, got %d: %v", clean, err)
	}
	// Воспроизводим старый запрос, оставшийся в очереди до смены версии.
	tag, err := tx.Exec(ctx, `UPDATE control_plane.interaction_deliveries notice
SET template_data=jsonb_build_object('title',gate.title,'context',gate.context_summary,'gateRef',gate.ref)
FROM control_plane.owner_gates gate JOIN control_plane.interaction_deliveries effect ON effect.approval_gate_id=gate.id
WHERE notice.root_run_id=$1 AND notice.gate_id=gate.id AND effect.capability_key='mattermost.result_mirror'`, runID)
	if err != nil || tag.RowsAffected() != 1 {
		t.Fatal("could not restore queued notice", err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	claimant := interactionDeliveryFixturePrincipal(t, ctx, repository, "platform.interactions.deliveries.claim")
	claims, err := service.ClaimInteractionDeliveries(ctx, claimant, "notice-worker", 32)
	if err != nil || len(claims) != 2 {
		t.Fatalf("expected exactly two requests before approval, got %d: %v", len(claims), err)
	}
	for _, claim := range claims {
		data := claim["templateData"].(map[string]any)
		if claim["connectionRef"] != destination.Ref || claim["capabilityKey"] != "mattermost.gate_decisions" ||
			claim["runRef"] != "notice_run" || claim["gateRef"] == "" || data["gateRef"] != claim["gateRef"] ||
			data["title"] != "Control Center" || data["context"] != claim["gateRef"] || len(data) != 3 {
			t.Error("unsafe or unrelated approval notice reached delivery worker")
		}
	}
}
