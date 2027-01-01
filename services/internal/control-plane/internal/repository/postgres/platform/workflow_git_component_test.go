package platform

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"github.com/codex-k8s/kodex/libs/go/objectstorage"
	"github.com/codex-k8s/kodex/libs/go/repositorybundle/gittransfer"
	port "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	"io"
	"strings"
	"testing"
	"time"

	platformservice "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// TestWorkflowGitComponent checks both approval orders and direct receipt submission after
// a lost response, with one published step, read-only recovery and repeated gateway delivery.
// TestWorkflowGitComponent проверяет оба порядка решения и прямую передачу квитанции после
// потери ответа на опубликованном шаге со сверкой чтением и повторной доставкой от шлюза.
func TestWorkflowGitComponent(t *testing.T) {
	for _, scenario := range []struct{ provider, timing string }{
		{"github", "inline"}, {"gitlab", "inline"},
		{"github", "early"}, {"gitlab", "early"},
		{"github", "late"}, {"gitlab", "late"},
		{"gitlab", "approved"}, {"gitlab", "rejected"},
	} {
		provider, timing := scenario.provider, scenario.timing
		t.Run(provider+"/"+timing, func(t *testing.T) {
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
			keys := []string{provider + ".git.push", provider + ".git.propose"}
			fetch := provider + ".git.fetch"
			grants, connections := map[string]string{}, map[string]string{}
			connect := func(name string, operations ...string) {
				conn := f.execute(command.CreateConnection, "git-connection-"+name, nil, command.ConnectionInput{DefinitionKey: provider, Name: "Git workspace " + name, CredentialPolicy: policy, PublicConfiguration: cfg}).Connection
				if _, err = pool.Exec(ctx, queryIntegrationGrantPolicyCredentialFixture, conn.Ref); err != nil {
					t.Fatal("seed fixture credential metadata")
				}
				connection, err := service.GetIntegrationConnection(ctx, owner, conn.Ref)
				if err != nil {
					t.Fatal(err)
				}
				for _, op := range operations {
					approval := "HUMAN_EACH_EFFECT"
					if op == fetch {
						approval = "NONE"
					}
					connections[op] = conn.Ref
					connection = *f.execute(command.ChangeIntegrationGrant, "git-grant-"+op, &connection.Version, command.IntegrationGrantInput{ConnectionRef: conn.Ref, AgentRef: writer.Ref, CapabilityKey: op, ApprovalPolicy: approval, Enabled: true}).Connection
				}
				for _, grant := range connection.Grants {
					grants[grant.CapabilityKey] = grant.Ref
				}
			}
			if timing == "inline" {
				connect("shared", fetch, keys[0], keys[1])
			} else {
				connect("fetch", fetch)
				connect("push", keys[0])
				connect("propose", keys[1])
			}
			step := entity.WorkflowStep{Key: "author", Position: 1, Name: "Предложение", AgentRef: writer.Ref, Instructions: "Опубликовать ветку и открыть предложение.", TimeoutSeconds: 120, RequiredCapabilityKeys: append(keys, provider+".git.fetch"), ResultRequirements: []entity.WorkflowResultRequirement{{Key: "pr", Kind: "PULL_REQUEST", Repository: repo}}}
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
			raw := bytes.Repeat([]byte{7, 18, 29}, gittransfer.PartSize/2)
			readArgs := map[string]any{"branch": "main", "head_sha": strings.Repeat("a", 40)}
			if provider == "github" {
				readArgs["repository_id"], readArgs["repository_full_name"] = 17, repo
			} else {
				readArgs["project_id"], readArgs["project_path"] = 17, repo
			}
			outgoing, err := service.ResolveIntegrationInvocation(ctx, worker, map[string]string{"run_ref": stringMap(lease, "runRef"), "node_ref": stringMap(lease, "nodeRef"), "connection_ref": connections[fetch], "capability_key": fetch, "idempotency_key": "git-read"}, readArgs)
			if err != nil {
				t.Fatal("resolve fetch", err)
			}
			active, err := service.ClaimIntegrationInvocations(ctx, gateway, "git-worker", 1)
			if err != nil || len(active) != 1 {
				t.Fatal("claim fetch", err)
			}
			got := active[0]
			readRef := stringMap(outgoing, "invocationRef")
			storage := &gitLostAckFixture{Store: repository.objects}
			repository.objects = storage
			providerPort := gitPartFixture(t, service, gateway, got, readRef, "fetch.stage")
			_, readBundle, err := gittransfer.Export(ctx, raw, gittransfer.Request{}, providerPort)
			if err != nil {
				t.Fatal("stage fetch", err)
			}
			summaryRead := asJSON(map[string]any{"head_sha": readArgs["head_sha"], "bundle_ref": readBundle})
			completionRead := command.IntegrationInvocationInput{InvocationRef: readRef, LeaseRef: stringMap(got, "leaseRef"), Fence: stringMap(got, "fence"), Generation: runtimeRevisionMapInt64(got, "generation"), Success: true, EffectKey: stringMap(got, "effectKey"), InputDigest: stringMap(got, "inputDigest"), ProviderEffectRef: provider + "-git:" + strings.Repeat("a", 40), ResultSummary: string(summaryRead), ResponseDigest: workflowResultSHA(summaryRead)}
			readPins := gittransfer.Request{Ref: readBundle, Grant: grants[provider+".git.fetch"], Invocation: readRef}
			reader := gitPartFixture(t, service, worker, lease, "", "fetch.read")
			if _, err = reader(ctx, readPins); err == nil {
				t.Fatal("read before receipt")
			}
			_, err = service.Execute(ctx, command.Command{Kind: command.CompleteIntegrationInvocation, Principal: gateway, Mutation: value.Mutation{IdempotencyKey: "git-complete-read"}, Payload: completionRead})
			if err != nil {
				t.Fatal("complete fetch", err)
			}
			if storage.writes != 2 {
				t.Fatal("unexpected object write count", storage.writes)
			}
			otherGrant := readPins
			otherGrant.Grant = grants[keys[0]]
			if _, err := reader(ctx, otherGrant); err == nil {
				t.Fatal("read with push grant")
			}
			storage.corrupt = true
			if _, err := reader(ctx, readPins); err == nil {
				t.Fatal("corrupt stored body")
			}
			storage.corrupt = false
			imported, err := gittransfer.Import(ctx, "", readPins, reader)
			if err != nil || !bytes.Equal(imported, raw) {
				t.Fatal("different fetch bytes", err)
			}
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
					args["expected_old_sha"] = strings.Repeat("0", 40)
					_, ref, err := gittransfer.Export(ctx, raw, gittransfer.Request{Grant: grants[op], Target: gittransfer.TargetDigest(args)}, gitPartFixture(t, service, worker, lease, "", "push.stage"))
					if err != nil {
						t.Fatal("stage push", err)
					}
					args["bundle_ref"] = ref
				} else {
					args["title"], args["body"] = "Change", "Test"
					providerRef = provider + "-proposal:7"
					summary = asJSON(map[string]any{"head_sha": head, "number": 7, "url": link})
				}
				request := map[string]string{"run_ref": stringMap(lease, "runRef"), "node_ref": stringMap(lease, "nodeRef"), "connection_ref": connections[op], "capability_key": op, "idempotency_key": "git-call-" + op}
				inv, err := service.ResolveIntegrationInvocation(ctx, worker, request, args)
				if err != nil {
					t.Fatalf("resolve %s: %s", op, completionOutcomeClass(err))
				}
				gate, err := service.GetOwnerGate(ctx, owner, stringMap(inv, "gateRef"))
				if err != nil {
					t.Fatal("read approval", err)
				}
				wait := func() {
					f.execute(command.CompleteExecution, "git-wait-"+op, nil, command.CompleteExecutionInput{NativeSession: nativeCheckpointForClaimFixture(lease), LeaseRef: stringMap(lease, "leaseRef"), Fence: stringMap(lease, "fence"), Generation: runtimeRevisionMapInt64(lease, "generation"), Success: true, Usage: turnUsageFixture(), ResultSummary: "Ожидаю решения владельца."})
				}
				if timing == "late" {
					wait()
					if len(f.claims("git-await-"+op)) != 0 {
						t.Fatal("continued before approval")
					}
				}
				if timing == "rejected" {
					f.execute(command.ResolveOwnerGate, "deny-"+op, &gate.Version, command.GateResolutionInput{GateRef: gate.Ref, Decision: "REJECT", Comment: "Не публиковать ветку."})
					wait()
					resumed := f.claims("git-denied-" + op)
					if len(resumed) != 1 {
						t.Fatalf("expected one rejection, got %d", len(resumed))
					}
					got := decodeIntegrationContinuationTask(t, stringMap(resumed[0], "task"))
					if got.InvocationRef != stringMap(inv, "invocationRef") || got.OwnerDecision.GateRef != gate.Ref || got.OwnerDecision.Decision != "REJECT" || got.State != "REJECTED" || got.ReceiptRef != "" {
						t.Fatal("wrong rejection outcome")
					}
					if work, err := service.ClaimIntegrationInvocations(ctx, gateway, "git-worker", 1); err != nil || len(work) != 0 {
						t.Fatal("rejected action became executable")
					}
					return
				}
				f.execute(command.ResolveOwnerGate, "approve-"+op, &gate.Version, command.GateResolutionInput{GateRef: gate.Ref, Decision: "APPROVE"})
				if timing == "approved" {
					wait()
					if len(f.claims("git-approved-"+op)) != 0 {
						t.Fatal("continued without the gateway result")
					}
				}
				ref := stringMap(inv, "invocationRef")
				var effect, digest string
				for attempt, mode := range []string{"EXECUTE", "RECOVER_READ_ONLY"} {
					work, err := service.ClaimIntegrationInvocations(ctx, gateway, "git-worker", 1)
					if err != nil || len(work) != 1 || stringMap(work[0], "workMode") != mode || stringMap(work[0], "invocationRef") != ref {
						t.Fatalf("claim %s %s count=%d err=%v", op, mode, len(work), err)
					}
					w := work[0]
					completion := command.IntegrationInvocationInput{InvocationRef: ref, LeaseRef: stringMap(w, "leaseRef"), Fence: stringMap(w, "fence"), Generation: runtimeRevisionMapInt64(w, "generation")}
					if i == 0 {
						call := gitPartFixture(t, service, gateway, w, ref, "push.read")
						bytesRead, readErr := gittransfer.Import(ctx, "", gittransfer.Request{Ref: args["bundle_ref"].(string)}, call)
						if attempt == 0 && (readErr != nil || !bytes.Equal(raw, bytesRead)) || attempt != 0 && (readErr == nil || len(bytesRead) != 0) {
							t.Fatal("unexpected push read", attempt, readErr)
						}
					}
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
					delivery := command.Command{Kind: command.CompleteIntegrationInvocation, Principal: gateway, Mutation: value.Mutation{IdempotencyKey: "git-complete-" + mode + "-" + op}, Payload: completion}
					_, err = service.Execute(ctx, delivery)
					if err != nil {
						t.Fatalf("complete %s %s: %s", op, mode, completionOutcomeClass(err))
					}
					if _, err = service.Execute(ctx, delivery); err != nil {
						t.Fatalf("redeliver %s %s: %s", op, mode, completionOutcomeClass(err))
					}
					if (timing == "late" || timing == "approved") && attempt == 0 && len(f.claims("git-unknown-"+op)) != 0 {
						t.Fatal("continued before recovery")
					}
				}
				if timing != "inline" {
					if timing == "early" {
						wait()
					}
					if snapshot := f.read(); len(snapshot.episodes) != 0 {
						t.Fatalf("unexpected recovery episode for %s", op)
					}
					resumed := f.claims("git-resume-" + op)
					if len(resumed) != 1 || stringMap(resumed[0], "nodeRef") == stringMap(lease, "nodeRef") {
						t.Fatalf("expected one continuation for %s, got %d, state %s", op, len(resumed), f.read().state)
					}
					lease = resumed[0]
					got := decodeIntegrationContinuationTask(t, stringMap(lease, "task"))
					if got.InvocationRef != ref || got.OwnerDecision.GateRef != gate.Ref || got.OwnerDecision.Decision != "APPROVE" || got.State != "SUCCEEDED" || got.ReceiptRef == "" || got.ResultSummary != string(summary) {
						t.Fatalf("wrong continuation for %s", op)
					}
					receipt = got.ReceiptRef
					continue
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
			if _, err = reader(ctx, readPins); err == nil {
				t.Fatal("read after terminal execution")
			}
			rows, err := pool.Query(ctx, queryGitRetireFixture, readBundle)
			if err != nil {
				t.Fatal("retire transfer", err)
			}
			keysToDelete := map[string]string{}
			for rows.Next() {
				var key, version string
				if err := rows.Scan(&key, &version); err != nil {
					t.Fatal(err)
				}
				keysToDelete[key] = version
			}
			rows.Close()
			if rows.Err() != nil || len(keysToDelete) != 2 {
				t.Fatal("missing staged object")
			}
			if work, err := service.ClaimIntegrationInvocations(ctx, gateway, "git-worker", 1); err != nil || len(work) != 0 {
				t.Fatal("idle cleanup", err)
			}
			for key, version := range keysToDelete {
				if _, err = repository.objects.Head(ctx, key, version); !errors.Is(err, objectstorage.ErrNotFound) {
					t.Fatal("expired Git object retained", err)
				}
			}
			if got := f.read(); got.state != "SUCCEEDED" {
				t.Fatalf("proposal not accepted: %s", got.state)
			}
		})
	}
}

// gitPartFixture reuses real claim coordinates to check owner admission, stale generations and duplicate acknowledgements.
// gitPartFixture по точным данным выдачи проверяет допуск владельцем, устаревшие поколения и повтор подтверждения.
func gitPartFixture(t *testing.T, service *platformservice.Service, actor value.Principal, lease map[string]any, invocation, permission string) gittransfer.Call {
	t.Helper()
	actor.Permission = "platform.workspace-git." + permission
	return func(ctx context.Context, r gittransfer.Request) (gittransfer.Response, error) {
		in := port.WorkspaceGitTransfer{Lease: stringMap(lease, "leaseRef"), Fence: stringMap(lease, "fence"), Generation: runtimeRevisionMapInt64(lease, "generation"), Request: r}
		source := r.Grant
		if invocation != "" {
			in.Instance = "git-worker"
			in.Request.Invocation = invocation
			source = invocation
		}
		if r.Part != nil {
			in.Key = r.Part.Key(in.Lease, source, r.Target)
		}
		stale := in
		stale.Generation++
		if _, err := service.TransferWorkspaceGit(ctx, actor, stale); err == nil {
			t.Fatal("stale transfer lease accepted")
		}
		result, err := service.TransferWorkspaceGit(ctx, actor, in)
		if r.Part != nil {
			if err != nil {
				t.Fatalf("part %s %d: %v", permission, r.Part.Offset, err)
			}
			again, repeatErr := service.TransferWorkspaceGit(ctx, actor, in)
			if repeatErr != nil || again.Ref != result.Ref || again.Next != result.Next {
				t.Fatal("lost part acknowledgement", repeatErr)
			}
		}
		return result, err
	}
}

// queryGitRetireFixture emulates expiry of a single terminal bundle inside the disposable test database.
// queryGitRetireFixture имитирует истечение срока одного завершённого пакета в одноразовой базе.
//
//go:embed testdata/sql/workspace_git__retire.sql
var queryGitRetireFixture string

// gitLostAckFixture loses the first PUT response and can return corrupted bytes with unchanged metadata.
// gitLostAckFixture теряет первый ответ PUT и позволяет вернуть повреждённые байты с прежними метаданными.
type gitLostAckFixture struct {
	objectstorage.Store
	writes  int
	corrupt bool
}

// Put preserves the stored version while withholding its original receipt once.
// Put сохраняет версию объекта и однократно удерживает исходную квитанцию.
func (s *gitLostAckFixture) Put(ctx context.Context, in objectstorage.PutInput) (objectstorage.Receipt, error) {
	receipt, err := s.Store.Put(ctx, in)
	if strings.Contains(in.Key, "/workspace-git/") {
		s.writes++
		if s.writes == 1 {
			return objectstorage.Receipt{}, objectstorage.ErrUnavailable
		}
	}
	return receipt, err
}

// Get optionally substitutes another body of the same length after a successful exact lookup.
// Get при необходимости меняет байты на данные той же длины после точного чтения.
func (s *gitLostAckFixture) Get(ctx context.Context, key, version string) (objectstorage.Object, error) {
	object, err := s.Store.Get(ctx, key, version)
	if err == nil && s.corrupt && strings.Contains(key, "/workspace-git/") {
		_ = object.Body.Close()
		object.Body = io.NopCloser(bytes.NewReader(make([]byte, object.SizeBytes)))
	}
	return object, err
}
