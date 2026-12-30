package platform

import (
	"context"
	"errors"
	"strings"
	"sync"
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
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// TestRuntimeWebReadAuthorityComponent verifies admission through an actual owner claim, live
// actor revocation, exact environment rebinding, and payload-free tool activity.
// TestRuntimeWebReadAuthorityComponent проверяет допуск через фактическую аренду, отзыв прав
// инициатора, смену точной привязки окружения и журнал инструмента без содержимого.
func TestRuntimeWebReadAuthorityComponent(t *testing.T) {
	for _, mode := range []string{runtimecontract.RuntimeWebAccessAllowlistReadOnly, runtimecontract.RuntimeWebAccessAllowlistFull, runtimecontract.RuntimeWebAccessFullPublic, runtimecontract.RuntimeWebAccessPublicReadOnly} {
		t.Run(mode, func(t *testing.T) { checkWebReadMode(t, mode) })
	}
}

// checkWebReadMode verifies current authorization, activity admission and revocation per mode.
// checkWebReadMode проверяет права, запись действия и отзыв отдельно для каждого режима.
func checkWebReadMode(t *testing.T, mode string) {
	t.Helper()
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
	managed := mode == runtimecontract.RuntimeWebAccessFullPublic
	if managed {
		agent = *execute(command.ChangeAgentCapability, owner, "workspace-files", &agent.Version, command.AgentBindingInput{AgentRef: agent.Ref, BindingRef: runtimecontract.ArtifactCapability, Enabled: true}).Agent
	}
	base, err := service.GetAgentRuntimeConfiguration(ctx, owner, agent.Ref)
	if err != nil {
		t.Fatal(err)
	}
	policy := runtimecontract.DefaultRuntimeEnvironmentPolicyWithoutDigests()
	if managed {
		policy.ManagedWorkspace = true
		policy.Resources.WorkspacePermissions = &runtimecontract.RuntimeWorkspacePermissions{Read: true, Create: true}
	}
	policy.Network.WebAccess = runtimecontract.RuntimeWebAccess{
		Mode: mode,
		Rules: []runtimecontract.RuntimeWebAccessRule{
			{DomainPattern: "docs.example.com", Protocol: runtimecontract.RuntimeWebProtocolHTTPS, Port: 443, HTTPMethods: []string{"GET"}},
			{DomainPattern: "status.example.com", Protocol: runtimecontract.RuntimeWebProtocolHTTPS, Port: 443, HTTPMethods: []string{"HEAD"}},
		},
	}
	var excluded error = errs.ErrForbidden
	if mode == runtimecontract.RuntimeWebAccessFullPublic || mode == runtimecontract.RuntimeWebAccessPublicReadOnly {
		policy.Network.WebAccess.ExcludedDomains = []string{"**.private.example.com"}
		policy.Network.WebAccess.Rules = []runtimecontract.RuntimeWebAccessRule{}
		excluded = nil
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
	permissions := []string{"agent.launch", "run.view"}
	if managed {
		permissions = append(permissions, "artifact.view", "artifact.download", "artifact.upload", "artifact.bind", "artifact.delete")
	}
	role := execute(command.CreateAccessRole, owner, "role", nil, command.AccessRoleInput{
		Name: "Web read run author", PermissionKeys: permissions,
		AllowedScopes: []string{"PROJECT"}, ChangeComment: "Synthetic web owner proof",
	}).AccessRole
	readerGrant := execute(command.CreateAccessBinding, owner, "grant", nil, command.AccessBindingInput{
		SubjectKind: "USER", SubjectRef: resolvedReader.ActorID, RoleVersionRef: role.CurrentVersion.Ref,
		Scope: entity.AccessScope{Kind: "PROJECT", ProjectRef: project.Ref},
	}).AccessBinding
	launch := command.LaunchRunInput{ProjectRef: project.Ref, Task: "Say hello", Target: entity.RunTarget{Type: "AGENT", Ref: agent.Ref}}
	if err := repository.ConfigureArtifactScanner(componentArtifactScanner{readyErr: errs.ErrUnavailable}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Execute(ctx, command.Command{Kind: command.LaunchRun, Principal: reader, Mutation: value.Mutation{IdempotencyKey: "web-read-run"}, Payload: launch}); !errors.Is(err, errs.ErrArtifactScannerUnavailable) {
		t.Fatal("web launch did not require a ready scanner", err)
	}
	configureComponentArtifactScanner(t, repository)
	run := execute(command.LaunchRun, reader, "run", nil, launch).Run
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
		{"HTTP outside HTTPS rule", digest, "http://docs.example.com/", authorizer, lease, excluded},
		{"excluded private subtree", digest, "https://a.private.example.com/", authorizer, lease, errs.ErrForbidden},
		{"wrong host", digest, "https://other.example.com/", authorizer, lease, excluded},
		{"GET excluded", digest, "https://status.example.com/", authorizer, lease, excluded},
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
	t.Run("concurrent lease renew", func(t *testing.T) {
		checkRuntimeWebReadLeaseUpdate(t, ctx, repository, authorizer, lease, digest, allowedURL, 30*time.Second, nil)
	})
	t.Run("concurrent lease expiry", func(t *testing.T) {
		checkRuntimeWebReadLeaseUpdate(t, ctx, repository, authorizer, lease, digest, allowedURL, -time.Second, errs.ErrForbidden)
	})
	auditor := resolvedTestPrincipal(t, ctx, repository, port.ProofPrincipalInput{
		ExternalActorID: "kodex-system-subject", ExternalTenantID: "kodex-installation", CallerWorkload: "runtime-controller", Operation: "platform.runtime.tool-call.record",
	}, "runtime-controller")
	workspacePolicy := func(key string, want error) {
		t.Helper()
		if !managed {
			return
		}
		_, err := service.Execute(ctx, command.Command{Kind: command.RecordRunToolCall, Principal: auditor, Mutation: value.Mutation{IdempotencyKey: "workspace-policy-" + key}, Payload: command.RunToolCallInput{LeaseRef: lease.LeaseRef, Fence: lease.Fence, Generation: lease.Generation, CallRef: "tcl_workspace_policy_" + key, Tool: runtimecontract.WorkspacePolicyTool, State: "RUNNING", Revision: 1, SafeParameters: map[string]any{}, CapabilityRef: runtimecontract.ArtifactCapability}})
		if !errors.Is(err, want) {
			t.Fatalf("workspace policy %s: want %v, got %v", key, want, err)
		}
	}
	if err := repository.ConfigureArtifactScanner(componentArtifactScanner{readyErr: errs.ErrUnavailable}); err != nil {
		t.Fatal(err)
	}
	if err := service.AuthorizeRuntimeWebRead(ctx, authorizer, lease, digest, allowedURL); !errors.Is(err, errs.ErrArtifactScannerUnavailable) {
		t.Fatal("web request did not require a ready scanner", err)
	}
	workspacePolicy("offline", errs.ErrArtifactScannerUnavailable)
	configureComponentArtifactScanner(t, repository)
	workspacePolicy("allowed", nil)
	if managed {
		policy := command.RunToolCallInput{
			LeaseRef: lease.LeaseRef, Fence: lease.Fence, Generation: lease.Generation, CallRef: "tcl_workspace_policy_allowed",
			Tool: runtimecontract.WorkspacePolicyTool, State: "SUCCEEDED", Revision: 2, SafeParameters: map[string]any{},
			SafeResult: runtimecontract.WorkspacePolicyTool + ":completed", CapabilityRef: runtimecontract.ArtifactCapability,
		}
		runtimecontract.AddUserActivity(policy.SafeParameters, map[string]any{"request": "{}", "response": `{"maximum_files":100}`}, 4096)
		execute(command.RecordRunToolCall, auditor, "workspace-policy-complete", nil, policy)
	}
	call := command.RunToolCallInput{
		LeaseRef: lease.LeaseRef, Fence: lease.Fence, Generation: lease.Generation, CallRef: "tcl_public_web_component",
		Tool: runtimecontract.PublicWebReadTool, State: "RUNNING", Revision: 1, SafeParameters: runtimecontract.PublicWebParameters("https://search.example.org/search?q=example&token=private"),
	}
	started := execute(command.RecordRunToolCall, auditor, "tool-start", nil, call).Event
	if started == nil || started.ToolCall == nil || len(started.ToolCall.SafeParameters) != 3 || started.ToolCall.SafeParameters["search"] != "example" {
		t.Fatal("safe tool activity was not recorded")
	}
	call.Revision, call.State, call.SafeResult = 2, "SUCCEEDED", "private response"
	if _, err := service.Execute(ctx, command.Command{Kind: command.RecordRunToolCall, Principal: auditor,
		Mutation: value.Mutation{IdempotencyKey: "web-read-unsafe-tool"}, Payload: call}); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("web response entered activity: %v", err)
	}
	call.SafeResult = "text/html · 128 B"
	execute(command.RecordRunToolCall, auditor, "tool-finish", nil, call)

	execute(command.RevokeAccessBinding, owner, "revoke", &readerGrant.Version, command.AccessBindingInput{BindingRef: readerGrant.Ref})
	workspacePolicy("revoked", errs.ErrForbidden)
	if err := service.AuthorizeRuntimeWebRead(ctx, authorizer, lease, digest, allowedURL); !errors.Is(err, errs.ErrForbidden) {
		t.Fatalf("response after permission revoke: %v", err)
	}
	if managed {
		partial := execute(command.CreateAccessRole, owner, "partial-role", nil, command.AccessRoleInput{
			Name: "Workspace uploader only", PermissionKeys: []string{"agent.launch", "run.view", "artifact.upload"}, AllowedScopes: []string{"PROJECT"}, ChangeComment: "Synthetic partial revoke",
		}).AccessRole
		limited := execute(command.CreateAccessBinding, owner, "partial-grant", nil, command.AccessBindingInput{
			SubjectKind: "USER", SubjectRef: resolvedReader.ActorID, RoleVersionRef: partial.CurrentVersion.Ref, Scope: entity.AccessScope{Kind: "PROJECT", ProjectRef: project.Ref},
		}).AccessBinding
		workspacePolicy("partial", errs.ErrForbidden)
		execute(command.RevokeAccessBinding, owner, "partial-revoke", &limited.Version, command.AccessBindingInput{BindingRef: limited.Ref})
	}
	execute(command.CreateAccessBinding, owner, "regrant", nil, command.AccessBindingInput{
		SubjectKind: "USER", SubjectRef: resolvedReader.ActorID, RoleVersionRef: role.CurrentVersion.Ref,
		Scope: entity.AccessScope{Kind: "PROJECT", ProjectRef: project.Ref},
	})
	if err := service.AuthorizeRuntimeWebRead(ctx, authorizer, lease, digest, allowedURL); err != nil {
		t.Fatalf("live execution after fresh grant: %v", err)
	}
	workspacePolicy("restored", nil)
	execute(command.BindAgentRuntimeEnvironment, owner, "rebind", &bound.AgentVersion, command.RuntimeEnvironmentBindingInput{
		AgentRef: agent.Ref, EnvironmentRef: base.Environment.Ref, VersionRef: base.Environment.CurrentVersion.Ref,
	})
	workspacePolicy("rebound", errs.ErrForbidden)
	if err := service.AuthorizeRuntimeWebRead(ctx, authorizer, lease, digest, allowedURL); !errors.Is(err, errs.ErrForbidden) {
		t.Fatalf("response after environment rebind: %v", err)
	}
}

// leaseReadTrace observes the exact owner query and signals its first PostgreSQL backend
// so the test can prove a real waiter before committing the conflicting lease update.
// leaseReadTrace наблюдает точный запрос владельца и передаёт идентификатор первого соединения
// PostgreSQL. Тест подтверждает ожидание блокировки до фиксации конкурирующего обновления аренды.
type leaseReadTrace struct {
	prefix              string
	mu                  sync.Mutex
	started             chan uint32
	attempts, conflicts int
}

// leaseReadTraceKey tags the owner query context for exact serialization conflict accounting.
// leaseReadTraceKey помечает контекст запроса владельца для точного подсчёта конфликтов сериализации.
type leaseReadTraceKey struct{}

// TraceQueryStart tags the selected authorization SQL and reports the first backend without
// blocking the query; later authorization attempts are counted under the same mutex.
// TraceQueryStart помечает выбранный запрос проверки доступа и сообщает первое соединение без блокировки
// запроса. Следующие попытки допуска учитываются под тем же мьютексом.
func (trace *leaseReadTrace) TraceQueryStart(ctx context.Context, conn *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	if !strings.HasPrefix(data.SQL, trace.prefix) {
		return ctx
	}
	trace.mu.Lock()
	trace.attempts++
	if trace.attempts == 1 {
		trace.started <- conn.PgConn().PID()
	}
	trace.mu.Unlock()
	return context.WithValue(ctx, leaseReadTraceKey{}, true)
}

// TraceQueryEnd counts only a serialization conflict from the selected authorization SQL.
// TraceQueryEnd учитывает только конфликт сериализации выбранного запроса проверки доступа.
func (trace *leaseReadTrace) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryEndData) {
	if matched, _ := ctx.Value(leaseReadTraceKey{}).(bool); matched {
		recordReadSerializationConflict(&trace.mu, &trace.conflicts, data.Err)
	}
}

// checkRuntimeWebReadLeaseUpdate holds an exact lease update until the web authorization is
// waiting on its lock. A valid renewal must succeed on a fresh snapshot; committed expiry must
// deny the same request. The test restores the disposable lease for the surrounding scenario.
// checkRuntimeWebReadLeaseUpdate удерживает точное обновление аренды до ожидания блокировки
// веб-допуском. Продление разрешает чтение на новом снимке, а фиксация истечения закрывает
// тот же запрос. Тест восстанавливает тестовую аренду для последующих проверок.
func checkRuntimeWebReadLeaseUpdate(t *testing.T, parent context.Context, repository *Repository,
	authorizer value.Principal, lease command.LeaseInput, digest, rawURL string, expiresIn time.Duration, want error,
) {
	t.Helper()
	service, trace := tracedLeaseReader(t, parent, repository, "-- name: runtime_web_read__authority :one")
	checkRuntimeLeaseUpdate(t, parent, repository, trace, lease, expiresIn, want, func(ctx context.Context) error {
		return service.AuthorizeRuntimeWebRead(ctx, authorizer, lease, digest, rawURL)
	})
}

// tracedLeaseReader isolates the PostgreSQL query observer from the lease writer and other tests.
// tracedLeaseReader изолирует наблюдение за запросом PostgreSQL от продления аренды и других тестов.
func tracedLeaseReader(t *testing.T, ctx context.Context, repository *Repository, prefix string) (*serviceplatform.Service, *leaseReadTrace) {
	t.Helper()
	trace := &leaseReadTrace{prefix: prefix}
	config := repository.pool.Config()
	config.ConnConfig.Tracer = trace
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal("create disposable runtime authorization connection pool")
	}
	t.Cleanup(pool.Close)
	readRepository := *repository
	readRepository.pool = pool
	service, err := serviceplatform.New(&readRepository)
	if err != nil {
		t.Fatal("create disposable runtime authorization service")
	}
	return service, trace
}

// checkRuntimeLeaseUpdate forces one actual serialization failure and requires exactly one new
// snapshot for the operation under test. The next check starts only after the previous one finishes.
// checkRuntimeLeaseUpdate вызывает один реальный конфликт сериализации и требует ровно один новый
// снимок для операции. Следующая проверка начинается после завершения предыдущей.
func checkRuntimeLeaseUpdate(t *testing.T, parent context.Context, repository *Repository, trace *leaseReadTrace, lease command.LeaseInput, expiresIn time.Duration, want error, read func(context.Context) error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(parent, 5*time.Second)
	defer cancel()
	trace.mu.Lock()
	trace.attempts, trace.conflicts, trace.started = 0, 0, make(chan uint32, 1)
	trace.mu.Unlock()
	update, err := repository.pool.Begin(ctx)
	if err != nil {
		t.Fatal("begin disposable lease update")
	}
	defer func() {
		cleanup, stop := context.WithTimeout(context.WithoutCancel(parent), time.Second)
		defer stop()
		if err := update.Rollback(cleanup); err != nil && !errors.Is(err, pgx.ErrTxClosed) {
			t.Error("release disposable lease update lock")
		}
		if _, err := repository.pool.Exec(cleanup, queryAssistantCurrentConfigurationRestoreExpiry, lease.LeaseRef, time.Now().UTC().Add(30*time.Second)); err != nil {
			t.Error("restore disposable lease expiry")
		}
	}()
	var leaseID string
	if err := update.QueryRow(ctx, queryAssistantLockedReadLeaseID, lease.LeaseRef).Scan(&leaseID); err != nil {
		t.Fatal("resolve disposable runtime authorization lease")
	}
	if expiresIn < 0 {
		if affected, err := update.Exec(ctx, queryAssistantCurrentConfigurationRestoreExpiry, lease.LeaseRef, time.Now().UTC().Add(expiresIn)); err != nil || affected.RowsAffected() != 1 {
			t.Fatal("expire disposable lease")
		}
	} else if affected, err := update.Exec(ctx, queryRuntimeRenewexecutionUpdateRuntimeLeasesExpiresAtUpdatedAt, leaseID); err != nil || affected.RowsAffected() != 1 {
		t.Fatal("hold exact disposable lease update")
	}

	completed := make(chan error, 1)
	go func() {
		completed <- read(ctx)
	}()
	var pid uint32
	select {
	case pid = <-trace.started:
	case <-ctx.Done():
		t.Fatal("runtime authorization did not reach the lease check")
	}
	wait := time.NewTicker(5 * time.Millisecond)
	defer wait.Stop()
	for {
		var blocked bool
		if err := repository.pool.QueryRow(ctx, queryWorkerGrantWaiting, pid).Scan(&blocked); err != nil {
			t.Fatal("observe the blocked runtime authorization backend")
		}
		if blocked {
			break
		}
		select {
		case result := <-completed:
			t.Fatalf("runtime authorization did not wait for the lease update: %v", result)
		case <-ctx.Done():
			t.Fatal("runtime authorization did not wait for the lease update")
		case <-wait.C:
		}
	}
	if err := update.Commit(ctx); err != nil {
		t.Fatal("commit disposable lease update")
	}
	select {
	case result := <-completed:
		if !errors.Is(result, want) {
			t.Fatalf("runtime authorization after committed lease update: want %v, got %v", want, result)
		}
	case <-ctx.Done():
		t.Fatal("runtime authorization retry exceeded the request budget")
	}
	trace.mu.Lock()
	defer trace.mu.Unlock()
	if trace.attempts != 2 || trace.conflicts != 1 {
		t.Fatalf("runtime authorization snapshot retry: attempts=%d conflicts=%d", trace.attempts, trace.conflicts)
	}
}
