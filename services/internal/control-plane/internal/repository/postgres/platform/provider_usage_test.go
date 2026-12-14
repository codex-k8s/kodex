package platform

import (
	"errors"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	platformrepo "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/modelcatalog"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
)

// providerUsageFixture returns a fresh authorized account, observed model catalog and candidate
// profile with explicit actor authority for pure usage tests.
// providerUsageFixture возвращает свежий авторизованный аккаунт, наблюдаемый каталог моделей и
// профиль-кандидат с явными полномочиями actor для чистых тестов использования.
func providerUsageFixture() (providerUsageAccount, providerUsageContext) {
	now := time.Now().UTC()
	expires := now.Add(time.Minute)
	return providerUsageAccount{Ref: "pacc_usage0001", Provider: "openai-codex", State: "AUTHORIZED", Version: 1, Enabled: true, ProviderEnabled: true, CredentialID: "credential-one", Maximum: 2, ObservedAt: now,
			RemoteObservedAt: &now, RemoteExpiresAt: &expires,
			Catalog:       entity.ModelCatalogStatus{State: "READY", Source: "REMOTE_API", Failure: "NONE", ObservedAt: &now, ExpiresAt: &expires},
			CatalogSource: `{"account":"pacc_usage0001","content":"content-one"}`,
			Models:        []platformrepo.ProviderModelCatalogRecord{{ID: "model-one", ReasoningEfforts: []string{"low", "medium"}, DefaultReasoningEffort: "medium"}}},
		providerUsageContext{Input: &entity.ProviderAccountUsageContext{Purpose: "CONFIGURE", AgentRef: "agt_usage00001", ProviderDefinitionKey: "openai-codex", Model: "model-one", RuntimeProfileRef: "profile-one"}, Profile: providerUsageProfile{Ref: "profile-one", Provider: "openai-codex", Model: "model-one", RuntimeRevision: "revision-one", Enabled: true}, ActorAllowed: true, AuthorityDigest: "authority-one"}
}

// TestProviderUsageSeparatesSubmissionAndOperationalEvidence checks independent selection,
// submission, capacity and scoped health dimensions across missing context, permissions,
// credentials and invalid model observations.
// TestProviderUsageSeparatesSubmissionAndOperationalEvidence проверяет независимые измерения
// выбора, отправки, ёмкости и ограниченного состояния здоровья при отсутствии контекста, прав,
// credential и при недопустимых наблюдениях модели.
func TestProviderUsageSeparatesSubmissionAndOperationalEvidence(t *testing.T) {
	for _, name := range []string{"verified reachability", "capacity exhausted", "no context", "model not selected", "empty verified catalog", "permission denied", "credential missing", "provider mismatch", "unsupported effort", "expired catalog", "authorization rejected"} {
		t.Run(name, func(t *testing.T) {
			account, context := providerUsageFixture()
			allowed, selectable := true, true
			modelReason := "AVAILABLE"
			switch name {
			case "capacity exhausted":
				account.Active = account.Maximum
			case "no context":
				context.Input = nil
				allowed = false
				selectable = false
				modelReason = "CONTEXT_REQUIRED"
			case "model not selected":
				context.Input.Model = ""
				allowed = false
				modelReason = "MODEL_REQUIRED"
			case "empty verified catalog":
				account.Models = nil
				allowed = false
				modelReason = "MODEL_UNSUPPORTED"
			case "permission denied":
				context.ActorAllowed = false
				allowed = false
				selectable = false
			case "credential missing":
				account.CredentialID = ""
				allowed = false
				selectable = false
			case "provider mismatch":
				context.Input.ProviderDefinitionKey = "other-provider"
				context.Profile.Provider = "other-provider"
				allowed = false
				selectable = false
				modelReason = "PROVIDER_MISMATCH"
			case "unsupported effort":
				context.Input.ReasoningEffort = "high"
				allowed = false
				modelReason = "EFFORT_UNSUPPORTED"
			case "expired catalog":
				account.RemoteObservedAt, account.RemoteExpiresAt = nil, nil
				account.Catalog.State = "EXPIRED"
				allowed = false
				modelReason = "CATALOG_EXPIRED"
			case "authorization rejected":
				account.RemoteObservedAt, account.RemoteExpiresAt = nil, nil
				account.Catalog.State = "FAILED"
				account.Catalog.Source = ""
				account.Catalog.Failure = "AUTHORIZATION_REJECTED"
				allowed = false
				modelReason = "CATALOG_AUTHORIZATION_REJECTED"
			}
			usage, err := providerAccountUsage(account, context)
			if err != nil || usage.AllowedToSubmit != allowed || usage.EligibleForSelection != selectable || usage.ModelCompatibility.Reason != modelReason {
				t.Fatalf("unexpected dimensions: %v", err)
			}
			wantHealth := "READY"
			if name == "credential missing" || name == "expired catalog" || name == "authorization rejected" {
				wantHealth = "UNKNOWN"
			}
			if usage.ProviderHealth.State != wantHealth || usage.ProviderHealthScope != "CREDENTIALED_CATALOG_REACHABILITY" || (usage.ProviderHealthObservedAt != nil) != (wantHealth == "READY") {
				t.Fatal("health observation scope or freshness lost")
			}
			if name == "capacity exhausted" && usage.Capacity.Reason != "CAPACITY_EXHAUSTED" {
				t.Fatal("capacity hidden")
			}
			if name == "authorization rejected" && usage.ModelCompatibility.Remediation != "AUTHORIZE_ACCOUNT" {
				t.Fatal("authorization remediation lost")
			}
		})
	}
}

// TestProviderUsageProbeDoesNotProveCatalogReachability verifies that a qualified model can be
// selected without claiming freshness for the separate credentialed GET catalog.
// TestProviderUsageProbeDoesNotProveCatalogReachability проверяет, что подтверждённая модель
// доступна для выбора независимо от свежести отдельного запроса каталога по credential.
func TestProviderUsageProbeDoesNotProveCatalogReachability(t *testing.T) {
	account, context := providerUsageFixture()
	account.Catalog.Source = "MODEL_PROBE"
	account.RemoteObservedAt, account.RemoteExpiresAt = nil, nil
	usage, err := providerAccountUsage(account, context)
	if err != nil || usage.ProviderHealth.State != "UNKNOWN" || !usage.AllowedToSubmit ||
		usage.ProviderHealthObservedAt != nil || usage.ProviderHealthExpiresAt != nil {
		t.Fatalf("probe-only health or execution eligibility is wrong: %v", err)
	}

	remoteObserved := account.ObservedAt.Add(-time.Second)
	remoteExpires := account.ObservedAt.Add(time.Minute)
	account.Catalog.Source = "COMBINED"
	account.RemoteObservedAt, account.RemoteExpiresAt = &remoteObserved, &remoteExpires
	usage, err = providerAccountUsage(account, context)
	if err != nil || usage.ProviderHealth.State != "READY" || !usage.AllowedToSubmit ||
		usage.ProviderHealthObservedAt == nil || !usage.ProviderHealthObservedAt.Equal(remoteObserved) ||
		usage.ProviderHealthExpiresAt == nil || !usage.ProviderHealthExpiresAt.Equal(remoteExpires) {
		t.Fatalf("combined catalog did not retain the independent reachability timestamps: %v", err)
	}
}

// providerUsageLaunchFixture prepares a fresh launch account and its saved catalog pins. The
// capability pin is included only for tests that exercise selected-model capability freshness.
// providerUsageLaunchFixture готовит новый launch account и сохранённые привязки каталога.
// Привязка capability добавляется только для проверок свежести capability выбранной модели.
func providerUsageLaunchFixture(t *testing.T, withCapability bool) (providerUsageAccount, providerUsageContext, *entity.ProviderAccountUsage) {
	t.Helper()
	account, context := providerUsageFixture()
	first, err := providerAccountUsage(account, context)
	if err != nil {
		t.Fatal(err)
	}
	context.Input = &entity.ProviderAccountUsageContext{Purpose: "LAUNCH", AgentRef: "agt_usage00001"}
	candidate := entity.ProviderAccountCandidate{AccountRef: account.Ref, ProviderDefinitionKey: account.Provider, CatalogRevision: first.CatalogRevision, CatalogDigest: first.CatalogDigest, DefaultReasoningEffort: "medium"}
	if withCapability {
		candidate.ModelCapabilityDigest = modelcatalog.CapabilityDigest(account.Provider, account.Ref, "model-one", []string{"low", "medium"}, "medium", false)
	}
	context.Agent = providerUsageAgent{Ref: context.Input.AgentRef, Enabled: true, State: "READY", ConfigRef: "rcfg_usage001", Provider: account.Provider, Model: "model-one", Candidates: []entity.ProviderAccountCandidate{candidate}}
	return account, context, first
}

// TestProviderUsageOpenCodeManagedWorkspace separates published workspace commands from native
// provider tools. Readiness does not grant execution: overlay, missing environment, catalog,
// credential and actor checks must still deny independently.
// TestProviderUsageOpenCodeManagedWorkspace отличает опубликованные команды workspace от native
// tools провайдера. Готовность не разрешает исполнение: overlay, отсутствие окружения, каталог,
// credential и полномочия actor по-прежнему проверяются независимо.
func TestProviderUsageOpenCodeManagedWorkspace(t *testing.T) {
	for _, scenario := range []struct {
		name    string
		count   int32
		managed bool
		overlay string
		denied  string
	}{
		{name: "legacy-no-tools"},
		{name: "managed-commands", count: 2, managed: true},
		{name: "unmanaged-commands", count: 2, denied: "RUNTIME_PROFILE_UNAVAILABLE"},
		{name: "missing-environment", count: -1, managed: true, denied: "RUNTIME_PROFILE_UNAVAILABLE"},
		{name: "retired-overlay", count: 2, managed: true, overlay: "personality = \"friendly\"", denied: "RUNTIME_PROFILE_UNAVAILABLE"},
		{name: "overlay", count: 2, managed: true, overlay: "model_reasoning_effort = \"low\"", denied: "EFFORT_UNSUPPORTED"},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			account, context := providerUsageFixture()
			account.Provider = "opencode-test-gateway"
			account.Models = []platformrepo.ProviderModelCatalogRecord{{ID: "model-one"}}
			context.Input = nil
			catalog, err := providerAccountUsage(account, context)
			if err != nil {
				t.Fatal(err)
			}
			context.Input = &entity.ProviderAccountUsageContext{Purpose: "LAUNCH", AgentRef: "agt_usage00001"}
			context.Agent = providerUsageAgent{Ref: context.Input.AgentRef, Enabled: true, State: "READY", ConfigRef: "rcfg_usage001", Provider: account.Provider, Model: "model-one", NativeToolCount: scenario.count, ManagedWorkspaceTools: scenario.managed, Overlay: scenario.overlay,
				Candidates: []entity.ProviderAccountCandidate{{AccountRef: account.Ref, ProviderDefinitionKey: account.Provider, CatalogRevision: catalog.CatalogRevision, CatalogDigest: catalog.CatalogDigest}}}
			usage, err := providerAccountUsage(account, context)
			if err != nil || usage.AllowedToSubmit != (scenario.denied == "") || scenario.denied != "" && usage.ModelCompatibility.Reason != scenario.denied {
				t.Fatalf("unexpected managed workspace admission: usage=%+v err=%v", usage, err)
			}
			if scenario.denied != "" {
				return
			}
			context.ActorAllowed = false
			denied, _ := providerAccountUsage(account, context)
			if denied.AllowedToSubmit || denied.ContextDigest == usage.ContextDigest {
				t.Fatal("workspace readiness replaced actor authority")
			}
			context.ActorAllowed = true
			account.Catalog.State = "PENDING"
			denied, _ = providerAccountUsage(account, context)
			if denied.AllowedToSubmit || denied.ModelCompatibility.Reason != "CATALOG_PENDING" {
				t.Fatal("workspace readiness replaced catalog evidence")
			}
			account.Catalog.State = "READY"
			account.State = "REVOKED"
			denied, _ = providerAccountUsage(account, context)
			if denied.AllowedToSubmit {
				t.Fatal("workspace readiness replaced credential lifecycle")
			}
		})
	}
}

// TestProviderUsageLaunchPinsAndFreshCredentialBinding accepts exact saved launch pins, binds
// context identity to credential changes and rejects pending observation or duplicate selected
// pins.
// TestProviderUsageLaunchPinsAndFreshCredentialBinding принимает точные сохранённые привязки
// запуска, связывает идентичность контекста со сменой credential и отклоняет ожидающее наблюдение
// либо дубли выбранных привязок.
func TestProviderUsageLaunchPinsAndFreshCredentialBinding(t *testing.T) {
	account, context, _ := providerUsageLaunchFixture(t, false)
	usage, err := providerAccountUsage(account, context)
	if err != nil || !usage.AllowedToSubmit {
		t.Fatal("matching immutable pins denied")
	}
	account.CredentialID = "credential-two"
	refreshed, _ := providerAccountUsage(account, context)
	if refreshed.ContextDigest == usage.ContextDigest || refreshed.CatalogDigest != usage.CatalogDigest {
		t.Fatal("credential and catalog content identity conflated")
	}
	account.Catalog.State = "PENDING"
	pending, _ := providerAccountUsage(account, context)
	if pending.AllowedToSubmit {
		t.Fatal("new credential used without verified observation")
	}
	account.Catalog.State = "READY"
	context.Agent.Candidates = append(context.Agent.Candidates, context.Agent.Candidates[0])
	duplicate, _ := providerAccountUsage(account, context)
	if duplicate.AllowedToSubmit {
		t.Fatal("duplicate selected pin admitted")
	}
}

// TestProviderUsageLaunchSelectedModelPinSurvivesOtherCatalogChanges keeps an unchanged
// selected-model capability usable across unrelated catalog changes while rejecting changed
// capability or revoked account authority.
// TestProviderUsageLaunchSelectedModelPinSurvivesOtherCatalogChanges сохраняет доступность
// неизменной capability выбранной модели при посторонних изменениях каталога, но отклоняет
// изменение этой capability либо отзыв аккаунта.
func TestProviderUsageLaunchSelectedModelPinSurvivesOtherCatalogChanges(t *testing.T) {
	account, context, first := providerUsageLaunchFixture(t, true)
	account.CatalogSource = `{"account":"pacc_usage0001","content":"content-two"}`
	account.Models = append(account.Models, platformrepo.ProviderModelCatalogRecord{ID: "unrelated-model"})
	updated, err := providerAccountUsage(account, context)
	if err != nil || !updated.AllowedToSubmit || updated.CatalogDigest == first.CatalogDigest {
		t.Fatal("unrelated model change blocked selected model")
	}
	account.Models[0].ReasoningEfforts = []string{"medium"}
	changed, err := providerAccountUsage(account, context)
	if err != nil || changed.AllowedToSubmit || changed.ModelCompatibility.Reason != "CATALOG_PIN_CHANGED" {
		t.Fatal("selected model change did not invalidate pin")
	}
	account.Models[0].ReasoningEfforts = []string{"low", "medium"}
	account.State = "REVOKED"
	revoked, err := providerAccountUsage(account, context)
	if err != nil || revoked.AllowedToSubmit {
		t.Fatal("revoked account admitted by model pin")
	}
}

// TestProviderUsageFreshHealthAndCandidateProfile keeps source identity stable across observation
// time changes, binds candidate runtime revision and suppresses health evidence for pending,
// failed or expired catalogs.
// TestProviderUsageFreshHealthAndCandidateProfile сохраняет идентичность источника при изменении
// времени наблюдения, привязывает ревизию runtime кандидата и скрывает подтверждение здоровья для
// ожидающих, ошибочных и просроченных каталогов.
func TestProviderUsageFreshHealthAndCandidateProfile(t *testing.T) {
	account, context := providerUsageFixture()
	first, err := providerAccountUsage(account, context)
	if err != nil {
		t.Fatal(err)
	}
	account.ObservedAt = account.ObservedAt.Add(time.Second)
	next, err := providerAccountUsage(account, context)
	if err != nil || first.ContextDigest != next.ContextDigest {
		t.Fatal("read clock changed source pin")
	}
	context.Profile.RuntimeRevision = "revision-two"
	next, err = providerAccountUsage(account, context)
	if err != nil || first.ContextDigest == next.ContextDigest {
		t.Fatal("candidate profile revision not pinned")
	}
	context.Profile.Enabled = false
	next, err = providerAccountUsage(account, context)
	if err != nil || next.AllowedToSubmit || next.ModelCompatibility.Reason != "RUNTIME_PROFILE_UNAVAILABLE" {
		t.Fatal("disabled candidate profile admitted")
	}
	for _, state := range []string{"PENDING", "FAILED", "EXPIRED"} {
		account.Catalog.State = state
		account.RemoteObservedAt, account.RemoteExpiresAt = nil, nil
		next, err = providerAccountUsage(account, context)
		if err != nil || next.ProviderHealth.State != "UNKNOWN" || next.ProviderHealthObservedAt != nil {
			t.Fatal("stale or failed observation reported healthy")
		}
	}
}

// TestProviderUsageCursorRejectsChangedSourceAndExpiry accepts an unchanged source cursor and
// rejects altered source identity or malformed tokens; this test does not advance time to exercise
// expiry.
// TestProviderUsageCursorRejectsChangedSourceAndExpiry принимает курсор неизменного источника и
// отклоняет изменение его идентичности либо некорректный токен; этот тест не сдвигает время для
// проверки срока действия.
func TestProviderUsageCursorRejectsChangedSourceAndExpiry(t *testing.T) {
	token := encodeProviderUsageCursor("source-one", time.Now().UTC(), "pacc_usage0001")
	if _, _, err := decodeProviderUsageCursor("source-one", token); err != nil {
		t.Fatal(err)
	}
	for _, source := range []string{"actor-changed", "context-changed", "credential-changed", "capacity-changed"} {
		if _, _, err := decodeProviderUsageCursor(source, token); !errors.Is(err, errs.ErrInvalid) {
			t.Fatal("changed snapshot accepted")
		}
	}
	if _, _, err := decodeProviderUsageCursor("source-one", "malformed"); !errors.Is(err, errs.ErrInvalid) {
		t.Fatal("malformed cursor accepted")
	}
}
