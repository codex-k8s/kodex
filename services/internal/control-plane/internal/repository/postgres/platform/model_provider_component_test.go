package platform

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/libs/go/objectstorage/objectstoragetest"
	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	platformrepo "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	platformservice "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/query"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/providercredentialclient"
	"github.com/jackc/pgx/v5/pgxpool"
)

// TestModelProviderBootstrapComponent proves optional Git-owned registration and restart affinity in disposable PostgreSQL.
// It never contacts a provider or interprets synthetic credential pins as verified secret material.
// Catalog claims additionally prove the API-key method, live owner proof, reasoning provenance and terminal replay.
// TestModelProviderBootstrapComponent проверяет optional Git-owned registration и restart affinity в disposable PostgreSQL.
// Не обращается к provider и не считает synthetic credential pins проверенным secret material.
// Catalog claims дополнительно проверяют API-key method, live owner proof, источник степеней рассуждений и terminal replay.
func TestModelProviderBootstrapComponent(t *testing.T) {
	for _, api := range []string{runtimecontract.ModelAPIChatCompletions, runtimecontract.ModelAPIMessages} {
		t.Run(api, func(t *testing.T) { testModelProviderBootstrapProfile(t, api) })
	}
}

// testModelProviderBootstrapProfile checks catalog and runtime eligibility for one exact installed reasoning profile.
// testModelProviderBootstrapProfile проверяет доступность в каталоге и runtime для точного профиля рассуждений установки.
func testModelProviderBootstrapProfile(t *testing.T, api string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	pool := newIsolatedAssistantComponentPool(t, ctx)
	defer pool.Close()
	repository, err := New(pool, "openai-codex", "gpt-5", objectstoragetest.New())
	if err != nil {
		t.Fatal(err)
	}
	configureComponentArtifactScanner(t, repository)
	configureComponentProviderAndRoleImages(t, repository)
	config := runtimecontract.ModelProviderConfiguration{Schema: runtimecontract.ModelProviderConfigurationSchema, ManagedBy: "git", SourceRevision: strings.Repeat("a", 40), Engine: "opencode", EngineVersion: runtimecontract.OpenCodeVersion, ToolMode: "managed_mcp", ProviderID: "test-gateway", BaseURL: "https://gateway.example.invalid/v1", AddressCIDRs: []string{"192.0.2.4/32"}, Models: []runtimecontract.ModelProviderModel{{ID: "vendor/model-v1", ContextWindowTokens: 32768, MaximumOutputTokens: 1024}}}
	config.API = api
	var choices []string
	var defaultEffort string
	if api == runtimecontract.ModelAPIMessages {
		budget := int32(2048)
		config.Models[0].MaximumOutputTokens = 4096
		config.Models[0].ThinkingBudgetTokens = &budget
	} else {
		choices, defaultEffort = []string{"high", "low"}, "high"
		config.Models[0].ReasoningEffort = &runtimecontract.ModelReasoningEffortPolicy{AllowedEfforts: choices, DefaultEffort: defaultEffort}
	}
	digest, err := config.Digest()
	if err != nil {
		t.Fatal(err)
	}
	if err := repository.ConfigureModelProvider(config, "vendor/model-v1"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := repository.Bootstrap(ctx); err != nil {
			t.Fatal("gateway bootstrap failed", err)
		}
	}
	tasks, err := repository.ClaimProviderModelCatalogTasks(ctx, "gateway-bootstrap-fixture", 16, &providercredentialclient.Client{})
	if err != nil || len(tasks) != 1 || tasks[0].AuthorizationMethod != "API_KEY" || tasks[0].ProviderDefinitionKey != config.DefinitionKey() {
		t.Fatalf("bootstrap gateway catalog did not select API_KEY: tasks=%+v err=%v", tasks, err)
	}
	task := tasks[0]
	savedProvider := repository.modelProviderCatalog
	repository.modelProviderCatalog = nil
	if _, err := repository.ResolveProviderModelCatalogProof(ctx, platformrepo.ProofPrincipalInput{CallerWorkload: "control-plane", Operation: platformrepo.ProviderModelCatalogOperation, RequestDigestSHA256: task.RequestDigest}); !errors.Is(err, errs.ErrForbidden) {
		t.Fatal("unconfigured provider retained catalog authority", err)
	}
	if claims, err := repository.ClaimProviderModelCatalogTasks(ctx, "unconfigured-fixture", 16, &providercredentialclient.Client{}); err != nil || len(claims) != 0 {
		t.Fatal("unconfigured provider created catalog work", err)
	}
	repository.modelProviderCatalog = savedProvider
	tasks, err = repository.ClaimProviderModelCatalogTasks(ctx, "restored-provider-fixture", 16, &providercredentialclient.Client{})
	if err != nil || len(tasks) != 1 || tasks[0].Ref == task.Ref {
		t.Fatal("retired catalog task was reused", err)
	}
	task = tasks[0]
	principal := platformrepo.ProofPrincipalInput{ExternalActorID: "kodex-system-subject", ExternalTenantID: "kodex-installation", CallerWorkload: "control-plane", Operation: platformrepo.ProviderModelCatalogOperation, RequestDigestSHA256: task.RequestDigest}
	if _, err := repository.ResolveProviderModelCatalogProof(ctx, principal); err != nil {
		t.Fatal("bootstrap catalog proof rejected", err)
	}
	observation := platformrepo.ProviderModelCatalogObservation{AccountRef: task.AccountRef, CredentialRef: task.CredentialRef, Source: "REMOTE_API", Failure: "NONE", ObservedAt: time.Now(), Models: []platformrepo.ProviderModelCatalogRecord{{ID: "vendor/model-v1"}}}
	wrong := observation
	wrong.Source = "REMOTE_CODEX"
	if err := repository.CompleteProviderModelCatalogTask(ctx, task, wrong); !errors.Is(err, errs.ErrInvalid) {
		t.Fatal("gateway accepted a device-code catalog source", err)
	}
	for _, staleDigest := range []string{"", strings.Repeat("f", 64)} {
		observation.Models[0].ReasoningQualificationSHA256 = staleDigest
		if err := repository.CompleteProviderModelCatalogTask(ctx, task, observation); !errors.Is(err, errs.ErrConflict) {
			t.Fatal("gateway accepted missing or stale reasoning qualification", err)
		}
	}
	observation.Models[0].ReasoningQualificationSHA256 = digest
	if api == runtimecontract.ModelAPIMessages {
		observation.Models[0].DefaultReasoningEffort = "high"
		observation.Models[0].ReasoningEfforts = []string{"high"}
	}
	if err := repository.CompleteProviderModelCatalogTask(ctx, task, observation); !errors.Is(err, errs.ErrConflict) {
		t.Fatal("gateway accepted a reasoning mode outside the pinned descriptor", err)
	}
	observation.Models[0].DefaultReasoningEffort = defaultEffort
	observation.Models[0].ReasoningEfforts = choices
	for i := 0; i < 2; i++ {
		if err := repository.CompleteProviderModelCatalogTask(ctx, task, observation); err != nil {
			t.Fatal("bootstrap catalog completion/replay rejected", err)
		}
	}
	if _, err := repository.ResolveProviderModelCatalogProof(ctx, principal); !errors.Is(err, errs.ErrForbidden) {
		t.Fatal("completed bootstrap catalog retained proof authority", err)
	}
	var provider, model string
	if err := pool.QueryRow(ctx, `SELECT definition_key FROM control_plane.provider_accounts WHERE stable_key=$1`, "default-"+config.DefinitionKey()).Scan(&provider); err != nil || provider != config.DefinitionKey() {
		t.Fatal("bootstrap credential affinity changed")
	}
	if err := pool.QueryRow(ctx, `SELECT provider,model FROM control_plane.runtime_profiles WHERE stable_key=$1`, repository.defaultRuntimeProfileKey()).Scan(&provider, &model); err != nil || provider != config.DefinitionKey() || model != "vendor/model-v1" {
		t.Fatal("default runtime profile affinity changed")
	}
	var organizationID, agentRef string
	if err := pool.QueryRow(ctx, `SELECT organization_id::text,ref FROM control_plane.agents WHERE system_key='system-assistant'`).Scan(&organizationID, &agentRef); err != nil {
		t.Fatal("system assistant lookup failed")
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	agents, readErr := readProviderUsageAgents(ctx, tx, organizationID, []string{agentRef})
	catalog, catalogErr := readModelCatalogTx(ctx, tx, scope{organizationID: organizationID}, config.DefinitionKey(), task.AccountRef)
	personalErr := validatePersonalRuntimePreferences(ctx, tx, config.DefinitionKey(), "vendor/model-v1", "")
	budgetOverlay := "model_thinking_budget_tokens = 1024\n"
	authority := scope{organizationID: organizationID}
	runtime, _, err := readRuntimeCatalogConfiguration(ctx, tx, organizationID, agentRef, "")
	if err != nil {
		t.Fatal("runtime configuration unavailable", err)
	}
	editor, err := runtimeOverlaySchema(ctx, tx, authority, runtime)
	if err != nil {
		t.Fatal("runtime overlay schema unavailable", err)
	}
	fieldIndex := slices.IndexFunc(editor.Fields, func(field runtimecontract.ConfigOverlayField) bool {
		return field.Key == runtimecontract.ModelThinkingBudgetOverlayKey
	})
	budgetErr := validateConfiguredOverlay(ctx, tx, authority, runtime, budgetOverlay)
	if api == runtimecontract.ModelAPIMessages {
		if fieldIndex < 0 || editor.Fields[fieldIndex].Minimum != 1024 || editor.Fields[fieldIndex].Maximum != 2048 || budgetErr != nil {
			t.Fatal("authorized Messages model did not expose or validate its budget", budgetErr)
		}
		if err := validateConfiguredOverlay(ctx, tx, authority, runtime, "model_thinking_budget_tokens = 2049\n"); !errors.Is(err, errs.ErrConflict) {
			t.Fatal("owner accepted a budget above the installation ceiling", err)
		}
		runtime.ProviderPolicy.AccountCandidates[0].RuntimeProfileRef = runtime.RuntimeProfileRef
		runtime.ProviderPolicy.AccountCandidates[0].ProviderDefinitionKey = runtime.Provider
		runtime.ProviderPolicy.AccountCandidates[0].Model = "other-model"
		if err := validateConfiguredOverlay(ctx, tx, authority, runtime, budgetOverlay); !errors.Is(err, errs.ErrConflict) {
			t.Fatal("alternate model reused the published route's budget", err)
		}
	} else if fieldIndex >= 0 || !errors.Is(budgetErr, errs.ErrConflict) {
		t.Fatal("unqualified protocol exposed or accepted a Messages budget", budgetErr)
	}
	rollbackErr := tx.Rollback(ctx)
	if readErr != nil || rollbackErr != nil || agents[agentRef].Provider != config.DefinitionKey() || agents[agentRef].NativeToolCount != 0 {
		t.Fatal("managed assistant preflight snapshot failed", readErr)
	}
	if catalogErr != nil || personalErr != nil || len(catalog.Models) != 1 || catalog.Models[0].ReasoningQualificationSHA256 != digest ||
		catalog.Models[0].DefaultReasoningEffort != defaultEffort || !slices.Equal(catalog.Models[0].ReasoningEfforts, choices) {
		t.Fatal("exact reasoning policy unavailable in catalog or personal default", catalogErr, personalErr)
	}
	changed := config
	changed.BaseURL = "https://other.example.invalid/v1"
	if err := repository.ConfigureModelProvider(changed, "vendor/model-v1"); err != nil {
		t.Fatal(err)
	}
	if err := repository.Bootstrap(ctx); err == nil {
		t.Fatal("existing credential endpoint was overwritten")
	}
	var endpoint string
	if err := pool.QueryRow(ctx, `SELECT capabilities->'modelProvider'->>'base_url' FROM control_plane.provider_definitions WHERE stable_key=$1`, config.DefinitionKey()).Scan(&endpoint); err != nil || endpoint != config.BaseURL {
		t.Fatal("failed reconcile changed endpoint")
	}
	changed = config
	changed.SourceRevision = strings.Repeat("b", 40)
	if err := repository.ConfigureModelProvider(changed, "vendor/model-v1"); err != nil {
		t.Fatal(err)
	}
	if err := repository.Bootstrap(ctx); err != nil {
		t.Fatal("same-endpoint configuration revision did not advance", err)
	}
	tx, err = pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	stale, err := readModelCatalogTx(ctx, tx, scope{organizationID: organizationID}, config.DefinitionKey(), task.AccountRef)
	if err != nil || stale.Status == nil || stale.Status.State != "PENDING" || len(stale.Models) != 0 || stale.Digest == catalog.Digest {
		t.Fatal("stale reasoning qualification remained eligible after configuration revision", err)
	}
}

// TestModelCatalogBootstrapMethodComponent checks configured API-key catalog work and rejects retired or missing routes in separate migrated databases. No provider is contacted and no authorization attempt is synthesized by production code.
// TestModelCatalogBootstrapMethodComponent проверяет каталог настроенного API-key маршрута и отказ для удалённых или отсутствующих маршрутов в отдельных мигрированных БД. Обращения к provider отсутствуют; production code не создаёт фиктивной authorization attempt.
func TestModelCatalogBootstrapMethodComponent(t *testing.T) {
	for _, scenario := range []struct {
		name, explicit, configured, want string
		gateway, disabled                bool
	}{
		{name: "configured-bootstrap", want: "API_KEY"},
		{name: "configured-explicit-api-key", explicit: "API_KEY", want: "API_KEY"},
		{name: "gateway-bootstrap", gateway: true, configured: "active", want: "API_KEY"},
		{name: "retired-device-method-rejected", gateway: true, configured: "active", explicit: "DEVICE_CODE"},
		{name: "gateway-explicit-api-key", gateway: true, configured: "active", explicit: "API_KEY", want: "API_KEY"},
		{name: "gateway-not-configured", gateway: true},
		{name: "gateway-different-definition", gateway: true, configured: "different"},
		{name: "disabled-gateway", gateway: true, configured: "active", disabled: true},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			pool := newIsolatedAssistantComponentPool(t, ctx)
			defer pool.Close()
			repository, err := New(pool, "openai-codex", "gpt-5", objectstoragetest.New())
			if err != nil {
				t.Fatal(err)
			}
			configureComponentArtifactScanner(t, repository)
			configureComponentProviderAndRoleImages(t, repository)
			config := runtimecontract.ModelProviderConfiguration{Schema: runtimecontract.ModelProviderConfigurationSchema, ManagedBy: "git", SourceRevision: strings.Repeat("a", 40), Engine: "opencode", EngineVersion: runtimecontract.OpenCodeVersion, ToolMode: "managed_mcp", ProviderID: "test-gateway", BaseURL: "https://gateway.example.invalid/v1", AddressCIDRs: []string{"192.0.2.4/32"}, Models: []runtimecontract.ModelProviderModel{{ID: "vendor/model-v1", ContextWindowTokens: 32768, MaximumOutputTokens: 1024}}}
			if scenario.gateway {
				if err := repository.ConfigureModelProvider(config, "vendor/model-v1"); err != nil {
					t.Fatal(err)
				}
			}
			if err := repository.Bootstrap(ctx); err != nil {
				t.Fatal("bootstrap method fixture", err)
			}
			if scenario.gateway && scenario.configured == "" {
				repository.modelProviderCatalog = nil
			} else if scenario.configured == "different" {
				config.ProviderID = "different-gateway"
				if err := repository.ConfigureModelProvider(config, "vendor/model-v1"); err != nil {
					t.Fatal(err)
				}
			}
			if scenario.explicit != "" {
				if _, err := pool.Exec(ctx, `INSERT INTO control_plane.provider_authorization_attempts(ref, organization_id, provider_account_id, method, state, created_by)
					SELECT 'pauth_catalogfixture', account.organization_id, account.id, $1, 'AUTHORIZED', account.created_by
					FROM control_plane.provider_accounts account`, scenario.explicit); err != nil {
					t.Fatal("insert explicit method fixture", err)
				}
			}
			if scenario.disabled {
				if _, err := pool.Exec(ctx, "UPDATE control_plane.provider_definitions SET enabled=false"); err != nil {
					t.Fatal("disable method fixture", err)
				}
			}
			tasks, err := repository.ClaimProviderModelCatalogTasks(ctx, "method-fixture", 16, &providercredentialclient.Client{})
			if err != nil {
				t.Fatal("claim method fixture", err)
			}
			if scenario.want == "" {
				if len(tasks) != 0 {
					t.Fatal("ineligible definition or authorization method produced a catalog task")
				}
			} else if len(tasks) != 1 || tasks[0].AuthorizationMethod != scenario.want {
				t.Fatalf("wrong catalog method: tasks=%+v want=%s", tasks, scenario.want)
			}
			var attempts int
			if err := pool.QueryRow(ctx, "SELECT count(*) FROM control_plane.provider_authorization_attempts").Scan(&attempts); err != nil {
				t.Fatal(err)
			}
			wantAttempts := 0
			if scenario.explicit != "" {
				wantAttempts = 1
			}
			if attempts != wantAttempts {
				t.Fatal("catalog claim created a fictitious authorization attempt")
			}
		})
	}
}

// newTwoRouteProviderFixture registers two synthetic OpenCode providers and an authorized account for each.
// newTwoRouteProviderFixture регистрирует два синтетических провайдера OpenCode и авторизованный аккаунт для каждого.
func newTwoRouteProviderFixture(t *testing.T, ctx context.Context, pool *pgxpool.Pool, alternativeModel string, otherModels ...string) (*Repository, runtimecontract.ModelProviderCatalog) {
	t.Helper()
	repository, err := New(pool, "opencode-test-gateway", "vendor/model-v1", objectstoragetest.New())
	if err != nil {
		t.Fatal(err)
	}
	configureComponentArtifactScanner(t, repository)
	configureComponentProviderAndRoleImages(t, repository)
	first := runtimecontract.ModelProviderConfiguration{Schema: runtimecontract.ModelProviderConfigurationSchema, ManagedBy: "git", SourceRevision: strings.Repeat("a", 40), Engine: "opencode", EngineVersion: runtimecontract.OpenCodeVersion, ToolMode: "managed_mcp", ProviderID: "test-gateway", BaseURL: "https://gateway.example.invalid/v1", AddressCIDRs: []string{"192.0.2.4/32"}, Models: []runtimecontract.ModelProviderModel{{ID: "vendor/model-v1", ContextWindowTokens: 32768, MaximumOutputTokens: 1024}}}
	second, err := first.Clone()
	if err != nil {
		t.Fatal(err)
	}
	second.ProviderID = "second-gateway"
	second.BaseURL = "https://second.example.invalid/v1"
	second.AddressCIDRs = []string{"192.0.2.5/32"}
	second.Models[0].ID = alternativeModel
	for _, id := range otherModels {
		extra := second.Models[0]
		extra.ID = id
		second.Models = append(second.Models, extra)
	}
	catalog := runtimecontract.ModelProviderCatalog{Schema: runtimecontract.ModelProviderCatalogSchema, ManagedBy: "git", SourceRevision: first.SourceRevision, DefaultProvider: first.DefinitionKey(), DefaultModel: first.Models[0].ID, Providers: []runtimecontract.ModelProviderConfiguration{first, second}}
	if err := repository.ConfigureModelProviderCatalog(catalog); err != nil {
		t.Fatal(err)
	}
	if err := repository.Bootstrap(ctx); err != nil {
		t.Fatal(err)
	}
	// Only fixture setup inserts synthetic credential metadata; no secret value or remote reachability is claimed.
	// Только fixture setup вставляет synthetic credential metadata; secret value или remote reachability не предполагаются.
	if _, err := pool.Exec(ctx, `INSERT INTO control_plane.provider_accounts(ref,organization_id,definition_key,stable_key,name,state,created_by)
 SELECT 'pacc_secondcatalog',organization_id,$1,'second-catalog','Second catalog','AUTHORIZED',created_by FROM control_plane.provider_accounts WHERE stable_key=$2`, second.DefinitionKey(), "default-"+first.DefinitionKey()); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO control_plane.provider_credential_revisions(ref,organization_id,provider_account_id,revision_number,secret_name,secret_uid,secret_resource_version,content_sha256,observed_at)
 SELECT 'pcred_secondcatalog',organization_id,id,1,'synthetic-second-catalog',gen_random_uuid(),'1',repeat('b',64),clock_timestamp() FROM control_plane.provider_accounts WHERE ref='pacc_secondcatalog'`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE control_plane.provider_accounts SET current_credential_revision_id=(SELECT id FROM control_plane.provider_credential_revisions WHERE ref='pcred_secondcatalog') WHERE ref='pacc_secondcatalog'`); err != nil {
		t.Fatal(err)
	}
	return repository, catalog
}

// TestModelProviderCatalogComponent proves independent registration, exact native selection and catalog grants for two accounts sharing a model alias; removing one route revokes only its pending work.
// TestModelProviderCatalogComponent проверяет независимую регистрацию, точный native selection и catalog grants двух accounts с общим alias; удаление маршрута отзывает только его pending work.
func TestModelProviderCatalogComponent(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	pool := newIsolatedAssistantComponentPool(t, ctx)
	defer pool.Close()
	repository, catalog := newTwoRouteProviderFixture(t, ctx, pool, "vendor/model-v1")
	first, second := catalog.Providers[0], catalog.Providers[1]
	for _, provider := range catalog.Providers {
		engine, selected, err := repository.runtimeProviderSelection(provider.DefinitionKey(), "vendor/model-v1")
		if err != nil || engine != "opencode" || selected.BaseURL != provider.BaseURL {
			t.Fatal("exact route selection failed", err)
		}
		var registered int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM control_plane.runtime_profiles WHERE provider=$1 AND model=$2 AND stable_key=$3`, provider.DefinitionKey(), "vendor/model-v1", modelProviderProfileKey(provider, "vendor/model-v1")).Scan(&registered); err != nil || registered != 1 {
			t.Fatal("independent profile registration failed", err)
		}
	}
	if _, _, err := repository.runtimeProviderSelection("vendor/model-v1", "vendor/model-v1"); !errors.Is(err, errs.ErrConflict) {
		t.Fatal("model alias selected a route")
	}
	tasks, err := repository.ClaimProviderModelCatalogTasks(ctx, "catalog-two-routes", 16, &providercredentialclient.Client{})
	if err != nil || len(tasks) != 2 {
		t.Fatal("two accounts did not receive independent catalog tasks", len(tasks), err)
	}
	principals := map[string]platformrepo.ProofPrincipalInput{}
	for _, task := range tasks {
		principal := platformrepo.ProofPrincipalInput{ExternalActorID: "kodex-system-subject", ExternalTenantID: "kodex-installation", CallerWorkload: "control-plane", Operation: platformrepo.ProviderModelCatalogOperation, RequestDigestSHA256: task.RequestDigest}
		if _, err := repository.ResolveProviderModelCatalogProof(ctx, principal); err != nil {
			t.Fatal("active route proof rejected", err)
		}
		principals[task.ProviderDefinitionKey] = principal
	}
	if len(principals) != 2 {
		t.Fatal("catalog identities collapsed")
	}
	catalog.Providers = catalog.Providers[:1]
	if err := repository.ConfigureModelProviderCatalog(catalog); err != nil {
		t.Fatal(err)
	}
	if err := repository.Bootstrap(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := repository.ResolveProviderModelCatalogProof(ctx, principals[second.DefinitionKey()]); !errors.Is(err, errs.ErrForbidden) {
		t.Fatal("removed route retained authority", err)
	}
	if _, err := repository.ResolveProviderModelCatalogProof(ctx, principals[first.DefinitionKey()]); err != nil {
		t.Fatal("remaining route lost authority", err)
	}
	if claimed, err := repository.ClaimProviderModelCatalogTasks(ctx, "catalog-after-removal", 16, &providercredentialclient.Client{}); err != nil || len(claimed) != 0 {
		t.Fatal("removed route reissued work", err)
	}
	for _, task := range tasks {
		var state, fence, digest string
		if err := pool.QueryRow(ctx, `SELECT state,fence,request_digest FROM control_plane.provider_model_catalog_tasks WHERE ref=$1`, task.Ref).Scan(&state, &fence, &digest); err != nil {
			t.Fatal(err)
		}
		if task.ProviderDefinitionKey == second.DefinitionKey() {
			if state != "CANCELLED" || fence != "" || digest != "" {
				t.Fatal("removed route task did not close atomically")
			}
		} else if state != "CLAIMED" || fence == "" || digest != task.RequestDigest {
			t.Fatal("remaining route task changed")
		}
	}
	if _, _, err := repository.runtimeProviderSelection(second.DefinitionKey(), "vendor/model-v1"); !errors.Is(err, errs.ErrConflict) {
		t.Fatal("removed route runtime selection survived")
	}
}

// TestAlternativeProviderAccountLaunchComponent checks ordered automatic fallback, explicit selection and native continuity across accounts and models.
// TestAlternativeProviderAccountLaunchComponent проверяет порядок резервов, явный выбор и сохранение сессии при смене аккаунта и модели.
func TestAlternativeProviderAccountLaunchComponent(t *testing.T) {
	for _, scenario := range []string{
		"continuity", "selection-authority", "automatic-profile", "revoke-account-before-claim", "revoke-launch-before-claim",
		"personal-before-claim", "fixed-remove-account", "fixed-remove-manual", "disable-profile", "revoke-after-eviction",
	} {
		t.Run(scenario, func(t *testing.T) { testAlternativeProviderAccountLaunch(t, scenario) })
	}
}

// testAlternativeProviderAccountLaunch uses an isolated two-provider catalog for each case.
// Revocation occurs through owner commands after the selected turn enters the queue.
// testAlternativeProviderAccountLaunch готовит изолированный каталог двух провайдеров для каждого случая.
// Отзыв выполняется командами владельца после постановки выбранного хода в очередь.
func testAlternativeProviderAccountLaunch(t *testing.T, scenario string) {
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	pool := newIsolatedAssistantComponentPool(t, ctx)
	defer pool.Close()
	repository, catalog := newTwoRouteProviderFixture(t, ctx, pool, "vendor/alternate", "vendor/manual-only")
	first, second := catalog.Providers[0], catalog.Providers[1]
	tasks, err := repository.ClaimProviderModelCatalogTasks(ctx, "alternative-account-catalog", 16, &providercredentialclient.Client{})
	if err != nil || len(tasks) != 2 {
		t.Fatalf("claim two catalog tasks: %d, %v", len(tasks), err)
	}
	for _, task := range tasks {
		model := first.Models[0].ID
		if task.ProviderDefinitionKey == second.DefinitionKey() {
			model = second.Models[0].ID
		}
		observation := platformrepo.ProviderModelCatalogObservation{
			AccountRef: task.AccountRef, CredentialRef: task.CredentialRef, Source: "REMOTE_API",
			Failure: "NONE", ObservedAt: time.Now(), Models: []platformrepo.ProviderModelCatalogRecord{{ID: model}},
		}
		if task.ProviderDefinitionKey == second.DefinitionKey() {
			observation.Models = append(observation.Models, platformrepo.ProviderModelCatalogRecord{ID: second.Models[1].ID})
		}
		if err := repository.CompleteProviderModelCatalogTask(ctx, task, observation); err != nil {
			t.Fatal("complete catalog fixture", err)
		}
	}
	owner := resolvedTestPrincipal(t, ctx, repository, platformrepo.ProofPrincipalInput{
		ExternalActorID: "20000000-0000-4000-8000-000000000001", ExternalTenantID: "20000000-0000-4000-8000-000000000002",
		CallerWorkload: "control-api-gateway", Operation: "platform.command.projects.create",
	}, "control-api-gateway")
	service, err := platformservice.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	project, err := service.Execute(ctx, command.Command{Kind: command.CreateProject, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "alternative-account-project"},
		Payload:  command.ProjectInput{Name: "Alternative account routing", Language: "en"}})
	if err != nil || project.Project == nil {
		t.Fatal("create project", err)
	}
	agent := createLifecycleAgent(t, ctx, service, owner, project.Project.Ref, "alternative-account-agent", "Routing reviewer")
	view, err := service.GetAgentRuntimeConfiguration(ctx, owner, agent.Ref)
	if err != nil {
		t.Fatal(err)
	}
	var primaryRef string
	if err := pool.QueryRow(ctx, "SELECT ref FROM control_plane.provider_accounts WHERE stable_key=$1", "default-"+first.DefinitionKey()).Scan(&primaryRef); err != nil {
		t.Fatal(err)
	}
	const secondaryRef = "pacc_secondcatalog"
	accountCandidate := func(accountRef, provider string) entity.ProviderAccountCandidate {
		t.Helper()
		models, err := service.ListModelCatalog(ctx, owner, provider, accountRef, query.Filter{})
		if err != nil {
			t.Fatal("read model catalog", err)
		}
		return entity.ProviderAccountCandidate{AccountRef: accountRef, Weight: 1, ProviderDefinitionKey: provider,
			CatalogRevision: models.Revision, CatalogDigest: models.Digest}
	}
	secondary := accountCandidate(secondaryRef, second.DefinitionKey())
	secondary.RuntimeProfileRef, secondary.Model = modelProviderProfileKey(second, second.Models[0].ID), second.Models[0].ID
	primaryProfile := modelProviderProfileKey(first, first.Models[0].ID)
	primaryCandidate := accountCandidate(primaryRef, first.DefinitionKey())
	fixed, err := service.Execute(ctx, command.Command{Kind: command.PublishAgentRuntimeConfig, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "single-fixed-account-policy", ExpectedVersion: &view.AgentVersion},
		Payload: command.AgentRuntimeConfigurationInput{
			AgentRef: agent.Ref, RuntimeProfileRef: primaryProfile, Model: first.Models[0].ID,
			ProviderPolicyMode: "FIXED", ProviderAccounts: []entity.ProviderAccountCandidate{primaryCandidate},
		}})
	if err != nil || fixed.RuntimeConfiguration == nil {
		t.Fatal("publish single fixed route", err)
	}
	trialPayload := command.LaunchRunInput{
		ProjectRef: project.Project.Ref, Task: "Return a synthetic result.",
		Target: entity.RunTarget{Type: "AGENT", Ref: agent.Ref}, ExpectedAgentRuntimeConfigurationRef: view.Configuration.Ref,
	}
	if rejected, err := service.Execute(ctx, command.Command{Kind: command.LaunchRun, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "stale-fixed-account-trial"}, Payload: trialPayload}); !errors.Is(err, errs.ErrVersionMismatch) || rejected.Run != nil {
		t.Fatal("stale test configuration created a run", err)
	}
	trialPayload.ExpectedAgentRuntimeConfigurationRef = fixed.RuntimeConfiguration.Configuration.Ref
	trial, err := service.Execute(ctx, command.Command{Kind: command.LaunchRun, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "single-fixed-account-trial"}, Payload: trialPayload})
	if err != nil || trial.Run == nil {
		t.Fatal("exact test configuration failed to launch", err)
	}
	var trialAccount string
	if err := pool.QueryRow(ctx, `SELECT a.ref FROM control_plane.sessions s JOIN control_plane.provider_accounts a ON a.id=s.provider_account_id WHERE s.ref=$1`, trial.Run.SessionRef).Scan(&trialAccount); err != nil || trialAccount != primaryRef {
		t.Fatal("test launch selected another account", err)
	}
	if _, err := service.Execute(ctx, command.Command{Kind: command.CancelRun, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "cancel-single-fixed-account-trial", ExpectedVersion: &trial.Run.Version},
		Payload:  command.RunCommandInput{RunRef: trial.Run.Ref, Reason: "End the synthetic test before claiming its execution."}}); err != nil {
		t.Fatal("cancel fixed account test fixture", err)
	}
	before, err := service.GetRunAttachmentEligibility(ctx, owner, project.Project.Ref, trialPayload.Target, "")
	if err != nil || len(before.ModelChoices) != 0 {
		t.Fatalf("unexpected automatic route choice: %v, %v", before.ModelChoices, err)
	}
	primaryCandidate.SelectionMode, secondary.SelectionMode = "BOTH", "BOTH"
	manualOnly := secondary
	manualOnly.RuntimeProfileRef = modelProviderProfileKey(second, second.Models[1].ID)
	manualOnly.Model, manualOnly.SelectionMode = second.Models[1].ID, "MANUAL"
	published, err := service.Execute(ctx, command.Command{Kind: command.PublishAgentRuntimeConfig, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "alternative-account-policy", ExpectedVersion: &fixed.RuntimeConfiguration.AgentVersion},
		Payload: command.AgentRuntimeConfigurationInput{
			AgentRef: agent.Ref, RuntimeProfileRef: primaryProfile, Model: first.Models[0].ID,
			ProviderPolicyMode: "FIXED", ProviderAccounts: []entity.ProviderAccountCandidate{primaryCandidate, manualOnly, secondary},
		}})
	if err != nil || published.RuntimeConfiguration == nil {
		t.Fatal("publish alternative route", err)
	}
	if scenario == "selection-authority" {
		editor, _ := previewAuthorityActor(t, ctx, repository, service, owner, "automatic-route-editor",
			[]string{"project.view", "agent.view", "agent.manage"}, entity.AccessScope{Kind: "PROJECT", ProjectRef: project.Project.Ref})
		publish := func(actor value.Principal, key string, expected int64, candidates []entity.ProviderAccountCandidate) (command.Result, error) {
			return service.Execute(ctx, command.Command{Kind: command.PublishAgentRuntimeConfig, Principal: actor,
				Mutation: value.Mutation{IdempotencyKey: key, ExpectedVersion: &expected},
				Payload: command.AgentRuntimeConfigurationInput{
					AgentRef: agent.Ref, RuntimeProfileRef: primaryProfile, Model: first.Models[0].ID,
					ProviderPolicyMode: "FIXED", ProviderAccounts: candidates,
				}})
		}
		automatic := []entity.ProviderAccountCandidate{primaryCandidate, manualOnly, secondary}
		for index := range automatic {
			automatic[index].SelectionMode = ""
		}
		version := published.RuntimeConfiguration.AgentVersion
		if result, err := publish(editor, "drop-all-selection-modes", version, automatic); !errors.Is(err, errs.ErrForbidden) || result.RuntimeConfiguration != nil {
			t.Fatal("delegated editor promoted a manual model to automatic fallback", err)
		}
		if result, err := publish(editor, "remove-all-alternatives", version, automatic[:1]); !errors.Is(err, errs.ErrForbidden) || result.RuntimeConfiguration != nil {
			t.Fatal("delegated editor removed the published model choices", err)
		}
		retained, err := service.GetAgentRuntimeConfiguration(ctx, owner, agent.Ref)
		if err != nil || retained.AgentVersion != version || retained.Configuration.Ref != published.RuntimeConfiguration.Configuration.Ref {
			t.Fatal("denied publication changed the model policy", err)
		}
		cleared, err := publish(owner, "owner-clears-model-choices", version, automatic)
		if err != nil || cleared.RuntimeConfiguration == nil {
			t.Fatal("owner could not remove manual selection", err)
		}
		version = cleared.RuntimeConfiguration.AgentVersion
		if result, err := publish(editor, "enable-explicit-selection", version, []entity.ProviderAccountCandidate{primaryCandidate, manualOnly}); !errors.Is(err, errs.ErrForbidden) || result.RuntimeConfiguration != nil {
			t.Fatal("delegated editor enabled manual selection", err)
		}
		if result, err := publish(editor, "update-automatic-policy", version, automatic[:1]); err != nil || result.RuntimeConfiguration == nil ||
			len(result.RuntimeConfiguration.Configuration.ProviderPolicy.AccountCandidates) != 1 {
			t.Fatal("delegated editor lost automatic policy management", err)
		}
		return
	}
	assigned := published.RuntimeConfiguration.Configuration.ProviderPolicy.AccountCandidates
	if len(assigned) != 3 || assigned[0].AccountRef != primaryRef || assigned[1].Model != manualOnly.Model || assigned[2].Model != secondary.Model {
		t.Fatalf("lost route order or model: %+v", assigned)
	}
	if rejected, err := service.Execute(ctx, command.Command{Kind: command.LaunchRun, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "reject-alternative-model-trial"}, Payload: command.LaunchRunInput{
			ProjectRef: project.Project.Ref, Task: "Return a synthetic result.", Target: entity.RunTarget{Type: "AGENT", Ref: agent.Ref},
			ExpectedAgentRuntimeConfigurationRef: published.RuntimeConfiguration.Configuration.Ref,
		}}); !errors.Is(err, errs.ErrConflict) || rejected.Run != nil {
		t.Fatal("profile with an alternative account was accepted for a model test", err)
	}
	launch := func(key string) (command.Result, error) {
		return service.Execute(ctx, command.Command{Kind: command.LaunchRun, Principal: owner,
			Mutation: value.Mutation{IdempotencyKey: key}, Payload: command.LaunchRunInput{
				ProjectRef: project.Project.Ref, Title: "Alternative route", Task: "Return a synthetic result.",
				Target: entity.RunTarget{Type: "AGENT", Ref: agent.Ref},
			}})
	}
	readSessionAccount := func(ref string) (id, organizationID, accountRef string) {
		t.Helper()
		err := pool.QueryRow(ctx, `SELECT s.id::text,s.organization_id::text,a.ref FROM control_plane.sessions s
JOIN control_plane.provider_accounts a ON a.id=s.provider_account_id WHERE s.ref=$1`, ref).Scan(&id, &organizationID, &accountRef)
		if err != nil {
			t.Fatal(err)
		}
		return id, organizationID, accountRef
	}
	setEnabled := func(ref string, enabled bool) {
		t.Helper()
		if _, err := pool.Exec(ctx, `UPDATE control_plane.provider_accounts
SET enabled=$2,state=CASE WHEN $2 THEN 'AUTHORIZED' ELSE 'DISABLED' END WHERE ref=$1`, ref, enabled); err != nil {
			t.Fatal(err)
		}
	}
	available, err := service.GetRunAttachmentEligibility(ctx, owner, project.Project.Ref, trialPayload.Target, "")
	if err != nil || len(available.ModelChoices) != 3 || available.ModelChoices[1].Model != manualOnly.Model || available.ModelChoices[2].Model != secondary.Model || available.ModelChoices[0].Ref == available.ModelChoices[1].Ref {
		t.Fatalf("missing selectable routes: %v, %v", available.ModelChoices, err)
	}
	manual := func(key, choice string) (command.Result, error) {
		return service.Execute(ctx, command.Command{Kind: command.LaunchRun, Principal: owner,
			Mutation: value.Mutation{IdempotencyKey: key}, Payload: command.LaunchRunInput{
				ProjectRef: project.Project.Ref, Task: trialPayload.Task, Target: trialPayload.Target, ModelChoiceRef: choice,
			}})
	}
	if failed, err := manual("unknown-route", "choice_"+strings.Repeat("a", 64)); !errors.Is(err, errs.ErrVersionMismatch) || failed.Run != nil {
		t.Fatalf("unknown route launched: %v", err)
	}
	worker := resolvedTestPrincipal(t, ctx, repository, platformrepo.ProofPrincipalInput{
		ExternalActorID: "kodex-system-subject", ExternalTenantID: "kodex-installation",
		CallerWorkload: "runtime-controller", Operation: "platform.runtime.execution.claim",
	}, "runtime-controller")
	choice := available.ModelChoices[1].Ref
	if scenario != "continuity" {
		if repository.roleImages.WorkspaceStorageProfile != "" {
			t.Fatal("expected a direct chat without workspace provisioning")
		}
		setProfileEnabled := func(profile string, enabled bool) {
			t.Helper()
			if result, err := pool.Exec(ctx, "UPDATE control_plane.runtime_profiles SET enabled=$2 WHERE stable_key=$1 AND enabled<>$2", profile, enabled); err != nil || result.RowsAffected() != 1 {
				t.Fatal("change runtime profile availability", err)
			}
		}
		var queued *entity.Run
		viewer := owner
		switch scenario {
		case "automatic-profile":
			primary, fallback := secondary, manualOnly
			primary.RuntimeProfileRef, primary.Model, primary.SelectionMode = "", "", ""
			fallback.SelectionMode = ""
			if _, err := service.Execute(ctx, command.Command{Kind: command.PublishAgentRuntimeConfig, Principal: owner,
				Mutation: value.Mutation{IdempotencyKey: "automatic-same-account", ExpectedVersion: &published.RuntimeConfiguration.AgentVersion},
				Payload: command.AgentRuntimeConfigurationInput{
					AgentRef: agent.Ref, RuntimeProfileRef: secondary.RuntimeProfileRef, Model: secondary.Model,
					ProviderPolicyMode: "FIXED", ProviderAccounts: []entity.ProviderAccountCandidate{primary, fallback},
				}}); err != nil {
				t.Fatal("publish automatic alternatives on one account", err)
			}
			setProfileEnabled(secondary.RuntimeProfileRef, false)
			start, err := launch("automatic-profile-fallback")
			if err != nil || start.Run == nil {
				t.Fatal("launch with disabled primary profile", err)
			}
			lease := claimComponentExecution(t, ctx, service, worker, start.Run.Ref, "automatic-profile")
			if stringMap(lease, "providerAccountRef") != secondaryRef || stringMap(lease, "runtimeKey") != fallback.RuntimeProfileRef ||
				stringMap(lease, "runtimeModel") != fallback.Model {
				t.Error("disabled profile displaced the automatic fallback on the same account")
			}
			completeClaimedExecution(t, ctx, service, worker, lease, "automatic-profile", false)
			diff, err := service.GetRuntimeRevisionDiff(ctx, owner, start.Run.Ref, stringMap(lease, "runtimeRevisionRef"))
			if err != nil || diff.Current.Selection == nil || diff.Current.Selection.Reason != "PRIMARY_UNAVAILABLE" || diff.Current.Selection.Model != fallback.Model {
				t.Error("missing exact automatic fallback history", err)
			}
			next, err := launch("automatic-profile-revoked")
			if err != nil || next.Run == nil {
				t.Fatal("queue another automatic fallback", err)
			}
			queued = next.Run
			setProfileEnabled(secondary.RuntimeProfileRef, true)
			setProfileEnabled(fallback.RuntimeProfileRef, false)
		case "revoke-after-eviction":
			testEvictedModelChoiceRevocation(t, &workflowRecoveryRegression{t: t, ctx: ctx, pool: pool,
				repository: repository, service: service, owner: owner, worker: worker, projectRef: project.Project.Ref},
				agent.Ref, choice, secondaryRef)
			return
		case "revoke-account-before-claim", "personal-before-claim", "fixed-remove-account", "fixed-remove-manual", "disable-profile":
			initial, err := manual("start-on-primary", available.ModelChoices[0].Ref)
			if err != nil || initial.Run == nil {
				t.Fatal("launch primary model", err)
			}
			lease := claimComponentExecution(t, ctx, service, worker, initial.Run.Ref, "on-primary")
			if stringMap(lease, "providerAccountRef") != primaryRef {
				t.Fatal("first turn did not use the primary account")
			}
			completeClaimedExecution(t, ctx, service, worker, lease, "on-primary", false)
			continued, err := service.Execute(ctx, command.Command{Kind: command.AddSessionTurn, Principal: owner,
				Mutation: value.Mutation{IdempotencyKey: "switch-before-revocation"},
				Payload: command.SessionTurnInput{SessionRef: initial.Run.SessionRef, RunRef: initial.Run.Ref,
					Task: "Switch to the second account.", ModelChoiceRef: choice}})
			if err != nil || continued.Run == nil || continued.Run.SessionRef != initial.Run.SessionRef {
				t.Fatal("accept account switch", err)
			}
			queued = continued.Run
			switch scenario {
			case "personal-before-claim", "fixed-remove-account", "fixed-remove-manual":
				config := command.AgentRuntimeConfigurationInput{
					AgentRef: agent.Ref, RuntimeProfileRef: primaryProfile, Model: first.Models[0].ID, ProviderPolicyMode: "FIXED",
				}
				switch scenario {
				case "personal-before-claim":
					config.ProviderPolicyMode = "PERSONAL"
				case "fixed-remove-account":
					primaryCandidate.SelectionMode = ""
					config.ProviderAccounts = []entity.ProviderAccountCandidate{primaryCandidate}
				case "fixed-remove-manual":
					config.ProviderAccounts = []entity.ProviderAccountCandidate{primaryCandidate, secondary}
				}
				if _, err := service.Execute(ctx, command.Command{Kind: command.PublishAgentRuntimeConfig, Principal: owner,
					Mutation: value.Mutation{IdempotencyKey: "replace-policy", ExpectedVersion: &published.RuntimeConfiguration.AgentVersion},
					Payload:  config}); err != nil {
					t.Fatal("replace policy before claim", err)
				}
			case "disable-profile":
				setProfileEnabled(manualOnly.RuntimeProfileRef, false)
			case "revoke-account-before-claim":
				account, err := service.GetProviderAccount(ctx, owner, secondaryRef)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := service.Execute(ctx, command.Command{Kind: command.RevokeProviderAccount, Principal: owner,
					Mutation: value.Mutation{IdempotencyKey: "revoke-pinned-account", ExpectedVersion: &account.Version},
					Payload:  command.ProviderAccountInput{AccountRef: secondaryRef}}); err != nil {
					t.Fatal("revoke selected account", err)
				}
			}
		case "revoke-launch-before-claim":
			access := entity.AccessScope{Kind: "PROJECT", ProjectRef: project.Project.Ref}
			actor, subject := previewAuthorityActor(t, ctx, repository, service, owner, "model-choice-author", []string{"project.view", "agent.view", "run.view"}, access)
			launchGrant := previewAuthorityGrant(t, ctx, service, owner, "model-choice-launch", subject, []string{"agent.launch"}, access)
			choices, err := service.GetRunAttachmentEligibility(ctx, actor, project.Project.Ref, trialPayload.Target, "")
			if err != nil || len(choices.ModelChoices) != 3 {
				t.Fatal("read initiator model choices", err)
			}
			created, err := service.Execute(ctx, command.Command{Kind: command.LaunchRun, Principal: actor,
				Mutation: value.Mutation{IdempotencyKey: "launch-before-revocation"},
				Payload: command.LaunchRunInput{ProjectRef: project.Project.Ref, Task: trialPayload.Task,
					Target: trialPayload.Target, ModelChoiceRef: choices.ModelChoices[1].Ref}})
			if err != nil || created.Run == nil {
				t.Fatal("accept first turn", err)
			}
			queued, viewer = created.Run, actor
			if _, err := service.Execute(ctx, command.Command{Kind: command.RevokeAccessBinding, Principal: owner,
				Mutation: value.Mutation{IdempotencyKey: "revoke-only-launch", ExpectedVersion: &launchGrant.Version},
				Payload:  command.AccessBindingInput{BindingRef: launchGrant.Ref}}); err != nil {
				t.Fatal("revoke launch", err)
			}
		}
		if queued == nil || queued.Source != "CONTROL_CENTER" {
			t.Fatal("expected an accepted direct chat turn")
		}
		checkTurn := func(state string) {
			t.Helper()
			var matches bool
			if err := pool.QueryRow(ctx, `SELECT node.state = $2 AND turn.state = $2 AND choice.user_selected = $4
    AND account.ref = $3 AND NOT EXISTS (SELECT 1 FROM control_plane.runtime_revisions WHERE run_id = run.id)
    AND NOT EXISTS (SELECT 1 FROM control_plane.runtime_leases WHERE run_id = run.id)
FROM control_plane.runs run
JOIN control_plane.run_nodes node ON node.run_id = run.id AND node.type = 'AGENT_EXECUTION'
JOIN control_plane.session_turns turn ON turn.id = node.turn_id AND turn.run_id = run.id
JOIN LATERAL control_plane.session_model_binding(run.organization_id, run.session_id, turn.turn_number) choice ON true
JOIN control_plane.provider_accounts account ON account.id = choice.provider_account_id
WHERE run.ref = $1`, queued.Ref, state, secondaryRef, scenario != "automatic-profile").Scan(&matches); err != nil || !matches {
				t.Fatalf("unexpected selected turn or runtime grant: want=%s error=%v", state, err)
			}
		}
		checkTurn("QUEUED")
		for _, key := range []string{"after-revocation", "after-revocation-again"} {
			claimed, err := service.Execute(ctx, command.Command{Kind: command.ClaimExecution, Principal: worker,
				Mutation: value.Mutation{IdempotencyKey: key}, Payload: command.LeaseInput{WorkloadInstance: "runtime-alternative-account", Limit: 1}})
			if err != nil || len(claimed.RuntimeItems) != 0 || claimed.ImagePreparation != nil {
				t.Fatalf("revoked turn returned work: claims=%d error=%v", len(claimed.RuntimeItems), err)
			}
			stored, err := service.GetRun(ctx, viewer, queued.Ref)
			if err != nil || stored.State != "FAILED" || stored.SafeErrorCode != runtimeInputInvalidCode {
				t.Fatalf("revoked turn did not close: state=%s code=%s error=%v", stored.State, stored.SafeErrorCode, err)
			}
			checkTurn("FAILED")
		}
		return
	}
	selected, err := manual("manual-route", choice)
	if err != nil || selected.Run == nil {
		t.Fatal("manual route rejected", err)
	}
	if _, _, account := readSessionAccount(selected.Run.SessionRef); account != secondaryRef {
		t.Fatal("manual choice ignored")
	}
	if replay, err := manual("manual-route", choice); err != nil || replay.Run == nil || replay.Run.Ref != selected.Run.Ref {
		t.Fatal("manual choice replay failed", err)
	}
	current := selected.Run
	var firstRevision string
	for index, step := range []struct{ key, model, account, choice string }{
		{"manual-initial", manualOnly.Model, secondaryRef, ""},
		{"manual-same-account", secondary.Model, secondaryRef, available.ModelChoices[2].Ref},
		{"manual-switch", first.Models[0].ID, primaryRef, available.ModelChoices[0].Ref},
		{"manual-sticky", first.Models[0].ID, primaryRef, ""},
	} {
		if index > 0 {
			eligibility, err := service.GetRunAttachmentEligibility(ctx, owner, project.Project.Ref, trialPayload.Target, current.Ref)
			if err != nil || len(eligibility.ModelChoices) != 3 || !eligibility.ModelChoices[index%3].Current || eligibility.ModelChoices[(index+1)%3].Current {
				t.Fatalf("invalid current route before %s: %v %v", step.key, eligibility.ModelChoices, err)
			}
			continued, err := service.Execute(ctx, command.Command{Kind: command.AddSessionTurn, Principal: owner, Mutation: value.Mutation{IdempotencyKey: step.key + "-turn"}, Payload: command.SessionTurnInput{SessionRef: current.SessionRef, RunRef: current.Ref, Task: "Continue on the selected model.", ModelChoiceRef: step.choice}})
			if err != nil || continued.Run == nil || continued.Run.SessionRef != selected.Run.SessionRef {
				t.Fatal("continue", step.key, err)
			}
			current = continued.Run
		}
		claimed, err := service.Execute(ctx, command.Command{Kind: command.ClaimExecution, Principal: worker, Mutation: value.Mutation{IdempotencyKey: step.key + "-claim"}, Payload: command.LeaseInput{WorkloadInstance: "runtime-alternative-account", Limit: 1}})
		if err != nil || len(claimed.RuntimeItems) != 1 {
			t.Fatal("claim", step.key, err)
		}
		lease := claimed.RuntimeItems[0]
		if stringMap(lease, "runRef") != current.Ref || stringMap(lease, "providerAccountRef") != step.account || stringMap(lease, "runtimeModel") != step.model {
			t.Fatal("wrong model in claim", step.key)
		}
		next := nativeCheckpointForClaimFixture(lease)
		if next.Generation != int64(index+1) {
			t.Fatal("lost native state", step.key)
		}
		if index == 0 {
			firstRevision = stringMap(lease, "runtimeRevisionRef")
		}
		completed, err := service.Execute(ctx, command.Command{Kind: command.CompleteExecution, Principal: worker, Mutation: value.Mutation{IdempotencyKey: step.key + "-complete"}, Payload: command.CompleteExecutionInput{LeaseRef: stringMap(lease, "leaseRef"), Fence: stringMap(lease, "fence"), Generation: lease["generation"].(int64), Success: true, ResultSummary: "Synthetic model choice.", Usage: turnUsageFixture(), NativeSession: next}})
		if err != nil || completed.Run == nil || completed.Run.State != "SUCCEEDED" {
			t.Fatal("complete", step.key, err)
		}
	}
	history, err := service.GetRuntimeRevisionDiff(ctx, owner, selected.Run.Ref, firstRevision)
	if err != nil || history.Current.Selection == nil || history.Current.Selection.Reason != "USER_CHOICE" || history.Current.Selection.Model != manualOnly.Model {
		t.Fatal("historical selection changed", err)
	}
	primary, err := launch("primary-route-run")
	if err != nil || primary.Run == nil {
		t.Fatal("launch primary route", err)
	}
	if _, _, account := readSessionAccount(primary.Run.SessionRef); account != primaryRef {
		t.Fatal("alternative displaced the healthy primary account")
	}
	setEnabled(primaryRef, false)
	fallback, err := launch("alternate-route-run")
	if err != nil || fallback.Run == nil {
		t.Fatal("launch fallback route", err)
	}
	sessionID, organizationID, accountRef := readSessionAccount(fallback.Run.SessionRef)
	if accountRef != secondaryRef {
		t.Fatal("alternate launch did not pin the alternative account")
	}
	claimed, err := service.Execute(ctx, command.Command{Kind: command.ClaimExecution, Principal: worker,
		Mutation: value.Mutation{IdempotencyKey: "alternative-route-claim"},
		Payload:  command.LeaseInput{WorkloadInstance: "runtime-alternative-account", Limit: 1}})
	if err != nil || len(claimed.RuntimeItems) != 1 {
		t.Fatalf("claim alternative session: %d, %v", len(claimed.RuntimeItems), err)
	}
	lease := claimed.RuntimeItems[0]
	if stringMap(lease, "runRef") != fallback.Run.Ref || stringMap(lease, "providerAccountRef") != secondaryRef ||
		stringMap(lease, "runtimeModel") != secondary.Model || stringMap(lease, "runtimeKey") != secondary.RuntimeProfileRef {
		t.Fatal("claim did not materialize the pinned alternate provider route")
	}
	verifySelection := func() {
		t.Helper()
		diff, err := service.GetRuntimeRevisionDiff(ctx, owner, fallback.Run.Ref, stringMap(lease, "runtimeRevisionRef"))
		if err != nil || diff.Current.Selection == nil {
			t.Fatal("missing authorized selection", err)
		}
		selected := diff.Current.Selection
		if selected.AccountRef != secondaryRef || selected.ProviderDefinitionKey != second.DefinitionKey() || selected.Reason != "PRIMARY_UNAVAILABLE" || selected.Model != secondary.Model {
			t.Fatal("historical fallback selection did not match the revision")
		}
	}
	verifySelection()
	setEnabled(primaryRef, true)
	setEnabled(secondaryRef, false)
	if failed, err := manual("revoked-choice", choice); !errors.Is(err, errs.ErrConflict) || failed.Run != nil {
		t.Fatal("disabled route launched", err)
	}
	verifySelection()
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	err = validateSessionRuntimeCatalog(ctx, tx, organizationID, sessionID, agent.Ref)
	if rollbackErr := tx.Rollback(ctx); rollbackErr != nil || !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("session switched route after revocation: %v, rollback: %v", err, rollbackErr)
	}
	setEnabled(primaryRef, false)
	if failed, err := launch("missing-provider-route"); !errors.Is(err, errs.ErrConflict) || failed.Run != nil {
		t.Fatalf("unavailable routes allowed a launch: %+v, %v", failed.Run, err)
	}
}

// testEvictedModelChoiceRevocation keeps the open decision and exact write receipt intact
// after eviction. Only the replacement lease may be refused once the external write settles.
// testEvictedModelChoiceRevocation сохраняет открытое решение и точную квитанцию записи
// после вытеснения. Только после завершения записи допустим отказ в повторной аренде.
func testEvictedModelChoiceRevocation(t *testing.T, f *workflowRecoveryRegression, agentRef, choice, accountRef string) {
	t.Helper()
	ctx, service := f.ctx, f.service
	gateway := resolvedTestPrincipal(t, ctx, f.repository, platformrepo.ProofPrincipalInput{
		ExternalActorID: "kodex-system-subject", ExternalTenantID: "kodex-installation",
		CallerWorkload: "integration-gateway", Operation: "platform.runtime.integrations.claim",
	}, "integration-gateway")
	connection := f.execute(command.CreateConnection, "connection", nil, command.ConnectionInput{
		DefinitionKey: "synthetic", Name: "Model approval", PublicConfiguration: map[string]any{"journal": "model"},
	}).Connection
	var version int64
	if err := f.pool.QueryRow(ctx, bootstrapComponentConnectIntegrationQuery, connection.Ref).Scan(&version); err != nil {
		t.Fatal("connect model journal", err)
	}
	const capability = "synthetic.journal.write"
	f.execute(command.ChangeIntegrationGrant, "grant", &version, command.IntegrationGrantInput{
		ConnectionRef: connection.Ref, CapabilityKey: capability, AgentRef: agentRef, Enabled: true, ApprovalPolicy: "HUMAN_EACH_EFFECT",
	})
	run := f.execute(command.LaunchRun, "launch", nil, command.LaunchRunInput{
		ProjectRef: f.projectRef, Task: "Write once.", Target: entity.RunTarget{Type: "AGENT", Ref: agentRef}, ModelChoiceRef: choice,
	}).Run
	lease := claimComponentExecution(t, ctx, service, f.worker, run.Ref, "selected-before-eviction")
	if stringMap(lease, "providerAccountRef") != accountRef {
		t.Fatal("wrong account before eviction")
	}
	invocation, err := service.ResolveIntegrationInvocation(ctx, f.worker, map[string]string{
		"run_ref": run.Ref, "node_ref": stringMap(lease, "nodeRef"), "connection_ref": connection.Ref,
		"capability_key": capability, "idempotency_key": "selected-model-write",
	}, map[string]any{"action": "UPDATE", "expected_sequence": 1, "value": "updated"})
	if err != nil {
		t.Fatal(err)
	}
	f.execute(command.CompleteExecution, "evict", nil, gateInterruptionFixture(lease, "i18n:RUNTIME_ENVIRONMENT_EVICTED"))
	account, err := service.GetProviderAccount(ctx, f.owner, accountRef)
	if err != nil {
		t.Fatal(err)
	}
	f.execute(command.RevokeProviderAccount, "revoke", &account.Version, command.ProviderAccountInput{AccountRef: accountRef})
	ref := stringMap(invocation, "invocationRef")
	assertWaiting := func(state string) {
		t.Helper()
		if len(f.claims("wait-"+state)) != 0 {
			t.Fatal("replacement lease issued before the receipt")
		}
		pending, err := service.GetIntegrationInvocation(ctx, f.worker, ref)
		if err != nil || stringMap(pending, "state") != state {
			t.Fatalf("lost pending effect: want=%s error=%v", state, err)
		}
	}
	assertWaiting("WAITING_APPROVAL")
	gate, err := service.GetOwnerGate(ctx, f.owner, stringMap(invocation, "gateRef"))
	if err != nil || gate.State != "OPEN" {
		t.Fatal("lost approval", err)
	}
	f.execute(command.ResolveOwnerGate, "approve", &gate.Version, command.GateResolutionInput{GateRef: gate.Ref, Decision: "APPROVE"})
	assertWaiting("READY")
	work, err := service.ClaimIntegrationInvocations(ctx, gateway, "selected-model-gateway", 1)
	if err != nil || len(work) != 1 || stringMap(work[0], "invocationRef") != ref {
		t.Fatal("approved write was not claimed", err)
	}
	assertWaiting("RUNNING")
	summary := string(asJSON(map[string]any{"journal": "model", "effect_key": stringMap(work[0], "effectKey"), "sequence": 2, "value": "updated", "count": 1}))
	if _, err := service.Execute(ctx, command.Command{Kind: command.CompleteIntegrationInvocation, Principal: gateway,
		Mutation: value.Mutation{IdempotencyKey: "write-receipt"}, Payload: command.IntegrationInvocationInput{
			InvocationRef: ref, LeaseRef: stringMap(work[0], "leaseRef"), Fence: stringMap(work[0], "fence"),
			Generation: runtimeRevisionMapInt64(work[0], "generation"), Success: true, ResultSummary: summary,
			EffectKey: stringMap(work[0], "effectKey"), InputDigest: stringMap(work[0], "inputDigest"),
			ProviderEffectRef: "synthetic-journal:model", ResponseDigest: workflowResultSHA([]byte(summary)),
		}}); err != nil {
		t.Fatal(err)
	}
	receipt, err := service.GetIntegrationInvocation(ctx, f.worker, ref)
	if err != nil || stringMap(receipt, "effectReceiptRef") == "" {
		t.Fatal("missing write receipt", err)
	}
	for _, key := range []string{"resume", "resume-again"} {
		if len(f.claims(key)) != 0 {
			t.Fatal("revoked model was reissued")
		}
		stored, err := service.GetRun(ctx, f.owner, run.Ref)
		if err != nil || stored.State != "FAILED" || stored.SafeErrorCode != runtimeInputInvalidCode {
			t.Fatal("requeued turn did not close", err)
		}
		if more, err := service.ClaimIntegrationInvocations(ctx, gateway, "selected-model-replay", 1); err != nil || len(more) != 0 {
			t.Fatal("previous action was reissued", err)
		}
		readback, err := service.GetIntegrationInvocation(ctx, f.worker, ref)
		if err != nil || stringMap(readback, "state") != "SUCCEEDED" || stringMap(readback, "effectReceiptRef") != stringMap(receipt, "effectReceiptRef") {
			t.Fatal("lost terminal receipt", err)
		}
	}
}
