package platform

import (
	"context"
	"strings"
	"testing"
	"time"

	platformservice "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// TestWorkflowGitComponent proves that a lost response yields a read-only claim and one
// accepted proposal, using a published step, two approved effects and synthetic provider replies.
// TestWorkflowGitComponent подтверждает выдачу только на чтение и приёмку одного предложения
// при потере ответа на опубликованном этапе с двумя одобрениями и тестовыми ответами провайдера.
func TestWorkflowGitComponent(t *testing.T) {
	for _, provider := range []string{"github", "gitlab"} {
		t.Run(provider, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 70*time.Second)
			defer cancel()
			pool := newIsolatedAssistantComponentPool(t, ctx)
			defer pool.Close()
			repository := newSyntheticRuntimeComponentRepository(t, ctx, pool, currentGitHubComponent(t))
			prepareObservedWarmFixture(t, ctx, repository)
			service, err := platformservice.New(repository)
			if err != nil {
				t.Fatal(err)
			}
			owner, worker, gateway := resolveIntegrationEffectTestPrincipals(t, ctx, repository)
			reportReadySystemAssistantFixture(t, ctx, repository, service, owner)
			f := &workflowRecoveryRegression{t: t, ctx: ctx, pool: pool, repository: repository, service: service, owner: owner, worker: worker}
			project := f.execute(command.CreateProject, "git-project", nil, command.ProjectInput{Name: "Git proposal", Language: "ru"}).Project
			manager := createLifecycleAgent(t, ctx, service, owner, project.Ref, "git-manager", "Менеджер")
			writer := createLifecycleAgent(t, ctx, service, owner, project.Ref, "git-writer", "Разработчик")
			policy := entity.IntegrationCredentialProjectShared
			cfg := map[string]any{"scope_kind": "ALL_ACCESSIBLE", "service_identity": "synthetic-service"}
			repo := "fixture/repository"
			link := "https://github.com/" + repo + "/pull/7"
			if provider == "gitlab" {
				policy = ""
				cfg = map[string]any{"scope_kind": "PROJECT", "base_url": "https://git.example.invalid", "project_path": repo}
				link = "https://git.example.invalid/" + repo + "/-/merge_requests/7"
			}
			conn := f.execute(command.CreateConnection, "git-connection", nil, command.ConnectionInput{DefinitionKey: provider, Name: "Git workspace", CredentialPolicy: policy, PublicConfiguration: cfg}).Connection
			if _, err = pool.Exec(ctx, queryIntegrationGrantPolicyCredentialFixture, conn.Ref); err != nil {
				t.Fatal("seed fixture credential metadata")
			}
			connection, err := service.GetIntegrationConnection(ctx, owner, conn.Ref)
			if err != nil {
				t.Fatal(err)
			}
			keys := []string{provider + ".git.push", provider + ".git.propose"}
			for _, op := range keys {
				connection = *f.execute(command.ChangeIntegrationGrant, "git-grant-"+op, &connection.Version, command.IntegrationGrantInput{ConnectionRef: conn.Ref, AgentRef: writer.Ref, CapabilityKey: op, ApprovalPolicy: "HUMAN_EACH_EFFECT", Enabled: true}).Connection
			}
			step := entity.WorkflowStep{Key: "author", Position: 1, Name: "Предложение", AgentRef: writer.Ref, Instructions: "Опубликовать ветку и открыть предложение.", TimeoutSeconds: 120, RequiredCapabilityKeys: keys, ResultRequirements: []entity.WorkflowResultRequirement{{Key: "pr", Kind: "PULL_REQUEST", Repository: repo}}}
			draft := entity.WorkflowVersion{ExecutionMode: "SERVER_DAG_V1", Name: "Открыть предложение", Purpose: "Проверить публикацию изменения.", CoordinatorAgentRef: manager.Ref, Concurrency: 1, TimeoutSeconds: 240, ResultSchema: map[string]any{}, Steps: []entity.WorkflowStep{step}}
			workflow := f.execute(command.CreateWorkflow, "git-create", nil, command.WorkflowInput{ProjectRef: project.Ref, Name: draft.Name, Purpose: draft.Purpose, CoordinatorAgentRef: manager.Ref, Draft: &draft}).Workflow
			workflow = f.execute(command.ValidateWorkflow, "git-validate", &workflow.Version, command.WorkflowInput{Ref: workflow.Ref}).Workflow
			workflow = f.execute(command.PublishWorkflow, "git-publish", &workflow.Version, command.WorkflowInput{Ref: workflow.Ref}).Workflow
			run := f.execute(command.LaunchRun, "git-launch", nil, command.LaunchRunInput{ProjectRef: project.Ref, Task: "Открыть предложение.", Target: entity.RunTarget{Type: "WORKFLOW", Ref: workflow.Ref}}).Run
			f.runRef, f.projectRef = run.Ref, project.Ref
			claims := f.claims("git-claim")
			if len(claims) != 1 {
				t.Fatal("missing published step lease")
			}
			lease := claims[0]
			var receipt string
			for i, op := range keys {
				head := strings.Repeat("b", 40)
				args := map[string]any{"branch": "kodex/edit", "base_branch": "main", "head_sha": head, "base_sha": strings.Repeat("a", 40)}
				if provider == "github" {
					args["repository_id"], args["repository_full_name"] = 17, repo
				} else {
					args["project_id"], args["project_path"] = 17, repo
				}
				providerRef := provider + "-git:" + head
				summary := asJSON(map[string]any{"head_sha": head, "branch": "kodex/edit"})
				if i == 0 {
					args["bundle_base64"], args["expected_old_sha"] = "YQ==", strings.Repeat("0", 40)
				} else {
					args["title"], args["body"] = "Change", "Test"
					providerRef = provider + "-proposal:7"
					summary = asJSON(map[string]any{"head_sha": head, "number": 7, "url": link})
				}
				request := map[string]string{"run_ref": stringMap(lease, "runRef"), "node_ref": stringMap(lease, "nodeRef"), "connection_ref": conn.Ref, "capability_key": op, "idempotency_key": "git-call-" + op}
				inv, err := service.ResolveIntegrationInvocation(ctx, worker, request, args)
				if err != nil {
					t.Fatalf("resolve %s: %s", op, completionOutcomeClass(err))
				}
				gate, err := service.GetOwnerGate(ctx, owner, stringMap(inv, "gateRef"))
				if err != nil {
					t.Fatal("read approval", err)
				}
				f.execute(command.ResolveOwnerGate, "approve-"+op, &gate.Version, command.GateResolutionInput{GateRef: gate.Ref, Decision: "APPROVE"})
				ref := stringMap(inv, "invocationRef")
				var effect, digest string
				for attempt, mode := range []string{"EXECUTE", "RECOVER_READ_ONLY"} {
					work, err := service.ClaimIntegrationInvocations(ctx, gateway, "git-worker", 1)
					if err != nil || len(work) != 1 || stringMap(work[0], "workMode") != mode || stringMap(work[0], "invocationRef") != ref {
						t.Fatalf("claim %s %s count=%d err=%v", op, mode, len(work), err)
					}
					w := work[0]
					completion := command.IntegrationInvocationInput{InvocationRef: ref, LeaseRef: stringMap(w, "leaseRef"), Fence: stringMap(w, "fence"), Generation: runtimeRevisionMapInt64(w, "generation")}
					if attempt == 0 {
						effect, digest = stringMap(w, "effectKey"), stringMap(w, "inputDigest")
						completion.UnknownOutcome, completion.SafeErrorCode = true, "INTEGRATION_OUTCOME_UNKNOWN"
					} else {
						if effect != stringMap(w, "effectKey") || digest != stringMap(w, "inputDigest") || completion.Generation != 2 {
							t.Fatal("claim pins changed")
						}
						completion.Success, completion.EffectKey, completion.InputDigest = true, effect, digest
						completion.ProviderEffectRef, completion.ResultSummary, completion.ResponseDigest = providerRef, string(summary), workflowResultSHA(summary)
					}
					_, err = service.Execute(ctx, command.Command{Kind: command.CompleteIntegrationInvocation, Principal: gateway, Mutation: value.Mutation{IdempotencyKey: "git-complete-" + mode + "-" + op}, Payload: completion})
					if err != nil {
						t.Fatalf("complete %s %s: %s", op, mode, completionOutcomeClass(err))
					}
				}
				state, err := service.GetIntegrationInvocation(ctx, worker, ref)
				receipt = stringMap(state, "effectReceiptRef")
				if err != nil || receipt == "" {
					t.Fatal("missing confirmed receipt")
				}
				request["idempotency_key"] = "git-repeat-" + op
				repeated, err := service.ResolveIntegrationInvocation(ctx, worker, request, args)
				if err != nil || stringMap(repeated, "receiptRef") != receipt {
					t.Fatal("no receipt on replay", err)
				}
			}
			if again, err := service.ClaimIntegrationInvocations(ctx, gateway, "git-worker", 1); err != nil || len(again) != 0 {
				t.Fatal("replayed external write")
			}
			f.execute(command.CompleteExecution, "git-complete-step", nil, command.CompleteExecutionInput{NativeSession: nativeCheckpointForClaimFixture(lease), LeaseRef: stringMap(lease, "leaseRef"), Fence: stringMap(lease, "fence"), Generation: runtimeRevisionMapInt64(lease, "generation"), Success: true, Usage: turnUsageFixture(), ResultSummary: `{"schema":"kodex.workflow-result.v1","results":[{"key":"pr","receiptRef":"` + receipt + `"}]}`})
			if got := f.read(); got.state != "SUCCEEDED" {
				t.Fatalf("proposal not accepted: %s", got.state)
			}
		})
	}
}
