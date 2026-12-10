package platform

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/libs/go/controlplaneclient"
	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	port "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	serviceplatform "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// TestRuntimeWebReadAuthorityComponent verifies admission through an actual owner claim, live
// actor revocation, exact environment rebinding, and payload-free tool activity.
// TestRuntimeWebReadAuthorityComponent проверяет допуск через фактическую аренду, отзыв прав
// инициатора, смену точной привязки окружения и журнал инструмента без содержимого.
func TestRuntimeWebReadAuthorityComponent(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	pool := newIsolatedAssistantComponentPool(t, ctx)
	defer pool.Close()
	repository := newSyntheticRuntimeComponentRepository(t, ctx, pool)
	seedObservedCatalogFixture(t, ctx, repository)
	owner, worker := resolveSystemGrantComponentPrincipals(t, ctx, repository)
	owner.CredentialAuthenticatedAt = time.Now().UTC()
	service, err := serviceplatform.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	execute := func(kind command.Kind, actor value.Principal, key string, version *int64, payload any) command.Result {
		t.Helper()
		result, err := service.Execute(ctx, command.Command{
			Kind: kind, Principal: actor, Mutation: value.Mutation{IdempotencyKey: "web-read-" + key, ExpectedVersion: version}, Payload: payload,
		})
		if err != nil {
			t.Fatalf("%s: %v", key, err)
		}
		return result
	}
	project := execute(command.CreateProject, owner, "project", nil, command.ProjectInput{Name: "Web read authority", Language: "en"}).Project
	agent := createLifecycleAgent(t, ctx, service, owner, project.Ref, "web-read-agent", "Web read test")
	base, err := service.GetAgentRuntimeConfiguration(ctx, owner, agent.Ref)
	if err != nil {
		t.Fatal(err)
	}
	policy := runtimecontract.DefaultRuntimeEnvironmentPolicyWithoutDigests()
	policy.Network.WebAccess = runtimecontract.RuntimeWebAccess{
		Mode: runtimecontract.RuntimeWebAccessAllowlistReadOnly,
		Rules: []runtimecontract.RuntimeWebAccessRule{
			{DomainPattern: "docs.example.com", Protocol: runtimecontract.RuntimeWebProtocolHTTPS, Port: 443, HTTPMethods: []string{"GET"}},
			{DomainPattern: "status.example.com", Protocol: runtimecontract.RuntimeWebProtocolHTTPS, Port: 443, HTTPMethods: []string{"HEAD"}},
		},
	}
	environment := execute(command.CreateRuntimeEnvironment, owner, "environment", nil, command.RuntimeEnvironmentInput{
		ProjectRef: project.Ref, Name: "Bound web", ImageArtifactRef: base.Environment.CurrentVersion.Image.ArtifactRef, Policy: policy,
	}).RuntimeEnvironment
	bound := execute(command.BindAgentRuntimeEnvironment, owner, "bind", &agent.Version, command.RuntimeEnvironmentBindingInput{
		AgentRef: agent.Ref, EnvironmentRef: environment.Ref, VersionRef: environment.CurrentVersion.Ref,
	}).RuntimeConfiguration
	reader := contextProjectReader(t, ctx, repository, service, owner, project.Ref, "WEB")
	resolvedReader, err := repository.ResolvePrincipal(ctx, reader)
	if err != nil {
		t.Fatal(err)
	}
	role := execute(command.CreateAccessRole, owner, "role", nil, command.AccessRoleInput{
		Name: "Web read run author", PermissionKeys: []string{"agent.launch", "run.view"},
		AllowedScopes: []string{"PROJECT"}, ChangeComment: "Synthetic web owner proof",
	}).AccessRole
	readerGrant := execute(command.CreateAccessBinding, owner, "grant", nil, command.AccessBindingInput{
		SubjectKind: "USER", SubjectRef: resolvedReader.ActorID, RoleVersionRef: role.CurrentVersion.Ref,
		Scope: entity.AccessScope{Kind: "PROJECT", ProjectRef: project.Ref},
	}).AccessBinding
	run := execute(command.LaunchRun, reader, "run", nil, command.LaunchRunInput{
		ProjectRef: project.Ref, Task: "Use the web read capability.", Target: entity.RunTarget{Type: "AGENT", Ref: agent.Ref},
	}).Run
	claims := execute(command.ClaimExecution, worker, "claim", nil, command.LeaseInput{WorkloadInstance: "web-read-component", Limit: 1}).RuntimeItems
	if len(claims) != 1 || stringMap(claims[0], "runRef") != run.Ref {
		t.Fatal("expected the exact ordinary runtime claim")
	}
	lease := command.LeaseInput{LeaseRef: stringMap(claims[0], "leaseRef"), Fence: stringMap(claims[0], "fence"), Generation: runtimeRevisionMapInt64(claims[0], "generation")}
	digest := stringMap(claims[0], "revisionDigest")
	authorizer := worker
	authorizer.Permission = controlplaneclient.AuthorizeRuntimeWebReadOperation
	const allowedURL = "https://docs.example.com/reference?section=introduction"
	for _, spec := range []struct {
		name, digest, url string
		principal         value.Principal
		lease             command.LeaseInput
		want              error
	}{
		{"allowed", digest, allowedURL, authorizer, lease, nil},
		{"response recheck", digest, allowedURL, authorizer, lease, nil},
		{"wrong host", digest, "https://other.example.com/", authorizer, lease, errs.ErrForbidden},
		{"GET excluded", digest, "https://status.example.com/", authorizer, lease, errs.ErrForbidden},
		{"ip literal", digest, "https://127.0.0.1/", authorizer, lease, errs.ErrInvalid},
		{"wrong method authority", digest, allowedURL, worker, lease, errs.ErrForbidden},
		{"browser actor", digest, allowedURL, owner, lease, errs.ErrForbidden},
		{"wrong revision", strings.Repeat("a", 64), allowedURL, authorizer, lease, errs.ErrForbidden},
		{"wrong generation", digest, allowedURL, authorizer, command.LeaseInput{LeaseRef: lease.LeaseRef, Fence: lease.Fence, Generation: lease.Generation + 1}, errs.ErrForbidden},
		{"wrong fence", digest, allowedURL, authorizer, command.LeaseInput{LeaseRef: lease.LeaseRef, Fence: "other-fence", Generation: lease.Generation}, errs.ErrForbidden},
	} {
		t.Run(spec.name, func(t *testing.T) {
			if err := service.AuthorizeRuntimeWebRead(ctx, spec.principal, spec.lease, spec.digest, spec.url); !errors.Is(err, spec.want) {
				t.Fatalf("authorization: want %v, got %v", spec.want, err)
			}
		})
	}
	auditor := resolvedTestPrincipal(t, ctx, repository, port.ProofPrincipalInput{
		ExternalActorID: "kodex-system-subject", ExternalTenantID: "kodex-installation", CallerWorkload: "runtime-controller", Operation: "platform.runtime.tool-call.record",
	}, "runtime-controller")
	call := command.RunToolCallInput{
		LeaseRef: lease.LeaseRef, Fence: lease.Fence, Generation: lease.Generation, CallRef: "tcl_public_web_component",
		Tool: runtimecontract.PublicWebReadTool, State: "RUNNING", Revision: 1, SafeParameters: map[string]any{"method": "GET"},
	}
	started := execute(command.RecordRunToolCall, auditor, "tool-start", nil, call).Event
	if started == nil || started.ToolCall == nil || len(started.ToolCall.SafeParameters) != 1 {
		t.Fatal("safe tool activity was not recorded")
	}
	call.Revision, call.State, call.SafeResult = 2, "SUCCEEDED", "private response"
	if _, err := service.Execute(ctx, command.Command{Kind: command.RecordRunToolCall, Principal: auditor,
		Mutation: value.Mutation{IdempotencyKey: "web-read-unsafe-tool"}, Payload: call}); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("web response entered activity: %v", err)
	}
	call.SafeResult = ""
	execute(command.RecordRunToolCall, auditor, "tool-finish", nil, call)

	execute(command.RevokeAccessBinding, owner, "revoke", &readerGrant.Version, command.AccessBindingInput{BindingRef: readerGrant.Ref})
	if err := service.AuthorizeRuntimeWebRead(ctx, authorizer, lease, digest, allowedURL); !errors.Is(err, errs.ErrForbidden) {
		t.Fatalf("response after permission revoke: %v", err)
	}
	execute(command.CreateAccessBinding, owner, "regrant", nil, command.AccessBindingInput{
		SubjectKind: "USER", SubjectRef: resolvedReader.ActorID, RoleVersionRef: role.CurrentVersion.Ref,
		Scope: entity.AccessScope{Kind: "PROJECT", ProjectRef: project.Ref},
	})
	if err := service.AuthorizeRuntimeWebRead(ctx, authorizer, lease, digest, allowedURL); err != nil {
		t.Fatalf("live execution after fresh grant: %v", err)
	}
	execute(command.BindAgentRuntimeEnvironment, owner, "rebind", &bound.AgentVersion, command.RuntimeEnvironmentBindingInput{
		AgentRef: agent.Ref, EnvironmentRef: base.Environment.Ref, VersionRef: base.Environment.CurrentVersion.Ref,
	})
	if err := service.AuthorizeRuntimeWebRead(ctx, authorizer, lease, digest, allowedURL); !errors.Is(err, errs.ErrForbidden) {
		t.Fatalf("response after environment rebind: %v", err)
	}
}
