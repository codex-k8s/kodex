package platform

import (
	"strings"
	"testing"

	"github.com/codex-k8s/kodex/libs/go/managedssh"
	port "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// TestSSHScopedFileOwnerComponent exercises the real decision for one versioned replacement without touching an external machine.
// TestSSHScopedFileOwnerComponent проверяет решение по замене одной версии файла без обращения к внешнему узлу.
func TestSSHScopedFileOwnerComponent(t *testing.T) {
	f := newSSHSetupNativeFixture(t)
	authenticateSSHExecutionFixture(t, f)
	seedObservedCatalogFixture(t, f.ctx, f.repository)
	execute := newComponentCommandExecutor(t, f.ctx, f.service, "ssh-scoped-file-")
	project := execute(command.CreateProject, f.transport, "project", nil, command.ProjectInput{Name: "SSH file replacement", Language: "ru"}).Project
	agent := createLifecycleAgent(t, f.ctx, f.service, f.transport, project.Ref, "ssh-file-agent", "SSH file manager")
	const operation = "ssh.file.replace"
	f.connection = *execute(command.ChangeIntegrationGrant, f.transport, "grant", &f.connection.Version, command.IntegrationGrantInput{
		ConnectionRef: f.connection.Ref, AgentRef: agent.Ref, CapabilityKey: operation, ApprovalPolicy: "HUMAN_SCOPED", Enabled: true,
		ApprovalScopePaths: []string{"/content_base64", "/expected", "/path", "/resource"},
	}).Connection
	run := execute(command.LaunchRun, f.transport, "launch", nil, command.LaunchRunInput{ProjectRef: project.Ref,
		Target: entity.RunTarget{Type: "AGENT", Ref: agent.Ref}, Task: "Replace a single versioned report"}).Run
	worker := resolvedTestPrincipal(t, f.ctx, f.repository, port.ProofPrincipalInput{ExternalActorID: "kodex-system-subject", ExternalTenantID: "kodex-installation", CallerWorkload: "runtime-controller", Operation: "platform.runtime.execution.claim"}, "runtime-controller")
	leases := execute(command.ClaimExecution, worker, "runtime", nil, command.LeaseInput{WorkloadInstance: "ssh-file-runtime", Limit: 1}).RuntimeItems
	if len(leases) != 1 || stringMap(leases[0], "runRef") != run.Ref {
		t.Fatal("missing replacement origin")
	}
	invocation, err := f.service.ResolveIntegrationInvocation(f.ctx, worker, map[string]string{"run_ref": run.Ref, "node_ref": stringMap(leases[0], "nodeRef"), "connection_ref": f.connection.Ref, "capability_key": operation, "idempotency_key": "ssh-review-replace"}, map[string]any{"resource": "files_synthetic", "path": "dispatch.txt", "expected": strings.Repeat("a", 64), "content_base64": "dGVzdA=="})
	if err != nil || stringMap(invocation, "state") != "WAITING_APPROVAL" {
		t.Fatal("resolve replacement", err)
	}
	viewer := f.transport
	viewer.Permission = "platform.query.owner-gates.get"
	gate, err := f.service.GetOwnerGate(f.ctx, viewer, stringMap(invocation, "gateRef"))
	if err != nil || gate.IntegrationIntent == nil {
		t.Fatal("read replacement decision", err)
	}
	if gate.IntegrationIntent.EffectPreview["approvalAvailable"] != true {
		t.Fatal("replacement approval unavailable")
	}
	execute(command.ResolveOwnerGate, f.transport, "approve", &gate.Version, command.GateResolutionInput{GateRef: gate.Ref, Decision: "APPROVE", IntegrationApproval: &command.IntegrationApprovalSelection{DurationSeconds: 60, MaxEffects: 1, Lifetime: "ROOT_RUN"}})

	_, _, gateway := resolveIntegrationEffectTestPrincipals(t, f.ctx, f.repository)
	claims, err := f.service.ClaimIntegrationInvocationsWithCapacity(f.ctx, gateway, "ssh-scope-gateway", 1, value.IntegrationInvocationDeliveryCapacity{SSH: 1})
	if err != nil || len(claims) != 1 || stringMap(claims[0], "invocationRef") != stringMap(invocation, "invocationRef") {
		t.Fatal("claim approved replacement", err)
	}

	claim := claims[0]
	binding := managedssh.Binding{WorkloadInstance: "ssh-scope-gateway", InvocationRef: stringMap(claim, "invocationRef"), LeaseRef: stringMap(claim, "leaseRef"), Fence: stringMap(claim, "fence"), Generation: runtimeRevisionMapInt64(claim, "generation"), InputDigest: stringMap(claim, "inputDigest")}
	broker := f.broker
	broker.Permission = "platform.runtime.ssh.execution.begin"
	if _, err := f.repository.BeginSSHExecution(f.ctx, broker, binding); err != nil {
		t.Fatal("admit replacement with exact version", err)
	}
}
