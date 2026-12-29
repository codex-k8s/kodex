package platform

import (
	"context"
	"errors"
	"slices"
	"testing"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/libs/go/integrationpackage"
	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	port "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	platformservice "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// assertPersonalConfluenceResourcePermission qualifies native owner preflight, Human Gate,
// claim and one-time Begin RPC with READ-only key proofs and an exact mandatory object-check
// profile. The external permission/effect is synthetic; no live Confluence or TLS is claimed.
// assertPersonalConfluenceResourcePermission проверяет native owner preflight, Human Gate,
// claim и одноразовый Begin RPC с READ-only proof ключа и обязательным exact object-check
// профилем. Внешние права/effect синтетические; live Confluence и TLS не подтверждаются.
func assertPersonalConfluenceResourcePermission(t *testing.T, ctx context.Context, repository *Repository, service *platformservice.Service, owner value.Principal) {
	t.Helper()
	for _, scenario := range []confluencePersonalScenario{
		{"update-page", "confluence.page.update", integrationpackage.CredentialResourcePermissionConfluencePageUpdateV1,
			cp.IntegrationCredentialResourcePermissionProfile_INTEGRATION_CREDENTIAL_RESOURCE_PERMISSION_PROFILE_CONFLUENCE_SERVER_PAGE_UPDATE_V1,
			map[string]any{"page_id": "101", "expected_version": 2, "body": "<p>synthetic update</p>"}},
		{"add-comment", "confluence.page.comment.create", integrationpackage.CredentialResourcePermissionConfluenceContentCreateV1,
			cp.IntegrationCredentialResourcePermissionProfile_INTEGRATION_CREDENTIAL_RESOURCE_PERMISSION_PROFILE_CONFLUENCE_SERVER_CONTENT_CREATE_V1,
			map[string]any{"page_id": "101", "body": "Synthetic footer comment"}},
		{"add-inline-comment", "confluence.page.comment.inline.create", integrationpackage.CredentialResourcePermissionConfluenceContentCreateV1,
			cp.IntegrationCredentialResourcePermissionProfile_INTEGRATION_CREDENTIAL_RESOURCE_PERMISSION_PROFILE_CONFLUENCE_SERVER_CONTENT_CREATE_V1,
			map[string]any{"page_id": "101", "expected_version": 2, "original_selection": "Synthetic target", "body": "Synthetic inline comment"}},
		{"reply-to-comment", "confluence.page.comment.reply", integrationpackage.CredentialResourcePermissionConfluenceContentCreateV1,
			cp.IntegrationCredentialResourcePermissionProfile_INTEGRATION_CREDENTIAL_RESOURCE_PERMISSION_PROFILE_CONFLUENCE_SERVER_CONTENT_CREATE_V1,
			map[string]any{"page_id": "101", "parent_comment_id": "202", "location": "inline", "body": "Synthetic threaded reply"}},
		{"create-page", "confluence.page.create", integrationpackage.CredentialResourcePermissionConfluenceContentCreateV1,
			cp.IntegrationCredentialResourcePermissionProfile_INTEGRATION_CREDENTIAL_RESOURCE_PERMISSION_PROFILE_CONFLUENCE_SERVER_CONTENT_CREATE_V1,
			map[string]any{"parent_id": "101", "title": "Synthetic child page", "body": "<p>Synthetic body</p>"}},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			assertPersonalConfluenceWrite(t, ctx, repository, service, owner, scenario, confluenceAgentWrite)
		})
	}
}

// TestWorkflowConfluencePersonalGateComponent checks personal admission and read-only reconciliation
// after provider failure in a real server workflow with a synthetic Confluence endpoint.
// TestWorkflowConfluencePersonalGateComponent проверяет реальный серверный допуск, решение
// владельца, личную учётную запись и рабочую выдачу. Внешний провайдер здесь синтетический.
func TestWorkflowConfluencePersonalGateComponent(t *testing.T) {
	for _, mode := range []confluenceTestExecution{confluenceWorkflowWrite, confluenceWorkflowFailureAtGate, confluenceWorkflowApproveAfterFailure, confluenceWorkflowApproveAfterCompletion} {
		t.Run(string(mode), func(t *testing.T) {
			assertWorkflowConfluencePersonalGate(t, mode)
		})
	}
}

// confluenceTestExecution chooses whether the fixture runs as an agent, completes a workflow effect, or stops with its gate open.
// confluenceTestExecution выбирает выполнение сотрудника, завершение эффекта workflow или отказ с открытым согласованием.
type confluenceTestExecution string

const (
	confluenceAgentWrite            confluenceTestExecution = "agent-write"
	confluenceWorkflowWrite         confluenceTestExecution = "workflow-write"
	confluenceWorkflowFailureAtGate confluenceTestExecution = "workflow-failure-at-gate"
	// confluenceWorkflowApproveAfterFailure exercises a single dispatch after a provider failure.
	// confluenceWorkflowApproveAfterFailure проверяет однократную выдачу после отказа провайдера.
	confluenceWorkflowApproveAfterFailure confluenceTestExecution = "workflow-approve-after-failure"
	// confluenceWorkflowApproveAfterCompletion resumes a finished physical turn after approval.
	// confluenceWorkflowApproveAfterCompletion продолжает завершённый физический ход после согласования.
	confluenceWorkflowApproveAfterCompletion confluenceTestExecution = "workflow-approve-after-completion"
)

// assertWorkflowConfluencePersonalGate creates an isolated native workflow for each completion path.
// assertWorkflowConfluencePersonalGate создаёт отдельный серверный workflow для каждого исхода выполнения.
func assertWorkflowConfluencePersonalGate(t *testing.T, mode confluenceTestExecution) {
	t.Helper()
	ctx := t.Context()
	pool, err := pgxpool.New(ctx, isolatedAssistantComponentDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	repository, _, owner, _, _ := newReadyAssistantComponentService(t, ctx, pool)
	service, err := platformservice.New(repository, platformservice.WithCredentialMaterializer(&personalCredentialComponentMaterializer{}))
	if err != nil {
		t.Fatal(err)
	}
	configureComponentArtifactScanner(t, repository)
	scenario := confluencePersonalScenario{
		name: "workflow-create-page", operation: "confluence.page.create",
		profile:     integrationpackage.CredentialResourcePermissionConfluenceContentCreateV1,
		wireProfile: cp.IntegrationCredentialResourcePermissionProfile_INTEGRATION_CREDENTIAL_RESOURCE_PERMISSION_PROFILE_CONFLUENCE_SERVER_CONTENT_CREATE_V1,
		input:       map[string]any{"parent_id": "101", "title": "Synthetic workflow child", "body": "<p>Synthetic body</p>"},
	}
	assertPersonalConfluenceWrite(t, ctx, repository, service, owner, scenario, mode)
}

// confluencePersonalScenario pins one synthetic operation, its mandatory owner/worker profile and input.
// confluencePersonalScenario фиксирует синтетическую операцию, обязательный профиль владельца и worker и вход.
type confluencePersonalScenario struct {
	name, operation, profile string
	wireProfile              cp.IntegrationCredentialResourcePermissionProfile
	input                    map[string]any
}

// assertPersonalConfluenceWrite verifies the exact admitted effect and its personal credential pins, before any provider call.
// assertPersonalConfluenceWrite сверяет точный разрешённый эффект и привязку личного ключа до вызова провайдера.
func assertPersonalConfluenceWrite(t *testing.T, ctx context.Context, repository *Repository, service *platformservice.Service, owner value.Principal, scenario confluencePersonalScenario, mode confluenceTestExecution) {
	t.Helper()
	inWorkflow := mode != confluenceAgentWrite
	workers, err := platformservice.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	execute := newComponentCommandExecutor(t, ctx, service, "personal-confluence-"+scenario.name+"-")
	connection := execute(command.CreateConnection, owner, "connection", nil, command.ConnectionInput{
		DefinitionKey: "confluence-server-dc", Name: "Synthetic personal pages " + scenario.name, PublicConfiguration: map[string]any{
			"base_url": "https://docs.example.invalid", "context_path": "/docs", "space_key": "DEMO", "auth_scheme": "BEARER"}}).Connection
	connection = execute(command.SetConnectionEnabled, owner, "disable", &connection.Version, command.ConnectionInput{Ref: connection.Ref, Enabled: false}).Connection
	owner.Permission = "platform.integrations.credential-policy.set"
	connection = execute(command.SetIntegrationCredentialPolicy, owner, "policy", &connection.Version, command.IntegrationCredentialPolicyInput{ConnectionRef: connection.Ref, Policy: entity.IntegrationCredentialInitiatorRequired}).Connection
	owner.Permission = "platform.command.integrations.enable"
	connection = execute(command.SetConnectionEnabled, owner, "enable", &connection.Version, command.ConnectionInput{Ref: connection.Ref, Enabled: true}).Connection
	owner.Permission = "platform.personal-integrations.create"
	binding := execute(command.CreatePersonalIntegrationCredential, owner, "binding", nil, command.PersonalIntegrationCredentialInput{ConnectionRef: connection.Ref, ExpectedConnectionVersion: connection.Version}).PersonalIntegrationCredential
	owner.Permission = "platform.personal-integrations.configure"
	configured, err := service.ConfigurePersonalIntegrationCredential(ctx, owner, value.Mutation{IdempotencyKey: "personal-confluence-key-" + scenario.name, ExpectedVersion: &binding.Version}, connection.Ref, connection.Version, []byte("synthetic-confluence-personal-key"))
	if err != nil {
		t.Fatal("configure personal Confluence key", err)
	}
	owner.Permission = "platform.personal-integrations.test"
	execute(command.TestPersonalIntegrationCredential, owner, "verify", &configured.Version, command.PersonalIntegrationCredentialInput{ConnectionRef: connection.Ref, ExpectedConnectionVersion: connection.Version})
	verifier := resolvedTestPrincipal(t, ctx, repository, port.ProofPrincipalInput{ExternalActorID: "kodex-system-subject", ExternalTenantID: "kodex-installation", CallerWorkload: "integration-gateway", Operation: "platform.personal-integration-tests.claim"}, "integration-gateway")
	claims, err := workers.ClaimPersonalIntegrationCredentialTests(ctx, verifier, "personal-confluence-verifier", 1)
	if err != nil || len(claims) != 1 || stringMap(claims[0], "connectionRef") != connection.Ref {
		t.Fatal("claim Confluence personal key verification", err)
	}
	probe := personalTestCompletionFromClaim(claims[0])
	verifier.Permission = "platform.personal-integration-tests.begin"
	if err := workers.BeginPersonalIntegrationCredentialProbe(ctx, verifier, probe); err != nil {
		t.Fatal("begin Confluence key verification", err)
	}
	probe.Outcome, probe.ConfirmedCapabilityKeys = entity.PersonalIntegrationCredentialAuthenticated, []string{"confluence.space.read", "confluence.identity.read"}
	verifier.Permission = "platform.personal-integration-tests.complete"
	execute(command.CompletePersonalIntegrationCredentialTest, verifier, "verified", nil, probe)
	owner.Permission = "platform.personal-integrations.get"
	current, err := service.GetPersonalIntegrationCredential(ctx, owner, connection.Ref)
	if err != nil || current.State != "READY" || slices.Contains(current.VerifiedCapabilities, scenario.operation) {
		t.Fatal("Confluence identity verification fabricated global WRITE", err)
	}
	project := execute(command.CreateProject, owner, "project", nil, command.ProjectInput{Name: "Synthetic personal Confluence " + scenario.name, Language: "ru"}).Project
	agent := createLifecycleAgent(t, ctx, service, owner, project.Ref, "personal-confluence-writer-"+scenario.name, "Personal page editor")
	connection = execute(command.ChangeIntegrationGrant, owner, "grant", &connection.Version, command.IntegrationGrantInput{
		ConnectionRef: connection.Ref, AgentRef: agent.Ref, CapabilityKey: scenario.operation, ApprovalPolicy: "HUMAN_EACH_EFFECT", Enabled: true}).Connection
	target := entity.RunTarget{Type: "AGENT", Ref: agent.Ref}
	if inWorkflow {
		agent = *execute(command.ChangeAgentCapability, owner, "artifact", &agent.Version, command.AgentBindingInput{
			AgentRef: agent.Ref, BindingRef: runtimecontract.ArtifactCapability, Enabled: true}).Agent
		draft := entity.WorkflowVersion{
			ExecutionMode: "SERVER_DAG_V1", Name: "Confluence document", Purpose: "Write one approved synthetic page.",
			CoordinatorAgentRef: agent.Ref, Concurrency: 1, TimeoutSeconds: 240, ResultSchema: map[string]any{},
			Steps: []entity.WorkflowStep{{
				Key: "author", Position: 1, Name: "Author", AgentRef: agent.Ref, Instructions: "Publish one page and return the exact receipt.",
				TimeoutSeconds: 120, RequiredCapabilityKeys: []string{scenario.operation, runtimecontract.ArtifactCapability},
				ResultRequirements: []entity.WorkflowResultRequirement{{Key: "report", Kind: "ARTIFACT", FileName: "report.md", MediaType: "text/markdown"}},
			}},
		}
		workflow := execute(command.CreateWorkflow, owner, "workflow", nil, command.WorkflowInput{
			ProjectRef: project.Ref, Name: draft.Name, Purpose: draft.Purpose, CoordinatorAgentRef: agent.Ref, Draft: &draft}).Workflow
		connection = execute(command.ChangeIntegrationGrant, owner, "workflow-grant", &connection.Version, command.IntegrationGrantInput{
			ConnectionRef: connection.Ref, WorkflowRef: workflow.Ref, CapabilityKey: scenario.operation, ApprovalPolicy: "HUMAN_EACH_EFFECT", Enabled: true}).Connection
		workflow = execute(command.ValidateWorkflow, owner, "validate", &workflow.Version, command.WorkflowInput{Ref: workflow.Ref}).Workflow
		workflow = execute(command.PublishWorkflow, owner, "publish", &workflow.Version, command.WorkflowInput{Ref: workflow.Ref}).Workflow
		target = entity.RunTarget{Type: "WORKFLOW", Ref: workflow.Ref}
	}
	run := execute(command.LaunchRun, owner, "launch", nil, command.LaunchRunInput{
		ProjectRef: project.Ref, Target: target, Task: "Write once to one approved synthetic page"}).Run
	worker := resolvedTestPrincipal(t, ctx, repository, port.ProofPrincipalInput{ExternalActorID: "kodex-system-subject", ExternalTenantID: "kodex-installation", CallerWorkload: "runtime-controller", Operation: "platform.runtime.execution.claim"}, "runtime-controller")
	leases := execute(command.ClaimExecution, worker, "runtime", nil, command.LeaseInput{WorkloadInstance: "personal-confluence-runtime", Limit: 1}).RuntimeItems
	if len(leases) != 1 {
		t.Fatalf("conditional personal Confluence launch was not claimed: %d", len(leases))
	}
	if stringMap(leases[0], "agentRef") != agent.Ref || (!inWorkflow && stringMap(leases[0], "runRef") != run.Ref) {
		t.Fatal("conditional personal Confluence launch selected another executor")
	}
	invocation, err := service.ResolveIntegrationInvocation(ctx, worker, map[string]string{
		"run_ref": stringMap(leases[0], "runRef"), "node_ref": stringMap(leases[0], "nodeRef"), "connection_ref": connection.Ref,
		"capability_key": scenario.operation, "idempotency_key": "personal-confluence-" + scenario.name}, scenario.input)
	if err != nil || stringMap(invocation, "state") != "WAITING_APPROVAL" {
		t.Fatal("conditional write bypassed Human Gate or failed owner pinning", err)
	}
	if inWorkflow {
		repeated, retryErr := service.ResolveIntegrationInvocation(ctx, worker, map[string]string{
			"run_ref": stringMap(leases[0], "runRef"), "node_ref": stringMap(leases[0], "nodeRef"),
			"connection_ref": connection.Ref, "capability_key": scenario.operation,
			"idempotency_key": "personal-confluence-second-call"}, scenario.input)
		if !errors.Is(retryErr, errs.ErrConflict) || repeated != nil {
			t.Fatal("second invocation duplicated a pending effect", retryErr)
		}
	}
	var storedProfile string
	if err := repository.pool.QueryRow(ctx, `SELECT pin.resource_permission_profile
FROM control_plane.integration_personal_invocation_credentials pin
JOIN control_plane.integration_invocations invocation ON invocation.id=pin.invocation_id
WHERE invocation.ref=$1`, stringMap(invocation, "invocationRef")).Scan(&storedProfile); err != nil || storedProfile != scenario.profile {
		t.Fatal("native credential pin omitted mandatory page permission profile", err)
	}
	_, denied := repository.pool.Exec(ctx, `INSERT INTO control_plane.integration_personal_invocation_credentials
(invocation_id,organization_id,connection_id,root_run_id,subject_id,binding_id,binding_generation,credential_revision_id,definition_digest,configuration_digest,resource_permission_profile)
SELECT pin.invocation_id,pin.organization_id,pin.connection_id,pin.root_run_id,pin.subject_id,pin.binding_id,pin.binding_generation,pin.credential_revision_id,pin.definition_digest,pin.configuration_digest,''
FROM control_plane.integration_personal_invocation_credentials pin
JOIN control_plane.integration_invocations invocation ON invocation.id=pin.invocation_id
WHERE invocation.ref=$1`, stringMap(invocation, "invocationRef"))
	var rejectedProfile *pgconn.PgError
	if !errors.As(denied, &rejectedProfile) || rejectedProfile.Code != "23514" {
		t.Fatal("database accepted an omitted object-check profile", denied)
	}
	gate, err := service.GetOwnerGate(ctx, owner, stringMap(invocation, "gateRef"))
	if err != nil {
		t.Fatal("read synthetic page update Gate", err)
	}
	if mode == confluenceWorkflowApproveAfterCompletion {
		lease := leases[0]
		execute(command.CompleteExecution, worker, "runtime-waiting", nil, command.CompleteExecutionInput{
			NativeSession: nativeCheckpointForClaimFixture(lease),
			LeaseRef:      stringMap(lease, "leaseRef"), Fence: stringMap(lease, "fence"), Generation: runtimeRevisionMapInt64(lease, "generation"),
			Success: true, ResultSummary: "Waiting for the approved page", Usage: turnUsageFixture(),
		})
	}
	if mode == confluenceWorkflowFailureAtGate || mode == confluenceWorkflowApproveAfterFailure {
		lease := leases[0]
		completion := execute(command.CompleteExecution, worker, "runtime-failed", nil, command.CompleteExecutionInput{
			LeaseRef: stringMap(lease, "leaseRef"), Fence: stringMap(lease, "fence"), Generation: runtimeRevisionMapInt64(lease, "generation"),
			SafeErrorCode: "PROVIDER_UNAVAILABLE", Usage: turnUsageFixture(),
		})
		var reason, state, nodeState string
		if err := repository.pool.QueryRow(ctx, `SELECT COALESCE(node.workflow_attempts->-1->>'reason',''),invocation.state,node.state
FROM control_plane.integration_invocations invocation
JOIN control_plane.run_nodes node ON node.id=invocation.node_id AND node.organization_id=invocation.organization_id
WHERE invocation.ref=$1`, stringMap(invocation, "invocationRef")).Scan(&reason, &state, &nodeState); err != nil || reason != "EXECUTION_FAILED" || state != "WAITING_APPROVAL" || nodeState != "FAILED" {
			t.Fatalf("terminal failure lost its recovery journal or changed the unapproved effect: reason=%q state=%q node=%q runtime=%v error=%v", reason, state, nodeState, completion.Runtime, err)
		}
	}
	if mode == confluenceWorkflowFailureAtGate {
		execute(command.ResolveOwnerGate, owner, "reject-unstarted", &gate.Version, command.GateResolutionInput{
			GateRef: gate.Ref, Decision: "REJECT", Comment: "Discard the unstarted synthetic effect.",
		})
		claims := execute(command.ClaimExecution, worker, "recovery-manager", nil, command.LeaseInput{WorkloadInstance: "synthetic-recovery-runtime", Limit: 1}).RuntimeItems
		var step string
		if len(claims) != 1 || repository.pool.QueryRow(ctx, `SELECT workflow_step_key FROM control_plane.run_nodes WHERE ref=$1`, stringMap(claims[0], "nodeRef")).Scan(&step) != nil || step != "workflow.coordinator.exception.1" {
			t.Fatalf("no bounded recovery coordinator was dispatched: step=%q", step)
		}
		return
	}
	execute(command.ResolveOwnerGate, owner, "approve", &gate.Version, command.GateResolutionInput{GateRef: gate.Ref, Decision: "APPROVE"})
	_, _, gateway := resolveIntegrationEffectTestPrincipals(t, ctx, repository)
	work, err := service.ClaimIntegrationInvocations(ctx, gateway, "personal-confluence-gateway", 1)
	if err != nil || len(work) != 1 || stringMap(work[0], "invocationRef") != stringMap(invocation, "invocationRef") ||
		stringMap(work[0], "resourcePermissionProfile") != scenario.profile || work[0]["credential"] != nil {
		t.Fatal("personal page update claim lost mandatory object check", err)
	}
	request := &cp.BeginPersonalIntegrationInvocationRequest{InvocationRef: stringMap(work[0], "invocationRef"), LeaseRef: stringMap(work[0], "leaseRef"), Fence: stringMap(work[0], "fence"), Generation: runtimeRevisionMapInt64(work[0], "generation"), WorkloadInstance: "personal-confluence-gateway"}
	rpc := personalRuntimeRPCClient(t, workers)
	admitted, err := rpc.BeginPersonalIntegrationInvocation(personalRuntimeRPCContext(ctx), request)
	if err != nil || !admitted.GetAdmitted() || admitted.GetCredentialRevision().GetRef() != current.Credential.Ref ||
		admitted.GetResourcePermissionProfile() != scenario.wireProfile {
		t.Fatal("personal Begin lost exact key or object-check profile", err)
	}
	// The adapter's separate HTTP tests prove object permission rejection. This native fixture
	// records recovery observations without claiming an external write or tainting key identity.
	// Отдельные HTTP tests adapter проверяют отказ прав объекта. Native fixture сохраняет
	// recovery observations, не заявляя внешнюю запись и не портя identity ключа.
	if scenario.operation == "confluence.page.update" {
		assertPersonalServerReadRecovery(t, ctx, repository, service, workers, gateway, work[0], request, current.Credential.Ref, "confluence-page:101", map[string]any{"id": "101", "title": "Synthetic page", "version": 3, "status": "current"})
	}
	if mode == confluenceWorkflowApproveAfterFailure || mode == confluenceWorkflowApproveAfterCompletion {
		if stringMap(work[0], "workMode") != "EXECUTE" || request.Generation != 1 {
			t.Fatal("expected the first and only external write")
		}
		assertPersonalServerReadRecovery(t, ctx, repository, service, workers, gateway, work[0], request, current.Credential.Ref, "confluence-page:102", map[string]any{"id": "102", "title": "Synthetic workflow child", "version": 1, "status": "current"})
		if extra, err := service.ClaimIntegrationInvocations(ctx, gateway, request.WorkloadInstance, 1); err != nil || len(extra) != 0 {
			t.Fatal("confirmed personal write was offered again", err)
		}
		claims := execute(command.ClaimExecution, worker, "resume-runtime", nil, command.LeaseInput{WorkloadInstance: "synthetic-resume-runtime", Limit: 1}).RuntimeItems
		expectedStep := "author"
		if mode == confluenceWorkflowApproveAfterFailure {
			expectedStep = "workflow.coordinator.exception.1"
		}
		var step string
		if len(claims) != 1 || repository.pool.QueryRow(ctx, `SELECT workflow_step_key FROM control_plane.run_nodes WHERE ref=$1`, stringMap(claims[0], "nodeRef")).Scan(&step) != nil || step != expectedStep || stringMap(claims[0], "runtimeRevisionRef") == stringMap(leases[0], "runtimeRevisionRef") {
			t.Fatalf("no fresh execution after confirmed write: step=%q claims=%d", step, len(claims))
		}
		if mode == confluenceWorkflowApproveAfterCompletion {
			lease := claims[0]
			execute(command.CompleteExecution, worker, "runtime-report", nil, withCompletionFiles(command.CompleteExecutionInput{
				NativeSession: nativeCheckpointForClaimFixture(lease),
				LeaseRef:      stringMap(lease, "leaseRef"), Fence: stringMap(lease, "fence"), Generation: runtimeRevisionMapInt64(lease, "generation"),
				Success: true, Usage: turnUsageFixture(),
				ResultSummary: `{"schema":"kodex.workflow-result.v1","results":[{"key":"report","source":{"kind":"CURRENT_COMPLETION"}}]}`,
			}, []completionFileFixture{workflowCaptureProgressArtifact("report.md", []byte("Создание страницы подтверждено сверкой.\n"))}))
		}
	}
	retained, err := service.GetPersonalIntegrationCredential(ctx, owner, connection.Ref)
	if err != nil || retained.State != "READY" || retained.Version != current.Version || slices.Contains(retained.VerifiedCapabilities, scenario.operation) {
		t.Fatal("object denial poisoned key readiness or fabricated global WRITE", err)
	}
	fresh, err := service.GetRun(ctx, owner, run.Ref)
	if err != nil {
		t.Fatal(err)
	}
	if mode == confluenceWorkflowApproveAfterCompletion {
		if fresh.State != "SUCCEEDED" {
			t.Fatalf("workflow did not finish after reporting the confirmed write: state=%s", fresh.State)
		}
		return
	}
	execute(command.CancelRun, owner, "cancel", &fresh.Version, command.RunCommandInput{RunRef: run.Ref})
}
