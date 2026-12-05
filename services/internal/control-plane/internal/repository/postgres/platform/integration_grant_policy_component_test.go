package platform

import (
	"context"
	_ "embed"
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/libs/go/integrationpackage"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	port "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	serviceplatform "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/query"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// queryIntegrationGrantPolicyCredentialFixture embeds insertion of one synthetic integration
// credential descriptor and connection-state/version binding for a fixture connection. It stores
// metadata only in the disposable database; no actual credential payload or external secret is
// read.
// queryIntegrationGrantPolicyCredentialFixture встраивает добавление одного синтетического
// integration credential descriptor с привязкой state/version fixture connection. Хранит только
// metadata в disposable БД; actual credential payload или внешний secret не читается.
//
//go:embed testdata/sql/integration_grant_policy_credential_fixture.sql
var queryIntegrationGrantPolicyCredentialFixture string

// TestIntegrationOperationApprovalMinimumComponent verifies versioned settings and narrowed grant
// choices for two operations, two connections and two projects without calling an external API.
// TestIntegrationOperationApprovalMinimumComponent проверяет версионируемые настройки и варианты
// выдачи разрешений для двух операций, подключений и проектов без вызова внешнего API.
func TestIntegrationOperationApprovalMinimumComponent(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, isolatedAssistantComponentDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	const digest = "537a92f2e304a5d670bf0bacc5dfae7d805b981aba5b262d2eb423b1afaaf44e"
	const review = "github.pull_request.review.create"
	const comment = "github.issue.comment.create"
	const scoped = "HUMAN_SCOPED"
	const each = "HUMAN_EACH_EFFECT"
	const none = "NONE"
	repository := newSyntheticRuntimeComponentRepository(t, ctx, pool, func(r *Repository) {
		definitions, err := integrationpackage.LoadShipped()
		if err != nil {
			t.Fatal(err)
		}
		definition, ok := integrationpackage.ResolveShippedRevision(definitions["github"], "6.0.0", digest)
		if !ok {
			t.Fatal("frozen GitHub operation policy fixture is unavailable")
		}
		r.integrationDefinitions["github"] = definition
	})
	seedObservedCatalogFixture(t, ctx, repository)
	proof := port.ProofPrincipalInput{
		ExternalActorID:  "20000000-0000-4000-8000-000000000001",
		ExternalTenantID: "20000000-0000-4000-8000-000000000002",
		CallerWorkload:   "control-api-gateway", Operation: "platform.command.integrations.create",
	}
	owner := resolvedTestPrincipal(t, ctx, repository, proof, proof.CallerWorkload)
	proof.Operation = integrationOperationApprovalsPermission
	settingsOwner := resolvedTestPrincipal(t, ctx, repository, proof, proof.CallerWorkload)
	service, err := serviceplatform.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	run := func(kind command.Kind, actor value.Principal, key string, version *int64, payload any, want error) command.Result {
		t.Helper()
		result, err := service.Execute(ctx, command.Command{
			Kind: kind, Principal: actor, Payload: payload,
			Mutation: value.Mutation{IdempotencyKey: "operation-minimum-" + key, ExpectedVersion: version},
		})
		if !errors.Is(err, want) {
			t.Fatalf("%s/%s: got %v, want %v", kind, key, err, want)
		}
		return result
	}
	create := command.ConnectionInput{
		DefinitionKey: "github", Name: "Repository with explicit minima",
		PublicConfiguration:      map[string]any{"owner": "fixture", "repository": "repository"},
		ApprovalMinimumPolicies:  map[string]string{review: scoped, comment: each},
		ApprovalDefinitionDigest: strings.Repeat("0", 64),
	}
	run(command.CreateConnection, owner, "stale-package", nil, create, errs.ErrVersionMismatch)
	create.ApprovalDefinitionDigest = digest
	primary := run(command.CreateConnection, owner, "primary", nil, create, nil).Connection
	if !maps.Equal(primary.ApprovalMinimumPolicies, create.ApprovalMinimumPolicies) {
		t.Fatal("create did not atomically store the exact operation minima")
	}
	create.Name = "Repository with inherited settings"
	create.ApprovalMinimumPolicies, create.ApprovalDefinitionDigest = nil, ""
	other := run(command.CreateConnection, owner, "other", nil, create, nil).Connection
	for _, connection := range []*entity.IntegrationConnection{primary, other} {
		if _, err := pool.Exec(ctx, queryIntegrationGrantPolicyCredentialFixture, connection.Ref); err != nil {
			t.Fatal("prepare synthetic credential metadata", err)
		}
	}
	read := func(ref string) entity.IntegrationConnection {
		t.Helper()
		connection, err := service.GetIntegrationConnection(ctx, owner, ref)
		if err != nil {
			t.Fatal(err)
		}
		return connection
	}
	left := read(primary.Ref)
	right := read(other.Ref)
	first := run(command.CreateProject, owner, "project-alpha", nil, command.ProjectInput{Name: "Operation minimum Alpha", Language: "en"}, nil).Project
	second := run(command.CreateProject, owner, "project-beta", nil, command.ProjectInput{Name: "Operation minimum Beta", Language: "en"}, nil).Project
	alpha := createLifecycleAgent(t, ctx, service, owner, first.Ref, "minimum-alpha", "Alpha operator")
	beta := createLifecycleAgent(t, ctx, service, owner, second.Ref, "minimum-beta", "Beta operator")
	choices := func(connection, project, agent, capability string) []string {
		t.Helper()
		catalog, err := service.ListIntegrationGrantCapabilityCandidates(ctx, owner, query.IntegrationCandidates{
			Purpose: "GRANT", Context: query.IntegrationCandidateContext{
				ConnectionRef: connection, ProjectRef: project, RecipientKind: "AGENT", RecipientRef: agent,
			}, Filter: query.Filter{Page: query.Page{Size: 64}},
		})
		if err != nil {
			t.Fatal("read operation candidates", err)
		}
		for _, row := range catalog.Items {
			if row.Capability.Key == capability {
				if !row.Grantable {
					t.Fatalf("operation %s is unexpectedly unavailable: %s", capability, row.Reason)
				}
				return row.Capability.AllowedApprovalPolicies
			}
		}
		t.Fatalf("operation %s is absent from %d candidates", capability, len(catalog.Items))
		return nil
	}
	if got := choices(left.Ref, first.Ref, alpha.Ref, review); !slices.Equal(got, []string{each, scoped}) {
		t.Fatalf("review candidates below scoped minimum: %v", got)
	}
	if got := choices(left.Ref, second.Ref, beta.Ref, comment); !slices.Equal(got, []string{each}) {
		t.Fatalf("comment candidates below mandatory approval: %v", got)
	}
	if got := choices(right.Ref, second.Ref, beta.Ref, comment); !slices.Contains(got, none) {
		t.Fatalf("minimum unexpectedly affected another connection: %v", got)
	}
	grant := command.IntegrationGrantInput{ConnectionRef: left.Ref, CapabilityKey: review, AgentRef: alpha.Ref, Enabled: true, ApprovalPolicy: none}
	run(command.ChangeIntegrationGrant, owner, "below-minimum", &left.Version, grant, errs.ErrInvalid)
	grant.ApprovalPolicy, grant.ApprovalScopePaths = scoped, []string{"/pull_request_number"}
	current := run(command.ChangeIntegrationGrant, owner, "compatible", &left.Version, grant, nil).Connection
	if len(current.Grants) != 1 {
		t.Fatal("compatible grant is missing")
	}
	_, err = pool.Exec(ctx, queryIntegrationOperationApprovalWeakenFixture, current.Grants[0].Ref)
	var pgError *pgconn.PgError
	if !errors.As(err, &pgError) || pgError.Code != "23514" {
		t.Fatal("storage admitted a grant below the connection minimum", err)
	}
	settings := command.IntegrationOperationApprovalsInput{
		ConnectionRef: current.Ref, MinimumPolicies: map[string]string{review: each, comment: each},
	}
	run(command.SetIntegrationOperationApprovals, owner, "wrong-operation", &current.Version, settings, errs.ErrForbidden)
	run(command.SetIntegrationOperationApprovals, settingsOwner, "stale-version", &left.Version, settings, errs.ErrVersionMismatch)
	run(command.SetIntegrationOperationApprovals, settingsOwner, "incompatible-active-grant", &current.Version, settings, errs.ErrConflict)
	settings.MinimumPolicies = map[string]string{"github.repository.metadata.read": scoped}
	run(command.SetIntegrationOperationApprovals, settingsOwner, "outside-package-options", &current.Version, settings, errs.ErrInvalid)
	settings.MinimumPolicies = map[string]string{review: scoped}
	saved := run(command.SetIntegrationOperationApprovals, settingsOwner, "save", &current.Version, settings, nil).Connection
	replayed := run(command.SetIntegrationOperationApprovals, settingsOwner, "save", &current.Version, settings, nil).Connection
	unchanged := run(command.SetIntegrationOperationApprovals, settingsOwner, "unchanged", &saved.Version, settings, nil).Connection
	if saved.Version != current.Version+1 || replayed.Version != saved.Version || unchanged.Version != saved.Version ||
		!maps.Equal(saved.ApprovalMinimumPolicies, settings.MinimumPolicies) || !maps.Equal(read(left.Ref).ApprovalMinimumPolicies, settings.MinimumPolicies) ||
		len(saved.Grants) != 1 || saved.Grants[0].Ref != current.Grants[0].Ref || saved.Grants[0].Version != current.Grants[0].Version {
		t.Fatal("version, replay, readback or compatible grant pins changed unexpectedly")
	}
	worker := resolvedTestPrincipal(t, ctx, repository, port.ProofPrincipalInput{
		ExternalActorID: "kodex-system-subject", ExternalTenantID: "kodex-installation",
		CallerWorkload: "runtime-controller", Operation: "platform.runtime.execution.claim",
	}, "runtime-controller")
	active := run(command.LaunchRun, owner, "active-run", nil, command.LaunchRunInput{
		ProjectRef: first.Ref, Title: "Scoped approval fixture", Task: "Prepare a synthetic effect",
		Target: entity.RunTarget{Type: "AGENT", Ref: alpha.Ref},
	}, nil).Run
	claimed := run(command.ClaimExecution, worker, "active-claim", nil, command.LeaseInput{
		WorkloadInstance: "operation-minimum-runtime", Limit: 1,
	}, nil).RuntimeItems
	if len(claimed) != 1 {
		t.Fatal("expected one synthetic runtime claim")
	}
	invocation, err := service.ResolveIntegrationInvocation(ctx, worker, map[string]string{
		"run_ref": active.Ref, "node_ref": stringMap(claimed[0], "nodeRef"), "connection_ref": saved.Ref,
		"capability_key": review, "idempotency_key": "operation-minimum-scoped-effect",
	}, map[string]any{"pull_request_number": 1, "sha": strings.Repeat("a", 40), "body": "Synthetic review", "event": "COMMENT"})
	if err != nil || stringMap(invocation, "state") != "WAITING_APPROVAL" || stringMap(invocation, "gateRef") == "" {
		t.Fatal("compatible grant did not retain its approval path", err)
	}
	settings.MinimumPolicies = map[string]string{}
	run(command.SetIntegrationOperationApprovals, settingsOwner, "clear-during-effect", &saved.Version, settings, errs.ErrConflict)
	activeSnapshot, err := service.GetRun(ctx, owner, active.Ref)
	if err != nil {
		t.Fatal(err)
	}
	run(command.CancelRun, owner, "cancel-active", &activeSnapshot.Version, command.RunCommandInput{
		RunRef: active.Ref, Reason: "Synthetic policy fixture cleanup",
	}, nil)
	cleared := run(command.SetIntegrationOperationApprovals, settingsOwner, "clear", &saved.Version, settings, nil).Connection
	if cleared.Version != saved.Version+1 || len(cleared.ApprovalMinimumPolicies) != 0 ||
		!slices.Contains(choices(left.Ref, first.Ref, alpha.Ref, review), none) || len(read(right.Ref).ApprovalMinimumPolicies) != 0 {
		t.Fatal("reset failed to restore the pinned package options for the exact connection")
	}
}

// queryIntegrationOperationApprovalWeakenFixture attempts to weaken a synthetic grant directly.
// queryIntegrationOperationApprovalWeakenFixture проверяет запрет прямого ослабления синтетического разрешения.
//
//go:embed testdata/sql/integration_operation_approval_weaken_fixture.sql
var queryIntegrationOperationApprovalWeakenFixture string

// TestIntegrationGrantApprovalPoliciesComponent checks NONE, HUMAN_EACH_EFFECT and HUMAN_SCOPED
// grants through persistence/replay, immutable runtime pins, active-policy conflicts, owner gating
// and exact invocation claims. Synthetic completion/rejection must retain safe typed callback
// provenance without presenting failed effects as success; cancel graph/replay assertions remain
// delegated to their existing fixture helper. It uses disposable PostgreSQL and no live
// GitHub/model/adapter.
// TestIntegrationGrantApprovalPoliciesComponent проверяет grants NONE, HUMAN_EACH_EFFECT и
// HUMAN_SCOPED через persistence/replay, immutable runtime pins, active-policy conflicts, owner
// gates и точные invocation claims. Синтетические completion/rejection обязаны сохранять
// безопасную typed callback provenance без выдачи failed effects за успех; cancel graph/replay
// assertions остаются у прежнего fixture helper. Использует disposable PostgreSQL без live
// GitHub/model/adapter.
func TestIntegrationGrantApprovalPoliciesComponent(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, isolatedAssistantComponentDSN(t))
	if err != nil {
		t.Fatal("open isolated grant-policy PostgreSQL")
	}
	defer pool.Close()
	r := newSyntheticRuntimeComponentRepository(t, ctx, pool, func(r *Repository) {
		definitions, err := integrationpackage.LoadShipped()
		if err != nil {
			t.Fatal(err)
		}
		previous, ok := integrationpackage.ResolveShippedRevision(definitions["github"], "6.0.0", "537a92f2e304a5d670bf0bacc5dfae7d805b981aba5b262d2eb423b1afaaf44e")
		if !ok {
			t.Fatal("frozen COMMENT-only GitHub policy fixture is unavailable")
		}
		r.integrationDefinitions["github"] = previous
	})
	seedObservedCatalogFixture(t, ctx, r)
	principal := func(workload, operation, actor, tenant string) value.Principal {
		return resolvedTestPrincipal(t, ctx, r, port.ProofPrincipalInput{ExternalActorID: actor, ExternalTenantID: tenant, CallerWorkload: workload, Operation: operation}, workload)
	}
	owner := principal("control-api-gateway", "platform.command.integrations.create", "20000000-0000-4000-8000-000000000001", "20000000-0000-4000-8000-000000000002")
	worker := principal("runtime-controller", "platform.runtime.execution.claim", "kodex-system-subject", "kodex-installation")
	gateway := principal("integration-gateway", "platform.runtime.integrations.claim", "kodex-system-subject", "kodex-installation")
	service, err := serviceplatform.New(r)
	if err != nil {
		t.Fatal(err)
	}
	execute := func(kind command.Kind, p value.Principal, key string, version *int64, payload any) command.Result {
		t.Helper()
		result, err := service.Execute(ctx, command.Command{Kind: kind, Principal: p, Mutation: value.Mutation{IdempotencyKey: "policy-" + key, ExpectedVersion: version}, Payload: payload})
		if err != nil {
			t.Fatalf("execute %s: %v", kind, err)
		}
		return result
	}
	connection := execute(command.CreateConnection, owner, "connection", nil, command.ConnectionInput{DefinitionKey: "github", Name: "Policy repository", PublicConfiguration: map[string]any{"owner": "fixture", "repository": "repository"}}).Connection
	if _, err = pool.Exec(ctx, queryIntegrationGrantPolicyCredentialFixture, connection.Ref); err != nil {
		t.Fatal("prepare synthetic credential metadata")
	}
	project := execute(command.CreateProject, owner, "project", nil, command.ProjectInput{Name: "Grant policies", Language: "en"}).Project
	agent := createLifecycleAgent(t, ctx, service, owner, project.Ref, "policy-agent", "Policy operator")
	for _, policy := range []string{"NONE", "HUMAN_EACH_EFFECT", "HUMAN_SCOPED"} {
		t.Run(policy, func(t *testing.T) {
			fresh, err := service.GetIntegrationConnection(ctx, owner, connection.Ref)
			if err != nil {
				t.Fatal(err)
			}
			paths := []string{}
			if policy == "HUMAN_SCOPED" {
				paths = []string{"/pull_request_number"}
			}
			input := command.IntegrationGrantInput{ConnectionRef: connection.Ref, CapabilityKey: "github.pull_request.review.create", AgentRef: agent.Ref, Enabled: true, ApprovalPolicy: policy, ApprovalScopePaths: paths}
			granted := execute(command.ChangeIntegrationGrant, owner, policy+"-grant", &fresh.Version, input).Connection
			if len(granted.Grants) != 1 || granted.Grants[0].ApprovalPolicy != policy {
				t.Fatal("selected grant policy was not persisted")
			}
			replayed := execute(command.ChangeIntegrationGrant, owner, policy+"-grant", &fresh.Version, input).Connection
			if len(replayed.Grants) != 1 || replayed.Grants[0].Version != granted.Grants[0].Version {
				t.Fatal("grant receipt replay changed version")
			}
			for _, invalid := range []string{"", "UNKNOWN"} {
				bad := input
				bad.ApprovalPolicy = invalid
				if _, err := service.Execute(ctx, command.Command{Kind: command.ChangeIntegrationGrant, Principal: owner, Mutation: value.Mutation{IdempotencyKey: "policy-invalid-" + policy + invalid, ExpectedVersion: &granted.Version}, Payload: bad}); !errors.Is(err, errs.ErrInvalid) {
					t.Fatal("invalid selected policy accepted")
				}
			}
			run := execute(command.LaunchRun, owner, policy+"-run", nil, command.LaunchRunInput{ProjectRef: project.Ref, Title: "Policy effect", Task: "Synthetic effect", Target: entity.RunTarget{Type: "AGENT", Ref: agent.Ref}}).Run
			claimed := execute(command.ClaimExecution, worker, policy+"-runtime", nil, command.LeaseInput{WorkloadInstance: "policy-runtime", Limit: 1}).RuntimeItems
			if len(claimed) != 1 {
				t.Fatal("runtime was not claimed")
			}
			grants, ok := claimed[0]["integrationGrants"].([]map[string]string)
			if !ok || len(grants) != 1 || grants[0]["approvalPolicy"] != policy || grants[0]["grantVersion"] == "" {
				t.Fatal("immutable runtime lost grant policy/version")
			}
			call := func(key, event string) (map[string]any, error) {
				return service.ResolveIntegrationInvocation(ctx, worker, map[string]string{"run_ref": run.Ref, "node_ref": stringMap(claimed[0], "nodeRef"), "connection_ref": connection.Ref, "capability_key": input.CapabilityKey, "idempotency_key": key}, map[string]any{"pull_request_number": 1, "sha": strings.Repeat("a", 40), "body": "Fixture review", "event": event})
			}
			if policy == "NONE" {
				if _, err := call("policy-forbidden-review", "APPROVE"); !errors.Is(err, errs.ErrForbidden) {
					t.Fatal("autonomous approve accepted")
				}
			}
			invocation, err := call("policy-effect-"+policy, "COMMENT")
			if err != nil {
				t.Fatal(err)
			}
			wantState := "READY"
			if policy != "NONE" {
				wantState = "WAITING_APPROVAL"
			}
			if stringMap(invocation, "state") != wantState {
				t.Fatal("policy gate state differs")
			}
			bad := input
			bad.ApprovalPolicy = "HUMAN_EACH_EFFECT"
			bad.ApprovalScopePaths = nil
			if policy == "HUMAN_EACH_EFFECT" {
				bad.ApprovalPolicy = "NONE"
			}
			if _, err := service.Execute(ctx, command.Command{Kind: command.ChangeIntegrationGrant, Principal: owner, Mutation: value.Mutation{IdempotencyKey: "policy-active-change-" + policy, ExpectedVersion: &granted.Version}, Payload: bad}); !errors.Is(err, errs.ErrConflict) {
				t.Fatal("active grant policy changed")
			}
			if policy != "NONE" {
				execute(command.CompleteExecution, worker, policy+"-original-complete", nil, command.CompleteExecutionInput{NativeSession: nativeCheckpointForClaimFixture(claimed[0]),
					LeaseRef: stringMap(claimed[0], "leaseRef"), Fence: stringMap(claimed[0], "fence"),
					Generation: runtimeRevisionMapInt64(claimed[0], "generation"), Success: true,
					ResultSummary: "Waiting for the synthetic integration result", Usage: turnUsageFixture(),
				})
				before, err := service.ClaimIntegrationInvocations(ctx, gateway, "policy-gateway", 1)
				if err != nil || len(before) != 0 {
					t.Fatal("unapproved effect was claimed")
				}
				gate, err := service.GetOwnerGate(ctx, owner, stringMap(invocation, "gateRef"))
				if err != nil {
					t.Fatal(err)
				}
				execute(command.ResolveOwnerGate, owner, policy+"-approval", &gate.Version, command.GateResolutionInput{GateRef: gate.Ref, Decision: "APPROVE"})
			}
			work, err := service.ClaimIntegrationInvocations(ctx, gateway, "policy-gateway", 1)
			if err != nil || len(work) != 1 {
				t.Fatalf("approved effect claim: %v", err)
			}
			if stringMap(work[0], "approvalPolicy") != policy || stringMap(work[0], "grantRef") != granted.Grants[0].Ref || work[0]["grantVersion"] != granted.Grants[0].Version {
				t.Fatal("claim lost exact selected grant pins")
			}
			execute(command.CompleteIntegrationInvocation, gateway, policy+"-failure", nil, command.IntegrationInvocationInput{InvocationRef: stringMap(work[0], "invocationRef"), LeaseRef: stringMap(work[0], "leaseRef"), Fence: stringMap(work[0], "fence"), Generation: work[0]["generation"].(int64), SafeErrorCode: "INTEGRATION_REQUEST_REJECTED"})
			if policy != "NONE" {
				events, _, _, readErr := service.ListRunEvents(ctx, owner, query.Filter{ResourceRef: run.Ref, Limit: 500})
				if readErr != nil {
					t.Fatal("read integration callback", readErr)
				}
				found := false
				for _, event := range events {
					if event.Delta.Message == nil || event.Delta.Message.Source.Origin != "CALLBACK_CONTINUATION" {
						continue
					}
					found = true
					if event.Actor.Kind != "AGENT" || event.Delta.Message.Text != callbackContinuationPublicText || event.Delta.Node == nil || event.Delta.Node.InputSummary != callbackContinuationPublicText {
						t.Fatal("integration callback exposed runtime instruction or inferred a successful effect")
					}
				}
				if !found {
					t.Fatal("integration failure continuation lost typed source")
				}
			}
			freshRun, err := service.GetRun(ctx, owner, run.Ref)
			if err != nil {
				t.Fatal(err)
			}
			execute(command.CancelRun, owner, policy+"-cancel", &freshRun.Version, command.RunCommandInput{RunRef: run.Ref, Reason: "Synthetic policy fixture cleanup"})
			if policy == "HUMAN_EACH_EFFECT" {
				run = execute(command.LaunchRun, owner, "reject-callback-run", nil, command.LaunchRunInput{ProjectRef: project.Ref, Title: "Rejected effect", Task: "Synthetic rejected effect", Target: entity.RunTarget{Type: "AGENT", Ref: agent.Ref}}).Run
				claimed = execute(command.ClaimExecution, worker, "reject-callback-runtime", nil, command.LeaseInput{WorkloadInstance: "policy-runtime", Limit: 1}).RuntimeItems
				if len(claimed) != 1 {
					t.Fatal("rejected callback origin runtime was not claimed")
				}
				rejected, err := call("policy-rejected-effect", "COMMENT")
				if err != nil {
					t.Fatal(err)
				}
				execute(command.CompleteExecution, worker, "reject-original-complete", nil, command.CompleteExecutionInput{NativeSession: nativeCheckpointForClaimFixture(claimed[0]), LeaseRef: stringMap(claimed[0], "leaseRef"), Fence: stringMap(claimed[0], "fence"), Generation: runtimeRevisionMapInt64(claimed[0], "generation"), Success: true, ResultSummary: "Waiting for the owner decision", Usage: turnUsageFixture()})
				gate, err := service.GetOwnerGate(ctx, owner, stringMap(rejected, "gateRef"))
				if err != nil {
					t.Fatal(err)
				}
				execute(command.ResolveOwnerGate, owner, "reject-callback-gate", &gate.Version, command.GateResolutionInput{GateRef: gate.Ref, Decision: "REJECT"})
				events, _, _, readErr := service.ListRunEvents(ctx, owner, query.Filter{ResourceRef: run.Ref, Limit: 500})
				if readErr != nil {
					t.Fatal(readErr)
				}
				found := false
				for _, event := range events {
					if event.Delta.Message != nil && event.Delta.Message.Source.Origin == "CALLBACK_CONTINUATION" {
						found = true
						if event.Delta.Message.Text != callbackContinuationPublicText {
							t.Fatal("rejected invocation was presented as successful or exposed runtime input")
						}
					}
				}
				if !found {
					t.Fatal("owner rejection did not preserve callback origin")
				}
				freshRun, err = service.GetRun(ctx, owner, run.Ref)
				if err != nil {
					t.Fatal(err)
				}
				execute(command.CancelRun, owner, "reject-callback-cancel", &freshRun.Version, command.RunCommandInput{RunRef: run.Ref, Reason: "Synthetic rejected callback cleanup"})
			}
		})
	}
	t.Run("cancel_project_graph", func(t *testing.T) {
		exerciseIntegrationCancelGraph(t, ctx, pool, service, owner, worker, gateway, connection.Ref, "cancel-project", func(key, policy string) {
			fresh, err := service.GetIntegrationConnection(ctx, owner, connection.Ref)
			if err != nil {
				t.Fatal(err)
			}
			paths := []string{}
			if policy == "HUMAN_SCOPED" {
				paths = []string{"/pull_request_number"}
			}
			execute(command.ChangeIntegrationGrant, owner, "cancel-project-"+key+"-grant", &fresh.Version, command.IntegrationGrantInput{ConnectionRef: connection.Ref, CapabilityKey: "github.pull_request.review.create", AgentRef: agent.Ref, Enabled: true, ApprovalPolicy: policy, ApprovalScopePaths: paths})
		}, func(key string) string {
			return execute(command.LaunchRun, owner, "cancel-project-"+key+"-run", nil, command.LaunchRunInput{ProjectRef: project.Ref, Title: "Cancel graph", Task: "Synthetic cancelled integration graph", Target: entity.RunTarget{Type: "AGENT", Ref: agent.Ref}}).Run.Ref
		})
	})
}
