package platform

import (
	"context"
	_ "embed"
	"sync/atomic"
	"testing"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// querySSHExecutionTestTouchRoot changes only the test run's tuple version so that event publication encounters a real concurrent update.
// querySSHExecutionTestTouchRoot меняет только версию строки тестового запуска для воспроизведения конфликта при публикации события.
//
//go:embed testdata/sql/ssh_execution_test__touch_root.sql
var querySSHExecutionTestTouchRoot string

// sshPublicationTrace commits one independent update after the owner has acquired its snapshot and counts aborted transactions.
// sshPublicationTrace фиксирует независимое обновление после получения снимка владельцем и считает прерванные транзакции.
type sshPublicationTrace struct {
	pool                 *pgxpool.Pool
	organization, root   string
	snapshots, conflicts atomic.Int32
	changed              atomic.Bool
}

// TraceQueryStart tags only the fixed lookup without retaining private arguments.
// TraceQueryStart отмечает только заданный запрос без сохранения закрытых параметров.
func (tr *sshPublicationTrace) TraceQueryStart(ctx context.Context, _ *pgx.Conn, q pgx.TraceQueryStartData) context.Context {
	return context.WithValue(ctx, tr, q.SQL == querySSHExecutionRead)
}

// TraceQueryEnd uses a separate pool after a successful lookup, never overriding query results or delaying unrelated queries.
// TraceQueryEnd после успешного поиска использует отдельный пул без подмены результатов или задержки посторонних запросов.
func (tr *sshPublicationTrace) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, q pgx.TraceQueryEndData) {
	if serializableTransactionConflict(q.Err) {
		tr.conflicts.Add(1)
	}
	if q.Err != nil || ctx.Value(tr) != true || tr.snapshots.Add(1) != 1 {
		return
	}
	tag, err := tr.pool.Exec(ctx, querySSHExecutionTestTouchRoot, tr.organization, tr.root)
	tr.changed.Store(err == nil && tag.RowsAffected() == 1)
}

// completeSSHWithConcurrentRunUpdate forces a conflict after the single dispatch and verifies that the final observation publishes exactly one receipt.
// completeSSHWithConcurrentRunUpdate вызывает конфликт после единственной отправки и проверяет, что наблюдение публикует ровно одну квитанцию.
func completeSSHWithConcurrentRunUpdate(t *testing.T, f *sshSetupNativeFixture, root string, broker value.Principal, input command.SSHExecutionComplete) entity.SSHExecutionReceipt {
	t.Helper()
	current, err := f.repository.resolveScope(f.ctx, f.owner)
	if err != nil {
		t.Fatal(err)
	}
	tr := &sshPublicationTrace{pool: f.pool, organization: current.organizationID, root: root}
	cfg := f.pool.Config()
	cfg.ConnConfig.Tracer = tr
	pool, err := pgxpool.NewWithConfig(f.ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	repo := *f.repository
	repo.pool = pool
	receipt, err := repo.CompleteSSHExecution(f.ctx, broker, input)
	if err != nil || !tr.changed.Load() || tr.conflicts.Load() != 1 || tr.snapshots.Load() != 2 {
		t.Fatalf("SSH publication: changed=%t conflicts=%d snapshots=%d err=%v", tr.changed.Load(), tr.conflicts.Load(), tr.snapshots.Load(), err)
	}
	var state, summary string
	var count int
	if err := f.pool.QueryRow(f.ctx, querySSHExecutionTestPublication, current.organizationID, input.Binding.InvocationRef).Scan(&state, &summary, &count); err != nil || state != "SUCCEEDED" || count != 1 || summary != string(input.Observation.Result) {
		t.Fatal("expected one durable SSH result after the conflict", err)
	}
	return receipt
}
