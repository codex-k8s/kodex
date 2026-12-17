package platform

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	platformservice "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/jackc/pgx/v5/pgxpool"
)

// assertWorkspaceBindReplay reads the committed writer independently of the lost response.
// Replaying a receipt must not change the graph, audit, event counter, writer or lease.
// assertWorkspaceBindReplay независимо от потерянного ответа проверяет записанного владельцем писателя.
// Повтор квитанции не меняет граф, аудит, счётчик событий, писателя и аренду.
func assertWorkspaceBindReplay(t *testing.T, ctx context.Context, service *platformservice.Service, pool *pgxpool.Pool, runRef string,
	observer, worker, owner value.Principal, input command.WorkspaceObservationInput, firstAck string,
) {
	t.Helper()
	const key = "workspace-owner-bind"
	snapshot := func(t *testing.T, receiptKey string) string {
		t.Helper()
		var raw string
		if err := pool.QueryRow(ctx, queryWorkspaceClaimContentionState, runRef, receiptKey).Scan(&raw); err != nil {
			t.Fatal("read durable writer state", err)
		}
		return raw
	}
	before := snapshot(t, key)
	var facts struct {
		Receipts, Leases, Revisions int
		Workspace                   struct {
			State      string
			Generation int64
			Released   bool
		}
	}
	if err := json.Unmarshal([]byte(before), &facts); err != nil || facts.Receipts != 1 || facts.Leases != 1 || facts.Revisions != 1 ||
		facts.Workspace.State != "WRITING" || facts.Workspace.Generation != input.WorkspaceGeneration || facts.Workspace.Released {
		t.Fatalf("unexpected committed writer facts: %+v, %v", facts, err)
	}
	for _, test := range []struct {
		name   string
		actor  value.Principal
		key    string
		change func(*command.WorkspaceObservationInput)
		want   error
	}{
		{"lost_response", observer, key, nil, nil},
		{"claim_permission", worker, key, nil, errs.ErrForbidden},
		{"owner_permission", owner, key, nil, errs.ErrForbidden},
		{"wrong_fence", observer, key, func(p *command.WorkspaceObservationInput) { p.Fence = strings.Repeat("a", len(p.Fence)) }, errs.ErrForbidden},
		{"wrong_lease_generation", observer, key, func(p *command.WorkspaceObservationInput) { p.Generation++ }, errs.ErrForbidden},
		{"wrong_generation", observer, key, func(p *command.WorkspaceObservationInput) { p.WorkspaceGeneration++ }, errs.ErrForbidden},
		{"wrong_revision", observer, key, func(p *command.WorkspaceObservationInput) { p.RuntimeRevisionDigest = strings.Repeat("a", 64) }, errs.ErrForbidden},
		{"different_pvc", observer, key, func(p *command.WorkspaceObservationInput) { p.PVCUID = p.PodUID }, errs.ErrForbidden},
		{"same_key_new_pod", observer, key, func(p *command.WorkspaceObservationInput) { p.PodUID = p.PVCUID }, errs.ErrIdempotencyReuse},
		{"same_key_new_binding", observer, key, func(p *command.WorkspaceObservationInput) { p.ExecutionBindingDigest = strings.Repeat("d", 64) }, errs.ErrIdempotencyReuse},
		{"different_pod", observer, "workspace-bind-new-pod", func(p *command.WorkspaceObservationInput) { p.PodUID = p.PVCUID }, errs.ErrConflict},
		{"different_binding", observer, "workspace-bind-new-binding", func(p *command.WorkspaceObservationInput) { p.ExecutionBindingDigest = strings.Repeat("d", 64) }, errs.ErrConflict},
		{"after_rejections", observer, key, nil, nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			current := snapshot(t, test.key)
			candidate := input
			if test.change != nil {
				test.change(&candidate)
			}
			result, err := service.Execute(ctx, command.Command{Kind: command.ObserveWorkspace, Principal: test.actor,
				Mutation: value.Mutation{IdempotencyKey: test.key}, Payload: candidate})
			if !errors.Is(err, test.want) {
				t.Fatalf("BIND error %v, want %v", err, test.want)
			}
			if test.want == nil {
				if result.Runtime["workspaceWriterAck"] != firstAck || result.Runtime["workspaceCommittedPhase"] != runtimecontract.WorkspaceObserveBind ||
					result.Runtime["workspaceCurrentTuple"] != true || result.Runtime["workspaceWriterReleased"] != false || result.Runtime["workspaceStorageState"] != "WRITING" {
					t.Fatal("BIND replay lost the original acknowledgement or its live custody")
				}
			} else if len(result.Runtime) != 0 {
				t.Fatal("rejected BIND exposed a writer acknowledgement")
			}
			if current != snapshot(t, test.key) || before != snapshot(t, key) {
				t.Fatal("BIND replay changed graph, sequence, audit, lease, writer or receipt")
			}
		})
	}
}
