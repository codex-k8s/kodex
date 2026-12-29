package platform

import (
	"context"
	"errors"
	"strings"
	"testing"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	platformrepo "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	platformservice "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	transport "github.com/codex-k8s/kodex/services/internal/control-plane/internal/transport/grpc"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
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
func testInteractionACK(t *testing.T, ctx context.Context, repository *Repository, pool *pgxpool.Pool, owner value.Principal, connectionRef string, connectionVersion int64) string {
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
	message := command.Command{Kind: command.AcceptInteractionMessage, Principal: acceptor, Mutation: value.Mutation{IdempotencyKey: "ack-accept", ExpectedVersion: &connectionVersion}, Payload: command.InteractionMessageInput{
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

// testInteractionACKAuthority exercises revocation before and after a claim, replay after
// a reconnect and repair of queued acknowledgements left by earlier connection versions.
// testInteractionACKAuthority проверяет отзыв до и после выдачи аренды, повтор после
// подключения и завершение накопившихся подтверждений от прежних версий подключения.
func testInteractionACKAuthority(t *testing.T) {
	ctx := t.Context()
	pool := newIsolatedAssistantComponentPool(t, ctx)
	defer pool.Close()
	repository := newSyntheticRuntimeComponentRepository(t, ctx, pool)
	service, owner := newProjectOwnerComponentService(t, ctx, repository)
	execute := newComponentCommandExecutor(t, ctx, service, "ack-authority-")
	actor, err := repository.ResolvePrincipal(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	config := command.ConnectionInput{DefinitionKey: "mattermost", Name: "ACK authority", PublicConfiguration: map[string]any{
		"base_url": "https://mattermost.example.test", "team_name": "test-team", "channel_name": "test-channel",
	}}
	connection := execute(command.CreateConnection, owner, "create", nil, config).Connection
	ref := connection.Ref
	if _, err := pool.Exec(ctx, `UPDATE control_plane.integration_connections SET state='CONNECTED',masked_credentials_state='CONFIGURED' WHERE ref=$1`, ref); err != nil {
		t.Fatal(err)
	}
	mapping := command.InteractionIdentityInput{ConnectionRef: ref, SubjectRef: actor.ActorID, ExternalTeamRef: "team-ref", ExternalChannelRef: "channel-ref", ExternalUserDigest: strings.Repeat("b", 64)}
	bound := execute(command.BindInteractionIdentity, owner, "bind", &connection.Version, mapping).InteractionIdentity
	testInteractionACK(t, ctx, repository, pool, owner, ref, connection.Version)
	claimant := interactionDeliveryFixturePrincipal(t, ctx, repository, "platform.interactions.deliveries.claim")
	profile := componentWorkerRPCAdmission{workload: "interaction-gateway", operations: map[string]string{
		cp.InteractionWorkService_ListInteractionSources_FullMethodName:   "platform.interactions.sources.list",
		cp.InteractionWorkService_AcceptInteractionMessage_FullMethodName: "platform.interactions.messages.accept",
	}}
	rpc := cp.NewInteractionWorkServiceClient(componentWorkerRPC(t, service, profile, func(server *grpc.Server, owner *transport.Server) {
		cp.RegisterInteractionWorkServiceServer(server, owner)
	}))
	rpcCtx := componentWorkerRPCContext(ctx)
	readSource := func(enabled bool) int64 {
		t.Helper()
		sources, err := rpc.ListInteractionSources(rpcCtx, &cp.ListInteractionSourcesRequest{})
		if err != nil {
			t.Fatalf("read listener snapshot: %v", err)
		}
		if !enabled && len(sources.Sources) == 0 {
			return 0
		}
		if !enabled || len(sources.Sources) != 1 || sources.Sources[0].ConnectionRef != ref || sources.Sources[0].ConnectionVersion != connection.Version {
			t.Fatal("unexpected listener snapshot")
		}
		return sources.Sources[0].ConnectionVersion
	}
	send := func(event, key string, version *int64) (*cp.AcceptInteractionMessageResponse, error) {
		return rpc.AcceptInteractionMessage(rpcCtx, &cp.AcceptInteractionMessageRequest{
			Mutation:      &cp.MutationContext{IdempotencyKey: key, ExpectedVersion: version},
			ConnectionRef: ref, ExternalTeamRef: mapping.ExternalTeamRef, ExternalChannelRef: mapping.ExternalChannelRef,
			ExternalEventRef: event, ExternalPostRef: "post-" + event, ExternalUserDigest: mapping.ExternalUserDigest,
			Message: "Synthetic inbound message",
		})
	}
	listenerVersion := readSource(true)
	accept := func(event string) {
		t.Helper()
		result, err := send(event, "ack-authority-"+event, &listenerVersion)
		if err != nil || result.GetOutcome() != cp.InteractionMessageOutcome_INTERACTION_MESSAGE_OUTCOME_RUN_STARTED || result.GetAcceptedResourceRef() == "" {
			t.Fatalf("missing inbound run for %s: %v", event, err)
		}
	}
	check := func(event, state string) {
		t.Helper()
		var count int
		err := pool.QueryRow(ctx, `SELECT count(*) FROM control_plane.interaction_message_receipts r
JOIN control_plane.interaction_deliveries d ON d.acceptance_receipt_id=r.id
WHERE r.external_event_digest=$1 AND d.state=$2 AND d.lease_ref IS NULL AND d.fence_digest IS NULL
 AND d.lease_expires_at IS NULL AND d.workload_instance IS NULL
 AND (d.state IN ('DUE','FAILED') OR d.completed_at IS NOT NULL)`, interactionDigest(ref, event), state).Scan(&count)
		if err != nil || count != 1 {
			t.Fatalf("acknowledgement %s did not reach %s: %v", event, state, err)
		}
	}
	claim := func(expected int) []map[string]any {
		t.Helper()
		items, err := service.ClaimInteractionDeliveries(ctx, claimant, "ack-authority-worker", 32)
		if err != nil || len(items) != expected {
			t.Fatalf("got %d claims, want %d: %v", len(items), expected, err)
		}
		return items
	}
	revoke := func(key string) {
		t.Helper()
		execute(command.RevokeInteractionIdentity, owner, key, &bound.Version, command.InteractionIdentityInput{IdentityRef: bound.Ref})
	}
	reject := func(event, key string, version *int64) {
		t.Helper()
		result, err := send(event, key, version)
		if status.Code(err) != codes.PermissionDenied || result != nil {
			t.Errorf("unauthorized event %s returned response=%t code=%v", key, result != nil, status.Code(err))
		}
	}
	originalVersion := listenerVersion
	accept("pending")
	config.Ref = ref
	config.Name = "Changed ACK authority"
	if _, err := service.Execute(ctx, command.Command{Kind: command.UpdateConnection, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "ack-block-update", ExpectedVersion: &connection.Version}, Payload: config}); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("configuration change during active delivery: %v", err)
	}
	check("pending", "DUE")
	connection = execute(command.SetConnectionEnabled, owner, "disable", &connection.Version, command.ConnectionInput{Ref: ref, Enabled: false}).Connection
	check("pending", "CANCELLED")
	readSource(false)
	reject("disabled", "ack-disabled", &originalVersion)
	check("ack-event", "SUCCEEDED")
	connection = execute(command.UpdateConnection, owner, "update", &connection.Version, config).Connection
	connection = execute(command.SetConnectionEnabled, owner, "enable", &connection.Version, command.ConnectionInput{Ref: ref, Enabled: true}).Connection
	// Имитируем успешную проверку внешнего канала и восстановление разрешения.
	if _, err := pool.Exec(ctx, `UPDATE control_plane.integration_connections SET state='CONNECTED' WHERE ref=$1`, ref); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE control_plane.integration_grants SET enabled=true WHERE ref='ack_inbound_grant'`); err != nil {
		t.Fatal(err)
	}
	revoke("withdraw")
	bound = execute(command.BindInteractionIdentity, owner, "rebind", &connection.Version, mapping).InteractionIdentity
	claim(0)
	listenerVersion = readSource(true)
	reject("pending", "ack-replay-pending", &listenerVersion)
	// Оба сообщения ранее не принимались. Внешний пользователь, канал и разрешение прежние.
	reject("delayed", "ack-delayed", &originalVersion)
	reject("unversioned", "ack-legacy", nil)
	var receipts int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM control_plane.interaction_message_receipts
WHERE external_event_digest IN ($1,$2,$3)`, interactionDigest(ref, "delayed"), interactionDigest(ref, "unversioned"),
		interactionDigest(ref, "disabled")).Scan(&receipts); err != nil || receipts != 0 {
		t.Fatalf("rejected events left %d receipts: %v", receipts, err)
	}
	claim(0)
	accept("retry")
	failed := claim(1)[0]
	completer := interactionDeliveryFixturePrincipal(t, ctx, repository, "platform.interactions.deliveries.complete")
	execute(command.CompleteInteractionDelivery, completer, "no-effect", nil, command.InteractionDeliveryInput{
		DeliveryRef: stringMap(failed, "deliveryRef"), LeaseRef: stringMap(failed, "leaseRef"), Fence: stringMap(failed, "fence"),
		Generation: failed["generation"].(int64), ConfirmedNoEffect: true, SafeErrorCode: "INTERACTION_UNAVAILABLE"})
	check("retry", "FAILED")
	accept("issued")
	active := claim(1)[0]
	accept("queued")
	revoke("withdraw-live")
	reject("revoked", "ack-revoked", &listenerVersion)
	check("issued", "UNKNOWN_OUTCOME")
	check("queued", "CANCELLED")
	check("retry", "CANCELLED")
	if _, err := service.Execute(ctx, command.Command{Kind: command.CompleteInteractionDelivery, Principal: completer, Mutation: value.Mutation{IdempotencyKey: "ack-late-complete"},
		Payload: command.InteractionDeliveryInput{DeliveryRef: stringMap(active, "deliveryRef"), LeaseRef: stringMap(active, "leaseRef"), Fence: stringMap(active, "fence"),
			Generation: active["generation"].(int64), Success: true, ExternalTeamRef: "team-ref", ExternalChannelRef: "channel-ref", ExternalPostRef: "result", ExternalThreadRef: "post-issued"}}); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("obsolete lease completed: %v", err)
	}
	if _, err := service.Execute(ctx, command.Command{Kind: command.UpdateConnection, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "ack-block-unknown", ExpectedVersion: &connection.Version}, Payload: config}); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("configuration change during unresolved delivery: %v", err)
	}
	execute(command.BindInteractionIdentity, owner, "bind-current", &connection.Version, mapping)
	// Повторная привязка того же пользователя при неизменной версии не открывает старую квитанцию.
	reject("issued", "ack-authority-issued", &listenerVersion)
	reject("issued", "ack-replay-issued", &listenerVersion)
	claim(0)
	accept("expired")
	expired := claim(1)[0]
	if _, err := pool.Exec(ctx, `UPDATE control_plane.interaction_deliveries SET lease_expires_at=clock_timestamp()-interval '1 second' WHERE ref=$1`, stringMap(expired, "deliveryRef")); err != nil {
		t.Fatal(err)
	}
	claim(0)
	accept("old-version")
	if _, err := pool.Exec(ctx, `UPDATE control_plane.integration_connections SET version=version+1 WHERE ref=$1`, ref); err != nil {
		t.Fatal(err)
	}
	claim(0)
	claim(0)
	check("old-version", "CANCELLED")
	check("issued", "UNKNOWN_OUTCOME")
	check("pending", "CANCELLED")

	current, err := service.GetIntegrationConnection(ctx, owner, ref)
	if err != nil {
		t.Fatal(err)
	}
	connection = execute(command.SetConnectionEnabled, owner, "stop-unknown", &current.Version, command.ConnectionInput{Ref: ref, Enabled: false}).Connection
	check("expired", "UNKNOWN_OUTCOME")
	blockDelete := func(key string) {
		t.Helper()
		if _, err := service.Execute(ctx, command.Command{Kind: command.DeleteConnection, Principal: owner,
			Mutation: value.Mutation{IdempotencyKey: key, ExpectedVersion: &connection.Version}, Payload: command.ConnectionInput{Ref: ref}}); !errors.Is(err, errs.ErrConflict) {
			t.Fatalf("premature deletion: %v", err)
		}
	}
	blockDelete("ack-within-lease")
	// Перематываем часы записей, сохраняя исходный срок отозванной аренды.
	if _, err := pool.Exec(ctx, `UPDATE control_plane.interaction_deliveries SET updated_at=clock_timestamp()-interval '1 minute'
WHERE state='UNKNOWN_OUTCOME'`); err != nil {
		t.Fatal(err)
	}
	blockDelete("ack-original-lease")
	if _, err := pool.Exec(ctx, `UPDATE control_plane.interaction_deliveries SET available_at=clock_timestamp()-interval '1 second'
WHERE state='UNKNOWN_OUTCOME'`); err != nil {
		t.Fatal(err)
	}
	// Строгий путь изменения политик и пакетов должен видеть оба неизвестных исхода.
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var connectionID string
	if err := tx.QueryRow(ctx, `SELECT id::text FROM control_plane.integration_connections WHERE ref=$1`, ref).Scan(&connectionID); err != nil {
		t.Fatal(err)
	}
	if effects, _, err := repository.integrationConnectionDependencies(ctx, tx, connectionID, false); err != nil || effects != 2 {
		t.Fatalf("strict dependencies: %d, %v", effects, err)
	}
	if _, err := tx.Exec(ctx, `WITH ack AS (
SELECT * FROM control_plane.interaction_deliveries WHERE state='UNKNOWN_OUTCOME' LIMIT 1
), decision AS (
INSERT INTO control_plane.owner_gates (ref,organization_id,project_id,root_run_id,node_id,title,prompt,allowed_decisions,state)
SELECT 'ack_decision_gate',ack.organization_id,ack.project_id,ack.root_run_id,node.id,'Decision','Confirm',ARRAY['APPROVE','REJECT'],'OPEN'
FROM ack JOIN control_plane.run_nodes node ON node.run_id=ack.root_run_id ORDER BY node.id LIMIT 1 RETURNING id
)
INSERT INTO control_plane.interaction_deliveries
(ref,organization_id,project_id,connection_id,grant_id,root_run_id,gate_id,capability_key,message_key,template_data,state,attempt,generation,completed_at,updated_at)
SELECT 'decision-test',organization_id,project_id,connection_id,grant_id,root_run_id,decision.id,'mattermost.gate_decisions','MATTERMOST_GATE_REQUEST','{}','UNKNOWN_OUTCOME',1,1,completed_at,updated_at
FROM ack CROSS JOIN decision`); err != nil {
		t.Fatal(err)
	}
	if effects, _, err := connectionDependencyCounts(ctx, tx, connectionID, false, true); err != nil || effects != 1 {
		t.Fatalf("unresolved decision dependencies: %d, %v", effects, err)
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	config.Name = "Recovered ACK authority"
	connection = execute(command.UpdateConnection, owner, "update-after-unknown", &connection.Version, config).Connection
	claim(0)
	deleted := execute(command.DeleteConnection, owner, "delete-after-unknown", &connection.Version, command.ConnectionInput{Ref: ref}).Connection
	if deleted.State != "DELETED" {
		t.Fatal("disabled connection was not deleted")
	}
	claim(0)
	check("expired", "UNKNOWN_OUTCOME")
	check("issued", "UNKNOWN_OUTCOME")
	check("ack-event", "SUCCEEDED")
}
