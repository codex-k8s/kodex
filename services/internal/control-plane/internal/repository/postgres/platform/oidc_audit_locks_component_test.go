package platform

import (
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// TestOIDCAuthorityLocksAllowConcurrentAuditComponent holds both production identity locks while a separate owner transaction commits audit.
// It verifies that competing identity writers and key-changing writes still conflict with the held locks.
// TestOIDCAuthorityLocksAllowConcurrentAuditComponent удерживает обе штатные блокировки OIDC, пока отдельная транзакция фиксирует аудит.
// Проверка подтверждает конфликт конкурирующих изменений полномочий и ключей с удерживаемыми блокировками.
func TestOIDCAuthorityLocksAllowConcurrentAuditComponent(t *testing.T) {
	repository, pool, identity := standardOIDCSessionFixture(t)
	ctx := t.Context()
	owner, err := repository.ResolveStandardOIDCIdentity(ctx, identity)
	if err != nil {
		t.Fatalf("resolve synthetic owner: %v", err)
	}
	identityTx, err := pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.Serializable})
	if err != nil {
		t.Fatalf("begin identity transaction: %v", err)
	}
	defer identityTx.Rollback(ctx)
	var organizationID, tenant, claim string
	var organizationVersion uint64
	if err := identityTx.QueryRow(ctx, queryLockInstallationOwnerClaim).Scan(&organizationID, &organizationVersion, &tenant, &claim); err != nil {
		t.Fatalf("lock installation owner claim: %v", err)
	}
	if organizationID != owner.OrganizationID || claim != "CLAIMED" {
		t.Fatalf("wrong installation identity lock: claim=%q", claim)
	}
	var locked int
	if err := identityTx.QueryRow(ctx, queryAccessSyncLockSubject, pgx.StrictNamedArgs{
		"organization_id": organizationID, "subject_id": owner.ActorID,
	}).Scan(&locked); err != nil || locked != 1 {
		t.Fatalf("lock identity subject: value=%d error=%v", locked, err)
	}

	auditTx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin concurrent audit transaction: %v", err)
	}
	defer auditTx.Rollback(ctx)
	if _, err := auditTx.Exec(ctx, `SET LOCAL lock_timeout = '500ms'`); err != nil {
		t.Fatal(err)
	}
	auditRef, err := newRef("aud")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := auditTx.Exec(ctx, queryCommandsExecuteInsertAuditEventsRefProjectIdAction,
		auditRef, organizationID, nil, owner.ActorID, "synthetic.audit.write", "SYNTHETIC", "synthetic_resource",
		"Synthetic concurrent audit", "synthetic-audit-locks"); err != nil {
		t.Fatalf("OIDC locks blocked audit foreign-key checks: %v", err)
	}
	if err := auditTx.Commit(ctx); err != nil {
		t.Fatalf("commit while the OIDC locks are held: %v", err)
	}

	for _, candidate := range []struct {
		name, query, id string
	}{
		{"organization writer", `SELECT 1 FROM control_plane.organizations WHERE id=$1::uuid FOR NO KEY UPDATE NOWAIT`, organizationID},
		{"owner claim writer", `SELECT 1 FROM control_plane.owner_claim_contracts WHERE organization_id=$1::uuid FOR NO KEY UPDATE NOWAIT`, organizationID},
		{"subject writer", `SELECT 1 FROM control_plane.subjects WHERE id=$1::uuid FOR NO KEY UPDATE NOWAIT`, owner.ActorID},
		{"subject key writer", `SELECT 1 FROM control_plane.subjects WHERE id=$1::uuid FOR UPDATE NOWAIT`, owner.ActorID},
	} {
		t.Run(candidate.name, func(t *testing.T) {
			var value int
			err := pool.QueryRow(ctx, candidate.query, candidate.id).Scan(&value)
			var lockErr *pgconn.PgError
			if !errors.As(err, &lockErr) || lockErr.Code != "55P03" {
				t.Fatalf("competing writer was not excluded: %v", err)
			}
		})
	}
}
