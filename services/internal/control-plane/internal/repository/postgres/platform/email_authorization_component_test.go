package platform

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	api "github.com/codex-k8s/kodex/libs/go/emailbridgeapi"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	platformrepo "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	platformservice "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/query"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// testEmailProducer checks exact email producer grants and mailbox approval, credential isolation
// and immutable report replay using synthetic worker observations.
// testEmailProducer проверяет точные полномочия отправителя почты, подтверждение доступа к ящику,
// изоляцию учётных данных и неизменяемый повтор отчёта на синтетических наблюдениях исполнителя.
func testEmailProducer(t *testing.T, ctx context.Context, repository *Repository, service *platformservice.Service, owner value.Principal, connection entity.IntegrationConnection, config api.Configuration) {
	t.Helper()
	seedObservedCatalogFixture(t, ctx, repository)
	worker := func(workload, operation string) value.Principal {
		return resolvedTestPrincipal(t, ctx, repository, platformrepo.ProofPrincipalInput{ExternalActorID: "kodex-system-subject",
			ExternalTenantID: "kodex-installation", CallerWorkload: workload, Operation: operation}, workload)
	}
	// Фикстура использует текущие immutable package pins, без historical decoder.
	resolvedOwner, err := repository.ResolvePrincipal(ctx, owner)
	if err != nil {
		t.Fatalf("resolve legacy fixture principal: %v", err)
	}
	currentScope, err := repository.resolveScope(ctx, resolvedOwner)
	if err != nil {
		t.Fatalf("resolve legacy fixture scope: %v", err)
	}
	connection, err = repository.readConnection(ctx, repository.pool, currentScope, connection.Ref)
	if err != nil {
		t.Fatalf("legacy fixture readback: %v", err)
	}
	email := worker("email-bridge", "platform.email.authorization.resolve")
	gateway := worker("integration-gateway", "platform.runtime.integration-tests.claim")
	if _, err := service.Execute(ctx, command.Command{Kind: command.TestConnection, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "email-producer-test", ExpectedVersion: &connection.Version},
		Payload:  command.ConnectionInput{Ref: connection.Ref}}); err != nil {
		t.Fatalf("queue legacy email health: %v", err)
	}
	claims, err := service.ClaimIntegrationConnectionTests(ctx, gateway, "email-producer-test", 32)
	if err != nil {
		t.Fatalf("claim legacy email health: %v", err)
	}
	var health map[string]any
	for _, claim := range claims {
		if stringMap(claim, "connectionRef") == connection.Ref {
			health = claim
		}
	}
	if health == nil || health["credential"] != nil {
		t.Fatal("email health claim missing")
	}
	testEmailGatewayClaim(t, health, "health")
	binding := entity.EmailExecutionBinding{ConnectionTestRef: stringMap(health, "testRef"), LeaseRef: stringMap(health, "leaseRef"),
		Fence: stringMap(health, "fence"), Generation: health["generation"].(int64), ExpiresAt: health["expiresAt"].(time.Time)}
	mailbox := config.Mailboxes[0]
	semantic, err := api.CommandForIntegration("email.delivery.health.read", mailbox.Id, mailbox.Sender, "", []byte(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	input := query.EmailAuthorization{Binding: binding, MailboxRef: mailbox.Id, ConfigurationRevision: mailbox.Revision,
		Operation: "health", Sender: mailbox.Sender, Folder: mailbox.Folder, SemanticInputDigest: api.Digest(semantic)}
	decision, err := service.ResolveEmailAuthorization(ctx, email, input)
	if err != nil || !decision.Allowed || decision.AgentRef != "" || decision.AgentScope != nil || decision.CredentialGeneration != mailbox.CredentialGeneration {
		t.Fatalf("authorize health: %v", err)
	}
	for _, kind := range []string{"worker", "fence", "digest", "mailbox", "revision", "sender", "expiry"} {
		bad, actor := input, email
		switch kind {
		case "worker":
			actor = gateway
		case "fence":
			bad.Binding.Fence += "wrong"
		case "digest":
			bad.SemanticInputDigest = strings.Repeat("e", 64)
		case "mailbox":
			bad.MailboxRef = "foreign-mailbox"
		case "revision":
			bad.ConfigurationRevision++
		case "sender":
			bad.Sender = "foreign@example.test"
		case "expiry":
			bad.Binding.ExpiresAt = bad.Binding.ExpiresAt.Add(time.Second)
		}
		if _, err := service.ResolveEmailAuthorization(ctx, actor, bad); !errors.Is(err, errs.ErrForbidden) {
			t.Fatalf("authorize wrong %s: %v", kind, err)
		}
	}
	complete, err := service.Execute(ctx, command.Command{Kind: command.CompleteConnectionTest, Principal: gateway,
		Mutation: value.Mutation{IdempotencyKey: "email-producer-test-complete"}, Payload: command.IntegrationConnectionTestInput{
			TestRef: binding.ConnectionTestRef, LeaseRef: binding.LeaseRef, Fence: binding.Fence, Generation: binding.Generation, Success: true}})
	if err != nil || complete.Connection == nil {
		t.Fatalf("complete email health: %v", err)
	}
	connection = *complete.Connection
	if _, err := service.ResolveEmailAuthorization(ctx, email, input); !errors.Is(err, errs.ErrForbidden) {
		t.Fatalf("terminal test authorized: %v", err)
	}
	project, err := service.Execute(ctx, command.Command{Kind: command.CreateProject, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "email-producer-project"}, Payload: command.ProjectInput{Name: "Email producer", Purpose: "Owner authorization", Language: "en"}})
	if err != nil || project.Project == nil {
		t.Fatalf("create email project: %v", err)
	}
	agent := createLifecycleAgent(t, ctx, service, owner, project.Project.Ref, "email-producer-agent", "Email operator")
	granted, err := service.Execute(ctx, command.Command{Kind: command.ChangeIntegrationGrant, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "email-producer-grant", ExpectedVersion: &connection.Version},
		Payload:  command.IntegrationGrantInput{ApprovalPolicy: "HUMAN_EACH_EFFECT", ConnectionRef: connection.Ref, CapabilityKey: "email.message.send", AgentRef: agent.Ref, Enabled: true}})
	if err != nil || granted.Connection == nil {
		t.Fatalf("grant email: %v", err)
	}
	granted, err = service.Execute(ctx, command.Command{Kind: command.ChangeIntegrationGrant, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "email-producer-read-grant", ExpectedVersion: &granted.Connection.Version},
		Payload:  command.IntegrationGrantInput{ApprovalPolicy: "NONE", ConnectionRef: connection.Ref, CapabilityKey: "email.message.list", AgentRef: agent.Ref, Enabled: true}})
	if err != nil || granted.Connection == nil {
		t.Fatalf("grant email read: %v", err)
	}
	config.Revision++
	config.Mailboxes[0].Revision++
	for index := range config.Mailboxes[0].Policies {
		if config.Mailboxes[0].Policies[index].Operation == api.OperationList {
			config.Mailboxes[0].Policies[index].Policy = api.HumanGate
		}
		if config.Mailboxes[0].Policies[index].Operation == api.OperationSend {
			config.Mailboxes[0].Policies[index].Policy = api.Allow
		}
	}
	configurationJSON, _ := json.Marshal(config)
	if err := repository.ConfigureEmail(ctx, configurationJSON); err != nil {
		t.Fatalf("publish email producer policy configuration: %v", err)
	}
	mailbox = config.Mailboxes[0]
	runtime := worker("runtime-controller", "platform.runtime.execution.claim")
	bounded := map[string]any{"to": "recipient@example.test", "subject": "Fixture", "body_text": "Bounded test"}
	cancelOwnedRun := func(ref, key string) bool {
		t.Helper()
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		current, err := service.GetRun(cleanupCtx, owner, ref)
		if err != nil {
			t.Errorf("read email producer run for cleanup: %v", err)
			return false
		}
		if current.Ref != ref || current.ProjectRef != project.Project.Ref || current.Target.Type != "AGENT" || current.Target.Ref != agent.Ref {
			t.Error("email producer run cleanup identity mismatch")
			return false
		}
		cancelled, err := service.Execute(cleanupCtx, command.Command{Kind: command.CancelRun, Principal: owner,
			Mutation: value.Mutation{IdempotencyKey: key, ExpectedVersion: &current.Version},
			Payload:  command.RunCommandInput{RunRef: ref}})
		if err != nil || cancelled.Run == nil || cancelled.Run.Ref != ref || cancelled.Run.State != "CANCELLED" {
			t.Errorf("cancel email producer run for cleanup: %v", err)
			return false
		}
		return true
	}
	// Положительная повторная выдача проверяется до pending WRITE effects.
	preflight, err := service.Execute(ctx, command.Command{Kind: command.LaunchRun, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "email-producer-preflight-run"}, Payload: command.LaunchRunInput{ProjectRef: project.Project.Ref,
			Title: "Email grant snapshot", Task: "Verify exact grant generation", Target: entity.RunTarget{Type: "AGENT", Ref: agent.Ref}}})
	if err != nil || preflight.Run == nil {
		t.Fatalf("launch email grant preflight: %v", err)
	}
	preflightCancelled := false
	defer func() {
		if !preflightCancelled {
			cancelOwnedRun(preflight.Run.Ref, "email-producer-preflight-cancel")
		}
	}()
	preflightClaim, err := service.Execute(ctx, command.Command{Kind: command.ClaimExecution, Principal: runtime,
		Mutation: value.Mutation{IdempotencyKey: "email-producer-preflight-execution"}, Payload: command.LeaseInput{WorkloadInstance: "email-producer-preflight-runtime", Limit: 1}})
	if err != nil || len(preflightClaim.RuntimeItems) != 1 || stringMap(preflightClaim.RuntimeItems[0], "runRef") != preflight.Run.Ref {
		t.Fatalf("claim exact email grant preflight: %v", err)
	}
	oldExecution := preflightClaim.RuntimeItems[0]
	denyOldSend := func(key string) {
		t.Helper()
		_, err := service.ResolveIntegrationInvocation(ctx, runtime, map[string]string{
			"run_ref": stringMap(oldExecution, "runRef"), "node_ref": stringMap(oldExecution, "nodeRef"), "connection_ref": connection.Ref,
			"capability_key": "email.message.send", "idempotency_key": key}, bounded)
		if !errors.Is(err, errs.ErrForbidden) {
			t.Fatalf("old email runtime snapshot authorized send: %v", err)
		}
	}
	preflightRevoked, err := service.Execute(ctx, command.Command{Kind: command.ChangeIntegrationGrant, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "email-producer-preflight-revoke", ExpectedVersion: &granted.Connection.Version},
		Payload:  command.IntegrationGrantInput{ApprovalPolicy: "HUMAN_EACH_EFFECT", ConnectionRef: connection.Ref, CapabilityKey: "email.message.send", AgentRef: agent.Ref, Enabled: false}})
	if err != nil || preflightRevoked.Connection == nil {
		t.Fatalf("revoke idle email preflight grant: %v", err)
	}
	denyOldSend("email-producer-preflight-revoked-send")
	granted, err = service.Execute(ctx, command.Command{Kind: command.ChangeIntegrationGrant, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "email-producer-preflight-regrant", ExpectedVersion: &preflightRevoked.Connection.Version},
		Payload:  command.IntegrationGrantInput{ApprovalPolicy: "HUMAN_EACH_EFFECT", ConnectionRef: connection.Ref, CapabilityKey: "email.message.send", AgentRef: agent.Ref, Enabled: true}})
	if err != nil || granted.Connection == nil {
		t.Fatalf("regrant idle email preflight authority: %v", err)
	}
	denyOldSend("email-producer-preflight-regranted-send")
	if !cancelOwnedRun(preflight.Run.Ref, "email-producer-preflight-cancel") {
		t.Fatal("email preflight cleanup failed")
	}
	preflightCancelled = true
	run, err := service.Execute(ctx, command.Command{Kind: command.LaunchRun, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "email-producer-run"}, Payload: command.LaunchRunInput{ProjectRef: project.Project.Ref,
			Title: "Email effect", Task: "Send approved message", Target: entity.RunTarget{Type: "AGENT", Ref: agent.Ref}}})
	if err != nil || run.Run == nil {
		t.Fatalf("launch email run: %v", err)
	}
	defer func() { cancelOwnedRun(run.Run.Ref, "email-producer-cancel") }()
	claimed, err := service.Execute(ctx, command.Command{Kind: command.ClaimExecution, Principal: runtime,
		Mutation: value.Mutation{IdempotencyKey: "email-producer-execution"}, Payload: command.LeaseInput{WorkloadInstance: "email-producer-runtime", Limit: 1}})
	if err != nil || len(claimed.RuntimeItems) != 1 || stringMap(claimed.RuntimeItems[0], "runRef") != run.Run.Ref {
		t.Fatalf("claim email runtime: %v", err)
	}
	execution := claimed.RuntimeItems[0]
	if stringMap(oldExecution, "runtimeRevisionRef") == "" || stringMap(execution, "runtimeRevisionRef") == "" || stringMap(oldExecution, "runtimeRevisionRef") == stringMap(execution, "runtimeRevisionRef") {
		t.Fatal("email main lifecycle reused old runtime revision")
	}
	readInvocation, err := service.ResolveIntegrationInvocation(ctx, runtime, map[string]string{
		"run_ref": stringMap(execution, "runRef"), "node_ref": stringMap(execution, "nodeRef"), "connection_ref": connection.Ref,
		"capability_key": "email.message.list", "idempotency_key": "email-producer-mailbox-read"}, map[string]any{})
	if err != nil || stringMap(readInvocation, "state") != "WAITING_APPROVAL" || stringMap(readInvocation, "gateRef") == "" {
		t.Fatalf("mailbox Human Gate did not protect READ operation: %v", err)
	}
	invocation, err := service.ResolveIntegrationInvocation(ctx, runtime, map[string]string{
		"run_ref": stringMap(execution, "runRef"), "node_ref": stringMap(execution, "nodeRef"), "connection_ref": connection.Ref,
		"capability_key": "email.message.send", "idempotency_key": "email-producer-send"}, bounded)
	if err != nil || stringMap(invocation, "state") != "WAITING_APPROVAL" || stringMap(invocation, "gateRef") == "" {
		t.Fatalf("mailbox ALLOW bypassed the mandatory send gate: %v", err)
	}
	if pending, err := service.ClaimIntegrationInvocations(ctx, gateway, "email-producer-before-approve", 32); err != nil || len(pending) != 0 {
		t.Fatalf("unapproved mailbox work was claimed: count=%d err=%v", len(pending), err)
	}
	approveEmailFixtureGate(t, ctx, service, owner, invocation, "email-producer-send-approve")
	claims, err = service.ClaimIntegrationInvocations(ctx, gateway, "email-producer-gateway", 32)
	if err != nil || len(claims) != 1 || stringMap(claims[0], "invocationRef") != stringMap(invocation, "invocationRef") {
		t.Fatalf("claim email effect: %d %v", len(claims), err)
	}
	claim := claims[0]
	if claim["credential"] != nil {
		t.Fatal("email owner claim unexpectedly contains generic credential")
	}
	testEmailGatewayClaim(t, claim, "invocation")
	binding = entity.EmailExecutionBinding{InvocationRef: stringMap(claim, "invocationRef"), LeaseRef: stringMap(claim, "leaseRef"),
		Fence: stringMap(claim, "fence"), Generation: claim["generation"].(int64), ExpiresAt: claim["expiresAt"].(time.Time)}
	encoded, _ := json.Marshal(bounded)
	semantic, err = api.CommandForIntegration("email.message.send", mailbox.Id, mailbox.Sender, stringMap(claim, "effectKey"), encoded)
	if err != nil {
		t.Fatal(err)
	}
	input = query.EmailAuthorization{Binding: binding, MailboxRef: mailbox.Id, ConfigurationRevision: mailbox.Revision,
		Operation: "send", Sender: mailbox.Sender, Folder: mailbox.Folder, SemanticInputDigest: api.Digest(semantic), EffectKey: semantic.EffectKey}
	decision, err = service.ResolveEmailAuthorization(ctx, email, input)
	if err != nil || !decision.Allowed || !decision.GateApproved || decision.Policy != "allow" || decision.AgentRef != agent.Ref || decision.ProjectRef != project.Project.Ref {
		t.Fatalf("authorize mailbox ALLOW send with exact approval: %v", err)
	}
	checkApprovedRead := func() query.EmailAuthorization {
		// Mailbox Human Gate действует независимо от generic approvalPolicy=NONE.
		// До решения READ не попал в claim выше; после решения выдаётся ровно один раз.
		approveEmailFixtureGate(t, ctx, service, owner, readInvocation, "email-producer-read-approve")
		running, err := service.GetRun(ctx, owner, run.Run.Ref)
		if err != nil || running.State != "RUNNING" {
			t.Fatalf("approved mailbox read did not keep its direct run active: %v", err)
		}
		readClaims, err := service.ClaimIntegrationInvocations(ctx, gateway, "email-producer-approved-read", 32)
		if err != nil || len(readClaims) != 1 || stringMap(readClaims[0], "invocationRef") != stringMap(readInvocation, "invocationRef") {
			t.Fatalf("claim approved mailbox gate: count=%d err=%v", len(readClaims), err)
		}
		readClaim := readClaims[0]
		readSemantic, err := api.CommandForIntegration("email.message.list", mailbox.Id, mailbox.Sender, stringMap(readClaim, "effectKey"), []byte(`{}`))
		if err != nil {
			t.Fatal(err)
		}
		readAuthorization := query.EmailAuthorization{Binding: entity.EmailExecutionBinding{
			InvocationRef: stringMap(readClaim, "invocationRef"), LeaseRef: stringMap(readClaim, "leaseRef"),
			Fence: stringMap(readClaim, "fence"), Generation: readClaim["generation"].(int64), ExpiresAt: readClaim["expiresAt"].(time.Time)},
			MailboxRef: mailbox.Id, ConfigurationRevision: mailbox.Revision, Operation: "list", Sender: mailbox.Sender,
			Folder: mailbox.Folder, SemanticInputDigest: api.Digest(readSemantic), EffectKey: readSemantic.EffectKey}
		readDecision, err := service.ResolveEmailAuthorization(ctx, email, readAuthorization)
		if err != nil || !readDecision.Allowed || !readDecision.GateApproved || readDecision.Policy != "human_gate" {
			t.Fatalf("authorize exact approved mailbox gate: %v", err)
		}
		changedRead := readAuthorization
		changedRead.SemanticInputDigest = strings.Repeat("e", 64)
		if _, err := service.ResolveEmailAuthorization(ctx, email, changedRead); !errors.Is(err, errs.ErrForbidden) {
			t.Fatalf("mailbox approval authorized changed input: %v", err)
		}
		if _, err := service.ResolveEmailAuthorization(ctx, gateway, readAuthorization); !errors.Is(err, errs.ErrForbidden) {
			t.Fatalf("mailbox approval authorized foreign workload: %v", err)
		}
		if repeated, err := service.ClaimIntegrationInvocations(ctx, gateway, "email-producer-read-no-duplicate", 32); err != nil || len(repeated) != 0 {
			t.Fatalf("approved mailbox gate claimed twice: count=%d err=%v", len(repeated), err)
		}
		return readAuthorization
	}
	report := command.Command{Kind: command.ReportEmailEffect, Principal: worker("email-bridge", "platform.email.effect-receipts.report"),
		Mutation: value.Mutation{IdempotencyKey: "email-producer-unknown"}, Payload: command.EmailEffectReportInput{
			Binding: binding, ExternalReceiptRef: strings.Repeat("f", 32), ExternalReceiptDigest: strings.Repeat("c", 64),
			SemanticInputDigest: input.SemanticInputDigest, Outcome: "UNKNOWN_OUTCOME"}}
	first, err := service.Execute(ctx, report)
	if err != nil || first.EmailReceipt == nil || first.EmailReceipt.Version != 1 {
		t.Fatalf("report before write: %v", err)
	}
	replay, err := service.Execute(ctx, report)
	if err != nil || replay.EmailReceipt == nil || replay.EmailReceipt.Ref != first.EmailReceipt.Ref {
		t.Fatalf("recover report response: %v", err)
	}
	badReport := report
	badPayload := report.Payload.(command.EmailEffectReportInput)
	badPayload.ExternalReceiptDigest = strings.Repeat("d", 64)
	badReport.Payload = badPayload
	if _, err := service.Execute(ctx, badReport); !errors.Is(err, errs.ErrForbidden) {
		t.Fatalf("mismatched receipt commitment: %v", err)
	}
	confirmed := report
	confirmed.Mutation.IdempotencyKey = "email-producer-confirmed"
	confirmedPayload := report.Payload.(command.EmailEffectReportInput)
	confirmedPayload.Outcome = "EFFECT_CONFIRMED"
	confirmed.Payload = confirmedPayload
	updated, err := service.Execute(ctx, confirmed)
	if err != nil || updated.EmailReceipt == nil || updated.EmailReceipt.Version != 2 {
		t.Fatalf("report confirmed effect: %v", err)
	}
	replay, err = service.Execute(ctx, report)
	if err != nil || replay.EmailReceipt == nil || replay.EmailReceipt.Version != 1 {
		t.Fatalf("immutable original report replay: %v", err)
	}
	testEmailLateReport(t, ctx, repository, service, owner, runtime, gateway, email, report.Principal, execution, connection.Ref, bounded, input)
	// Модель завершила ход до человеческого решения; effect сохраняет exact origin.
	if _, err := service.Execute(ctx, command.Command{Kind: command.CompleteExecution, Principal: runtime,
		Mutation: value.Mutation{IdempotencyKey: "email-producer-original-complete"},
		Payload: command.CompleteExecutionInput{NativeSession: nativeCheckpointForClaimFixture(execution), LeaseRef: stringMap(execution, "leaseRef"), Fence: stringMap(execution, "fence"),
			Generation: runtimeRevisionMapInt64(execution, "generation"), Success: true,
			ResultSummary: "Waiting for the mailbox approval", Usage: turnUsageFixture()}}); err != nil {
		t.Fatalf("complete email model turn before mailbox approval: %v", err)
	}
	if before, err := service.ClaimIntegrationInvocations(ctx, gateway, "email-producer-completed-before-approve", 32); err != nil || len(before) != 0 {
		t.Fatalf("completed model bypassed mailbox approval: count=%d err=%v", len(before), err)
	}
	readAuthorization := checkApprovedRead()
	revokedRead, err := service.Execute(ctx, command.Command{Kind: command.ChangeIntegrationGrant, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "email-producer-read-revoke", ExpectedVersion: &granted.Connection.Version},
		Payload:  command.IntegrationGrantInput{ApprovalPolicy: "NONE", ConnectionRef: connection.Ref, CapabilityKey: "email.message.list", AgentRef: agent.Ref, Enabled: false}})
	if err != nil || revokedRead.Connection == nil {
		t.Fatalf("revoke approved mailbox read grant: %v", err)
	}
	granted = revokedRead
	if _, err := service.ResolveEmailAuthorization(ctx, email, readAuthorization); !errors.Is(err, errs.ErrForbidden) {
		t.Fatalf("approved mailbox gate revived revoked grant: %v", err)
	}
	if repeated, err := service.ClaimIntegrationInvocations(ctx, gateway, "email-producer-revoked-read", 32); err != nil || len(repeated) != 0 {
		t.Fatalf("revoked mailbox gate claimed: count=%d err=%v", len(repeated), err)
	}
	revoked, err := service.Execute(ctx, command.Command{Kind: command.ChangeIntegrationGrant, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "email-producer-revoke", ExpectedVersion: &granted.Connection.Version},
		Payload:  command.IntegrationGrantInput{ApprovalPolicy: "HUMAN_EACH_EFFECT", ConnectionRef: connection.Ref, CapabilityKey: "email.message.send", AgentRef: agent.Ref, Enabled: false}})
	if err != nil || revoked.Connection == nil {
		t.Fatalf("revoke email grant: %v", err)
	}
	if _, err := service.ResolveEmailAuthorization(ctx, email, input); !errors.Is(err, errs.ErrForbidden) {
		t.Fatalf("revoked grant authorized: %v", err)
	}
	if _, err := service.Execute(ctx, command.Command{Kind: command.ChangeIntegrationGrant, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "email-producer-regrant", ExpectedVersion: &revoked.Connection.Version},
		Payload:  command.IntegrationGrantInput{ApprovalPolicy: "HUMAN_EACH_EFFECT", ConnectionRef: connection.Ref, CapabilityKey: "email.message.send", AgentRef: agent.Ref, Enabled: true}}); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("pending email effect allowed grant replacement: %v", err)
	}
	unchanged, err := service.GetIntegrationConnection(ctx, owner, connection.Ref)
	if err != nil || unchanged.Ref != revoked.Connection.Ref || unchanged.Version != revoked.Connection.Version || !reflect.DeepEqual(unchanged.Grants, revoked.Connection.Grants) {
		t.Fatalf("blocked email regrant changed exact grant snapshot: %v", err)
	}
	if _, err := service.ResolveEmailAuthorization(ctx, email, input); !errors.Is(err, errs.ErrForbidden) {
		t.Fatalf("new grant version revived old runtime: %v", err)
	}
	replay, err = service.Execute(ctx, report)
	if err != nil || replay.EmailReceipt == nil || replay.EmailReceipt.Ref != first.EmailReceipt.Ref {
		t.Fatalf("revocation destroyed immutable receipt read: %v", err)
	}
}

// approveEmailFixtureGate approves one exact owner Gate through the public mutation and checks
// that an integration proposal was still waiting before the decision.
// approveEmailFixtureGate одобряет один точный owner Gate штатной командой и проверяет, что
// предложение интеграции ожидало решения и сохраняло тот же Gate.
func approveEmailFixtureGate(t *testing.T, ctx context.Context, service *platformservice.Service, owner value.Principal, invocation map[string]any, key string) {
	t.Helper()
	ref := stringMap(invocation, "gateRef")
	if ref == "" || stringMap(invocation, "state") != "WAITING_APPROVAL" {
		t.Fatal("email fixture invocation did not wait for the owner gate")
	}
	gate, err := service.GetOwnerGate(ctx, owner, ref)
	if err != nil || gate.Ref != ref || gate.State != "OPEN" {
		t.Fatalf("read exact open email gate: %v", err)
	}
	approved, err := service.Execute(ctx, command.Command{Kind: command.ResolveOwnerGate, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: key, ExpectedVersion: &gate.Version},
		Payload:  command.GateResolutionInput{GateRef: ref, Decision: "APPROVE"}})
	if err != nil || approved.Gate == nil || approved.Gate.Ref != ref || approved.Gate.State != "APPROVED" {
		t.Fatalf("approve exact email gate: %v", err)
	}
}
