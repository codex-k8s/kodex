package platform

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// TestLaunchImageContractRefreshComponent rotates the runtime contract without changing the
// trusted runner digest. Unready agents must never get delegated work or a new turn. Replaying
// bootstrap preserves the existing queue and only advances each pinned binding once.
// TestLaunchImageContractRefreshComponent меняет контракт при неизменном дайджесте доверенного
// образа. До готовности сотруднику нельзя делегировать работу или добавлять ход. Повтор установки
// сохраняет очередь и обновляет каждую привязку только один раз.
func TestLaunchImageContractRefreshComponent(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	pool := newIsolatedAssistantComponentPool(t, ctx)
	defer pool.Close()
	repository, service, owner, worker, err := newRunComponentFixture(t, ctx, pool, false)
	if err != nil {
		t.Fatal(err)
	}
	execute := func(kind command.Kind, actor value.Principal, key string, version *int64, payload any) command.Result {
		t.Helper()
		result, err := service.Execute(ctx, command.Command{Kind: kind, Principal: actor, Mutation: value.Mutation{IdempotencyKey: "contract-" + key, ExpectedVersion: version}, Payload: payload})
		if err != nil {
			t.Fatalf("%s: %v", key, err)
		}
		return result
	}
	project := execute(command.CreateProject, owner, "project", nil, command.ProjectInput{Name: "Image contract", Language: "en"}).Project
	manager := createLifecycleAgent(t, ctx, service, owner, project.Ref, "contract-manager", "Manager")
	execute(command.ChangeAgentCapability, owner, "enable-delegation", &manager.Version, command.AgentBindingInput{AgentRef: manager.Ref, BindingRef: "platform.run.delegate", Enabled: true})
	agent := createLifecycleAgent(t, ctx, service, owner, project.Ref, "contract-agent", "Recipient")
	launch := func(key, ref string) *entity.Run {
		t.Helper()
		return execute(command.LaunchRun, owner, key, nil, command.LaunchRunInput{ProjectRef: project.Ref, Target: entity.RunTarget{Type: "AGENT", Ref: ref}, Task: "Check launch readiness"}).Run
	}
	root := launch("root", manager.Ref)
	lease := claimComponentExecution(t, ctx, service, worker, root.Ref, "contract-root")
	_, initialGraph, err := service.GetRunGraphSnapshot(ctx, owner, root.Ref)
	if err != nil || len(initialGraph.Runs) != 1 {
		t.Fatal("missing initial delegation graph", err)
	}
	task := launch("task", agent.Ref)
	cancelled := execute(command.CancelRun, owner, "cancel", &task.Version, command.RunCommandInput{RunRef: task.Ref}).Run
	queued := launch("queued", agent.Ref)
	binding := func() entity.AgentRuntimeEnvironmentBinding {
		t.Helper()
		view, err := service.GetAgentRuntimeConfiguration(ctx, owner, agent.Ref)
		if err != nil {
			t.Fatal(err)
		}
		return view.EnvironmentBinding
	}
	initial := binding()
	previous := repository.roleImages
	previous.TrustedRoleBaseDigest = previous.DefaultImageDigest
	next := previous
	next.RoleRuntimeContractRevision++
	next.RoleRuntimeContractSHA256 = strings.Repeat("3", 64)
	if err := repository.ConfigureRoleImages(next); err != nil {
		t.Fatal(err)
	}
	delegation := command.DelegateInput{LeaseRef: stringMap(lease, "leaseRef"), Fence: stringMap(lease, "fence"), Generation: runtimeRevisionMapInt64(lease, "generation"), TargetAgentRef: agent.Ref, Task: "Delegate after readiness"}
	retry := command.RunCommandInput{RunRef: task.Ref}
	for _, test := range []struct {
		kind    command.Kind
		actor   value.Principal
		version *int64
		input   any
	}{
		{command.DelegateExecution, worker, nil, delegation},
		{command.RetryRun, owner, &cancelled.Version, retry},
		{command.AddSessionTurn, owner, nil, command.SessionTurnInput{SessionRef: task.SessionRef, RunRef: task.Ref, Task: "Continue after readiness"}},
	} {
		result, err := service.Execute(ctx, command.Command{Kind: test.kind, Principal: test.actor, Mutation: value.Mutation{IdempotencyKey: "contract-denied-" + string(test.kind), ExpectedVersion: test.version}, Payload: test.input})
		if !errors.Is(err, errs.ErrConflict) || errors.Is(err, errs.ErrLaunchImageBuilding) || result.Run != nil {
			t.Fatalf("%s admitted an outdated contract: %v", test.kind, err)
		}
	}
	_, graph, err := service.GetRunGraphSnapshot(ctx, owner, root.Ref)
	if err != nil || len(graph.Runs) != 1 || len(graph.Edges) != len(initialGraph.Edges) || len(graph.Nodes) != len(initialGraph.Nodes) || graph.Sequence != initialGraph.Sequence {
		t.Fatal("unready delegation changed the graph", err)
	}
	blocked, err := service.GetRun(ctx, owner, task.Ref)
	if err != nil || blocked.SessionReadiness == nil || blocked.SessionReadiness.Reason != runtimeDefaultImageStale || containsString(blocked.NextActions, "RETRY") {
		t.Fatal("stale contract was not reported", err)
	}
	if got := binding(); got.Version != initial.Version || got.VersionRef != initial.VersionRef {
		t.Fatal("user or delegate advanced a platform-owned binding")
	}
	bootstrap := func(config RoleImageConfig) {
		t.Helper()
		if err := repository.ConfigureRoleImages(config); err != nil {
			t.Fatal(err)
		}
		if err := repository.Bootstrap(ctx); err != nil {
			t.Fatal(err)
		}
	}
	bootstrap(next)
	bootstrap(next)
	current := binding()
	if current.Version != initial.Version+1 || current.VersionRef == initial.VersionRef {
		t.Fatal("bootstrap must upgrade the contract exactly once")
	}
	bootstrap(previous)
	if got := binding(); got.Version != current.Version || got.VersionRef != current.VersionRef {
		t.Fatal("older bootstrap downgraded the role image")
	}
	bootstrap(next)
	waiting, err := service.GetRun(ctx, owner, queued.Ref)
	if err != nil || waiting.State != queued.State || waiting.SessionRef != queued.SessionRef || waiting.EventSequence != queued.EventSequence {
		t.Fatal("bootstrap changed queued work", err)
	}
	claimed := claimComponentExecution(t, ctx, service, worker, queued.Ref, "contract-queued")
	if runtimeRevisionMapInt64(claimed, "roleRuntimeContractRevision") != int64(next.RoleRuntimeContractRevision) || stringMap(claimed, "roleRuntimeContractSHA256") != next.RoleRuntimeContractSHA256 {
		t.Fatal("queued work did not pin the installed contract")
	}
	child := execute(command.DelegateExecution, worker, "delegate", nil, delegation).Run
	if child == nil || child.RootRunRef != root.Ref {
		t.Fatal("ready delegation lost root lineage")
	}
	retried := execute(command.RetryRun, owner, "retry", &cancelled.Version, retry).Run
	if retried == nil || retried.SessionRef != task.SessionRef || retried.RetryOfRunRef != task.Ref {
		t.Fatal("ready retry lost session or retry lineage")
	}
}
