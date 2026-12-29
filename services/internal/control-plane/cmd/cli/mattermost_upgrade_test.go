package main

import (
	"context"
	_ "embed"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/codex-k8s/kodex/libs/go/objectstorage/objectstoragetest"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	platformservice "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	platformpostgres "github.com/codex-k8s/kodex/services/internal/control-plane/internal/repository/postgres/platform"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pressly/goose/v3"
)

// mattermostUpgradeSeed creates a synthetic connection, grant, identity and historical receipt on the previous schema.
// mattermostUpgradeSeed создаёт тестовые подключение, разрешение, привязку и квитанцию на прежней схеме.
//
//go:embed testdata/mattermost_upgrade_seed.sql
var mattermostUpgradeSeed string

// mattermostUpgradeRead collects ordered snapshots inside a disposable database without logging any row.
// mattermostUpgradeRead собирает упорядоченные снимки в одноразовой базе без вывода строк в журнал.
//
//go:embed testdata/mattermost_upgrade_read.sql
var mattermostUpgradeRead string

// mattermostUpgradeInterrupt forces the version write to fail after the last schema change.
// mattermostUpgradeInterrupt вызывает отказ записи версии после последнего изменения схемы.
//
//go:embed testdata/mattermost_upgrade_interrupt.sql
var mattermostUpgradeInterrupt string

// mattermostUpgradeResume removes the injected failure without changing the recorded versions.
// mattermostUpgradeResume устраняет причину отказа без изменения записей версий.
//
//go:embed testdata/mattermost_upgrade_resume.sql
var mattermostUpgradeResume string

// TestMattermostConnectedUpgrade checks that an interrupted upgrade preserves existing integration state and history.
// TestMattermostConnectedUpgrade проверяет сохранность действующей интеграции и истории при прерванном обновлении.
func TestMattermostConnectedUpgrade(t *testing.T) {
	checkMattermostUpgrade(t, true)
}

// TestMattermostAbsentUpgrade checks that a previous installation without connections stays disconnected.
// TestMattermostAbsentUpgrade проверяет, что обновление не подключает Mattermost автоматически.
func TestMattermostAbsentUpgrade(t *testing.T) {
	checkMattermostUpgrade(t, false)
}

// checkMattermostUpgrade runs one previous configuration per fresh database. It stops at a committed
// intermediate version, resumes and repeats the forward migration, checking every row at each boundary.
// checkMattermostUpgrade запускает каждую прежнюю конфигурацию в новой базе. Проверяет все строки после
// остановки на промежуточной версии схемы, после продолжения и после повтора обновления.
func checkMattermostUpgrade(t *testing.T, connected bool) {
	t.Helper()
	ctx, observer := prepareMattermostUpgrade(t, connected, nil)
	if connected {
		checkMattermostLifecycle(t, ctx, observer)
	}
}

// prepareMattermostUpgrade reuses one migration and rollback sequence for both synthetic and
// real channel coordinates. No credential bytes are passed into PostgreSQL.
// prepareMattermostUpgrade применяет одну проверку миграции и отката к синтетическим и настоящим
// координатам канала. Содержимое реквизитов в PostgreSQL не передаётся.
func prepareMattermostUpgrade(t *testing.T, connected bool, peer []byte) (context.Context, *pgx.Conn) {
	t.Helper()
	ctx, db, observer := newWorkflowUpgradeDatabase(t)
	if err := goose.UpToContext(ctx, db, "migrations", 20261224000200); err != nil {
		t.Fatal("prepare previous schema", err)
	}
	want := 0
	if connected {
		want = 1
		if peer != nil {
			if _, err := observer.Exec(ctx, `SELECT set_config('fixture.mattermost', $1, false)`, string(peer)); err != nil {
				t.Fatal("set anonymous peer coordinates")
			}
		}
		if _, err := observer.Exec(ctx, mattermostUpgradeSeed); err != nil {
			t.Fatal("populate synthetic integration state", err)
		}
	}
	read := func() string {
		t.Helper()
		var count, history int
		var state string
		if err := observer.QueryRow(ctx, mattermostUpgradeRead).Scan(&count, &history, &state); err != nil || count != want || history != want {
			t.Fatalf("unexpected connection or authorized delivery count %d/%d: %v", count, history, err)
		}
		return state
	}
	before := read()
	for _, version := range []int64{20261228000100, 20261228000200, 20261228000250, 20261228000300} {
		if err := goose.UpToContext(ctx, db, "migrations", version); err != nil {
			t.Fatal("advance schema", err)
		}
		current, err := goose.GetDBVersionContext(ctx, db)
		if err != nil || current != version || read() != before {
			t.Fatalf("schema version or integration state changed unexpectedly at %d", version)
		}
	}
	if _, err := observer.Exec(ctx, mattermostUpgradeInterrupt); err != nil {
		t.Fatal("prepare migration interruption", err)
	}
	err := goose.UpToContext(ctx, db, "migrations", 20261228000400)
	var failure *pgconn.PgError
	if !errors.As(err, &failure) || failure.Code != "23514" || failure.ConstraintName != "mattermost_upgrade_interruption" {
		t.Fatalf("expected the injected migration failure, got %v", err)
	}
	if current, err := goose.GetDBVersionContext(ctx, db); err != nil || current != 20261228000300 || read() != before {
		t.Fatal("migration failure changed schema version or integration state")
	}
	if _, err := observer.Exec(ctx, mattermostUpgradeResume); err != nil {
		t.Fatal("remove migration interruption", err)
	}
	for range 2 {
		if err := goose.UpToContext(ctx, db, "migrations", 20261228000400); err != nil {
			t.Fatal("resume or repeat migration", err)
		}
		if current, err := goose.GetDBVersionContext(ctx, db); err != nil || current != 20261228000400 || read() != before {
			t.Fatal("unexpected schema version or integration state after retry")
		}
	}

	return ctx, observer
}

// mattermostUpgradeLifecycle reads the actual connection, grants, queue and immutable history after each command.
// mattermostUpgradeLifecycle читает подключение, разрешения, очередь и неизменяемую историю после каждой команды.
//
//go:embed testdata/mattermost_upgrade_lifecycle.sql
var mattermostUpgradeLifecycle string

// checkMattermostLifecycle exercises the domain service through the runtime DB role after a resumed upgrade.
// Only the gateway's successful probe response is synthetic. No external requests or secrets are needed.
// checkMattermostLifecycle проверяет команды доменного сервиса с рабочей ролью БД после возобновления обновления.
// Успех проверки имитируется на границе шлюза. Внешние запросы и секреты не требуются.
func checkMattermostLifecycle(t *testing.T, ctx context.Context, observer *pgx.Conn) {
	t.Helper()
	service := mattermostRuntimeService(t, ctx, observer)
	principal := func(ref, caller, permission string) value.Principal {
		t.Helper()
		p := value.Principal{CallerWorkload: caller, Permission: permission, CredentialRevision: 1, CorrelationRef: "mm-upgrade-switch"}
		if err := observer.QueryRow(ctx, `SELECT id::text,organization_id::text FROM control_plane.subjects WHERE ref=$1`, ref).Scan(&p.ActorID, &p.AuthorityTenant); err != nil {
			t.Fatal("missing fixture actor", err)
		}
		return p
	}
	owner := principal("usr_mm_manager", "control-api-gateway", "platform.command.integrations.enable")
	member := principal("usr_mm_migration", "control-api-gateway", owner.Permission)
	worker := principal("sys_platform", "interaction-gateway", "platform.interactions.connection-tests.claim")
	const ref = "conn_mm_migration"
	sources := worker
	sources.Permission = "platform.interactions.sources.list"
	var original string
	check := func(state string, enabled bool, version int64, grants int, ack string) {
		t.Helper()
		var status, queue, history string
		var active bool
		var revision int64
		var granted, deliveries int
		err := observer.QueryRow(ctx, mattermostUpgradeLifecycle).Scan(&status, &active, &revision, &granted, &deliveries, &queue, &history)
		if err != nil || status != state || active != enabled || revision != version || granted != grants || deliveries != 2 || queue != ack {
			t.Fatalf("unexpected %s transition: state=%s enabled=%t version=%d grants=%d deliveries=%d ACK=%s: %v", state, status, active, revision, granted, deliveries, queue, err)
		}
		current, err := service.ListInteractionSources(ctx, sources)
		if err != nil {
			t.Fatal("read interaction sources", err)
		}
		if grants == 0 {
			if len(current) != 0 {
				t.Fatal("inactive channel returned to interaction gateway")
			}
		} else if len(current) != 1 || current[0]["connectionRef"] != ref || current[0]["connectionVersion"] != version ||
			current[0]["credentialRevisionRef"] != "cred_mm_migration" || current[0]["credentialRevision"] != int64(3) ||
			!slices.Equal(current[0]["capabilities"].([]string), []string{"mattermost.inbound"}) {
			t.Fatal("unexpected inherited interaction source or credential binding")
		}
		if original == "" {
			original = history
		} else if history != original {
			t.Fatalf("history, settings or authority changed at %s", state)
		}
	}
	check("CONNECTED", true, 7, 2, "DUE")
	acceptor := worker
	acceptor.Permission = "platform.interactions.messages.accept"
	sourceVersion := int64(7)
	replay := command.Command{
		Kind: command.AcceptInteractionMessage, Principal: acceptor,
		Mutation: value.Mutation{IdempotencyKey: "inherited-message-replay", ExpectedVersion: &sourceVersion},
		Payload: command.InteractionMessageInput{
			ConnectionRef: ref, ExternalTeamRef: "team", ExternalChannelRef: "channel", ExternalUserDigest: strings.Repeat("d", 64),
			ExternalEventRef: "event-original", ExternalPostRef: "root", ExternalRootPostRef: "root", Message: "Prepare report",
		},
	}
	if result, err := service.Execute(ctx, replay); err != nil || result.Runtime["outcome"] != "DUPLICATE" ||
		result.Runtime["acceptedResourceRef"] != "run_mm_migration" || result.Run != nil {
		t.Fatal("inherited message was not deduplicated", err)
	}
	check("CONNECTED", true, 7, 2, "DUE")
	toggle := func(actor value.Principal, key string, version int64, enable bool) error {
		t.Helper()
		result, err := service.Execute(ctx, command.Command{
			Kind: command.SetConnectionEnabled, Principal: actor,
			Mutation: value.Mutation{IdempotencyKey: key, ExpectedVersion: &version},
			Payload:  command.ConnectionInput{Ref: ref, Enabled: enable},
		})
		if err == nil && (result.Connection == nil || result.Connection.Ref != ref || result.Connection.Enabled != enable) {
			t.Fatal("unexpected switch result", key)
		}
		return err
	}
	if err := toggle(member, "member-disable", 7, false); !errors.Is(err, errs.ErrNotFound) {
		t.Fatal("member disable must be denied", err)
	}
	check("CONNECTED", true, 7, 2, "DUE")
	for range 2 {
		if err := toggle(owner, "owner-disable", 7, false); err != nil {
			t.Fatal("disable inherited connection", err)
		}
		check("DISABLED", false, 8, 0, "CANCELLED")
	}
	if err := toggle(owner, "stale-enable", 7, true); !errors.Is(err, errs.ErrVersionMismatch) {
		t.Fatal("old connection version must not reactivate the channel", err)
	}
	scheduleProbe := func(version int64) error {
		p := owner
		p.Permission = "platform.command.integrations.test"
		_, err := service.Execute(ctx, command.Command{
			Kind: command.TestConnection, Principal: p,
			Mutation: value.Mutation{IdempotencyKey: "test-inherited", ExpectedVersion: &version},
			Payload:  command.ConnectionInput{Ref: ref},
		})
		return err
	}
	if err := scheduleProbe(8); !errors.Is(err, errs.ErrConflict) {
		t.Fatal("disabled connection accepted a probe", err)
	}
	if err := toggle(member, "member-enable", 8, true); !errors.Is(err, errs.ErrNotFound) {
		t.Fatal("member enable must be denied", err)
	}
	check("DISABLED", false, 8, 0, "CANCELLED")
	for range 2 {
		if err := toggle(owner, "owner-enable", 8, true); err != nil {
			t.Fatal("reactivate inherited connection", err)
		}
		check("NOT_CONNECTED", true, 9, 0, "CANCELLED")
	}
	if err := scheduleProbe(9); err != nil {
		t.Fatal("schedule inherited connection probe", err)
	}
	check("TESTING", true, 10, 0, "CANCELLED")
	tests, err := service.ClaimIntegrationConnectionTests(ctx, worker, "mm-upgrade-worker", 8)
	if err != nil || len(tests) != 1 || tests[0]["connectionRef"] != ref {
		t.Fatalf("expected one probe, got %d: %v", len(tests), err)
	}
	probe := tests[0]
	worker.Permission = "platform.interactions.connection-tests.complete"
	if _, err := service.Execute(ctx, command.Command{
		Kind: command.CompleteConnectionTest, Principal: worker,
		Mutation: value.Mutation{IdempotencyKey: "finish-inherited-probe"},
		Payload: command.IntegrationConnectionTestInput{
			TestRef: probe["testRef"].(string), LeaseRef: probe["leaseRef"].(string),
			Fence: probe["fence"].(string), Generation: probe["generation"].(int64), Success: true,
		},
	}); err != nil {
		t.Fatal("complete inherited connection probe", err)
	}
	check("CONNECTED", true, 11, 0, "CANCELLED")
	restoreInbound := func(actor value.Principal) error {
		version := int64(11)
		actor.Permission = "platform.command.integration-grants.change"
		_, err := service.Execute(ctx, command.Command{
			Kind: command.ChangeIntegrationGrant, Principal: actor,
			Mutation: value.Mutation{IdempotencyKey: "restore-inbound", ExpectedVersion: &version},
			Payload: command.IntegrationGrantInput{
				ConnectionRef: ref, AgentRef: "agent_fixture", CapabilityKey: "mattermost.inbound", Enabled: true, ApprovalPolicy: "NONE",
			},
		})
		return err
	}
	if err := restoreInbound(member); !errors.Is(err, errs.ErrNotFound) {
		t.Fatal("member must not restore inbound grant", err)
	}
	check("CONNECTED", true, 11, 0, "CANCELLED")
	if err := restoreInbound(owner); err != nil {
		t.Fatal("restore inbound grant", err)
	}
	check("CONNECTED", true, 12, 1, "CANCELLED")
	if _, err := service.Execute(ctx, replay); !errors.Is(err, errs.ErrForbidden) {
		t.Fatal("stale listener accessed a receipt after reactivation", err)
	}
	sourceVersion = 12
	if _, err := service.Execute(ctx, replay); !errors.Is(err, errs.ErrForbidden) {
		t.Fatal("stale identity accessed a receipt after reactivation", err)
	}
	worker.Permission = "platform.interactions.deliveries.claim"
	if claims, err := service.ClaimInteractionDeliveries(ctx, worker, "mm-upgrade-worker", 8); err != nil || len(claims) != 0 {
		t.Fatalf("unexpected deliveries after reactivation: %d, %v", len(claims), err)
	}
	check("CONNECTED", true, 12, 1, "CANCELLED")
}

// mattermostRuntimeService uses the disposable database runtime role after schema verification.
// mattermostRuntimeService открывает одноразовую базу от рабочей роли после проверки схемы.
func mattermostRuntimeService(t *testing.T, ctx context.Context, observer *pgx.Conn) *platformservice.Service {
	t.Helper()
	config, err := pgxpool.ParseConfig(observer.Config().ConnString())
	if err != nil {
		t.Fatal("parse disposable runtime configuration")
	}
	config.ConnConfig.User = "control_plane_runtime_g1"
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal("open disposable runtime pool")
	}
	t.Cleanup(pool.Close)
	repository, err := platformpostgres.New(pool, "synthetic", "synthetic", objectstoragetest.New())
	if err != nil {
		t.Fatal("open runtime repository", err)
	}
	service, err := platformservice.New(repository)
	if err != nil {
		t.Fatal("create domain service", err)
	}
	return service
}
