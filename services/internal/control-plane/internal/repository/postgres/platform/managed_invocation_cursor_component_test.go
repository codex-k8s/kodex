package platform

import (
	"context"
	_ "embed"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// queryManagedInvocationTestCursors observes row versions without acquiring a queue lock.
// queryManagedInvocationTestCursors читает версии строк без блокировки очередей.
//
//go:embed testdata/sql/managed_invocation_test__cursors.sql
var queryManagedInvocationTestCursors string

// TestManagedInvocationCursorComponent keeps one gateway transaction open while two peers poll
// both queues. The available queue must wrap even when the other cursor cannot be locked.
// TestManagedInvocationCursorComponent удерживает транзакцию шлюза, пока две реплики опрашивают
// обе очереди. Свободная очередь должна вернуться к началу даже при занятом соседнем курсоре.
func TestManagedInvocationCursorComponent(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	config, err := pgxpool.ParseConfig(isolatedAssistantComponentDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	config.ConnConfig.Tracer = integrationClaimInterleave{}
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	repository := newSyntheticRuntimeComponentRepository(t, ctx, pool)
	if err := repository.ConfigureKubernetesOperator(kubernetesOperatorComponentFixture(t)); err != nil {
		t.Fatal(err)
	}
	if err := repository.RegisterKubernetesOperator(ctx); err != nil {
		t.Fatal(err)
	}
	if err := repository.ConfigureSSHIdentitySetup(value.SSHIdentityUploadEndpoint{Origin: "https://ssh-upload.example.invalid", TLSServerName: "ssh-upload.example.invalid"}); err != nil {
		t.Fatal(err)
	}
	_, _, gateway := resolveIntegrationEffectTestPrincipals(t, ctx, repository)
	principal, err := repository.ResolvePrincipal(ctx, gateway)
	if err != nil {
		t.Fatal(err)
	}
	current, err := repository.resolveScope(ctx, principal)
	if err != nil {
		t.Fatal(err)
	}
	args := pgx.StrictNamedArgs{"organization_id": current.organizationID}
	capacity := value.IntegrationInvocationDeliveryCapacity{Kubernetes: 1, SSH: 1}
	poll := func(ctx context.Context, instance string) error {
		claims, err := repository.ClaimIntegrationInvocationsWithCapacity(ctx, principal, instance, 2, capacity)
		if len(claims) != 0 {
			t.Errorf("idle gateway received %d claims", len(claims))
		}
		return err
	}
	read := func() [4]string {
		t.Helper()
		var state [4]string
		if err := pool.QueryRow(ctx, queryManagedInvocationTestCursors, args).Scan(&state[0], &state[1], &state[2], &state[3]); err != nil {
			t.Fatal(err)
		}
		return state
	}
	if err := poll(ctx, "cursor-first"); err != nil {
		t.Fatal("initialize both cursors", err)
	}
	initial := read()
	if err := poll(ctx, "cursor-idle"); err != nil {
		t.Fatal(err)
	}
	if read() != initial {
		t.Error("idle poll rewrote cursor rows")
	}
	for i, lock := range []string{queryKubernetesInvocationCursor, querySSHInvocationCursor} {
		for _, advance := range []string{queryKubernetesInvocationCursorAdvance, querySSHInvocationCursorAdvance} {
			if _, err := pool.Exec(ctx, advance, pgx.StrictNamedArgs{"organization_id": current.organizationID, "after_created_at": time.Now().UTC(), "after_ref": "cursor-last"}); err != nil {
				t.Fatal(err)
			}
		}
		before := read()
		tx, err := pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.Serializable})
		if err != nil {
			t.Fatal(err)
		}
		var at time.Time
		var ref string
		err = tx.QueryRow(ctx, lock, args).Scan(&at, &ref)
		if err != nil || ref != "cursor-last" {
			_ = tx.Rollback(ctx)
			t.Fatal("lock cursor", err)
		}
		bounded, stop := context.WithTimeout(ctx, 3*time.Second)
		done := make(chan error, 2)
		for _, name := range []string{"cursor-peer-a", "cursor-peer-b"} {
			go func() { done <- poll(bounded, name) }()
		}
		first, second := <-done, <-done
		stop()
		rollbackErr := tx.Rollback(ctx)
		if first != nil || second != nil || rollbackErr != nil {
			t.Fatalf("queue %d: peers stalled or failed: %v / %v / %v", i, first, second, rollbackErr)
		}
		during := read()
		if during[i] != before[i] || during[2+i] != "cursor-last" || during[3-i] != "" {
			t.Fatal("peer changed held cursor or skipped available queue", i)
		}
		if err := poll(ctx, "cursor-resumed"); err != nil {
			t.Fatal(err)
		}
		after := read()
		if after[2] != "" || after[3] != "" || during[1-i] != after[1-i] {
			t.Fatal("released queue did not wrap independently", i)
		}
	}

	// Commit after the snapshot is fixed by the operator read, before the queue lock.
	// Изменяем позицию после получения снимка при чтении оператора, до блокировки очереди.
	for i, query := range []string{queryKubernetesInvocationCursor, querySSHInvocationCursor} {
		race := &integrationClaimRace{query: query, win: func() {
			advance := []string{queryKubernetesInvocationCursorAdvance, querySSHInvocationCursorAdvance}[i]
			if _, err := pool.Exec(ctx, advance, pgx.StrictNamedArgs{"organization_id": current.organizationID, "after_created_at": time.Now().UTC(), "after_ref": "cursor-peer"}); err != nil {
				t.Fatal(err)
			}
		}}
		losing := context.WithValue(ctx, integrationClaimInterleave{}, race)
		if i == 0 {
			dedicated := principal
			dedicated.Permission = "platform.runtime.kubernetes.claim"
			claims, err := repository.ClaimManagedKubernetesInvocations(losing, dedicated, "cursor-retry", 1)
			if err != nil || len(claims) != 0 {
				t.Fatal("dedicated queue did not recover", err)
			}
		} else if err := poll(losing, "cursor-retry"); err != nil {
			t.Fatal("mixed queues did not recover", err)
		}
		if race.win != nil || race.conflicts != 1 || read()[2+i] != "" {
			t.Fatal("expected one conflict and a fresh scan", i, race.conflicts)
		}
	}
}
