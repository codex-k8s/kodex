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
