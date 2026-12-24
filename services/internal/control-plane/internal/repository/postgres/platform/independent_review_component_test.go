package platform

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	platformrepo "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/jackc/pgx/v5/pgxpool"
)

// TestIndependentReviewComponent checks receipt fan-in and single-child retry through public commands.
// TestIndependentReviewComponent проверяет сбор квитанций и повтор одного поручения публичными командами.
func TestIndependentReviewComponent(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, isolatedAssistantComponentDSN(t))
	if err != nil {
		t.Fatal("open isolated usage fixture")
	}
	defer pool.Close()
	_, service, owner, worker, _ := newReadyAssistantComponentService(t, ctx, pool)
	execute := func(kind command.Kind, actor value.Principal, key string, version *int64, payload any) command.Result {
		t.Helper()
		result, failure := service.Execute(ctx, command.Command{Kind: kind, Principal: actor,
			Mutation: value.Mutation{IdempotencyKey: "independent-" + key, ExpectedVersion: version}, Payload: payload})
		if failure != nil {
			t.Fatalf("native usage fixture command %s %s: %s", kind, key, completionOutcomeClass(failure))
		}
		return result
	}
	project := execute(command.CreateProject, owner, "project", nil, command.ProjectInput{Name: "Independent reviews", Language: "ru"}).Project

	manager := execute(command.CreateAgent, owner, "manager", nil, command.AgentInput{ProjectRef: project.Ref, Name: "Manager", Purpose: "Collect three independent reviews", RoleDescription: "Reviewer", Instructions: "Read reviews and report failures.\n\n{{task_message}}", InitialCapabilities: []string{"platform.run.delegate", runtimecontract.ArtifactCapability}}).Agent
	specialist := execute(command.CreateAgent, owner, "independent-reviewer", nil, command.AgentInput{
		ProjectRef: project.Ref, Name: "Reviewer", Purpose: "Check the assignment", RoleDescription: "Reviewer",
		Instructions: "Read the assignment and report the findings.\n\n{{task_message}}", InitialCapabilities: []string{runtimecontract.ArtifactCapability},
	}).Agent
	for _, count := range []int{1, 3, 2} {
		prefix := fmt.Sprintf("review-%d-", count)
		root := execute(command.LaunchRun, owner, prefix+"launch", nil, command.LaunchRunInput{ProjectRef: project.Ref, Task: "Collect independent reviews.", Target: entity.RunTarget{Type: "AGENT", Ref: manager.Ref}}).Run
		parent := claimComponentExecution(t, ctx, service, worker, root.Ref, prefix+"parent")
		delegation := func(lease map[string]any, task, retry string) command.DelegateInput {
			return command.DelegateInput{LeaseRef: stringMap(lease, "leaseRef"), Fence: stringMap(lease, "fence"), Generation: runtimeRevisionMapInt64(lease, "generation"), TargetAgentRef: specialist.Ref, Task: task, RetryChildRunRef: retry}
		}
		children := make([]string, count)
		dispatch := make(chan struct{})
		results := make(chan error, count)
		for i := range children {
			key := fmt.Sprintf("%sdelegate-%d", prefix, i)
			input := command.Command{Kind: command.DelegateExecution, Principal: worker, Mutation: value.Mutation{IdempotencyKey: "independent-" + key}, Payload: delegation(parent, key, "")}
			go func() {
				<-dispatch
				child, err := service.Execute(ctx, input)
				if err == nil && child.Run != nil {
					children[i] = child.Run.Ref
				}
				results <- err
			}()
		}
		close(dispatch)
		for range children {
			if err := <-results; err != nil {
				t.Errorf("parallel dispatch: %s", completionOutcomeClass(err))
			}
		}
		if t.Failed() || slices.Contains(children, "") {
			t.Fatal("missing parallel delegation")
		}
		completeClaimedExecution(t, ctx, service, worker, parent, prefix+"parent-done", false)
		// Dispatch order is concurrent. Bind each lease to its actual assignment.
		// При параллельной выдаче связываем аренду с фактическим поручением.
		leases := make(map[string]map[string]any, count)
		for i := range children {
			claim := execute(command.ClaimExecution, worker, fmt.Sprintf("%spick-%d", prefix, i), nil, command.LeaseInput{WorkloadInstance: "runtime-test", Limit: 1})
			if len(claim.RuntimeItems) != 1 {
				t.Fatal("missing review workload")
			}
			pin := claim.RuntimeItems[0]
			ref := stringMap(pin, "runRef")
			if leases[ref] != nil || !slices.Contains(children, ref) {
				t.Fatal("duplicate or unrelated review workload")
			}
			leases[ref] = pin
		}
		if count == 2 {
			inputs := make([]command.Command, 2)
			for i, ref := range children {
				key := fmt.Sprintf("%srace-%d", prefix, i)
				lease := leases[ref]
				payload := command.CompleteExecutionInput{NativeSession: nativeCheckpointForClaimFixture(lease), LeaseRef: stringMap(lease, "leaseRef"), Fence: stringMap(lease, "fence"), Generation: runtimeRevisionMapInt64(lease, "generation"), Success: i == 1, ResultSummary: "Approved."}
				if i == 0 {
					payload.SafeErrorCode = "RUNTIME_ARTIFACT_INVALID"
					payload.ResultSummary = "PRIVATE_MARKER"
				}
				inputs[i] = command.Command{Kind: command.CompleteExecution, Principal: worker, Mutation: value.Mutation{IdempotencyKey: key + "-complete"}, Payload: payload}
			}
			start := make(chan struct{})
			results := make(chan error, 2)
			for _, input := range inputs {
				go func() { <-start; _, err := service.Execute(ctx, input); results <- err }()
			}
			close(start)
			for range 2 {
				if err := <-results; err != nil {
					t.Fatalf("concurrent completion: %s", completionOutcomeClass(err))
				}
			}
			join := claimComponentExecution(t, ctx, service, worker, root.Ref, prefix+"race-join")
			var task string
			if err := pool.QueryRow(ctx, `SELECT content FROM control_plane.session_turns WHERE ref=$1`, stringMap(join, "turnRef")).Scan(&task); err != nil || !strings.Contains(task, "CHILD_AGENT_FAILED_REVIEW") || strings.Contains(task, "PRIVATE_MARKER") {
				t.Fatalf("untrusted failure: query=%v bytes=%d", err, len(task))
			}
			var count int
			if err := pool.QueryRow(ctx, `SELECT count(*) FROM control_plane.run_edges edge JOIN control_plane.runs root ON root.id=edge.root_run_id WHERE root.ref=$1 AND edge.type='CONTINUES'`, root.Ref).Scan(&count); err != nil || count != 1 {
				t.Fatalf("continuation count=%d", count)
			}
			for i, ref := range children {
				if _, err := service.Execute(ctx, command.Command{Kind: command.DelegateExecution, Principal: worker, Mutation: value.Mutation{IdempotencyKey: fmt.Sprintf("%sunsafe-%d", prefix, i)}, Payload: delegation(join, "", ref)}); err == nil {
					t.Fatal("unsafe or successful review repeated")
				}
			}
			live, err := service.GetRun(ctx, owner, root.Ref)
			if err != nil {
				t.Fatal("missing parent before cancellation")
			}
			cancelled := execute(command.CancelRun, owner, prefix+"cancel", &live.Version, command.RunCommandInput{RunRef: root.Ref})
			if cancelled.Run.State != "CANCELLED" {
				t.Fatal("parent cancellation lost")
			}
			if _, err := service.Execute(ctx, command.Command{Kind: command.DelegateExecution, Principal: worker, Mutation: value.Mutation{IdempotencyKey: prefix + "closed"}, Payload: delegation(join, "new assignment", "")}); err == nil {
				t.Fatal("cancelled parent delegated work")
			}
			continue
		}
		for i, ref := range children {
			key := fmt.Sprintf("%schild-%d", prefix, i)
			lease := leases[ref]
			if i == 0 {
				if count == 3 {
					auditor := worker
					auditor.Permission = "platform.runtime.tool-call.record"
					call := command.RunToolCallInput{LeaseRef: stringMap(lease, "leaseRef"), Fence: stringMap(lease, "fence"), Generation: runtimeRevisionMapInt64(lease, "generation"), CallRef: "tcl_review_policy_read", Tool: runtimecontract.WorkspacePolicyTool, State: "SUCCEEDED", Revision: 2, SafeParameters: map[string]any{}, SafeResult: runtimecontract.WorkspacePolicyTool + ":completed", CapabilityRef: runtimecontract.ArtifactCapability}
					execute(command.RecordRunToolCall, auditor, key+"-read", nil, call)
				}
				failure := command.CompleteExecutionInput{NativeSession: nativeCheckpointForClaimFixture(lease), LeaseRef: stringMap(lease, "leaseRef"), Fence: stringMap(lease, "fence"), Generation: runtimeRevisionMapInt64(lease, "generation"), Success: false, SafeErrorCode: "PROVIDER_UNAVAILABLE", ResultSummary: "i18n:PROVIDER_UNAVAILABLE"}
				if count == 3 {
					pin := command.LeaseInput{LeaseRef: stringMap(lease, "leaseRef"), Fence: stringMap(lease, "fence"), Generation: runtimeRevisionMapInt64(lease, "generation")}
					_, err := service.SendWorkMessage(ctx, owner, value.Mutation{IdempotencyKey: key + "-stop"}, platformrepo.WorkMessageInput{RunRef: root.Ref, Mode: "STOP", SessionRefs: []string{stringMap(lease, "sessionRef")}})
					if err != nil {
						t.Fatal(err)
					}
					claim, record := worker, worker
					claim.Permission = "platform.runtime.session-deliveries.claim"
					record.Permission = "platform.runtime.session-deliveries.record"
					intent, err := service.ClaimSessionDelivery(ctx, claim, pin)
					if err != nil || intent == nil || intent.Mode != "STOP" {
						t.Fatalf("claim stop: %v", err)
					}
					receipt := runtimecontract.SessionDeliveryReceipt{Ref: intent.Ref, ClaimToken: intent.ClaimToken, NativeID: intent.NativeID, State: "STOPPED"}
					if err := service.RecordSessionDelivery(ctx, record, pin, receipt); err != nil {
						t.Fatal(err)
					}

					failure.SafeErrorCode = "RUNTIME_UNAVAILABLE"
					failure.ResultSummary = "i18n:RUNTIME_INTERRUPTED"
				}
				for range 2 {
					execute(command.CompleteExecution, worker, key+"-failed", nil, failure)
				}
				observed, err := service.GetRun(ctx, owner, root.Ref)
				if err != nil || observed.State != "RUNNING" {
					t.Fatalf("independent failure closed parent: %s", observed.State)
				}
			} else {
				completeClaimedExecution(t, ctx, service, worker, lease, key+"-done", false)
			}
		}
		join := claimComponentExecution(t, ctx, service, worker, root.Ref, prefix+"join")
		wantFailure := "PROVIDER_UNAVAILABLE"
		if count == 3 {
			wantFailure = "RUNTIME_INTERRUPTED"
		}
		var task string
		if err := pool.QueryRow(ctx, `SELECT content FROM control_plane.session_turns WHERE ref=$1`, stringMap(join, "turnRef")).Scan(&task); err != nil || !strings.Contains(task, wantFailure) || !strings.Contains(task, "retryAllowed") {
			t.Fatalf("missing typed failure: query=%v bytes=%d", err, len(task))
		}
		for _, ref := range children {
			if strings.Count(task, ref) != 1 {
				t.Fatal("missing or duplicate child")
			}
		}
		retry := delegation(join, "", children[0])
		accepted := execute(command.DelegateExecution, worker, prefix+"retry", nil, retry)
		repeated := accepted.Run
		if _, _, err := service.GetRunGraphSnapshot(ctx, owner, root.Ref); err != nil {
			t.Fatalf("snapshot with independent retry: %v", err)
		}
		retries := 0
		for _, edge := range accepted.Graph.Edges {
			if edge.Type == "RETRY_OF" {
				retries++
			}
		}
		if retries != 1 || repeated.RetryOfRunRef != children[0] {
			t.Fatal("missing retry lineage")
		}
		if repeated.Ref == children[0] || repeated.Task != prefix+"delegate-0" {
			t.Fatal("retry changed assignment")
		}
		if _, err := service.Execute(ctx, command.Command{Kind: command.DelegateExecution, Principal: worker, Mutation: value.Mutation{IdempotencyKey: prefix + "duplicate"}, Payload: retry}); err == nil {
			t.Fatal("second retry accepted")
		}
		completeClaimedExecution(t, ctx, service, worker, join, prefix+"join-done", false)
		child := claimComponentExecution(t, ctx, service, worker, repeated.Ref, prefix+"retry")
		completeClaimedExecution(t, ctx, service, worker, child, prefix+"retry-done", false)
		final := claimComponentExecution(t, ctx, service, worker, root.Ref, prefix+"final")
		completeClaimedExecution(t, ctx, service, worker, final, prefix+"final-done", false)
		if _, _, err := service.GetRunGraphSnapshot(ctx, owner, root.Ref); err != nil {
			t.Fatalf("snapshot with independent retry: %v", err)
		}
		observed, err := service.GetRun(ctx, owner, root.Ref)
		if err != nil || observed.State != "SUCCEEDED" {
			t.Fatalf("root not completed: %s", observed.State)
		}
	}
}
