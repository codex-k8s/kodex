package platform

import (
	"context"
	_ "embed"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/libs/go/objectstorage/objectstoragetest"
	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	domainerrs "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	platformrepo "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	platformservice "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/query"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/jackc/pgx/v5/pgxpool"
)

// TestProviderAccountActionsUseCanonicalNextActions checks literal ordered action lists for eight
// provider lifecycle/authorization states under full management flags. These are presentation
// hints, not proof of command permission or provider reachability.
// TestProviderAccountActionsUseCanonicalNextActions проверяет буквальные упорядоченные actions
// восьми lifecycle и authorization состояний provider при полных management flags. Это подсказки
// интерфейса, не доказательство прав команды и доступности provider.
func TestProviderAccountActionsUseCanonicalNextActions(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		item entity.ProviderAccount
		want []string
	}{
		{name: "pending without attempt", item: entity.ProviderAccount{State: "PENDING_AUTHORIZATION"}, want: []string{"OPEN", "EDIT", "DELETE", "CONFIGURE_CREDENTIAL", "REVOKE"}},
		{name: "pending device authorization", item: entity.ProviderAccount{
			State:         "PENDING_AUTHORIZATION",
			Authorization: &entity.ProviderAuthorization{State: "PENDING"},
		}, want: []string{"OPEN", "EDIT", "DELETE", "REFRESH_AUTHORIZATION", "REVOKE"}},
		{name: "active", item: entity.ProviderAccount{State: "AUTHORIZED", Enabled: true}, want: []string{"OPEN", "EDIT", "DELETE", "CONFIGURE_CREDENTIAL", "REFRESH_AUTHORIZATION", "TEST", "REVOKE", "DISABLE"}},
		{name: "disabled", item: entity.ProviderAccount{State: "DISABLED"}, want: []string{"OPEN", "EDIT", "DELETE", "REVOKE", "ENABLE"}},
		{name: "configure", item: entity.ProviderAccount{State: "REAUTHORIZATION_REQUIRED"}, want: []string{"OPEN", "EDIT", "DELETE", "CONFIGURE_CREDENTIAL", "REVOKE"}},
		{name: "revoked", item: entity.ProviderAccount{State: "REVOKED"}, want: []string{"OPEN", "EDIT", "DELETE"}},
		{name: "deleting", item: entity.ProviderAccount{State: "DELETING"}, want: []string{"OPEN"}},
		{name: "deleted", item: entity.ProviderAccount{State: "DELETED"}, want: []string{"OPEN"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			if got := providerAccountActions(test.item, true, true, true, true); !reflect.DeepEqual(got, test.want) {
				t.Fatalf("provider account actions = %v, want %v", got, test.want)
			}
		})
	}
}

// TestProviderAccountLifecycleStateMatrix checks ten explicit state/enabled combinations,
// including the existing reauthorization allowance and invalid authorized/disabled/revoked forms.
// It validates the local state predicate without changing account rows.
// TestProviderAccountLifecycleStateMatrix проверяет десять явных сочетаний state и enabled,
// включая прежний допуск reauthorization и неверные authorized, disabled и revoked формы.
// Проверяет локальный предикат без изменения account rows.
func TestProviderAccountLifecycleStateMatrix(t *testing.T) {
	t.Parallel()
	tests := []struct {
		state   string
		enabled bool
		valid   bool
	}{
		{state: "PENDING_AUTHORIZATION", valid: true},
		{state: "AUTHORIZED", enabled: true, valid: true},
		{state: "DISABLED", valid: true},
		{state: "REAUTHORIZATION_REQUIRED", valid: true},
		{state: "REAUTHORIZATION_REQUIRED", enabled: true, valid: true},
		{state: "REVOKED", valid: true},
		{state: "AUTHORIZED", valid: false},
		{state: "DISABLED", enabled: true, valid: false},
		{state: "REVOKED", enabled: true, valid: false},
		{state: "UNKNOWN", valid: false},
	}
	for _, test := range tests {
		if got := validProviderAccountLifecycle(test.state, test.enabled); got != test.valid {
			t.Fatalf("lifecycle %s/enabled=%v = %v, want %v", test.state, test.enabled, got, test.valid)
		}
	}
}

// TestProviderAccountStatusReasonIsSafeAndDeterministic requires literal safe reason codes for
// eight status/authorization cases and a fallback when a raw provider failure string is supplied.
// It does not perform provider calls or classify arbitrary remote payloads.
// TestProviderAccountStatusReasonIsSafeAndDeterministic требует буквальные safe reason codes
// восьми status и authorization случаев и fallback при сыром provider failure. Не вызывает
// provider и не классифицирует произвольные внешние данные.
func TestProviderAccountStatusReasonIsSafeAndDeterministic(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		item entity.ProviderAccount
		want string
	}{
		{name: "authorized", item: entity.ProviderAccount{State: "AUTHORIZED"}, want: "AUTHORIZED"},
		{name: "credential required", item: entity.ProviderAccount{State: "PENDING_AUTHORIZATION"}, want: "CREDENTIAL_CONFIGURATION_REQUIRED"},
		{name: "device pending", item: entity.ProviderAccount{State: "PENDING_AUTHORIZATION", Authorization: &entity.ProviderAuthorization{State: "PENDING"}}, want: "DEVICE_AUTHORIZATION_PENDING"},
		{name: "reauthorization", item: entity.ProviderAccount{State: "REAUTHORIZATION_REQUIRED"}, want: "REAUTHORIZATION_REQUIRED"},
		{name: "safe provider failure", item: entity.ProviderAccount{State: "REAUTHORIZATION_REQUIRED", Authorization: &entity.ProviderAuthorization{SafeFailureCode: "DEVICE_AUTHORIZATION_EXPIRED"}}, want: "DEVICE_AUTHORIZATION_EXPIRED"},
		{name: "unsafe provider failure", item: entity.ProviderAccount{State: "REAUTHORIZATION_REQUIRED", Authorization: &entity.ProviderAuthorization{SafeFailureCode: "raw provider detail"}}, want: "REAUTHORIZATION_REQUIRED"},
		{name: "disabled", item: entity.ProviderAccount{State: "DISABLED"}, want: "ACCOUNT_DISABLED"},
		{name: "revoked", item: entity.ProviderAccount{State: "REVOKED"}, want: "ACCOUNT_REVOKED"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			if got := providerAccountStatusReason(test.item); got != test.want {
				t.Fatalf("safe status reason = %q, want %q", got, test.want)
			}
		})
	}
}

// TestProviderAccountEnabledTransitionMatrix checks seven enable/disable outcomes, retaining
// credential requirements, terminal-state rejection and conflict on redundant requests. It
// exercises only the pure transition predicate, not transaction locking or actor authority.
// TestProviderAccountEnabledTransitionMatrix проверяет семь enable и disable исходов, требование
// credential, отказ terminal состоянию и конфликт повторного запроса. Проверяет чистый переход, не
// блокировки транзакции и authority субъекта.
func TestProviderAccountEnabledTransitionMatrix(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name                              string
		state                             string
		enabled, hasCredential, requested bool
		wantState                         string
		wantOK                            bool
	}{
		{name: "disable", state: "AUTHORIZED", enabled: true, hasCredential: true, wantState: "DISABLED", wantOK: true},
		{name: "enable", state: "DISABLED", hasCredential: true, requested: true, wantState: "AUTHORIZED", wantOK: true},
		{name: "revoke terminal", state: "REVOKED", hasCredential: true, requested: true},
		{name: "reauthorization cannot enable", state: "REAUTHORIZATION_REQUIRED", hasCredential: true, requested: true},
		{name: "missing credential", state: "DISABLED", requested: true},
		{name: "disable idempotent conflict", state: "DISABLED", hasCredential: true},
		{name: "enable idempotent conflict", state: "AUTHORIZED", enabled: true, hasCredential: true, requested: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			state, ok := providerAccountEnabledTransition(test.state, test.enabled, test.hasCredential, test.requested)
			if state != test.wantState || ok != test.wantOK {
				t.Fatalf("transition = %q/%v, want %q/%v", state, ok, test.wantState, test.wantOK)
			}
		})
	}
}

// TestValidStableKey checks eight literal provider-key grammar boundaries covering lowercase,
// digits, separator, minimum length and rejected whitespace/case/punctuation. It is lexical
// validation without registry lookup.
// TestValidStableKey проверяет восемь буквальных границ provider-key: нижний регистр, цифры,
// разделитель, минимум длины и отказ пробелам, регистру и пунктуации. Это лексика без registry
// lookup.
func TestValidStableKey(t *testing.T) {
	t.Parallel()
	tests := []struct {
		value string
		valid bool
	}{
		{value: "openai-codex", valid: true},
		{value: "provider_2", valid: true},
		{value: "a0", valid: true},
		{value: "a", valid: false},
		{value: "0provider", valid: false},
		{value: "Provider", valid: false},
		{value: "provider.key", valid: false},
		{value: "provider key", valid: false},
	}
	for _, test := range tests {
		t.Run(test.value, func(t *testing.T) {
			t.Parallel()
			if got := validStableKey(test.value); got != test.valid {
				t.Fatalf("validStableKey(%q) = %t, want %t", test.value, got, test.valid)
			}
		})
	}
}

// TestRuntimeEnvironmentReadinessRequiresCurrentRoleRuntimeContract projects readiness from six
// synthetic current/stale contract and image cases, requiring exact blocker codes and preservation
// of the platform-bootstrap image rule. This static projection does not prove a running image,
// Kubernetes deployment or capacity admission.
// TestRuntimeEnvironmentReadinessRequiresCurrentRoleRuntimeContract выводит readiness из шести
// синтетических current и stale contract/image случаев с точными blocker codes и правилом
// platform-bootstrap image. Статическая проекция не доказывает работающий image, Kubernetes
// deployment и capacity admission.
func TestRuntimeEnvironmentReadinessRequiresCurrentRoleRuntimeContract(t *testing.T) {
	t.Parallel()
	const currentContractRevision = 7
	currentContractSHA256 := strings.Repeat("a", 64)
	repository := &Repository{roleImages: RoleImageConfig{
		RoleRuntimeContractRevision: currentContractRevision,
		RoleRuntimeContractSHA256:   currentContractSHA256,
		DefaultImageDigest:          "sha256:" + strings.Repeat("c", 64),
	}}
	base := entity.RuntimeEnvironmentSet{
		Ref: "renv_readiness", Version: 3, State: "ACTIVE",
		CurrentVersion: entity.RuntimeEnvironmentVersion{
			Ref: "renvv_readiness", Digest: strings.Repeat("b", 64),
			Image: entity.RuntimeEnvironmentImage{
				Reference: "registry.invalid/kodex/runtime@sha256:" + strings.Repeat("c", 64),
				Digest:    strings.Repeat("c", 64), RoleRuntimeContractRevision: currentContractRevision,
				RoleRuntimeContractSHA256: currentContractSHA256,
			},
		},
	}
	tests := []struct {
		name    string
		mutate  func(*entity.RuntimeEnvironmentSet)
		ready   bool
		blocker string
	}{
		{name: "current contract", ready: true},
		{name: "stale revision", mutate: func(item *entity.RuntimeEnvironmentSet) {
			item.CurrentVersion.Image.RoleRuntimeContractRevision--
		}, blocker: "ROLE_RUNTIME_CONTRACT_STALE"},
		{name: "stale digest", mutate: func(item *entity.RuntimeEnvironmentSet) {
			item.CurrentVersion.Image.RoleRuntimeContractSHA256 = strings.Repeat("d", 64)
		}, blocker: "ROLE_RUNTIME_CONTRACT_STALE"},
		{name: "missing promoted image", mutate: func(item *entity.RuntimeEnvironmentSet) {
			item.CurrentVersion.Image.Reference = ""
			item.CurrentVersion.Image.Digest = ""
		}, blocker: "PROMOTED_IMAGE_MISSING"},
		{name: "current platform bootstrap", mutate: func(item *entity.RuntimeEnvironmentSet) {
			item.CurrentVersion.Image.PlatformOwnedBootstrap = true
			item.CurrentVersion.Image.Digest = repository.roleImages.DefaultImageDigest
		}, ready: true},
		{name: "stale platform bootstrap", mutate: func(item *entity.RuntimeEnvironmentSet) {
			item.CurrentVersion.Image.PlatformOwnedBootstrap = true
			item.CurrentVersion.Image.Digest = "sha256:" + strings.Repeat("e", 64)
		}, blocker: "DEFAULT_ROLE_IMAGE_STALE"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			item := base
			if test.mutate != nil {
				test.mutate(&item)
			}
			readiness := repository.runtimeEnvironmentReadiness(item)
			if readiness.Ready != test.ready {
				t.Fatalf("readiness = %v, want %v: %#v", readiness.Ready, test.ready, readiness.Blockers)
			}
			if test.blocker == "" && len(readiness.Blockers) != 0 {
				t.Fatalf("unexpected blockers: %#v", readiness.Blockers)
			}
			if test.blocker != "" && !contains(readiness.Blockers, test.blocker) {
				t.Fatalf("blockers = %#v, want %q", readiness.Blockers, test.blocker)
			}
		})
	}
}

// TestProviderCompensationQueryWaitsForOwnerTransactionAndMatchesExactDescriptor asserts literal
// row-lock and authorization/materializer/credential descriptor predicates in compensation SQL. It
// guards query shape only, not actual lock waiting, owner eligibility or external deletion.
// TestProviderCompensationQueryWaitsForOwnerTransactionAndMatchesExactDescriptor проверяет
// буквальные row-lock и authorization, materializer, credential descriptor условия compensation
// SQL. Подтверждает только форму query, не ожидание блокировки, owner eligibility и внешнее
// удаление.
func TestProviderCompensationQueryWaitsForOwnerTransactionAndMatchesExactDescriptor(t *testing.T) {
	t.Parallel()
	if !strings.Contains(queryProviderAccountsMaterializationGuard, "FOR UPDATE") {
		t.Fatal("provider compensation guard does not wait for the owner transaction")
	}
	for _, field := range []string{
		"auth_attempt.ref = @authorization_ref",
		"auth_attempt.materializer_attempt_ref = @materializer_attempt_ref",
		"credential.secret_name = @secret_name",
		"credential.secret_uid::text = @secret_uid",
		"credential.secret_resource_version = @secret_resource_version",
		"credential.content_sha256 = @content_sha256",
	} {
		if !strings.Contains(queryProviderAccountsMaterializationReferenced, field) {
			t.Fatalf("provider compensation query does not match %q", field)
		}
	}
}

// queryConfiguredBootstrapProviderAccount selects the exact configured bootstrap account in disposable fixtures.
// It reads only a locator and supplies no credential or account authority.
// queryConfiguredBootstrapProviderAccount выбирает точный настроенный bootstrap account в disposable fixtures.
// Запрос читает лишь locator и не выдаёт credential или полномочия аккаунта.
//
//go:embed testdata/sql/configured_bootstrap_provider_account.sql
var queryConfiguredBootstrapProviderAccount string

// TestBootstrapComponentProviderAccountLifecycle runs only with the configured component DSN,
// initializes synthetic provider/image metadata, bootstraps and resolves the exact default account
// before materialization-reference and disable/enable/revoke assertions. Descriptor mismatch must
// not remain referenced and revoked re-enable conflicts. Without DSN it skips; no real
// credentials, provider authorization or Kubernetes materialization are exercised.
// TestBootstrapComponentProviderAccountLifecycle работает только при component DSN: задаёт
// синтетические provider и image metadata, делает bootstrap и разрешает точный default account до
// reference, disable, enable и revoke assertions. Descriptor mismatch не должен оставаться
// referenced, включение revoked даёт конфликт. Без DSN пропускается; реальные credentials,
// provider authorization и Kubernetes materialization не проверяются.
func TestBootstrapComponentProviderAccountLifecycle(t *testing.T) {
	dsn := os.Getenv("KODEX_CONTROL_PLANE_TEST_DSN")
	if dsn == "" {
		t.Skip("KODEX_CONTROL_PLANE_TEST_DSN is not configured")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("open disposable PostgreSQL: %v", err)
	}
	defer pool.Close()
	repository, err := New(pool, "openai-codex", "gpt-5", objectstoragetest.New())
	if err != nil {
		t.Fatalf("construct repository: %v", err)
	}
	credentialConfig := configureComponentProviderAndRoleImages(t, repository)
	if err := repository.Bootstrap(ctx); err != nil {
		t.Fatalf("bootstrap provider account: %v", err)
	}
	owner := resolvedTestPrincipal(t, ctx, repository, platformrepo.ProofPrincipalInput{
		ExternalActorID: "20000000-0000-4000-8000-000000000001", ExternalTenantID: "20000000-0000-4000-8000-000000000002",
		ExternalDisplayName: "Provider lifecycle owner", CallerWorkload: "control-api-gateway",
		Operation: "platform.command.provider-accounts.set-enabled",
	}, "control-api-gateway")
	service, err := platformservice.New(repository)
	if err != nil {
		t.Fatalf("construct provider lifecycle service: %v", err)
	}
	accounts, _, _, err := service.ListProviderAccounts(ctx, owner, query.Filter{Page: query.Page{Size: 20}})
	if err != nil || len(accounts) == 0 {
		t.Fatalf("list provider accounts: accounts=%#v err=%v", accounts, err)
	}
	// Выбираем точный bootstrap-аккаунт, а не первый элемент общего каталога.
	var bootstrapAccountRef string
	if err := pool.QueryRow(ctx, queryConfiguredBootstrapProviderAccount, "default-"+repository.defaultModelProvider().DefinitionKey()).Scan(&bootstrapAccountRef); err != nil {
		t.Fatalf("resolve bootstrap provider account: %v", err)
	}
	account, err := service.GetProviderAccountWithUsage(ctx, owner, bootstrapAccountRef, nil)
	if err != nil {
		t.Fatalf("read bootstrap provider account: %v", err)
	}
	materializerPrincipal, err := repository.ResolvePrincipal(ctx, owner)
	if err != nil {
		t.Fatalf("resolve provider materializer principal: %v", err)
	}
	credential := entity.ProviderCredentialDescriptor{
		SecretName:            credentialConfig.SecretName,
		SecretUID:             credentialConfig.SecretUID,
		SecretResourceVersion: credentialConfig.SecretResourceVersion,
		ContentSHA256:         credentialConfig.ContentSHA256,
	}
	referenced, err := repository.ProviderMaterializationReferenced(
		ctx, materializerPrincipal, account.Ref, "pauth_component_exact", "", &credential,
	)
	if err != nil || !referenced {
		t.Fatalf("exact provider materialization reference = %v, err=%v", referenced, err)
	}
	credential.ContentSHA256 = strings.Repeat("f", 64)
	referenced, err = repository.ProviderMaterializationReferenced(
		ctx, materializerPrincipal, account.Ref, "pauth_component_mismatch", "", &credential,
	)
	if err != nil || referenced {
		t.Fatalf("mismatched provider materialization reference = %v, err=%v", referenced, err)
	}

	account = executeProviderEnabledTransition(t, ctx, service, owner, account, false, "provider-disable-component")
	if account.State != "DISABLED" || account.Enabled || account.Ready ||
		!reflect.DeepEqual(account.NextActions, []string{"OPEN", "EDIT", "DELETE", "REVOKE", "ENABLE"}) {
		t.Fatalf("disabled provider account = %#v", account)
	}
	account = executeProviderEnabledTransition(t, ctx, service, owner, account, true, "provider-enable-component")
	if account.State != "AUTHORIZED" || !account.Enabled || !account.Ready ||
		!reflect.DeepEqual(account.NextActions, []string{"OPEN", "EDIT", "DELETE", "CONFIGURE_CREDENTIAL", "REFRESH_AUTHORIZATION", "TEST", "REVOKE", "DISABLE"}) {
		t.Fatalf("re-enabled provider account = %#v", account)
	}
	version := account.Version
	revoked, err := service.Execute(ctx, command.Command{
		Kind: command.RevokeProviderAccount, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "provider-revoke-component", ExpectedVersion: &version},
		Payload:  command.ProviderAccountInput{AccountRef: account.Ref},
	})
	if err != nil || revoked.ProviderAccount == nil {
		t.Fatalf("revoke provider account: account=%#v err=%v", revoked.ProviderAccount, err)
	}
	account = *revoked.ProviderAccount
	if account.State != "REVOKED" || account.Enabled || account.Ready ||
		!reflect.DeepEqual(account.NextActions, []string{"OPEN", "EDIT", "DELETE"}) {
		t.Fatalf("revoked provider account = %#v", account)
	}
	version = account.Version
	_, err = service.Execute(ctx, command.Command{
		Kind: command.SetProviderAccountEnabled, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "provider-revoked-enable-component", ExpectedVersion: &version},
		Payload:  command.ProviderAccountInput{AccountRef: account.Ref, Enabled: true},
	})
	if !errors.Is(err, domainerrs.ErrConflict) {
		t.Fatalf("terminal revoked account enable error = %v", err)
	}
}

// executeProviderEnabledTransition issues the specialized enabled-state command with the supplied
// principal, exact current account version and idempotency key, requiring a provider-account
// result. It leaves state/action assertions to its component caller and does not bypass service
// authority.
// executeProviderEnabledTransition вызывает специализированную команду enabled с principal, точной
// текущей версией account и ключом идемпотентности, требуя account result. State и actions
// проверяет component caller; service authority не обходится.
func executeProviderEnabledTransition(
	t *testing.T,
	ctx context.Context,
	service *platformservice.Service,
	principal value.Principal,
	account entity.ProviderAccount,
	enabled bool,
	idempotencyKey string,
) entity.ProviderAccount {
	t.Helper()
	version := account.Version
	result, err := service.Execute(ctx, command.Command{
		Kind: command.SetProviderAccountEnabled, Principal: principal,
		Mutation: value.Mutation{IdempotencyKey: idempotencyKey, ExpectedVersion: &version},
		Payload:  command.ProviderAccountInput{AccountRef: account.Ref, Enabled: enabled},
	})
	if err != nil || result.ProviderAccount == nil {
		t.Fatalf("set provider account enabled=%v: account=%#v err=%v", enabled, result.ProviderAccount, err)
	}
	return *result.ProviderAccount
}

// TestSynchronousPurgeKeepsTombstoneNameUnique requires the finalization SQL to clear the current
// revision, retain a PURGED tombstone and reject retained revisions without mutating file_name. It
// is a string-level invariant, not a storage purge or database uniqueness proof.
// TestSynchronousPurgeKeepsTombstoneNameUnique требует очистки current revision, сохранения PURGED
// tombstone и отказа retained revisions без изменения file_name в SQL. Это строковый инвариант, не
// storage purge и не проверка уникальности БД.
func TestSynchronousPurgeKeepsTombstoneNameUnique(t *testing.T) {
	if !strings.Contains(queryArtifactsPurgeFinalize, "current_revision_id = NULL") ||
		!strings.Contains(queryArtifactsPurgeFinalize, "lifecycle_state = 'PURGED'") ||
		!strings.Contains(queryArtifactsPurgeFinalize, "NOT control_plane.artifact_has_retained_revisions(id)") ||
		strings.Contains(queryArtifactsPurgeFinalize, "file_name") {
		t.Fatal("synchronous artifact purge retained file metadata or lost minimal tombstone fence")
	}
}

// TestAttachmentSnapshotQueriesKeepImmutableRuntimeBoundary checks literal materialization locks,
// pinned revision/digest/size, soft-deleted snapshot reads, skill/file provenance and purge
// retention predicates across existing SQL. It rejects mutable artifact-version dependencies while
// preserving ordinary-download lifecycle filtering; no live authorization, locking or content read
// occurs.
// TestAttachmentSnapshotQueriesKeepImmutableRuntimeBoundary проверяет буквальные materialization
// locks, revision, digest, size, soft-deleted snapshot reads, skill и file provenance и purge
// retention в прежних SQL. Отклоняет зависимости от mutable artifact version, сохраняя
// ordinary-download filtering; живой authorization, locking и content read отсутствуют.
func TestAttachmentSnapshotQueriesKeepImmutableRuntimeBoundary(t *testing.T) {
	for _, fragment := range []string{
		"artifact.lifecycle_state = 'ACTIVE'",
		"artifact.revision = item.artifact_revision",
		"content.digest = item.digest",
		"content.size_bytes = item.size_bytes",
		"JOIN control_plane.artifact_heads head ON head.id=artifact.id",
		"FOR SHARE OF head",
	} {
		if !strings.Contains(queryAttachmentSetsLockMaterializableItems, fragment) {
			t.Fatalf("attachment set materialization lock lacks %q", fragment)
		}
	}
	for _, fragment := range []string{
		"artifact.lifecycle_state IN ('ACTIVE', 'DELETED')",
		"artifact.revision = item.artifact_revision",
		"content.digest = item.digest",
		"input_artifact.lifecycle_state IN ('ACTIVE', 'DELETED')",
		"runtime_revision.safe_snapshot -> 'artifacts'",
	} {
		if !strings.Contains(queryRuntimeClaimExecutionSelectClaimableAgentExecutions, fragment) &&
			!strings.Contains(queryArtifactsImpact, fragment) {
			t.Fatalf("runtime snapshot queries lack %q", fragment)
		}
	}
	for _, forbidden := range []string{
		"artifact.version = item.artifact_version",
		"input_artifact.version = input_item.artifact_version",
	} {
		if strings.Contains(queryRuntimeClaimExecutionSelectClaimableAgentExecutions, forbidden) {
			t.Fatalf("runtime claim depends on mutable artifact version through %q", forbidden)
		}
	}
	for _, fragment := range []string{
		"artifact.lifecycle_state IN ('ACTIVE', 'DELETED')",
		"exact.item -> 'revision' = to_jsonb(artifact.revision)",
		"exact.item ->> 'digest' = content.digest",
		"WITH ORDINALITY AS exact(item, ordinal)",
		"(exact_snapshot.item ->> 'version')::bigint",
		"ORDER BY exact.ordinal LIMIT 1",
		"ON exact_snapshot.item IS NOT NULL",
		"{contextSnapshot,skills}",
		"binding.ref=skill.item->>'binding_ref'",
		"to_jsonb(binding.version)=skill.item->'binding_version' AND binding.enabled",
		"WHERE visible.catalog_id=skill_catalog.id AND visible.purpose='SKILL'",
		"visible.artifact_id=artifact.id AND visible.artifact_revision=artifact.revision",
		"visible.artifact_digest=artifact.digest AND visible.source_revision_ref=skill_revision.ref",
		"WHERE skill_catalog.runtime_revision_ref=revision.ref AND skill_catalog.organization_id=lease.organization_id",
		"skill_catalog.generation=lease.generation AND skill_catalog.frozen",
		"file.item->'artifact_revision'=to_jsonb(artifact.revision)",
		"control_plane.skill_revision_visible",
	} {
		if !strings.Contains(queryRuntimeReadexecutionartifactSelectArtifactContent, fragment) {
			t.Fatalf("runtime artifact read lacks %q", fragment)
		}
	}
	if strings.Contains(queryRuntimeReadexecutionartifactSelectArtifactContent, "artifact.version,") {
		t.Fatal("runtime artifact read returns mutable artifact version instead of immutable snapshot version")
	}
	if !strings.Contains(queryArtifactsDownloadartifactSelectArtifactForGrant, "ar.lifecycle_state = 'ACTIVE'") {
		t.Fatal("ordinary artifact download no longer rejects soft-deleted artifacts")
	}
	for _, fragment := range []string{
		"FROM control_plane.artifact_revisions revision WHERE revision.artifact_id=artifact.id",
		"control_plane.artifact_active_binding_count(artifact.id)",
		"runtime_revision.safe_snapshot -> 'artifacts'",
		"run.id = runtime_revision.root_run_id",
	} {
		if !strings.Contains(queryArtifactsImpact, fragment) {
			t.Fatalf("artifact purge guard lacks %q", fragment)
		}
	}
}

// TestProviderAccountActionsForViewOnlyMember requires only OPEN when all provider-management
// presentation flags are false. It checks output hints, not the enforcement of command
// permissions.
// TestProviderAccountActionsForViewOnlyMember требует только OPEN при отключённых
// provider-management flags, проверяя подсказки результата, не исполнение прав команд.
func TestProviderAccountActionsForViewOnlyMember(t *testing.T) {
	t.Parallel()
	item := entity.ProviderAccount{State: "AUTHORIZED", Enabled: true}
	if got := providerAccountActions(item, false, false, false, false); !reflect.DeepEqual(got, []string{"OPEN"}) {
		t.Fatalf("view-only provider account actions = %v, want [OPEN]", got)
	}
}

// TestIssue1019RemediationQueriesKeepExactAuthorityAndProvenance checks literal exact-run prompt
// preview, Human Gate workflow-step layering, VFS run/turn/artifact provenance and nonlegacy
// search ordering/authority clauses. It is a SQL-shape regression and cannot substitute for
// executed cross-boundary scenarios.
// TestIssue1019RemediationQueriesKeepExactAuthorityAndProvenance проверяет буквальные exact-run
// prompt preview, Human Gate workflow-step layering, VFS run, turn и artifact provenance и search
// ordering/authority без legacy membership. Это SQL-shape regression, не замена сквозным
// исполненным сценариям.
func TestIssue1019RemediationQueriesKeepExactAuthorityAndProvenance(t *testing.T) {
	t.Parallel()
	if !strings.Contains(queryPromptPreviewSnapshot, "run.ref = @target_ref") ||
		strings.Contains(queryPromptPreviewSnapshot, "requested.root_run_id") {
		t.Fatal("RUN prompt preview is not pinned to the exact requested run")
	}
	for _, fragment := range []string{
		"WHEN NOT n.human_gate_after THEN NULL::text[]",
		"WHEN workflow_version.id IS NULL THEN '{}'::text[]",
		"step.value ->> 'Key' = n.workflow_step_key",
	} {
		if !strings.Contains(queryRuntimeClaimExecutionSelectClaimableAgentExecutions, fragment) {
			t.Fatalf("runtime Human Gate capability layer lacks %q", fragment)
		}
	}
	for _, fragment := range []string{
		"binding.run_id = run.id",
		"turn.run_id = run.id",
		"artifact.source IN ('AGENT_RESULT', 'INTEGRATION_RESULT')",
		"artifact.ref = item.artifact_ref",
		"artifact.revision = item.artifact_revision",
	} {
		if !strings.Contains(queryVFSListNodes, fragment) {
			t.Fatalf("VFS provenance query lacks %q", fragment)
		}
	}
	if strings.Contains(queryQueriesSearchSelectEligibleResources, "membership.permissions") ||
		!strings.Contains(queryQueriesSearchSelectEligibleResources, "created_at AS order_time") {
		t.Fatal("global search still trusts legacy membership or mutable ordering")
	}
}

// configureComponentProviderAndRoleImages configures the three component fixtures with the same
// existing synthetic provider descriptor followed by role-image policy, deadlines, registry refs
// and a freshly allocated synthetic signing key. It returns a value copy of the provider metadata
// for lifecycle assertions, fails through testing.T with the original messages and reads no
// environment or real credentials. Preview fixtures with different values are intentionally
// separate.
// configureComponentProviderAndRoleImages настраивает три component fixtures прежним синтетическим
// provider descriptor, затем role-image policy, deadlines, registry refs и новым срезом
// синтетического signing key. Возвращает копию provider metadata для lifecycle assertions,
// завершает тест прежними сообщениями и не читает env или реальные credentials. Preview fixtures с
// иными значениями остаются отдельными.
func configureComponentProviderAndRoleImages(t *testing.T, repository *Repository) ProviderCredentialConfig {
	t.Helper()
	configureComponentModelProvider(t, repository)
	credentialConfig := ProviderCredentialConfig{
		SecretName:            "runtime-provider-openai-default-r1",
		SecretUID:             "10000000-0000-4000-8000-000000000001",
		SecretResourceVersion: "1",
		ContentSHA256:         "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855",
	}
	if err := repository.ConfigureProviderCredential(credentialConfig); err != nil {
		t.Fatalf("configure provider credential: %v", err)
	}
	if err := repository.ConfigureRoleImages(namespacedRoleImageComponentConfig()); err != nil {
		t.Fatalf("configure role images: %v", err)
	}
	return credentialConfig
}

// configureComponentModelProvider installs the exact synthetic OpenCode route before bootstrap without reading environment or credentials.
// configureComponentModelProvider задаёт точный синтетический маршрут OpenCode до bootstrap, не читая окружение или credentials.
func configureComponentModelProvider(t *testing.T, repository *Repository) {
	t.Helper()
	profile := runtimecontract.ModelProviderConfiguration{Schema: runtimecontract.ModelProviderConfigurationSchema, ManagedBy: "git", SourceRevision: strings.Repeat("a", 40), Engine: "opencode", EngineVersion: runtimecontract.OpenCodeVersion,
		ToolMode: "managed_mcp", ProviderID: "synthetic", BaseURL: "https://model.example.invalid/v1", AddressCIDRs: []string{"192.0.2.1/32"}, Models: []runtimecontract.ModelProviderModel{{ID: "gpt-5", ContextWindowTokens: 32768, MaximumOutputTokens: 1024}}}
	if repository.ConfigureModelProvider(profile, "gpt-5") != nil {
		t.Fatal("configure synthetic native provider")
	}
}
