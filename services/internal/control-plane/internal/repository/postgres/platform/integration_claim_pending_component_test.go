package platform

import (
	_ "embed"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

// pendingInvocationFixture models one queue row without fabricating a full invocation or changing its state.
// pendingInvocationFixture моделирует строку очереди без создания полного вызова и изменения его состояния.
//
//go:embed testdata/sql/integration_claim_pending_row.sql
var pendingInvocationFixture string

// TestIntegrationClaimPendingComponent checks the polling shortcut on both sides of the recovery budget.
// TestIntegrationClaimPendingComponent проверяет быстрый опрос до и после исчерпания числа сверок.
func TestIntegrationClaimPendingComponent(t *testing.T) {
	ctx := t.Context()
	pool, err := pgxpool.New(ctx, isolatedAssistantComponentDSN(t))
	if err != nil {
		t.Fatal("open isolated integration database")
	}
	defer pool.Close()
	query := strings.Replace(queryIntegrationClaimPending, "control_plane.integration_invocations", pendingInvocationFixture, 1)
	for _, test := range []struct {
		state, operation  string
		generation        int
		receipt, expected bool
	}{
		{"READY", "jira.issue.create", 4, false, true},
		{"UNKNOWN_OUTCOME", "jira.issue.create", 3, false, true},
		{"UNKNOWN_OUTCOME", "jira.issue.create", 4, false, false},
		{"UNKNOWN_OUTCOME", "gitlab.git.propose", 4, false, false},
		{"UNKNOWN_OUTCOME", "synthetic.journal.write", 7, false, true},
		{"UNKNOWN_OUTCOME", "ssh.compose.deploy", 7, false, true},
		{"UNKNOWN_OUTCOME", "ssh.compose.deploy", 7, true, false},
		{"SUCCEEDED", "jira.issue.create", 1, false, false},
	} {
		var pending bool
		if err := pool.QueryRow(ctx, query, "00000000-0000-4000-8000-000000000001", test.state, test.operation, test.generation, test.receipt).Scan(&pending); err != nil || pending != test.expected {
			t.Fatalf("pending check %v returned %v: %v", test, pending, err)
		}
	}
}
