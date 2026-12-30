package platform

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"testing"

	"github.com/codex-k8s/kodex/libs/go/integrationpackage"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	platformservice "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// exerciseGitPackageRead uses the selected revision with an explicit grant and either a gateway
// receipt or a fixed response. Revocation must block both queued work and a new request on the same turn.
// exerciseGitPackageRead проверяет явное назначение с выбранной ревизией и квитанцией шлюза либо
// заданным ответом. Отзыв должен остановить и работу в очереди, и новый запрос в том же ходе.
func exerciseGitPackageRead(t *testing.T, ctx context.Context, repository *Repository, service *platformservice.Service, connected entity.IntegrationConnection, definition integrationpackage.Package, bridge *gitCatalogGateway) entity.IntegrationConnection {
	t.Helper()
	owner, runtime, gateway := resolveIntegrationEffectTestPrincipals(t, ctx, repository)
	execute := func(principal value.Principal, kind command.Kind, key string, version *int64, input any) command.Result {
		t.Helper()
		result, err := service.Execute(ctx, command.Command{Kind: kind, Principal: principal,
			Mutation: value.Mutation{IdempotencyKey: "git-read-" + key, ExpectedVersion: version}, Payload: input})
		if err != nil {
			t.Fatalf("Git package %s: %v", key, err)
		}
		return result
	}
	if len(connected.Grants) != 0 || definition.Metadata.Origin != integrationpackage.OriginGit {
		t.Fatal("package binding granted access or lost its Git origin")
	}
	project := execute(owner, command.CreateProject, "project", nil, command.ProjectInput{Name: "Git package", Language: "en"}).Project
	agent := createLifecycleAgent(t, ctx, service, owner, project.Ref, "git-package-agent", "Git package reader")
	grant := command.IntegrationGrantInput{ApprovalPolicy: "NONE", ConnectionRef: connected.Ref, CapabilityKey: "synthetic.journal.read", AgentRef: agent.Ref, Enabled: true}
	write := grant
	write.CapabilityKey, write.ApprovalPolicy = "synthetic.journal.write", "HUMAN_EACH_EFFECT"
	if _, err := service.Execute(ctx, command.Command{Kind: command.ChangeIntegrationGrant, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "git-read-reject-write", ExpectedVersion: &connected.Version}, Payload: write}); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("write from an unselected package version: %v", err)
	}
	granted := execute(owner, command.ChangeIntegrationGrant, "grant", &connected.Version, grant).Connection
	if len(granted.Grants) != 1 || granted.Grants[0].Risk != "READ" {
		t.Fatal("incorrect Git package permission")
	}
	run := execute(owner, command.LaunchRun, "run", nil, command.LaunchRunInput{
		ProjectRef: project.Ref, Task: "Read the journal.", Target: entity.RunTarget{Type: "AGENT", Ref: agent.Ref}}).Run
	items := execute(runtime, command.ClaimExecution, "claim", nil, command.LeaseInput{WorkloadInstance: "git-package-reader", Limit: 1}).RuntimeItems
	if len(items) != 1 || stringMap(items[0], "runRef") != run.Ref {
		t.Fatal("missing reader execution")
	}
	resolve := func(key string) (map[string]any, error) {
		return service.ResolveIntegrationInvocation(ctx, runtime, map[string]string{
			"run_ref": run.Ref, "node_ref": stringMap(items[0], "nodeRef"), "connection_ref": connected.Ref,
			"capability_key": grant.CapabilityKey, "idempotency_key": "git-package-" + key}, map[string]any{})
	}
	read, err := resolve("read")
	if err != nil || stringMap(read, "state") != "READY" {
		t.Fatalf("admit Git package read: %v", err)
	}
	claims, err := service.ClaimIntegrationInvocations(ctx, gateway, "git-package-read", 1)
	if err != nil || len(claims) != 1 {
		t.Fatalf("claim Git package read: %v", err)
	}
	claim := claims[0]
	raw, _ := claim["definitionPackage"].([]byte)
	pkg, err := integrationpackage.Parse(raw)
	if err != nil || pkg.Digest != definition.Digest || pkg.Metadata.Origin != integrationpackage.OriginGit ||
		len(pkg.Spec.Capabilities) != 1 || stringMap(claim, "invocationRef") != stringMap(read, "invocationRef") ||
		stringMap(claim, "operation") != grant.CapabilityKey || stringMap(claim, "definitionVersion") != definition.Metadata.Version ||
		stringMap(claim, "definitionDigest") != definition.Digest || stringMap(claim, "grantRef") != granted.Grants[0].Ref {
		t.Fatal("worker did not receive the exact reviewed read-only version and grant")
	}
	var completion command.IntegrationInvocationInput
	if bridge != nil {
		completion = bridge.invoke(t, claim)
	} else {
		summary := `{"journal":"reviewed-git","count":1}`
		digest := sha256.Sum256([]byte(summary))
		completion = command.IntegrationInvocationInput{ResultSummary: summary, EffectKey: stringMap(claim, "effectKey"), InputDigest: stringMap(claim, "inputDigest"), ProviderEffectRef: "synthetic-journal:reviewed-git:1", ResponseDigest: hex.EncodeToString(digest[:])}
	}
	ref := stringMap(read, "invocationRef")
	completion.InvocationRef, completion.LeaseRef, completion.Fence = ref, stringMap(claim, "leaseRef"), stringMap(claim, "fence")
	completion.Generation, completion.Success = runtimeRevisionMapInt64(claim, "generation"), true
	execute(gateway, command.CompleteIntegrationInvocation, "complete", nil, completion)
	result, err := service.GetIntegrationInvocation(ctx, runtime, ref)
	if err != nil || stringMap(result, "state") != "SUCCEEDED" || stringMap(result, "resultSummary") != completion.ResultSummary {
		t.Fatalf("read completed operation: %v", err)
	}
	if queued, err := resolve("queued"); err != nil || stringMap(queued, "state") != "READY" {
		t.Fatalf("queue read before grant revocation: %v", err)
	}
	grant.Enabled = false
	revoked := execute(owner, command.ChangeIntegrationGrant, "revoke", &granted.Version, grant).Connection
	if denied, err := service.ClaimIntegrationInvocations(ctx, gateway, "git-package-revoked", 1); err != nil || len(denied) != 0 {
		t.Fatalf("queued read after revocation: %v", err)
	}
	if _, err := resolve("denied"); !errors.Is(err, errs.ErrForbidden) {
		t.Fatalf("new read after revocation: %v", err)
	}
	current, err := service.GetRun(ctx, owner, run.Ref)
	if err != nil {
		t.Fatal(err)
	}
	execute(owner, command.CancelRun, "cancel", &current.Version, command.RunCommandInput{RunRef: run.Ref, Reason: "Component test cleanup"})
	return *revoked
}
