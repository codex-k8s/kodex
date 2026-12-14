package platform

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// testSessionArchiveObjectDeletionBudget exhausts a real owner task and verifies that the next sweep neither replaces it nor reports the object deleted.
// testSessionArchiveObjectDeletionBudget исчерпывает попытки реального owner task и проверяет, что следующий проход не создаёт замену и не отмечает объект удалённым.
func testSessionArchiveObjectDeletionBudget(t *testing.T, ctx context.Context, pool *pgxpool.Pool, archiveRef string) {
	t.Helper()
	// Этот контур откатывает намеренно неудавшиеся попытки до штатного завершения внешнего lifecycle-теста.
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, "UPDATE control_plane.session_archives SET retention_until = clock_timestamp() - interval '1 second' WHERE ref = $1", archiveRef); err != nil {
		t.Fatal("allow the retained archive to reach GC in this fixture", err)
	}
	materializerArgs := pgx.StrictNamedArgs{
		"idle_seconds":      int64(sessionArchiveIdleAfter / time.Second),
		"retention_seconds": int64(sessionArchiveRetention / time.Second),
		"maximum_attempts":  1,
	}
	if _, err := tx.Exec(ctx, querySessionArchiveMaterializeTasks, materializerArgs); err != nil {
		t.Fatal("materialize the eligible archive deletion", err)
	}
	var taskID, objectKey string
	if err := tx.QueryRow(ctx, `SELECT task.id::text, task.object_key
		FROM control_plane.session_archive_tasks task JOIN control_plane.session_archives archive ON archive.id = task.archive_id
		WHERE archive.ref = $1 AND task.kind = 'DELETE_OBJECT' AND task.state = 'READY'`, archiveRef).Scan(&taskID, &objectKey); err != nil {
		t.Fatal("read the owner-created exact deletion task", err)
	}
	var attempt int32
	var generation int64
	if err := tx.QueryRow(ctx, querySessionArchiveClaimTask, pgx.StrictNamedArgs{
		"task_id": taskID, "object_key": objectKey, "input_digest": strings.Repeat("a", 64),
		"workload_instance": "gc-budget-component", "lease_ref": "lea_gc_budget_fixture",
		"fence_digest": strings.Repeat("b", 64), "lease_expires_at": time.Now().Add(time.Minute),
	}).Scan(&attempt, &generation); err != nil || attempt != 1 || generation != 1 {
		t.Fatal("claim the deletion with one allowed attempt", err)
	}
	var taskRef, state string
	var retry bool
	if err := tx.QueryRow(ctx, querySessionArchiveFailTask, pgx.StrictNamedArgs{
		"task_id": taskID, "safe_error_code": "SESSION_ARCHIVE_OBJECT_DELETE_FAILED", "maximum_attempts": 1,
	}).Scan(&taskRef, &state, &retry); err != nil || state != "DEAD_LETTER" || retry {
		t.Fatal("exhaust the exact deletion task", err)
	}
	if _, err := tx.Exec(ctx, querySessionArchiveMaterializeTasks, materializerArgs); err != nil {
		t.Fatal("recheck the eligible archive after a terminal deletion", err)
	}
	var total, terminal int
	var lifecycle string
	if err := tx.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE task.ref = $2 AND task.state = 'DEAD_LETTER'), archive.lifecycle_state
		FROM control_plane.session_archives archive JOIN control_plane.session_archive_tasks task ON task.archive_id = archive.id
		WHERE archive.ref = $1 AND task.kind = 'DELETE_OBJECT' GROUP BY archive.lifecycle_state`, archiveRef, taskRef).
		Scan(&total, &terminal, &lifecycle); err != nil || total != 1 || terminal != 1 || lifecycle != "SUPERSEDED" {
		t.Fatalf("the sweep reset the exact deletion budget or claimed a physical effect: tasks=%d terminal=%d archive=%s err=%v", total, terminal, lifecycle, err)
	}
}

// testSessionArchiveGCReceiptAdmission verifies that unsafe historical receipts never produce new GC tasks.
// A valid system archive keeps its original key when its owner promotes the session to a project.
// testSessionArchiveGCReceiptAdmission проверяет, что неподходящие исторические квитанции не создают заданий GC.
// При переносе системной сессии в проект прежний ключ допустимой квитанции сохраняется.
func testSessionArchiveGCReceiptAdmission(t *testing.T, ctx context.Context, pool *pgxpool.Pool, archiveRef string) {
	t.Helper()
	for _, fixture := range []struct {
		name, version, pathScope string
		want                     int
	}{
		{name: "empty version", pathScope: "_system"},
		{name: "null version", version: "NuLl", pathScope: "_system"},
		{name: "invalid version", version: "version\nvalue", pathScope: "_system"},
		{name: "foreign object path", version: "real-version", pathScope: "foreign-project"},
		{name: "retained system object path", version: "real-version", pathScope: "_system", want: 1},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			tx, err := pool.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = tx.Rollback(ctx) }()
			var id string
			if err := tx.QueryRow(ctx, `WITH source AS (
			    SELECT archive.*, content_generation + 10 AS generation,
			           regexp_replace(source_relative_path, '/g[0-9]+/', '/g' || (content_generation + 10)::text || '/') AS path
			    FROM control_plane.session_archives archive WHERE ref = $1
			)
			INSERT INTO control_plane.session_archives (
			    ref, organization_id, project_id, session_id, provider_account_id, runtime_revision_id,
			    native_session_id, native_checkpoint, content_generation, format_version,
			    source_relative_path, source_sha256, source_size_bytes, object_key, object_version,
			    object_etag, object_digest, object_size_bytes, lifecycle_state, retention_until
			)
			SELECT 'sar_historical_gc_fixture', source.organization_id, source.project_id, source.session_id, source.provider_account_id, source.runtime_revision_id,
			       source.native_session_id, jsonb_set(jsonb_set(source.native_checkpoint, '{generation}', to_jsonb(source.generation)), '{relative_path}', to_jsonb(source.path)),
			       source.generation, source.format_version, source.path, source.source_sha256, source.source_size_bytes,
			       format('session-archive/v3/%s/%s/%s/g%s/sat_historical_gc_fixture-a1.tar', organization.ref, $3::text, session.ref, source.generation),
			       $2::text, source.object_etag, source.object_digest, source.object_size_bytes, 'SUPERSEDED', clock_timestamp() - interval '1 minute'
			FROM source JOIN control_plane.organizations organization ON organization.id = source.organization_id
			JOIN control_plane.sessions session ON session.id = source.session_id
			RETURNING id::text`, archiveRef, fixture.version, fixture.pathScope).Scan(&id); err != nil {
				t.Fatalf("insert historical receipt fixture: %v", err)
			}
			if _, err := tx.Exec(ctx, querySessionArchiveMaterializeTasks, pgx.StrictNamedArgs{
				"idle_seconds":      int64(sessionArchiveIdleAfter / time.Second),
				"retention_seconds": int64(sessionArchiveRetention / time.Second),
				"maximum_attempts":  sessionArchiveMaxAttempts,
			}); err != nil {
				t.Fatalf("materialize archive GC: %v", err)
			}
			var got int
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM control_plane.session_archive_tasks
				WHERE archive_id = $1::uuid AND kind = 'DELETE_OBJECT'`, id).Scan(&got); err != nil || got != fixture.want {
				t.Fatalf("GC tasks = %d, want %d, err=%v", got, fixture.want, err)
			}
		})
	}
}
