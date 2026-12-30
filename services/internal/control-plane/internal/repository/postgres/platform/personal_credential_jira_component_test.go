package platform

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode/utf16"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/libs/go/integrationpackage"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	port "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	platformservice "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/jackc/pgx/v5/pgconn"
)

// queryJiraDescriptionRecoveryProof reads only receipt cardinality and safe audit evidence for the original Jira effect.
// queryJiraDescriptionRecoveryProof читает только число квитанций и признак безопасной записи аудита исходного действия Jira.
//
//go:embed testdata/sql/jira_description_recovery_proof.sql
var queryJiraDescriptionRecoveryProof string

// TestJiraDescriptionComponent exercises per-effect Jira approval, read receipts and one-time execution in an isolated project.
// TestJiraDescriptionComponent проверяет согласование Jira, квитанции чтения и единственное исполнение в отдельном проекте.
func TestJiraDescriptionComponent(t *testing.T) {
	ctx := t.Context()
	pool := newIsolatedAssistantComponentPool(t, ctx)
	defer pool.Close()
	repository, _, owner, _, _ := newReadyAssistantComponentService(t, ctx, pool)
	service, err := platformservice.New(repository, platformservice.WithCredentialMaterializer(&personalCredentialComponentMaterializer{}))
	if err != nil {
		t.Fatal(err)
	}
	assertPersonalJiraResourcePermissions(t, ctx, repository, service, owner)
}

// assertPersonalJiraResourcePermissions exercises all Server write profiles through native
// verification, launch, Human Gate, DB pin, worker claim and one-time Begin RPC. External READ
// proofs and object denials are synthetic; this proves no live Jira permission or HTTP effect.
// assertPersonalJiraResourcePermissions проверяет все профили записи Server через native
// verification, launch, Human Gate, DB pin, worker claim и одноразовый Begin RPC. Внешние READ
// proofs и object denials синтетические; живые Jira права и HTTP effects не подтверждаются.
func assertPersonalJiraResourcePermissions(t *testing.T, ctx context.Context, repository *Repository, service *platformservice.Service, owner value.Principal) {
	t.Helper()
	workers, err := platformservice.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	execute := newComponentCommandExecutor(t, ctx, service, "personal-jira-")
	connection := execute(command.CreateConnection, owner, "connection", nil, command.ConnectionInput{
		DefinitionKey: "jira-server-dc", Name: "Synthetic personal issues", PublicConfiguration: map[string]any{
			"base_url": "https://issues.example.invalid", "context_path": "/tracker", "project_key": "DEMO", "issue_type": "Task", "auth_scheme": "BEARER",
			"description_renderer": "WIKI", "description_limit": "32767",
			"issue_create_fields": `{"hours":{"id":"customfield_11002","type":"NUMBER"},"epic":{"id":"customfield_11003","type":"ISSUE_KEY"}}`}}).Connection
	connection = execute(command.SetConnectionEnabled, owner, "disable", &connection.Version, command.ConnectionInput{Ref: connection.Ref, Enabled: false}).Connection
	owner.Permission = "platform.integrations.credential-policy.set"
	connection = execute(command.SetIntegrationCredentialPolicy, owner, "policy", &connection.Version, command.IntegrationCredentialPolicyInput{ConnectionRef: connection.Ref, Policy: entity.IntegrationCredentialInitiatorRequired}).Connection
	owner.Permission = "platform.command.integrations.enable"
	connection = execute(command.SetConnectionEnabled, owner, "enable", &connection.Version, command.ConnectionInput{Ref: connection.Ref, Enabled: true}).Connection
	owner.Permission = "platform.personal-integrations.create"
	binding := execute(command.CreatePersonalIntegrationCredential, owner, "binding", nil, command.PersonalIntegrationCredentialInput{ConnectionRef: connection.Ref, ExpectedConnectionVersion: connection.Version}).PersonalIntegrationCredential
	owner.Permission = "platform.personal-integrations.configure"
	configured, err := service.ConfigurePersonalIntegrationCredential(ctx, owner, value.Mutation{IdempotencyKey: "personal-jira-key", ExpectedVersion: &binding.Version}, connection.Ref, connection.Version, []byte("synthetic-jira-personal-key"))
	if err != nil {
		t.Fatal("configure personal Jira key", err)
	}
	owner.Permission = "platform.personal-integrations.test"
	execute(command.TestPersonalIntegrationCredential, owner, "verify", &configured.Version, command.PersonalIntegrationCredentialInput{ConnectionRef: connection.Ref, ExpectedConnectionVersion: connection.Version})
	verifier := resolvedTestPrincipal(t, ctx, repository, port.ProofPrincipalInput{ExternalActorID: "kodex-system-subject", ExternalTenantID: "kodex-installation", CallerWorkload: "integration-gateway", Operation: "platform.personal-integration-tests.claim"}, "integration-gateway")
	claims, err := workers.ClaimPersonalIntegrationCredentialTests(ctx, verifier, "personal-jira-verifier", 1)
	if err != nil || len(claims) != 1 || stringMap(claims[0], "connectionRef") != connection.Ref {
		t.Fatal("claim personal Jira verification", err)
	}
	probe := personalTestCompletionFromClaim(claims[0])
	verifier.Permission = "platform.personal-integration-tests.begin"
	if err := workers.BeginPersonalIntegrationCredentialProbe(ctx, verifier, probe); err != nil {
		t.Fatal("begin personal Jira verification", err)
	}
	probe.Outcome, probe.ConfirmedCapabilityKeys = entity.PersonalIntegrationCredentialAuthenticated, []string{"jira.project.read", "jira.identity.read"}
	verifier.Permission = "platform.personal-integration-tests.complete"
	execute(command.CompletePersonalIntegrationCredentialTest, verifier, "verified", nil, probe)
	owner.Permission = "platform.personal-integrations.get"
	current, err := service.GetPersonalIntegrationCredential(ctx, owner, connection.Ref)
	if err != nil || current.State != "READY" || len(current.VerifiedCapabilities) != 2 {
		t.Fatal("personal Jira key lost exact READ-only verification", err)
	}
	project := execute(command.CreateProject, owner, "project", nil, command.ProjectInput{Name: "Synthetic personal Jira writes", Language: "ru"}).Project
	agent := createLifecycleAgent(t, ctx, service, owner, project.Ref, "personal-jira-writer", "Personal issue editor")
	operations := []string{integrationpackage.JiraDescriptionUpdate, "jira.issue.create", "jira.issue.comment.write", "jira.issue.transition.apply"}
	connection = execute(command.ChangeIntegrationGrant, owner, "grant-read", &connection.Version, command.IntegrationGrantInput{ConnectionRef: connection.Ref, AgentRef: agent.Ref, CapabilityKey: "jira.issue.read", ApprovalPolicy: "NONE", Enabled: true}).Connection
	for _, operation := range operations {
		connection = execute(command.ChangeIntegrationGrant, owner, "grant-"+operation, &connection.Version, command.IntegrationGrantInput{ConnectionRef: connection.Ref, AgentRef: agent.Ref, CapabilityKey: operation, ApprovalPolicy: "HUMAN_EACH_EFFECT", Enabled: true}).Connection
	}
	run := execute(command.LaunchRun, owner, "launch", nil, command.LaunchRunInput{ProjectRef: project.Ref, Target: entity.RunTarget{Type: "AGENT", Ref: agent.Ref}, Task: "Perform only explicitly approved synthetic issue actions"}).Run
	worker := resolvedTestPrincipal(t, ctx, repository, port.ProofPrincipalInput{ExternalActorID: "kodex-system-subject", ExternalTenantID: "kodex-installation", CallerWorkload: "runtime-controller", Operation: "platform.runtime.execution.claim"}, "runtime-controller")
	leases := execute(command.ClaimExecution, worker, "runtime", nil, command.LeaseInput{WorkloadInstance: "personal-jira-runtime", Limit: 1}).RuntimeItems
	if len(leases) != 1 || stringMap(leases[0], "runRef") != run.Ref {
		t.Fatal("conditional personal Jira launch was not claimed")
	}
	_, _, gateway := resolveIntegrationEffectTestPrincipals(t, ctx, repository)
	rpc := personalRuntimeRPCClient(t, workers)
	before := strings.Repeat("A & B ", 5300) + "конец исходника"
	before += strings.Repeat("Z", 32768-len(before))
	after := "||Поле||Значение||\n|ссылка|[Документ|https://example.invalid]|\n* Пункт 🟢\nконец новой редакции"
	after += strings.Repeat("Z", 16384-len(after))
	editorLimit := len(utf16.Encode([]rune(after)))
	read, err := service.ResolveIntegrationInvocation(ctx, worker, map[string]string{"run_ref": run.Ref, "node_ref": stringMap(leases[0], "nodeRef"), "connection_ref": connection.Ref, "capability_key": "jira.issue.read", "idempotency_key": "jira-source-read"}, map[string]any{"issue_key": "DEMO-1", "for_description_update": true})
	if err != nil || stringMap(read, "state") != "READY" {
		t.Fatal("resolve Jira source read", err)
	}
	reads, err := service.ClaimIntegrationInvocations(ctx, gateway, "personal-jira-gateway", 1)
	if err != nil || len(reads) != 1 {
		t.Fatal("claim Jira source read", err)
	}
	source := reads[0]
	start := &cp.BeginPersonalIntegrationInvocationRequest{InvocationRef: stringMap(source, "invocationRef"), LeaseRef: stringMap(source, "leaseRef"), Fence: stringMap(source, "fence"), Generation: runtimeRevisionMapInt64(source, "generation"), WorkloadInstance: "personal-jira-gateway"}
	if admission, err := rpc.BeginPersonalIntegrationInvocation(personalRuntimeRPCContext(ctx), start); err != nil || !admission.GetAdmitted() {
		t.Fatal("Jira source read refused", err)
	}
	summary := asJSON(map[string]string{"key": "DEMO-1", "issue_id": "123", "summary": "Proposal", "status": "Open", "description": before, "description_sha256": strings.Repeat("a", 64), "updated": "2026-12-29T11:00:00.000+0400"})
	hash := sha256.Sum256(summary)
	execute(command.CompleteIntegrationInvocation, gateway, "complete-source", nil, command.IntegrationInvocationInput{InvocationRef: start.InvocationRef, LeaseRef: start.LeaseRef, Fence: start.Fence, Generation: start.Generation, Success: true, ResultSummary: string(summary), EffectKey: stringMap(source, "effectKey"), InputDigest: stringMap(source, "inputDigest"), ProviderEffectRef: "jira-description-source:DEMO-1:" + strconv.Itoa(editorLimit), ResponseDigest: hex.EncodeToString(hash[:])})
	storedRead, err := service.GetIntegrationInvocation(ctx, gateway, start.InvocationRef)
	receipt := stringMap(storedRead, "effectReceiptRef")
	if err != nil || receipt == "" {
		t.Fatal("Jira source did not receive an immutable receipt", err)
	}
	for _, operation := range operations {
		contract, exists := integrationpackage.CredentialResourcePermissionContractFor("jira-server-dc", operation)
		if !exists || slices.Contains(current.VerifiedCapabilities, operation) {
			t.Fatal("Jira profile missing or global WRITE fabricated")
		}
		input := map[string]any{"summary": "Synthetic issue", "description": "Synthetic body"}
		if operation == "jira.issue.create" {
			input["fields_json"], input["reporter_self"] = `{"hours":0,"epic":"DEMO-42"}`, true
		}
		if operation == "jira.issue.comment.write" {
			input = map[string]any{"issue_key": "DEMO-1", "body": "Synthetic comment"}
		} else if operation == "jira.issue.transition.apply" {
			input = map[string]any{"issue_key": "DEMO-1", "transition_id": "11"}
		} else if operation == integrationpackage.JiraDescriptionUpdate {
			input = map[string]any{"issue_key": "DEMO-1", "source_receipt_ref": receipt, "description_wiki": after}
			tooLong := map[string]any{"issue_key": "DEMO-1", "source_receipt_ref": receipt, "description_wiki": strings.Repeat("X", editorLimit+1)}
			if _, err := service.ResolveIntegrationInvocation(ctx, worker, map[string]string{"run_ref": run.Ref, "node_ref": stringMap(leases[0], "nodeRef"), "connection_ref": connection.Ref, "capability_key": operation, "idempotency_key": "jira-editor-limit"}, tooLong); !errors.Is(err, errs.ErrInvalid) {
				t.Fatal("proposal above the editor limit did not fail validation before approval", err)
			}
			for key, bad := range map[string]any{"issue_key": "DEMO-2", "source_receipt_ref": "efr_foreign123", "current_description": "forged", "description_wiki": "[link](https://example.invalid)", "summary": "unauthorized"} {
				invalid := map[string]any{"issue_key": "DEMO-1", "source_receipt_ref": receipt, "description_wiki": after}
				invalid[key] = bad
				if _, err := service.ResolveIntegrationInvocation(ctx, worker, map[string]string{"run_ref": run.Ref, "node_ref": stringMap(leases[0], "nodeRef"), "connection_ref": connection.Ref, "capability_key": operation, "idempotency_key": "jira-forged-" + key}, invalid); err == nil {
					t.Fatal("forged Jira update was admitted", key)
				}
			}
		}
		invocation, err := service.ResolveIntegrationInvocation(ctx, worker, map[string]string{"run_ref": run.Ref, "node_ref": stringMap(leases[0], "nodeRef"), "connection_ref": connection.Ref, "capability_key": operation, "idempotency_key": "personal-jira-" + operation}, input)
		if err != nil || stringMap(invocation, "state") != "WAITING_APPROVAL" {
			t.Fatal("personal Jira write bypassed Human Gate or failed exact pinning", operation, err)
		}
		var storedProfile string
		if err := repository.pool.QueryRow(ctx, `SELECT pin.resource_permission_profile FROM control_plane.integration_personal_invocation_credentials pin
JOIN control_plane.integration_invocations invocation ON invocation.id=pin.invocation_id WHERE invocation.ref=$1`, stringMap(invocation, "invocationRef")).Scan(&storedProfile); err != nil || storedProfile != contract.Profile {
			t.Fatal("personal Jira DB pin lost its exact profile", err)
		}
		for _, wrong := range []string{"", integrationpackage.CredentialResourcePermissionConfluencePageUpdateV1} {
			_, err := repository.pool.Exec(ctx, `INSERT INTO control_plane.integration_personal_invocation_credentials
(invocation_id,organization_id,connection_id,root_run_id,subject_id,binding_id,binding_generation,credential_revision_id,definition_digest,configuration_digest,resource_permission_profile)
SELECT pin.invocation_id,pin.organization_id,pin.connection_id,pin.root_run_id,pin.subject_id,pin.binding_id,pin.binding_generation,pin.credential_revision_id,pin.definition_digest,pin.configuration_digest,$2
FROM control_plane.integration_personal_invocation_credentials pin
JOIN control_plane.integration_invocations invocation ON invocation.id=pin.invocation_id WHERE invocation.ref=$1`, stringMap(invocation, "invocationRef"), wrong)
			var rejected *pgconn.PgError
			if !errors.As(err, &rejected) || rejected.Code != "23514" {
				t.Fatal("database accepted a missing or foreign personal Jira profile", err)
			}
		}
		gate, err := service.GetOwnerGate(ctx, owner, stringMap(invocation, "gateRef"))
		if err != nil {
			t.Fatal(err)
		}
		if operation == "jira.issue.create" {
			if gate.IntegrationIntent == nil {
				t.Fatal("Jira create gate omitted canonical intent")
			}
			preview, _ := json.Marshal(gate.IntegrationIntent.EffectPreview)
			var observed map[string]any
			if json.Unmarshal(preview, &observed) != nil || observed["contentComplete"] != true {
				t.Fatal("Jira custom input preview is incomplete")
			}
			seen := map[string]bool{}
			for _, item := range observed["fields"].([]any) {
				field := item.(map[string]any)
				key := field["key"].(string)
				if key == "fields_json" || key == "reporter_self" {
					if field["value"] != input[key] || field["opaque"] != false {
						t.Fatal("native gate changed Jira create intent")
					}
					seen[key] = true
				}
			}
			if len(seen) != 2 {
				t.Fatal("native gate hid Jira custom fields or self reporter")
			}
		}
		if operation == integrationpackage.JiraDescriptionUpdate {
			if gate.IntegrationIntent == nil || gate.IntegrationIntent.EffectPreview["approvalAvailable"] != true {
				t.Fatal("description gate lost its complete preview")
			}
			seen := map[string]any{}
			for _, item := range gate.IntegrationIntent.EffectPreview["fields"].([]any) {
				field := item.(map[string]any)
				seen[field["key"].(string)] = field["value"]
			}
			if seen["current_description"] != before || seen["description_wiki"] != after || seen["issue_key"] != "DEMO-1" || seen["summary"] != nil {
				t.Fatal("description preview changed target or content")
			}
			if unapproved, err := service.ClaimIntegrationInvocations(ctx, gateway, "personal-jira-gateway", 1); err != nil || len(unapproved) != 0 {
				t.Fatal("description was claimed before approval", err)
			}
		}
		execute(command.ResolveOwnerGate, owner, "approve-"+operation, &gate.Version, command.GateResolutionInput{GateRef: gate.Ref, Decision: "APPROVE"})
		work, err := service.ClaimIntegrationInvocations(ctx, gateway, "personal-jira-gateway", 1)
		if err != nil || len(work) != 1 || stringMap(work[0], "invocationRef") != stringMap(invocation, "invocationRef") || stringMap(work[0], "resourcePermissionProfile") != contract.Profile || work[0]["credential"] != nil {
			t.Fatal("personal Jira claim lost mandatory permission check", err)
		}
		if operation == integrationpackage.JiraDescriptionUpdate {
			bounded, ok := work[0]["boundedInput"].(map[string]any)
			if !ok || bounded["current_description"] != before || bounded["description_wiki"] != after {
				t.Fatal("worker claim lost the full approved Jira text")
			}
		}
		if operation == "jira.issue.create" {
			bounded, ok := work[0]["boundedInput"].(map[string]any)
			configuration, configured := work[0]["configuration"].(map[string]any)
			if !ok || !configured || bounded["fields_json"] != input["fields_json"] || bounded["reporter_self"] != true || configuration["issue_create_fields"] != connection.PublicConfiguration["issue_create_fields"] {
				t.Fatal("worker claim changed approved Jira input or configuration snapshot")
			}
		}
		request := &cp.BeginPersonalIntegrationInvocationRequest{InvocationRef: stringMap(work[0], "invocationRef"), LeaseRef: stringMap(work[0], "leaseRef"), Fence: stringMap(work[0], "fence"), Generation: runtimeRevisionMapInt64(work[0], "generation"), WorkloadInstance: "personal-jira-gateway"}
		admitted, err := rpc.BeginPersonalIntegrationInvocation(personalRuntimeRPCContext(ctx), request)
		if err != nil || !admitted.GetAdmitted() || admitted.GetCredentialRevision().GetRef() != current.Credential.Ref || admitted.GetResourcePermissionProfile().String() != "INTEGRATION_CREDENTIAL_RESOURCE_PERMISSION_PROFILE_"+contract.Profile {
			t.Fatal("personal Jira Begin lost root key or exact profile", err)
		}
		if operation == integrationpackage.JiraDescriptionUpdate {
			assertPersonalServerReadRecovery(t, ctx, repository, service, workers, gateway, work[0], request, current.Credential.Ref, "jira-description:123", map[string]any{"issue_key": "DEMO-1", "issue_id": "123", "updated": "2026-12-29T11:03:00.000+0400", "description_sha256": strings.Repeat("b", 64)})
			var receipts, audits int
			var safe bool
			if err := repository.pool.QueryRow(ctx, queryJiraDescriptionRecoveryProof, request.InvocationRef, stringMap(work[0], "effectKey"), "jira-description:123").Scan(&receipts, &audits, &safe); err != nil || receipts != 1 || audits != 3 || !safe {
				t.Fatalf("Jira recovery evidence mismatch: receipts=%d audits=%d safe=%t error=%v", receipts, audits, safe, err != nil)
			}
			continue
		}
		if operation == "jira.issue.create" || operation == "jira.issue.comment.write" {
			output := map[string]any{"id": "1", "key": "DEMO-1"}
			providerRef := "jira-issue:DEMO-1"
			if operation == "jira.issue.comment.write" {
				output = map[string]any{"comment_id": "801", "issue_key": "DEMO-1"}
				providerRef = "jira-comment:801"
			}
			assertPersonalServerReadRecovery(t, ctx, repository, service, workers, gateway, work[0], request, current.Credential.Ref, providerRef, output)
			continue
		}
		code := "INTEGRATION_REQUEST_REJECTED"
		if operation == "jira.issue.create" {
			code = "INTEGRATION_RESPONSE_INVALID"
		} else if operation == "jira.issue.comment.write" {
			code = "INTEGRATION_UNAVAILABLE"
		}
		execute(command.CompleteIntegrationInvocation, gateway, "rejected-"+operation, nil, command.IntegrationInvocationInput{InvocationRef: request.InvocationRef, LeaseRef: request.LeaseRef, Fence: request.Fence, Generation: request.Generation, SafeErrorCode: code})
		stored, err := service.GetIntegrationInvocation(ctx, gateway, request.InvocationRef)
		if err != nil || stringMap(stored, "state") != "FAILED" || stringMap(stored, "safeErrorCode") != code || stringMap(stored, "effectReceiptRef") != "" {
			t.Fatal("native pre-effect Jira refusal became unknown or fabricated an effect", err)
		}
	}
	proposal, err := service.ResolveIntegrationInvocation(ctx, worker, map[string]string{"run_ref": run.Ref, "node_ref": stringMap(leases[0], "nodeRef"), "connection_ref": connection.Ref, "capability_key": integrationpackage.JiraDescriptionUpdate, "idempotency_key": "jira-second-proposal"}, map[string]any{"issue_key": "DEMO-1", "source_receipt_ref": receipt, "description_wiki": "Another proposal"})
	if err != nil || stringMap(proposal, "state") != "WAITING_APPROVAL" {
		t.Fatal("second Jira proposal reused the previous approval", err)
	}
	gate, err := service.GetOwnerGate(ctx, owner, stringMap(proposal, "gateRef"))
	if err != nil {
		t.Fatal(err)
	}
	execute(command.ResolveOwnerGate, owner, "reject-change", &gate.Version, command.GateResolutionInput{GateRef: gate.Ref, Decision: "REJECT", Comment: "Keep current text"})
	rejected, err := service.GetIntegrationInvocation(ctx, gateway, stringMap(proposal, "invocationRef"))
	if err != nil || stringMap(rejected, "state") != "REJECTED" || stringMap(rejected, "effectReceiptRef") != "" {
		t.Fatal("rejected Jira update generated an effect", err)
	}
	if work, err := service.ClaimIntegrationInvocations(ctx, gateway, "personal-jira-gateway", 1); err != nil || len(work) != 0 {
		t.Fatal("rejected Jira update was claimed", err)
	}
	revoked, err := service.ResolveIntegrationInvocation(ctx, worker, map[string]string{
		"run_ref": run.Ref, "node_ref": stringMap(leases[0], "nodeRef"), "connection_ref": connection.Ref,
		"capability_key": integrationpackage.JiraDescriptionUpdate, "idempotency_key": "jira-revoked-proposal",
	}, map[string]any{"issue_key": "DEMO-1", "source_receipt_ref": receipt, "description_wiki": "Check current permission"})
	if err != nil || stringMap(revoked, "state") != "WAITING_APPROVAL" {
		t.Fatal("new Jira proposal did not require a separate decision", err)
	}
	gate, err = service.GetOwnerGate(ctx, owner, stringMap(revoked, "gateRef"))
	if err != nil {
		t.Fatal(err)
	}
	execute(command.ResolveOwnerGate, owner, "approve-before-revocation", &gate.Version, command.GateResolutionInput{GateRef: gate.Ref, Decision: "APPROVE"})
	execute(command.ChangeIntegrationGrant, owner, "revoke-before-claim", &connection.Version, command.IntegrationGrantInput{
		ConnectionRef: connection.Ref, AgentRef: agent.Ref, CapabilityKey: integrationpackage.JiraDescriptionUpdate, ApprovalPolicy: "HUMAN_EACH_EFFECT", Enabled: false,
	})
	for range 2 {
		if work, err := service.ClaimIntegrationInvocations(ctx, gateway, "personal-jira-gateway", 1); err != nil || len(work) != 0 {
			t.Fatal("revoked Jira grant admitted a write", err)
		}
	}
	closed, err := service.GetIntegrationInvocation(ctx, gateway, stringMap(revoked, "invocationRef"))
	if err != nil || stringMap(closed, "state") != "FAILED" || stringMap(closed, "safeErrorCode") != integrationNotStarted || stringMap(closed, "effectReceiptRef") != "" {
		t.Fatal("revoked Jira write did not settle without an effect", err)
	}
	retained, err := service.GetPersonalIntegrationCredential(ctx, owner, connection.Ref)
	if err != nil || retained.State != "READY" || retained.Version != current.Version || !slices.Equal(retained.VerifiedCapabilities, current.VerifiedCapabilities) {
		t.Fatal("Jira object denial changed key readiness or global permission proofs", err)
	}
	fresh, err := service.GetRun(ctx, owner, run.Ref)
	if err != nil {
		t.Fatal(err)
	}
	execute(command.CancelRun, owner, "cancel", &fresh.Version, command.RunCommandInput{RunRef: run.Ref})
}

// TestJiraDescriptionSourceLimit requires a canonical editor limit pinned to the same Jira issue.
// TestJiraDescriptionSourceLimit требует канонический предел редактора для той же задачи Jira.
func TestJiraDescriptionSourceLimit(t *testing.T) {
	for ref, want := range map[string]int{
		"jira-description-source:DEMO-1:1":       1,
		"jira-description-source:DEMO-1:999999":  999999,
		"jira-description-source:DEMO-1:1000000": 0,
		"jira-description-source:DEMO-1:0":       0,
		"jira-description-source:DEMO-1:+20":     0,
		"jira-description-source:DEMO-1:020":     0,
		"jira-description-source:DEMO-1:20:30":   0,
		"jira-description-source:DEMO-10:20":     0,
		"jira-issue:DEMO-1":                      0,
	} {
		if got := jiraDescriptionSourceLimit(ref, "DEMO-1"); got != want {
			t.Fatalf("source %q returned limit %d, want %d", ref, got, want)
		}
	}
}
