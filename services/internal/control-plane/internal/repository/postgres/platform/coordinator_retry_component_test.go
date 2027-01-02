package platform

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	platformservice "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/query"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// TestCoordinatorRetryComponent drives the published workflow through a real delegation, approved gate,
// ambiguous failure and two racing decisions, then tests the bounded backoff on a separate root.
// TestCoordinatorRetryComponent проводит опубликованный процесс через делегирование, решение,
// неоднозначный сбой и две конкурирующие команды, затем проверяет задержки на отдельном корне.
func TestCoordinatorRetryComponent(t *testing.T) {
	for _, automatic := range []bool{false, true} {
		t.Run(fmt.Sprintf("auto-%t", automatic), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
			defer cancel()
			pool := newIsolatedAssistantComponentPool(t, ctx)
			defer pool.Close()
			r := newSyntheticRuntimeComponentRepository(t, ctx, pool)
			prepareObservedWarmFixture(t, ctx, r)
			testHumanGateLifecycle(t, ctx, r, pool, func(service *platformservice.Service, owner, worker value.Principal, root, gate string) {
				lease := claimComponentExecution(t, ctx, service, worker, root, "after-gate")
				reader := runtimeFilesTestPrincipal(t, ctx, r, "manifest")
				received := func(item map[string]any) string {
					execution := runtimeFilesTestContext(t, item, runtimecontract.FilePurposeRunResult)
					page, err := service.GetExecutionFileManifest(ctx, reader, execution, query.Page{Size: 100})
					if err != nil || len(page.Items) != 1 || page.Total != 1 {
						t.Fatalf("expected one approved file: count=%d error=%v", page.Total, err)
					}
					file := page.Items[0]
					return fmt.Sprintf("%s:%d:%s", file.ArtifactRef, file.Revision, file.Digest)
				}
				originalFile := received(lease)

				user := owner
				user.Permission = "platform.query.runs.node-retry.get"
				for index := 0; index < 3; index++ {
					key := fmt.Sprintf("retry-%d", index)
					node := stringMap(lease, "nodeRef")
					failed := command.CompleteExecutionInput{LeaseRef: stringMap(lease, "leaseRef"), Fence: stringMap(lease, "fence"), Generation: runtimeRevisionMapInt64(lease, "generation"), SafeErrorCode: "PROVIDER_UNAVAILABLE", ResultSummary: "i18n:RUNTIME_PROVIDER_UNAVAILABLE", NativeSession: nativeCheckpointForClaimFixture(lease)}
					if automatic {
						failed.NativeSession = nil
						failed.SafeErrorCode, failed.ResultSummary = "RUNTIME_UNAVAILABLE", "i18n:RUNTIME_MATERIALIZATION_FAILED"
						failed.FailurePhase, failed.EffectState, failed.RetryDisposition = "BEFORE_TURN_SUBMISSION", "NONE", "AUTO_SAFE"
					}
					outcome, err := service.Execute(ctx, command.Command{Kind: command.CompleteExecution, Principal: worker, Mutation: value.Mutation{IdempotencyKey: key + "-failure"}, Payload: failed})
					if err != nil || outcome.Run == nil {
						t.Fatalf("failure capture: %v", err)
					}
					decision, err := service.GetRunNodeRetry(ctx, user, root, node)
					if err != nil {
						t.Fatalf("decision after failure %s: %v", outcome.Run.State, err)
					}
					if automatic {
						if decision.Allowed || decision.EffectState != "NONE" {
							t.Fatalf("unsafe automatic decision: %s %s", decision.FailurePhase, decision.RetryDisposition)
						}
						if index == 2 {
							if decision.RetryDisposition != "BLOCKED" || outcome.Run.State != "FAILED" {
								t.Fatal("attempt budget exceeded")
							}
							return
						}
						if decision.RetryDisposition != "AUTO_SAFE" || outcome.Run.State != "RUNNING" {
							t.Fatalf("automatic decision: %s %s", decision.RetryDisposition, outcome.Run.State)
						}
						blocked, err := service.Execute(ctx, command.Command{Kind: command.ClaimExecution, Principal: worker, Mutation: value.Mutation{IdempotencyKey: key + "-early"}, Payload: command.LeaseInput{WorkloadInstance: "runtime-test", Limit: 1}})
						if err != nil || len(blocked.RuntimeItems) != 0 {
							t.Fatal("backoff missing", err)
						}
						time.Sleep(time.Duration(5<<index) * time.Second)
					} else {
						if !decision.Allowed || decision.RetryDisposition != "REVIEW_REQUIRED" || decision.EffectState != "UNKNOWN" || outcome.Run.State != "FAILED" {
							t.Fatalf("manual decision: %s %s %t", outcome.Run.State, decision.RetryDisposition, decision.Allowed)
						}
						owner.Permission = "platform.command.runs.node.retry"
						retry := func(key string, ver int64, reviewed bool) (command.Result, error) {
							return service.Execute(ctx, command.Command{Kind: command.RetryRunNode, Principal: owner, Mutation: value.Mutation{IdempotencyKey: key, ExpectedVersion: &ver}, Payload: command.RunNodeRetryInput{RunRef: root, NodeRef: node, EffectsReviewed: reviewed}})
						}
						if _, err = retry("retry-stale", decision.NodeVersion+1, true); !errors.Is(err, errs.ErrVersionMismatch) {
							t.Fatal("stale OCC", err)
						}
						if _, err = retry("retry-unconfirmed", decision.NodeVersion, false); !errors.Is(err, errs.ErrInvalid) {
							t.Fatal("unconfirmed retry", err)
						}
						// answer captures just the outcome of an independent competing request.
						// answer фиксирует только исход отдельного конкурирующего запроса.
						type answer struct {
							k   string
							v   command.Result
							err error
						}
						results := make(chan answer, 2)
						for _, k := range []string{"retry-one", "retry-two"} {
							go func() { v, err := retry(k, decision.NodeVersion, true); results <- answer{k, v, err} }()
						}
						winner, loser := <-results, <-results
						if winner.err != nil {
							winner, loser = loser, winner
						}
						if winner.err != nil || !errors.Is(loser.err, errs.ErrConflict) || winner.v.Run == nil || winner.v.Run.State != "RUNNING" {
							t.Fatalf("concurrent results %v %v", winner.err, loser.err)
						}
						replay, err := retry(winner.k, decision.NodeVersion, true)
						if err != nil || replay.Event == nil || winner.v.Event == nil || replay.Event.Ref != winner.v.Event.Ref {
							t.Fatal("receipt mismatch", err)
						}
					}
					_, snapshot, err := service.GetRunGraphSnapshot(ctx, owner, root)
					if err != nil || len(snapshot.Runs) != 2 {
						t.Fatal("retry graph lost its exact root or child", err)
					}
					next := claimComponentExecution(t, ctx, service, worker, root, key+"-new")
					if received(next) != originalFile {
						t.Fatal("approved version changed")
					}
					previousAttempt, newAttempt := 0, 0
					for _, entry := range snapshot.Nodes {
						if entry.Ref == node {
							previousAttempt = int(entry.Attempt)
						}
						if entry.Ref == stringMap(next, "nodeRef") {
							newAttempt = int(entry.Attempt)
						}
					}
					if previousAttempt == 0 || newAttempt != previousAttempt+1 {
						t.Fatal("attempt mismatch")
					}

					for _, field := range []string{"leaseRef", "runtimeRevisionRef", "nodeRef", "turnRef"} {
						if stringMap(next, field) == "" || stringMap(next, field) == stringMap(lease, field) {
							t.Fatal("reused", field)
						}
					}
					for _, field := range []string{"sessionRef", "providerAccountRef"} {
						if stringMap(next, field) == "" || stringMap(next, field) != stringMap(lease, field) {
							t.Fatal("affinity", field)
						}
					}
					if _, err = service.Execute(ctx, command.Command{Kind: command.CompleteExecution, Principal: worker, Mutation: value.Mutation{IdempotencyKey: key + "-old"}, Payload: failed}); err == nil {
						t.Fatal("old lease was accepted")
					}
					if automatic {
						lease = next
						continue
					}
					final := completeClaimedExecution(t, ctx, service, worker, next, key+"-finish", false)
					if final.Run == nil || final.Run.State != "SUCCEEDED" || len(final.Run.GateRefs) != 1 || final.Run.GateRefs[0] != gate {
						t.Fatal("root not completed exactly once")
					}
					counts := map[string]int{}
					for _, edge := range final.Graph.Edges {
						counts[edge.Type]++
					}
					if counts["RETRY_OF"] != 1 || counts["CONTINUES"] != 1 || counts["CALLBACK_TO"] != 1 || len(final.Graph.Nodes) != len(outcome.Graph.Nodes)+1 {
						t.Fatal("duplicate edges or nodes", counts)
					}
					return
				}
			})
		})
	}
}
