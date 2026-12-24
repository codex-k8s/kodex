package platform

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	platformrepo "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	platformservice "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/jackc/pgx/v5/pgxpool"
)

// interactionDeliveryFixturePrincipal resolves the gateway's system authority for the specific
// registered delivery operation, keeping acceptance, claim and completion proofs separate.
// interactionDeliveryFixturePrincipal разрешает системное полномочие шлюза на точную
// зарегистрированную операцию доставки, разделяя доказательства приёма, захвата и завершения.
func interactionDeliveryFixturePrincipal(t *testing.T, ctx context.Context, repository *Repository, operation string) value.Principal {
	t.Helper()
	return resolvedTestPrincipal(t, ctx, repository, platformrepo.ProofPrincipalInput{
		ExternalActorID: "kodex-system-subject", ExternalTenantID: "kodex-installation",
		CallerWorkload: "interaction-gateway", Operation: operation,
	}, "interaction-gateway")
}

// testInteractionACK checks one durable inbound ACK and its exact channel and root binding,
// including completion replay, and returns the accepted run reference.
// testInteractionACK проверяет единственное сохранённое подтверждение входящего сообщения и точную
// привязку канала и корня, включая повтор завершения, и возвращает ссылку принятого запуска.
func testInteractionACK(t *testing.T, ctx context.Context, repository *Repository, pool *pgxpool.Pool, owner value.Principal, connectionRef string) string {
	t.Helper()
	seedObservedCatalogFixture(t, ctx, repository)
	service, err := platformservice.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	project, err := service.Execute(ctx, command.Command{Kind: command.CreateProject, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "ack-project"}, Payload: command.ProjectInput{Name: "ACK project", Purpose: "Durable acceptance", Language: "en"}})
	if err != nil || project.Project == nil {
		t.Fatalf("ack project: %v", err)
	}
	agent := createLifecycleAgent(t, ctx, service, owner, project.Project.Ref, "ack-agent", "ACK agent")
	_, err = pool.Exec(ctx, `INSERT INTO control_plane.integration_grants
(ref,organization_id,connection_id,capability_key,target_kind,target_ref,created_by,resource_kind,definition_version,definition_digest)
SELECT 'ack_inbound_grant',organization_id,id,'mattermost.inbound','AGENT',$2,created_by,'MATTERMOST_CHANNEL',definition_version,definition_digest
FROM control_plane.integration_connections WHERE ref=$1`, connectionRef, agent.Ref)
	if err != nil {
		t.Fatal(err)
	}
	seedInteractionCredential(t, ctx, pool, connectionRef, "ack")
	acceptor := interactionDeliveryFixturePrincipal(t, ctx, repository, "platform.interactions.messages.accept")
	message := command.Command{Kind: command.AcceptInteractionMessage, Principal: acceptor, Mutation: value.Mutation{IdempotencyKey: "ack-accept"}, Payload: command.InteractionMessageInput{
		ConnectionRef: connectionRef, ExternalTeamRef: "team-ref", ExternalChannelRef: "channel-ref", ExternalUserDigest: strings.Repeat("b", 64),
		ExternalEventRef: "ack-event", ExternalPostRef: "ack-post", ExternalRootPostRef: "ack-root", Message: "Prepare bounded result",
	}}
	accepted, err := service.Execute(ctx, message)
	if err != nil || accepted.Run == nil {
		t.Fatalf("accept inbound: %v", err)
	}
	if _, err := service.Execute(ctx, message); err != nil {
		t.Fatalf("accept replay: %v", err)
	}
	var count int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM control_plane.interaction_deliveries delivery
JOIN control_plane.runs run ON run.id=delivery.root_run_id WHERE run.ref=$1 AND delivery.capability_key='mattermost.acknowledgements'`, accepted.Run.Ref).Scan(&count); err != nil || count != 1 {
		t.Fatalf("ack cardinality %d: %v", count, err)
	}
	if _, err := service.ClaimInteractionDeliveries(ctx, acceptor, "ack-worker", 32); !errors.Is(err, errs.ErrForbidden) {
		t.Fatalf("acceptance authority could claim ACK: %v", err)
	}
	claimant := interactionDeliveryFixturePrincipal(t, ctx, repository, "platform.interactions.deliveries.claim")
	claims, err := service.ClaimInteractionDeliveries(ctx, claimant, "ack-worker", 32)
	if err != nil {
		t.Fatalf("claim accepted ACK: %v", err)
	}
	var claim map[string]any
	for _, item := range claims {
		if stringMap(item, "runRef") == accepted.Run.Ref && stringMap(item, "capabilityKey") == "mattermost.acknowledgements" {
			claim = item
		}
	}
	if claim == nil || stringMap(claim, "externalTeamRef") != "team-ref" || stringMap(claim, "externalChannelRef") != "channel-ref" ||
		stringMap(claim, "externalRootPostRef") != "ack-root" || stringMap(claim, "acceptanceReceiptRef") == "" {
		t.Fatalf("exact ACK claim missing: %v", claim != nil)
	}
	completer := interactionDeliveryFixturePrincipal(t, ctx, repository, "platform.interactions.deliveries.complete")
	complete := command.Command{Kind: command.CompleteInteractionDelivery, Principal: completer, Mutation: value.Mutation{IdempotencyKey: "ack-complete-wrong-channel"}, Payload: command.InteractionDeliveryInput{
		DeliveryRef: stringMap(claim, "deliveryRef"), LeaseRef: stringMap(claim, "leaseRef"), Fence: stringMap(claim, "fence"), Generation: claim["generation"].(int64),
		Success: true, ExternalTeamRef: "team-ref", ExternalChannelRef: "other-channel", ExternalPostRef: "ack-result", ExternalThreadRef: "ack-root",
	}}
	if _, err := service.Execute(ctx, complete); !errors.Is(err, errs.ErrForbidden) {
		t.Fatalf("wrong ACK channel: %v", err)
	}
	payload := complete.Payload.(command.InteractionDeliveryInput)
	payload.ExternalChannelRef = "channel-ref"
	payload.ExternalThreadRef = "other-root"
	complete.Payload = payload
	complete.Mutation.IdempotencyKey = "ack-complete-wrong-root"
	if _, err := service.Execute(ctx, complete); !errors.Is(err, errs.ErrForbidden) {
		t.Fatalf("wrong ACK root: %v", err)
	}
	payload.ExternalThreadRef = "ack-root"
	complete.Payload = payload
	complete.Mutation.IdempotencyKey = "ack-complete"
	if _, err := service.Execute(ctx, complete); err != nil {
		t.Fatalf("ACK completion: %v", err)
	}
	if _, err := service.Execute(ctx, complete); err != nil {
		t.Fatalf("ACK completion replay: %v", err)
	}
	return accepted.Run.Ref
}

// seedInteractionCredential pins a synthetic credential revision without reading any secrets.
// seedInteractionCredential закрепляет тестовую ревизию учётных данных без чтения секретов.
func seedInteractionCredential(t *testing.T, ctx context.Context, pool *pgxpool.Pool, connectionRef, prefix string) {
	t.Helper()
	if _, err := pool.Exec(ctx, `UPDATE control_plane.integration_connections SET credential_materialization_ref=$2 WHERE ref=$1`, connectionRef, prefix+"_fixture_credential"); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `WITH revision AS (
INSERT INTO control_plane.integration_credential_revisions
(ref,organization_id,connection_id,revision,secret_ref,secret_uid,secret_resource_version,content_sha256,created_by)
SELECT $2,organization_id,id,1,'kodex-system/kodex-integration-credentials#ack-token',gen_random_uuid(),'1',repeat('d',64),created_by
FROM control_plane.integration_connections WHERE ref=$1 RETURNING id,connection_id)
UPDATE control_plane.integration_connections connection SET credential_revision_id=revision.id FROM revision WHERE connection.id=revision.connection_id`, connectionRef, prefix+"_credential_revision"); err != nil {
		t.Fatal(err)
	}
}
