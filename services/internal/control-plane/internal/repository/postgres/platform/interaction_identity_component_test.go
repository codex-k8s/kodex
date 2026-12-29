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
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/query"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/jackc/pgx/v5/pgxpool"
)

// testInteractionIdentity checks exact interaction identity mapping, source-version invalidation
// and revocation without granting mapped members gateway approval authority.
// testInteractionIdentity проверяет точное сопоставление личности взаимодействия, сброс допуска
// при смене версии источника и отзыв без выдачи участникам права подтверждения шлюза.
func testInteractionIdentity(t *testing.T, ctx context.Context, repository *Repository, pool *pgxpool.Pool) {
	owner := resolvedTestPrincipal(t, ctx, repository, platformrepo.ProofPrincipalInput{
		ExternalActorID: "20000000-0000-4000-8000-000000000001", ExternalTenantID: "20000000-0000-4000-8000-000000000002",
		CallerWorkload: "control-api-gateway", Operation: "platform.command.interaction-identities.bind",
	}, "control-api-gateway")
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
	const connectionRef = "interaction_identity_connection"
	_, err = pool.Exec(ctx, `INSERT INTO control_plane.integration_connections
(ref,organization_id,definition_key,name,state,masked_credentials_state,created_by,definition_version,definition_digest,public_configuration)
SELECT $1,$2::uuid,'mattermost','Identity component connection','CONNECTED','CONFIGURED',$3::uuid,definition_version,digest,
'{"base_url":"https://mattermost.example.test","team_name":"test-team","channel_name":"test-channel"}'::jsonb
FROM control_plane.integration_definitions WHERE stable_key='mattermost'`, connectionRef, current.organizationID, current.actorID)
	if err != nil {
		t.Fatal(err)
	}
	version := int64(1)
	bind := command.Command{Kind: command.BindInteractionIdentity, Principal: owner, Mutation: value.Mutation{IdempotencyKey: "identity-bind", ExpectedVersion: &version},
		Payload: command.InteractionIdentityInput{ConnectionRef: connectionRef, SubjectRef: current.actorRef, ExternalTeamRef: "team-ref", ExternalChannelRef: "channel-ref", ExternalUserDigest: strings.Repeat("b", 64)}}
	created, err := service.Execute(ctx, bind)
	if err != nil || created.InteractionIdentity == nil {
		t.Fatalf("bind identity: %v", err)
	}
	replayed, err := service.Execute(ctx, bind)
	if err != nil || replayed.InteractionIdentity.Ref != created.InteractionIdentity.Ref {
		t.Fatalf("identity replay: %v", err)
	}
	items, next, err := service.ListInteractionIdentities(ctx, owner, connectionRef, query.Page{Size: 1})
	if err != nil || len(items) != 1 || next != "" {
		t.Fatalf("identity list: %v", err)
	}
	message := command.InteractionMessageInput{ConnectionRef: connectionRef, ExternalTeamRef: "team-ref", ExternalChannelRef: "channel-ref", ExternalUserDigest: strings.Repeat("b", 64)}
	resolve := func(input command.InteractionMessageInput) (scope, error) {
		t.Helper()
		tx, err := pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback(ctx) }()
		return repository.resolveInteractionIdentity(ctx, tx, current, input, &version)
	}
	human, err := resolve(message)
	if err != nil || human.actorID != current.actorID || human.interactionIdentityID == "" || !human.credentialAuthenticatedAt.IsZero() {
		t.Fatalf("mapped identity: %v", err)
	}
	ackRunRef := testInteractionACK(t, ctx, repository, pool, owner, connectionRef, version)
	t.Run("retire_obsolete_ACK", testInteractionACKAuthority)
	testInteractionUnknownOutcome(t, ctx, repository, pool, ackRunRef)
	for _, field := range []string{"team", "channel", "user", "connection"} {
		other := message
		switch field {
		case "team":
			other.ExternalTeamRef = "other"
		case "channel":
			other.ExternalChannelRef = "other"
		case "user":
			other.ExternalUserDigest = strings.Repeat("c", 64)
		case "connection":
			other.ConnectionRef = "other"
		}
		if _, err := resolve(other); !errors.Is(err, errs.ErrForbidden) {
			t.Fatalf("cross-%s identity: %v", field, err)
		}
	}
	if _, err := pool.Exec(ctx, `UPDATE control_plane.integration_connections SET version=version+1 WHERE ref=$1`, connectionRef); err != nil {
		t.Fatal(err)
	}
	sources, err := service.ListInteractionSources(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	foundSource := false
	for _, source := range sources {
		if stringMap(source, "connectionRef") == connectionRef {
			foundSource = true
			if source["connectionVersion"] != int64(2) || stringMap(source, "credentialRef") != "ack_fixture_credential" {
				t.Fatal("source version did not change with a stable credential reference")
			}
		}
	}
	if !foundSource {
		t.Fatal("interaction source not projected")
	}
	version = 2
	if _, err := resolve(message); !errors.Is(err, errs.ErrForbidden) {
		t.Fatalf("changed connection retained identity authority: %v", err)
	}
	stale := created.InteractionIdentity.Version + 1
	revoke := command.Command{Kind: command.RevokeInteractionIdentity, Principal: owner, Mutation: value.Mutation{IdempotencyKey: "identity-revoke-stale", ExpectedVersion: &stale}, Payload: command.InteractionIdentityInput{IdentityRef: created.InteractionIdentity.Ref}}
	if _, err := service.Execute(ctx, revoke); !errors.Is(err, errs.ErrVersionMismatch) {
		t.Fatalf("stale revoke: %v", err)
	}
	revoke.Mutation.IdempotencyKey = "identity-revoke"
	revoke.Mutation.ExpectedVersion = &created.InteractionIdentity.Version
	revoked, err := service.Execute(ctx, revoke)
	if err != nil || revoked.InteractionIdentity.State != "REVOKED" {
		t.Fatalf("revoke identity: %v", err)
	}
	var memberRef, gateRef string
	err = pool.QueryRow(ctx, `INSERT INTO control_plane.subjects
(organization_id,ref,issuer,external_subject_digest,display_name)
VALUES ($1::uuid,'usr_interaction_member','verified-oidc-subject',repeat('e',64),'Interaction member') RETURNING ref`, current.organizationID).Scan(&memberRef)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Execute(ctx, command.Command{Kind: command.AddPlatformMembership, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "interaction-member-add"}, Payload: command.PlatformMembershipInput{UserRef: memberRef, Role: "MEMBER", Active: true}}); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO control_plane.owner_gates
(ref,organization_id,project_id,root_run_id,node_id,title,prompt,allowed_decisions,state)
SELECT 'interaction_identity_gate',run.organization_id,run.project_id,run.id,node.id,'Identity gate','Confirm',ARRAY['APPROVE','REJECT'],'OPEN'
FROM control_plane.runs run JOIN control_plane.run_nodes node ON node.run_id=run.id
WHERE run.organization_id=$1::uuid AND run.ref=$2 ORDER BY node.id LIMIT 1 RETURNING ref`, current.organizationID, ackRunRef).Scan(&gateRef); err != nil {
		t.Fatal(err)
	}
	bind.Mutation.IdempotencyKey = "identity-bind-member"
	payload := bind.Payload.(command.InteractionIdentityInput)
	payload.SubjectRef = memberRef
	bind.Payload = payload
	if _, err := service.Execute(ctx, bind); err != nil {
		t.Fatal(err)
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := repository.requireAccess(ctx, tx, current, "gate.resolve", entity.AccessScope{Kind: "RESOURCE_INSTANCE", ResourceKind: "OWNER_GATE", ResourceRef: gateRef}); err != nil {
		t.Fatalf("owner cannot resolve test gate: %v", err)
	}
	if _, err := repository.resolveInteractionIdentity(ctx, tx, current, message, &created.InteractionIdentity.ConnectionVersion); !errors.Is(err, errs.ErrForbidden) {
		t.Fatalf("previous listener acquired a replacement author's authority: %v", err)
	}
	human, err = repository.resolveInteractionIdentity(ctx, tx, current, message, &version)
	if err != nil || human.actorRef != memberRef {
		t.Fatalf("expected the current mapped author: %v", err)
	}
	if err := repository.requireAccess(ctx, tx, human, "gate.resolve", entity.AccessScope{Kind: "RESOURCE_INSTANCE", ResourceKind: "OWNER_GATE", ResourceRef: gateRef}); err == nil {
		t.Fatal("mapped member acquired gateway gate authority")
	}
	_ = tx.Rollback(ctx)
	t.Run("event_from_previous_binding", func(t *testing.T) {
		acceptor := interactionDeliveryFixturePrincipal(t, ctx, repository, "platform.interactions.messages.accept")
		replay := message
		replay.ExternalEventRef, replay.ExternalPostRef, replay.ExternalRootPostRef = "ack-event", "ack-post", "ack-root"
		replay.Message = "Prepare bounded result"
		for _, key := range []string{"ack-accept", "ack-replay-after-rebind"} {
			result, err := service.Execute(ctx, command.Command{Kind: command.AcceptInteractionMessage, Principal: acceptor,
				Mutation: value.Mutation{IdempotencyKey: key, ExpectedVersion: &version}, Payload: replay})
			if !errors.Is(err, errs.ErrForbidden) || result.Run != nil || result.Runtime != nil {
				t.Errorf("previous event replay with %s returned run=%t runtime=%t err=%v", key, result.Run != nil, result.Runtime != nil, err)
			}
		}
		var receipts, acks int
		err = pool.QueryRow(ctx, `SELECT count(DISTINCT r.id),count(d.id)
FROM control_plane.interaction_message_receipts r JOIN control_plane.integration_connections c ON c.id=r.connection_id
LEFT JOIN control_plane.interaction_deliveries d ON d.acceptance_receipt_id=r.id
WHERE c.ref=$1 AND r.external_event_digest=$2`, connectionRef, interactionDigest(connectionRef, replay.ExternalEventRef)).Scan(&receipts, &acks)
		if err != nil || receipts != 1 || acks != 1 {
			t.Fatal("duplicate receipt or acknowledgement after reconnect")
		}
	})
	for _, capability := range []string{"mattermost.notifications", "mattermost.result_mirror"} {
		t.Run(capability, func(t *testing.T) {
			testInteractionDeliveryApproval(t, ctx, repository, pool, owner, connectionRef, ackRunRef, capability)
		})
	}
	t.Run("mattermost_notifications", func(t *testing.T) {
		testMattermostNotificationSubscriptions(t, ctx, repository, service, owner, connectionRef, ackRunRef)
	})
	t.Run("private_gate_notices", func(t *testing.T) {
		testInteractionApprovalNotice(t, ctx, repository, pool, service, owner, current, connectionRef, ackRunRef)
	})
}
