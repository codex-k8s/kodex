package platform

import (
	_ "embed"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	port "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/jackc/pgx/v5"
)

// queryWorkflowGateExecutionProof observes exact execution/gate states and immutable clock anchors without preparing business rows.
// queryWorkflowGateExecutionProof читает exact execution/gate states и clock anchors без подготовки business rows.
//
//go:embed testdata/sql/workflow_gate_execution_proof.sql
var queryWorkflowGateExecutionProof string

// workflowGateExecutionProof preserves only bounded owner state, counters and clock anchors for the isolation regression.
// workflowGateExecutionProof сохраняет только bounded state/counters и clock anchors для isolation regression.
type workflowGateExecutionProof struct {
	root, physical, node, lease, rootDeadline, physicalDeadline string
	rootClock, physicalClock                                    time.Time
	ownOpen, allOpen, invocations, receipts, models             int64
}

// readWorkflowGateExecutionProof binds its SELECT to exact native node/lease refs and never logs their values.
// readWorkflowGateExecutionProof связывает SELECT с exact native node/lease refs и не логирует их значения.
func readWorkflowGateExecutionProof(t *testing.T, f *workflowRecoveryRegression, lease map[string]any) workflowGateExecutionProof {
	t.Helper()
	var p workflowGateExecutionProof
	if err := f.pool.QueryRow(f.ctx, queryWorkflowGateExecutionProof, pgx.StrictNamedArgs{"node_ref": stringMap(lease, "nodeRef"), "lease_ref": stringMap(lease, "leaseRef")}).Scan(&p.root, &p.physical, &p.node, &p.lease, &p.rootClock, &p.physicalClock, &p.ownOpen, &p.allOpen, &p.invocations, &p.receipts, &p.models, &p.rootDeadline, &p.physicalDeadline); err != nil {
		t.Fatal("read native gate isolation proof", completionOutcomeClass(err))
	}
	return p
}

// runWorkflowGateIsolationScenario exercises real renewal, expiry, independent reclaim and owner decisions.
// Each approved worker runs once after expiry. Only the two durable receipts release the model claim.
// runWorkflowGateIsolationScenario проверяет продление, истечение, возврат независимого шага и решения владельца.
// Каждый одобренный исполнитель работает один раз после истечения аренды. Модель получает аренду после двух устойчивых квитанций.
func runWorkflowGateIsolationScenario(t *testing.T, f *workflowRecoveryRegression, gated, independent map[string]any, invocation map[string]any, bundle *repositoryBundleFixture) {
	t.Helper()
	ownerGate, err := f.service.GetOwnerGate(f.ctx, f.owner, stringMap(invocation, "gateRef"))
	if err != nil {
		t.Fatal("read PR owner gate")
	}
	bundleGate, err := f.service.GetOwnerGate(f.ctx, f.owner, bundle.proposal.GateRef)
	if err != nil {
		t.Fatal("read bundle owner gate")
	}
	a, b := readWorkflowGateExecutionProof(t, f, independent), readWorkflowGateExecutionProof(t, f, gated)
	if a.root != "WAITING_HUMAN" || a.physical != "RUNNING" || b.physical != "RUNNING" || a.node != "RUNNING" || b.node != "RUNNING" || a.ownOpen != 0 || b.ownOpen != 2 || a.allOpen != 2 || a.models != 2 {
		t.Fatal("owner gate globally paused an independent physical execution")
	}
	gateway := resolvedTestPrincipal(t, f.ctx, f.repository, port.ProofPrincipalInput{ExternalActorID: "kodex-system-subject", ExternalTenantID: "kodex-installation", CallerWorkload: "integration-gateway", Operation: "platform.runtime.integrations.claim"}, "integration-gateway")
	if work, err := f.service.ClaimIntegrationInvocations(f.ctx, gateway, "isolation-before-decisions", 2); err != nil || len(work) != 0 {
		t.Fatal("OPEN owner gate admitted provider work")
	}
	for index, lease := range []map[string]any{gated, independent} {
		result, err := f.service.Execute(f.ctx, command.Command{Kind: command.RenewExecution, Principal: f.worker, Mutation: value.Mutation{IdempotencyKey: []string{"isolation-renew-gated", "isolation-renew-independent"}[index]}, Payload: command.LeaseInput{LeaseRef: stringMap(lease, "leaseRef"), Fence: stringMap(lease, "fence"), Generation: runtimeRevisionMapInt64(lease, "generation")}})
		if err != nil {
			t.Fatal("live lease renew failed while another owner gate was OPEN", completionOutcomeClass(err))
		}
		if stringMap(result.Runtime, "leaseRef") != stringMap(lease, "leaseRef") {
			t.Fatal("renew changed the workflow execution lease")
		}
	}
	afterRenew := readWorkflowGateExecutionProof(t, f, independent)
	if afterRenew.rootClock != a.rootClock || afterRenew.physicalClock != a.physicalClock || afterRenew.rootDeadline != a.rootDeadline || afterRenew.physicalDeadline != a.physicalDeadline {
		t.Fatal("gate or renew reset the workflow clock")
	}
	f.stopExpiredWorkflowWriters("isolation-expired-writers", gated, independent)
	claims := f.claims("isolation-expired-independent")
	if len(claims) != 1 || stringMap(claims[0], "nodeRef") != stringMap(independent, "nodeRef") || stringMap(claims[0], "runtimeRevisionRef") == stringMap(independent, "runtimeRevisionRef") {
		after := readWorkflowGateExecutionProof(t, f, independent)
		t.Fatalf("sibling OPEN gate prevented exact independent expiry/reclaim: claims=%d root=%s physical=%s node=%s lease=%s ownOpen=%d allOpen=%d models=%d", len(claims), after.root, after.physical, after.node, after.lease, after.ownOpen, after.allOpen, after.models)
	}
	freshIndependent := claims[0]
	bAfter := readWorkflowGateExecutionProof(t, f, gated)
	if bAfter.root != "WAITING_HUMAN" || bAfter.lease != "EXPIRED" || bAfter.node != "QUEUED" || bAfter.ownOpen != 2 || bAfter.invocations != 2 || bAfter.receipts != 0 || bAfter.models != 1 {
		t.Fatal("expired own-gated execution was claimed or lost its durable queue")
	}
	for _, old := range []entity.OwnerGate{ownerGate, bundleGate} {
		current, err := f.service.GetOwnerGate(f.ctx, f.owner, old.Ref)
		if err != nil || current.State != "OPEN" || current.Version != old.Version {
			t.Fatal("model reclaim resolved or changed an owner gate")
		}
	}
	bundle.noObjectEffects()
	f.execute(command.CompleteExecution, "isolation-independent-complete", nil, withCompletionFiles(command.CompleteExecutionInput{NativeSession: nativeCheckpointForClaimFixture(freshIndependent), LeaseRef: stringMap(freshIndependent, "leaseRef"), Fence: stringMap(freshIndependent, "fence"), Generation: runtimeRevisionMapInt64(freshIndependent, "generation"), Success: true, Usage: turnUsageFixture(), ResultSummary: `{"schema":"kodex.workflow-result.v1","results":[{"key":"report","source":{"kind":"CURRENT_COMPLETION"}}]}`}, []completionFileFixture{workflowCaptureProgressArtifact("independent.md", []byte("Независимый результат при двух OPEN Gates.\n"))}))
	// Независимая ветвь записала собственный артефакт в общее тестовое хранилище.
	bundle.initialPuts = bundle.store.puts
	f.execute(command.ResolveOwnerGate, "isolation-approve-one", &ownerGate.Version, command.GateResolutionInput{GateRef: ownerGate.Ref, Decision: "APPROVE"})
	if claims := f.claims("isolation-one-own-gate-left"); len(claims) != 0 {
		t.Fatal("one remaining own OPEN gate admitted a fresh model")
	}
	stillOpen, err := f.service.GetOwnerGate(f.ctx, f.owner, bundleGate.Ref)
	if err != nil || stillOpen.State != "OPEN" || stillOpen.Version != bundleGate.Version {
		t.Fatal("resolving another gate changed the bundle decision")
	}
	f.execute(command.ResolveOwnerGate, "isolation-approve-second", &bundleGate.Version, command.GateResolutionInput{GateRef: bundleGate.Ref, Decision: "APPROVE"})
	if claims := f.claims("isolation-after-own-decisions"); len(claims) != 0 {
		t.Fatal("approved but unsettled effects admitted a model for their own native session")
	}
	current := readWorkflowGateExecutionProof(t, f, gated)
	if current.root != "RUNNING" || current.physical != "RUNNING" || current.node != "QUEUED" || current.lease != "EXPIRED" ||
		current.ownOpen != 0 || current.models != 0 || current.invocations != 2 || current.receipts != 0 ||
		current.rootClock != b.rootClock || current.physicalClock != b.physicalClock || current.rootDeadline != b.rootDeadline || current.physicalDeadline != b.physicalDeadline {
		t.Fatal("own decisions lost the queued node, changed its clock, or duplicated an effect")
	}
	approved, err := f.service.ClaimIntegrationInvocations(f.ctx, gateway, "isolation-approved-after-expired-origin", 2)
	if err != nil || len(approved) != 1 || stringMap(approved[0], "invocationRef") != stringMap(invocation, "invocationRef") || stringMap(approved[0], "workMode") != "EXECUTE" {
		t.Fatalf("exact approved effect is not claimable after origin expiry: claims=%d error=%s", len(approved), completionOutcomeClass(err))
	}
	if duplicate, err := f.service.ClaimIntegrationInvocations(f.ctx, gateway, "isolation-approved-duplicate", 2); err != nil || len(duplicate) != 0 {
		t.Fatal("running effect issued a second worker lease")
	}
	if claims := f.claims("isolation-known-effect-not-yet-recorded"); len(claims) != 0 {
		t.Fatal("claimed external effect admitted a model before receipt")
	}
	summary := `{"number":7,"state":"open","sha":"` + strings.Repeat("a", 40) + `","draft":false}`
	work := approved[0]
	_, err = f.service.Execute(f.ctx, command.Command{
		Kind: command.CompleteIntegrationInvocation, Principal: gateway, Mutation: value.Mutation{IdempotencyKey: "isolation-approved-receipt"},
		Payload: command.IntegrationInvocationInput{
			InvocationRef: stringMap(work, "invocationRef"), LeaseRef: stringMap(work, "leaseRef"), Fence: stringMap(work, "fence"),
			Generation: runtimeRevisionMapInt64(work, "generation"), Success: true, EffectKey: stringMap(work, "effectKey"), InputDigest: stringMap(work, "inputDigest"),
			ProviderEffectRef: "github-pull:7", ResultSummary: summary, ResponseDigest: workflowResultSHA([]byte(summary)),
		},
	})
	if err != nil {
		t.Fatal("approved effect did not record its receipt after origin expiry", completionOutcomeClass(err))
	}
	if observed := readWorkflowGateExecutionProof(t, f, gated); observed.receipts != 1 || observed.invocations != 2 || observed.models != 0 || observed.node != "QUEUED" {
		t.Fatal("completed effect lost its receipt or displaced the original queued node")
	}
	if claims := f.claims("isolation-bundle-still-unsettled"); len(claims) != 0 {
		t.Fatal("first receipt admitted a model while the second effect was unsettled")
	}
	effect := bundle.claim()
	bundle.begin(effect)
	bundle.complete(effect)
	afterSettlement := readWorkflowGateExecutionProof(t, f, gated)
	if afterSettlement.receipts != 2 || afterSettlement.invocations != 2 || afterSettlement.node != "QUEUED" || afterSettlement.models != 0 {
		t.Fatal("settlement did not preserve the queued node and both receipts")
	}
	restored := f.claims("isolation-resume-after-both-receipts")
	if len(restored) != 1 || stringMap(restored[0], "nodeRef") != stringMap(gated, "nodeRef") ||
		stringMap(restored[0], "runtimeRevisionRef") == stringMap(gated, "runtimeRevisionRef") ||
		runtimeRevisionMapInt64(restored[0], "generation") <= runtimeRevisionMapInt64(gated, "generation") {
		t.Fatal("settled origin did not obtain exactly one fresh native lease")
	}
	if claims := f.claims("isolation-duplicate-restored-claim"); len(claims) != 0 {
		t.Fatal("already restored origin issued another model lease")
	}
	run, err := f.service.GetRun(f.ctx, f.owner, f.runRef)
	if err != nil {
		t.Fatal("read exact cancel version")
	}
	f.execute(command.CancelRun, "isolation-terminal-cancel", &run.Version, command.RunCommandInput{RunRef: f.runRef, Reason: "Native gate isolation cleanup"})
	closed := readWorkflowGateExecutionProof(t, f, gated)
	if closed.root != "CANCELLED" || closed.node != "CANCELLED" || closed.models != 0 || closed.invocations != 2 || closed.receipts != 2 {
		t.Fatal("terminal cancel did not close the complete model graph")
	}
	if claims := f.claims("isolation-terminal-claim"); len(claims) != 0 {
		t.Fatal("terminal root reopened a model after gate decisions")
	}
	if _, err := f.service.Execute(f.ctx, command.Command{Kind: command.RenewExecution, Principal: f.worker, Mutation: value.Mutation{IdempotencyKey: "isolation-terminal-renew"}, Payload: command.LeaseInput{LeaseRef: stringMap(gated, "leaseRef"), Fence: stringMap(gated, "fence"), Generation: runtimeRevisionMapInt64(gated, "generation")}}); !errors.Is(err, errs.ErrForbidden) {
		t.Fatal("terminal lease renewal did not preserve its exact denial", completionOutcomeClass(err))
	}
	if afterDeniedRenew := readWorkflowGateExecutionProof(t, f, gated); afterDeniedRenew != closed {
		t.Fatal("denied terminal renewal changed graph, lease, counters or clock anchors")
	}
}
