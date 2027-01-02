package app

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/codex-k8s/kodex/libs/go/integrationpackage"
	"google.golang.org/protobuf/types/known/timestamppb"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/services/external/integration-gateway/internal/integration"
)

// personalCredentialProbeAdapter exposes only bounded health/registered READ verification;
// it cannot invoke arbitrary capabilities, select endpoints, write or execute a shell.
// personalCredentialProbeAdapter открывает только bounded health/registered READ verification;
// произвольные capabilities, endpoints, запись либо shell недоступны.
type personalCredentialProbeAdapter interface {
	// PersonalCredentialProjected checks the projected name without reading its contents.
	// PersonalCredentialProjected проверяет наличие имени проекции без чтения содержимого.
	PersonalCredentialProjected(*integration.CredentialRevision) bool
	// VerifyPersonalCredential returns safe metadata for its owner-pinned READ batch, never payload.
	// VerifyPersonalCredential возвращает safe metadata owner-pinned READ batch без payload.
	VerifyPersonalCredential(context.Context, integration.Request) (integration.CredentialProbeResult, error)
}

// personalCredentialProbeContractVersion declares the finite allowance capability that old gateway requests omit; unsupported versions never receive owner admission.
// personalCredentialProbeContractVersion объявляет finite allowance capability, отсутствующую у старых gateways; неизвестная версия не получает owner admission.
const personalCredentialProbeContractVersion uint32 = 1

// personalProjectionWait bounds local preparation without borrowing time from the provider operation.
// personalProjectionWait ограничивает подготовку без расходования времени проверки провайдера.
const personalProjectionWait = 90 * time.Second

// personalProbeWorker holds at most one owner claim between sequential polls on this replica.
// Only its descriptor is retained. Worker loss leaves expiration and audit to the control plane.
// personalProbeWorker сохраняет один захват между последовательными опросами этой реплики.
// Хранятся лишь метаданные. При уходе работника срок и аудит контролирует control plane.
type personalProbeWorker struct {
	pending  *cp.IntegrationConnectionTestClaim
	observed time.Time
}

// processPersonalCredentialTests takes one job at a time so its finite lease is not spent in a
// local batch. Owner admission is consumed before its pinned READ batch, never retried after lost
// ACK; metrics count an attempted verification even when subsequent owner completion fails.
// processPersonalCredentialTests берёт по одному заданию, не расходуя finite lease в локальном batch.
// Owner admission расходуется перед pinned READ batch и не повторяется после lost ACK; metrics
// учитывают начатую verification даже при последующей ошибке owner completion.
func (worker *personalProbeWorker) processPersonalCredentialTests(ctx context.Context, client cp.PersonalIntegrationCredentialServiceClient, adapter personalCredentialProbeAdapter, config Config, record func(bool), brokerConsumers ...*brokerIdentityConsumers) (int, error) {
	if client == nil || adapter == nil || record == nil || len(brokerConsumers) > 1 {
		return 0, errors.New("personal credential verifier is unavailable")
	}
	claim, observed := worker.pending, worker.observed
	worker.pending = nil
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if claim == nil {
		claims, err := client.ClaimPersonalIntegrationCredentialTests(ctx, &cp.ClaimPersonalIntegrationCredentialTestsRequest{WorkloadInstance: config.InstanceID, Limit: 1})
		if err != nil {
			return 0, err
		}
		if claims == nil || len(claims.Claims) > 1 {
			return 0, errors.New("personal credential claim response is invalid")
		}
		if len(claims.Claims) == 0 {
			return 0, nil
		}
		claim, observed = claims.Claims[0], time.Now()
	}
	kind, err := healthClaimRepresentation(claim)
	if err != nil || kind == cp.IntegrationCredentialDeliveryKind_INTEGRATION_CREDENTIAL_DELIVERY_KIND_NONE {
		return 0, brokerIdentityWorkUnavailable
	}
	if kind == cp.IntegrationCredentialDeliveryKind_INTEGRATION_CREDENTIAL_DELIVERY_KIND_BROKER_IDENTITY {
		var consumers *brokerIdentityConsumers
		if len(brokerConsumers) == 1 {
			consumers = brokerConsumers[0]
		}
		return runBrokerIdentityProbe(ctx, consumers, claim, true, config, record)
	}
	lease := claim.GetLease()
	if lease == nil || lease.GetExpiresAt() == nil || lease.GetExpiresAt().CheckValid() != nil || lease.GetGeneration() != 1 || lease.GetRef() == "" || lease.GetFence() == "" || claim.GetTestRef() == "" || claim.GetCredentialRevision() == nil ||
		lease.GetExpiresAt().AsTime().Before(observed.Add(config.OperationTimeout+config.RequestTimeout)) {
		return 0, errors.New("personal credential claim lease is invalid or insufficient")
	}
	// Retain one pre-RPC monotonic anchor; fresh permission and transport latency cannot renew the original claim.
	// Сохраняем один pre-RPC monotonic anchor: fresh permission и transport latency не продлевают original claim.
	originalUntil := personalInvocationDeadline(observed, lease.GetExpiresAt().AsTime())
	// A missing projection yields to the rest of the cycle. Never hold a transaction,
	// a goroutine or a provider allowance across polls, and consume the slot before Begin.
	// При отсутствии проекции продолжаем остальные задачи цикла. Между опросами нет
	// транзакции, горутины и допуска провайдера. Перед Begin слот уже освобождён.
	prepareUntil := observed.Add(personalProjectionWait)
	if reserve := originalUntil.Add(-config.OperationTimeout - config.RequestTimeout); reserve.Before(prepareUntil) {
		prepareUntil = reserve
	}
	if !time.Now().Before(prepareUntil) {
		return 0, nil
	}
	request := integration.RequestFromTest(claim)
	projected := adapter.PersonalCredentialProjected(request.Credential)
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if !time.Now().Before(prepareUntil) {
		return 0, nil
	}
	if !projected {
		worker.pending, worker.observed = claim, observed
		return 0, nil
	}
	admissionContext, cancelAdmission := context.WithDeadline(ctx, originalUntil)
	defer cancelAdmission()
	admission, err := client.BeginPersonalIntegrationCredentialProbe(admissionContext, &cp.BeginPersonalIntegrationCredentialProbeRequest{
		TestRef: claim.GetTestRef(), LeaseRef: lease.GetRef(), Fence: lease.GetFence(), Generation: lease.GetGeneration(), AdmissionContractVersion: personalCredentialProbeContractVersion})
	if err != nil {
		return 0, err
	}
	if admission == nil {
		return 0, errors.New("personal credential admission response is invalid")
	}
	if !admission.Admitted {
		return 1, nil
	}
	if admission.GetAuthorizedUntil() == nil || admission.GetAuthorizedUntil().CheckValid() != nil {
		return 0, errors.New("personal credential admission allowance is invalid")
	}
	freshUntil := personalInvocationDeadline(observed, admission.GetAuthorizedUntil().AsTime())
	if !freshUntil.After(observed) || !time.Now().Before(freshUntil) || personalOperationError(admissionContext, time.Now()) != nil {
		return 0, errors.New("personal credential admission allowance expired")
	}
	allowanceContext, cancelAllowance := context.WithDeadline(admissionContext, freshUntil)
	defer cancelAllowance()
	operation, cancel := context.WithTimeout(allowanceContext, config.OperationTimeout)
	if err := personalOperationError(operation, time.Now()); err != nil {
		cancel()
		return 0, err
	}
	observation, operationErr := adapter.VerifyPersonalCredential(operation, request)
	cancel()
	record(operationErr == nil)
	outcome := cp.PersonalIntegrationCredentialTestResult_PERSONAL_INTEGRATION_CREDENTIAL_TEST_RESULT_UNAVAILABLE
	success, code := integration.Outcome(operationErr)
	if success {
		outcome = cp.PersonalIntegrationCredentialTestResult_PERSONAL_INTEGRATION_CREDENTIAL_TEST_RESULT_AUTHENTICATED
	} else if code == "INTEGRATION_AUTH_REJECTED" {
		outcome = cp.PersonalIntegrationCredentialTestResult_PERSONAL_INTEGRATION_CREDENTIAL_TEST_RESULT_AUTH_REJECTED
	}
	if !success {
		observation = integration.CredentialProbeResult{}
	}
	profiles := make([]cp.PersonalIntegrationCredentialObservationProfile, 0, len(observation.ObservedPermissionProfiles))
	for _, profile := range observation.ObservedPermissionProfiles {
		if profile == integrationpackage.CredentialObservationGrafanaPermissionsV1 {
			profiles = append(profiles, cp.PersonalIntegrationCredentialObservationProfile_PERSONAL_INTEGRATION_CREDENTIAL_OBSERVATION_PROFILE_GRAFANA_CURRENT_PERMISSIONS_V1)
			continue
		}
		if profile == integrationpackage.CredentialObservationSentryScopesV1 {
			profiles = append(profiles, cp.PersonalIntegrationCredentialObservationProfile_PERSONAL_INTEGRATION_CREDENTIAL_OBSERVATION_PROFILE_SENTRY_TOKEN_SCOPES_V1)
			continue
		}
		if profile != integrationpackage.CredentialObservationGitLabProjectWriteScopeV1 {
			return 1, errors.New("personal credential observation profile is invalid")
		}
		profiles = append(profiles, cp.PersonalIntegrationCredentialObservationProfile_PERSONAL_INTEGRATION_CREDENTIAL_OBSERVATION_PROFILE_GITLAB_PROJECT_WRITE_SCOPE_V1)
	}
	var expiry *timestamppb.Timestamp
	if observation.ExpiresAt != nil {
		expiry = timestamppb.New(*observation.ExpiresAt)
		if expiry.CheckValid() != nil {
			return 1, errors.New("personal credential observation expiry is invalid")
		}
	}
	receipt, err := client.CompletePersonalIntegrationCredentialTest(ctx, &cp.CompletePersonalIntegrationCredentialTestRequest{
		Mutation: &cp.MutationContext{IdempotencyKey: stableKey(claim.GetTestRef(), fmt.Sprintf("personal-complete:%d", lease.GetGeneration()))},
		TestRef:  claim.GetTestRef(), LeaseRef: lease.GetRef(), Fence: lease.GetFence(), Generation: lease.GetGeneration(), Result: outcome, ConfirmedCapabilityKeys: observation.ConfirmedCapabilityKeys, DeniedCapabilityKeys: observation.DeniedCapabilityKeys, ObservedPermissionProfiles: profiles, ExpiresAt: expiry, GithubDiscovery: githubDiscoveryProto(observation.GitHubDiscovery)})
	if err != nil {
		return 1, err
	}
	if receipt == nil || receipt.TestRef != claim.GetTestRef() || (receipt.State != "SUCCEEDED" && receipt.State != "FAILED" && receipt.State != "CANCELLED") ||
		(receipt.State == "CANCELLED" && receipt.Applied) || (receipt.State != "CANCELLED" && !receipt.Applied) ||
		(receipt.State == "SUCCEEDED" && !success) || (receipt.State == "FAILED" && success) {
		return 1, errors.New("personal credential completion receipt is invalid")
	}
	return 1, nil
}

// githubDiscoveryProto copies a validated safe page into the worker completion; no raw provider response or credential is serialized.
// githubDiscoveryProto копирует проверенную безопасную страницу в worker completion без сериализации provider response либо credential.
func githubDiscoveryProto(page *integrationpackage.GitHubDiscoveryPage) *cp.GitHubRepositoryDiscoveryPage {
	if page == nil || !page.Valid() {
		return nil
	}
	result := &cp.GitHubRepositoryDiscoveryPage{IdentityId: page.IdentityID, Login: page.Login, Page: int32(page.Page), NextPage: int32(page.NextPage), Items: []*cp.GitHubDiscoveredRepository{}}
	for _, repo := range page.Items {
		result.Items = append(result.Items, &cp.GitHubDiscoveredRepository{Id: repo.ID, FullName: repo.FullName, OwnerKind: repo.OwnerKind, Private: repo.Private, Archived: repo.Archived, CanRead: repo.CanRead, CanPush: repo.CanPush})
	}
	return result
}

// personalOperationError checks the earliest effective deadline even if its timer callback
// is still queued. A late admission response cannot extend the originating lease.
// personalOperationError сверяет ближайшую границу времени, даже если обработчик таймера
// ещё ждёт запуска. Позднее подтверждение не может продлить исходную аренду.
func personalOperationError(ctx context.Context, now time.Time) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if deadline, ok := ctx.Deadline(); ok && !now.Before(deadline) {
		return context.DeadlineExceeded
	}
	return nil
}
