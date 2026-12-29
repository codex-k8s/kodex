package platform

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/libs/go/objectstorage/objectstoragetest"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	port "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	serviceplatform "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/providercredentialclient"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// TestProviderCredentialRenewalComponent runs disposable renewal completion, unknown-read recovery
// and account-version cancellation variants with synthetic provider descriptors and receipts.
// TestProviderCredentialRenewalComponent выполняет одноразовые варианты завершения продления,
// восстановления неизвестного исхода чтением и отмены после смены версии аккаунта с искусственными
// дескрипторами и квитанциями провайдера.
func TestProviderCredentialRenewalComponent(t *testing.T) {
	t.Run("completion", func(t *testing.T) { testProviderCredentialRenewalComponent(t, false, false) })
	t.Run("unknown-read-recovery", func(t *testing.T) { testProviderCredentialRenewalComponent(t, true, false) })
	t.Run("account-version-cancels-authorized-intent", func(t *testing.T) { testProviderCredentialRenewalComponent(t, false, true) })
}

// testProviderCredentialRenewalComponent checks exact renewal claim/authorize/read-recovery
// fencing, cancellation and terminal denial, then requires one credential/version/audit effect
// under lost-ACK replay; it performs no real OAuth renewal.
// testProviderCredentialRenewalComponent проверяет точный fencing захвата, авторизации и
// восстановления чтением продления, отмену и окончательный запрет, затем требует один эффект
// credential, версии и аудита при повторе после потери ACK; не выполняет реальное OAuth-продление.
func testProviderCredentialRenewalComponent(t *testing.T, recoverUnknown, cancelIntent bool) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	pool, err := pgxpool.New(ctx, isolatedAssistantComponentDSN(t))
	if err != nil {
		t.Fatal("open isolated PostgreSQL")
	}
	defer pool.Close()
	repository, err := New(pool, "openai-codex", "gpt-6.1-sol", objectstoragetest.New())
	if err != nil {
		t.Fatal(err)
	}
	configureComponentModelProvider(t, repository)
	if err := repository.ConfigureRoleImages(namespacedRoleImageComponentConfig()); err != nil {
		t.Fatal(err)
	}
	if err := repository.Bootstrap(ctx); err != nil {
		t.Fatal(err)
	}
	if err := repository.CheckProviderCredentialRenewalReadiness(ctx); err != nil {
		t.Fatal("renewal schema readiness", err)
	}
	if err := repository.ConfigureProviderCredential(ProviderCredentialConfig{SecretName: "runtime-provider-component", SecretUID: "10000000-0000-4000-8000-000000000001", SecretResourceVersion: "1", ContentSHA256: strings.Repeat("a", 64)}); err != nil {
		t.Fatal(err)
	}
	seedHistoricalRenewalAccount(t, ctx, repository)
	encoder := &providercredentialclient.Client{}
	tasks, err := repository.ClaimProviderCredentialRenewalTasks(ctx, "renewal-component-worker", encoder)
	if err != nil || len(tasks) != 1 {
		t.Fatalf("renewal claim: %d %v", len(tasks), err)
	}
	task := tasks[0]
	if duplicate, err := repository.ClaimProviderCredentialRenewalTasks(ctx, "other-worker", encoder); err != nil || len(duplicate) != 0 {
		t.Fatal("second worker claimed same account")
	}
	service, err := serviceplatform.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	principal := resolvedTestPrincipal(t, ctx, repository, port.ProofPrincipalInput{ExternalActorID: "kodex-system-subject", ExternalTenantID: "kodex-installation",
		CallerWorkload: "secret-broker", Operation: port.ProviderCredentialRenewalAuthorizeOperation, RequestDigestSHA256: task.OwnerRequestDigest}, "secret-broker")
	wrong := task
	wrong.Generation++
	if err := service.AuthorizeProviderCredentialRenewal(ctx, principal, wrong); !errors.Is(err, errs.ErrForbidden) {
		t.Fatal("changed binding authorized")
	}
	foreign := principal
	foreign.CallerWorkload = "runtime-controller"
	if err := service.AuthorizeProviderCredentialRenewal(ctx, foreign, task); !errors.Is(err, errs.ErrForbidden) {
		t.Fatal("foreign workload authorized")
	}
	if err := service.AuthorizeProviderCredentialRenewal(ctx, principal, task); err != nil {
		t.Fatal("authorize task", err)
	}
	if err := service.AuthorizeProviderCredentialRenewal(ctx, principal, task); err != nil {
		t.Fatal("same authorization replay", err)
	}
	result := port.ProviderCredentialRenewalResult{State: "SUCCEEDED", ReceiptUID: "73000000-0000-4000-8000-000000000001", ReceiptVersion: "1",
		Credential: &entity.ProviderCredentialDescriptor{SecretName: "provider-credential-component-result", SecretUID: "74000000-0000-4000-8000-000000000001", SecretResourceVersion: "1", ContentSHA256: strings.Repeat("b", 64)}}
	if cancelIntent {
		readPrincipal := resolvedTestPrincipal(t, ctx, repository, port.ProofPrincipalInput{ExternalActorID: "kodex-system-subject", ExternalTenantID: "kodex-installation",
			CallerWorkload: "secret-broker", Operation: port.ProviderCredentialRenewalValidateOperation, RequestDigestSHA256: task.OwnerRequestDigest}, "secret-broker")
		// Только disposable fixture: проверяется owner trigger, не полная UI-команда.
		if _, err := pool.Exec(ctx, queryCatalogFixtureAdvanceAccount, task.OrganizationID, task.AccountRef); err != nil {
			t.Fatal("fixture account version change", err)
		}
		if err := service.AuthorizeProviderCredentialRenewal(ctx, principal, task); !errors.Is(err, errs.ErrForbidden) {
			t.Fatal("cancelled intent authorized another effect")
		}
		if err := service.ValidateProviderCredentialRenewalObservation(ctx, readPrincipal, task); !errors.Is(err, errs.ErrForbidden) {
			t.Fatal("cancelled intent retained READ recovery authority")
		}
		result.Recovered = true
		if err := repository.CompleteProviderCredentialRenewalTask(ctx, task, result); !errors.Is(err, errs.ErrConflict) {
			t.Fatal("cancelled intent activated late credential")
		}
		if tasks, err := repository.ListProviderCredentialRenewalRecoveryTasks(ctx); err != nil || len(tasks) != 0 {
			t.Fatal("cancelled intent was renewed through recovery")
		}
		var state string
		if err := pool.QueryRow(ctx, `SELECT state FROM control_plane.provider_credential_renewal_tasks WHERE ref=$1`, task.Ref).Scan(&state); err != nil || state != "CANCELLED" {
			t.Fatal("owner version change did not atomically cancel intent")
		}
		return
	}
	if recoverUnknown {
		if err := repository.CompleteProviderCredentialRenewalTask(ctx, task, port.ProviderCredentialRenewalResult{State: "UNKNOWN_OUTCOME"}); err != nil {
			t.Fatal("durable unknown outcome", err)
		}
		if duplicate, err := repository.ClaimProviderCredentialRenewalTasks(ctx, "restart-worker", encoder); err != nil || len(duplicate) != 0 {
			t.Fatal("unknown outcome restarted OAuth writer")
		}
		if err := repository.CompleteProviderCredentialRenewalTask(ctx, task, result); !errors.Is(err, errs.ErrForbidden) {
			t.Fatal("late writer activated without fresh READ recovery")
		}
		recoveries, err := repository.ListProviderCredentialRenewalRecoveryTasks(ctx)
		if err != nil || len(recoveries) != 1 || recoveries[0].Ref != task.Ref {
			t.Fatal("unknown outcome lost exact recovery task")
		}
		readPrincipal := resolvedTestPrincipal(t, ctx, repository, port.ProofPrincipalInput{ExternalActorID: "kodex-system-subject", ExternalTenantID: "kodex-installation",
			CallerWorkload: "secret-broker", Operation: port.ProviderCredentialRenewalValidateOperation, RequestDigestSHA256: task.OwnerRequestDigest}, "secret-broker")
		if err := service.ValidateProviderCredentialRenewalObservation(ctx, readPrincipal, task); err != nil {
			t.Fatal("fresh owner READ authorization", err)
		}
		result.Recovered = true
	}
	if err := repository.CompleteProviderCredentialRenewalTask(ctx, task, result); err != nil {
		t.Fatal("atomic completion", err)
	}
	result.ReceiptVersion = "2"
	result.Recovered = true
	if err := repository.CompleteProviderCredentialRenewalTask(ctx, task, result); err != nil {
		t.Fatal("lost-ACK semantic replay", err)
	}
	if err := service.AuthorizeProviderCredentialRenewal(ctx, principal, task); !errors.Is(err, errs.ErrForbidden) {
		t.Fatal("terminal task authorized another effect")
	}
	var version, revisions, audits int64
	if err := pool.QueryRow(ctx, `SELECT account.version,
        (SELECT count(*) FROM control_plane.provider_credential_revisions credential WHERE credential.provider_account_id = account.id),
        (SELECT count(*) FROM control_plane.audit_events audit WHERE audit.resource_ref = account.ref AND audit.action = 'PROVIDER_CREDENTIAL_RENEWED')
        FROM control_plane.provider_accounts account WHERE account.ref = $1`, task.AccountRef).Scan(&version, &revisions, &audits); err != nil {
		t.Fatal("completion readback")
	}
	if version != task.AccountVersion+1 || revisions != 2 || audits != 1 {
		t.Fatal("completion duplicated or lost durable effects")
	}
}

// seedHistoricalRenewalAccount recreates a rejected DEVICE_CODE catalog observation in the
// disposable database. Current bootstrap and catalog workers no longer create this state.
// No renewal task or renewal authority is seeded.
// seedHistoricalRenewalAccount воспроизводит в одноразовой БД отказ каталога для DEVICE_CODE.
// Нынешние инициализация и обработчик каталога больше не создают это состояние.
// Задачу продления и полномочия на неё тест не создаёт.
func seedHistoricalRenewalAccount(t *testing.T, ctx context.Context, repository *Repository) {
	t.Helper()
	actor, err := repository.resolveProofIdentity(ctx, port.ProofPrincipalInput{
		CallerWorkload: "control-plane", Operation: port.ProviderCredentialRenewalOperation,
		ExternalActorID: "kodex-system-subject", ExternalTenantID: "kodex-installation",
	})
	if err != nil {
		t.Fatal(err)
	}
	err = pgx.BeginFunc(ctx, repository.pool, func(tx pgx.Tx) error {
		const method = "DEVICE_CODE"
		if _, err := tx.Exec(ctx, `INSERT INTO control_plane.provider_definitions (stable_key, name, adapter_key)
			VALUES ('openai-codex', 'Historical provider', 'openai-codex')`); err != nil {
			return err
		}
		var accountID, credentialID string
		if err := tx.QueryRow(ctx, queryRepositoryBootstrapInsertProviderAccount, "pacc_renewal_component",
			actor.OrganizationID, actor.ActorID, "openai-codex", "default-openai-codex").Scan(&accountID); err != nil {
			return err
		}
		current := scope{actorID: actor.ActorID, organizationID: actor.OrganizationID}
		if err := repository.insertProviderAuthorization(ctx, tx, current, accountID, command.ProviderAccountInput{
			AuthorizationRef: "pauth_renewal_component", AuthorizationMethod: method, AuthorizationState: "AUTHORIZED",
		}); err != nil {
			return err
		}
		descriptor := repository.providerCredential
		if err := tx.QueryRow(ctx, queryRepositoryBootstrapInsertProviderCredentialRevision, "pcr_renewal_component",
			actor.OrganizationID, accountID, descriptor.SecretName, descriptor.SecretUID, descriptor.SecretResourceVersion,
			descriptor.ContentSHA256).Scan(&credentialID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, queryRepositoryBootstrapActivateProviderCredentialRevision, accountID, credentialID); err != nil {
			return err
		}
		var version int64
		if err := tx.QueryRow(ctx, `SELECT version FROM control_plane.provider_accounts
			WHERE id = $1 AND current_credential_revision_id = $2`, accountID, credentialID).Scan(&version); err != nil {
			return err
		}
		var taskID string
		var expiresAt time.Time
		if err := tx.QueryRow(ctx, queryModelCatalogCreateTask, "mcattsk_renewal_component", actor.OrganizationID,
			accountID, version, credentialID, method).Scan(&taskID, &expiresAt); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, queryModelCatalogClaimTask, taskID, "catalog-seed-fixture", 1,
			"renewal-component-fence", strings.Repeat("c", 64), expiresAt); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, queryModelCatalogComplete, taskID, strings.Repeat("d", 64), "",
			"AUTHORIZATION_REJECTED", "[]", strings.Repeat("e", 64), time.Now(), "")
		return err
	})
	if err != nil {
		t.Fatal("seed historical renewal account", err)
	}
}
