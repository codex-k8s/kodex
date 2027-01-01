// Package app composes protected integration work, technical HTTP and process-owned startup, polling and shutdown.
// RU: Пакет app собирает защищённую работу интеграций, технический HTTP и управляемые процессом запуск, опрос и остановку.
package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"sync/atomic"
	"time"

	controlplanev1 "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/libs/go/controlplaneclient"
	"github.com/codex-k8s/kodex/libs/go/httpserver"
	"github.com/codex-k8s/kodex/libs/go/integrationpackage"
	"github.com/codex-k8s/kodex/libs/go/internalrpcauth/transportprofile"
	sharedobservability "github.com/codex-k8s/kodex/libs/go/observability"
	"github.com/codex-k8s/kodex/libs/go/observability/errorclass"
	secretbrokerv1 "github.com/codex-k8s/kodex/libs/go/secretbrokerapi/gen/secretbroker/v1"
	"github.com/codex-k8s/kodex/libs/go/serviceruntime"
	"github.com/codex-k8s/kodex/libs/go/sshcompose"
	"github.com/codex-k8s/kodex/services/external/integration-gateway/internal/integration"
	businessmetrics "github.com/codex-k8s/kodex/services/external/integration-gateway/internal/observability/metrics"
	"github.com/google/uuid"
)

const (
	// issuerUID pins the expected owner of projected application-grant files; it does not identify the invoking user.
	// RU: issuerUID закрепляет ожидаемого владельца файлов application grant, а не идентичность вызывающего пользователя.
	issuerUID = 29001
	// issuerGID pins the expected issuer group checked by the protected control-plane client.
	// RU: issuerGID закрепляет ожидаемую группу издателя, проверяемую защищённым клиентом control plane.
	issuerGID = 29000
)

// Run validates configuration and initializes telemetry, protected owner RPC, the adapter and the technical listener before polling.
// RU: Run проверяет конфигурацию и создаёт телеметрию, защищённый owner RPC, адаптер и технический listener до начала опроса.
// Once workers have started, it clears readiness on termination and performs ordered bounded cleanup using the independent shutdown base.
// RU: После запуска workers функция снимает готовность при завершении и выполняет упорядоченную ограниченную очистку с независимой базой shutdown.
func Run(lifecycle, shutdownBase context.Context, buildVersion string) (resultErr error) {
	lifecycle, stopActivities := context.WithCancel(lifecycle)
	defer stopActivities()
	config, err := loadConfig()
	if err != nil {
		return err
	}
	composeAdmission, err := sshcompose.LocalAdmission(config.SSHComposeLocalTarget, config.SSHComposeLocalSHA256)
	if err != nil || config.SSHComposeLocalTarget != "" && (config.RPCProfile != "") {
		return sshcompose.ErrorInvalid
	}
	startup, cancelStartup := context.WithTimeout(lifecycle, config.StartupTimeout)
	defer cancelStartup()
	var workers *serviceruntime.WorkerGroup
	var brokerConsumers *brokerIdentityConsumers
	var technicalShutdown func(context.Context) error
	var technicalJoined func() bool
	var dependencies []serviceruntime.ShutdownOperation
	defer func() {
		stopActivities()
		resultErr = errors.Join(resultErr, finishIntegrationOwnedResources(shutdownBase, config.ShutdownTimeout, workers, brokerConsumers, technicalShutdown, technicalJoined, dependencies))
	}()

	telemetry, err := sharedobservability.NewRuntimeFromEnv(startup, serviceName, buildVersion)
	if err != nil {
		return err
	}
	dependencies = append(dependencies,
		serviceruntime.ShutdownOperation{Name: "error reporting", Timeout: 5 * time.Second, Run: telemetry.FlushSentry},
		serviceruntime.ShutdownOperation{Name: "tracing", Timeout: 5 * time.Second, Run: telemetry.ShutdownTracing})
	logger := telemetry.Logger(os.Stdout)
	metrics := sharedobservability.NewMetrics(metricsSubsystem, buildVersion, map[string]string{})
	business, err := businessmetrics.New(metrics)
	if err != nil {
		return err
	}
	readiness := serviceruntime.NewReadiness()
	control, err := controlplaneclient.Dial(startup, controlplaneclient.Config{ServiceIdentity: true,
		RPCProfile: config.RPCProfile, CallerWorkload: serviceName,
		Target: config.ControlPlaneTarget, TLSServerName: config.ControlPlaneTLSServerName, CAFile: config.ControlPlaneCAFile,
		ClientCertificateFile: config.ControlPlaneCertificateFile, ClientPrivateKeyFile: config.ControlPlanePrivateKeyFile,
		ApplicationGrantFile: config.ApplicationGrantFile, ExpectedIssuerUID: issuerUID, ExpectedIssuerGID: issuerGID,
		DialTimeout: config.RequestTimeout, Operations: controlplaneclient.IntegrationGatewayOperations(),
	})
	if err != nil {
		return err
	}
	dependencies = append(dependencies, serviceruntime.ShutdownOperation{Name: "control-plane client", Timeout: config.ShutdownTimeout / 4, Run: func(context.Context) error { return control.Close() }})
	adapter, err := integration.New(integration.Config{
		RPCProfile:          config.RPCProfile,
		CredentialDirectory: config.CredentialDirectory, ProxyURL: config.EgressProxyURL, OpenAPIProxyURL: config.OpenAPIProxyURL,
		NativeProxyURL:                 config.NativeProxyURL,
		ObservabilityQualificationFile: config.ObservabilityQualificationFile, ObservabilityQualificationSHA256: config.ObservabilityQualificationSHA256,
		SyntheticBaseURL: config.SyntheticBaseURL, LocalOpenAPIBaseURL: config.LocalOpenAPIBaseURL,
		LocalOpenAPICAFile: config.LocalOpenAPICAFile, Timeout: config.OperationTimeout,
		EmailCAFile: config.ControlPlaneCAFile, EmailCertificateFile: config.ControlPlaneCertificateFile, EmailPrivateKeyFile: config.ControlPlanePrivateKeyFile,
	})
	if err != nil {
		return err
	}
	broker, err := controlplaneclient.Dial(startup, controlplaneclient.Config{RPCProfile: config.RPCProfile, CallerWorkload: serviceName,
		Target: config.SecretBrokerTarget, TLSServerName: config.SecretBrokerTLSServerName, CAFile: config.ControlPlaneCAFile,
		ResolverTarget: config.ControlPlaneTarget, ResolverTLSServerName: config.ControlPlaneTLSServerName, ResolverCAFile: config.ControlPlaneCAFile,
		ClientCertificateFile: config.ControlPlaneCertificateFile, ClientPrivateKeyFile: config.ControlPlanePrivateKeyFile, ApplicationGrantFile: config.ApplicationGrantFile,
		ExpectedIssuerUID: issuerUID, ExpectedIssuerGID: issuerGID, DialTimeout: config.RequestTimeout, Operations: integrationBrokerOperations(config)})
	if err != nil {
		return err
	}
	dependencies = append(dependencies, serviceruntime.ShutdownOperation{Name: "broker client", Timeout: config.ShutdownTimeout / 4, Run: func(context.Context) error { return broker.Close() }})
	if config.RPCProfile != transportprofile.TrustedCluster {
		brokerConsumers, err = newKubernetesHealthRegistry(lifecycle, config.InstanceID, adapter, secretbrokerv1.NewManagedKubernetesServiceClient(broker.ManagedKubernetesBrokerConnection()), control.KubernetesOperations)
		if err != nil {
			return err
		}
		brokerConsumers.SSH, err = newSSHConfiguredConsumer(lifecycle, config, adapter, secretbrokerv1.NewManagedSSHServiceClient(broker.SSHIdentityBrokerConnection()))
		if err != nil {
			return err
		}
		if err := checkBrokerIdentityDelivery(startup, brokerConsumers); err != nil {
			return err
		}
	}
	sshWorker := &sshComposeWorker{admission: composeAdmission, control: control, broker: secretbrokerv1.NewRuntimeCredentialProjectionServiceClient(broker.SSHComposeCredentialConnection()), adapter: adapter, config: config}
	technical, err := httpserver.New(httpserver.StandardProcessConfig(config.TechnicalListen), readiness, metrics.PrometheusHandler())
	if err != nil {
		return err
	}
	var technicalHandlersJoined atomic.Bool
	technicalJoined = technicalHandlersJoined.Load
	technicalShutdown = func(ctx context.Context) error {
		err := technical.Shutdown(ctx)
		if err == nil {
			technicalHandlersJoined.Store(true)
		}
		return err
	}
	if err := technical.Listen(); err != nil {
		return err
	}
	readiness.Set(true, "ready")
	metrics.SetReady(true)
	workHealth := &workCycleHealth{}
	workers = serviceruntime.StartWorkers(lifecycle, httpserver.ShutdownWorker(technical.Serve, technicalShutdown, config.ShutdownTimeout/2), monitorWorkPathHealth(workHealth, business, config), runIntegrationLoop(control, adapter, workHealth, business, logger, config, sshWorker, brokerConsumers), sshWorker.runSSHComposeLoop(business), monitorBrokerIdentityConsumers(brokerConsumers, stopActivities))
	_ = workers.Wait(lifecycle)
	readiness.Set(false, "stopping")
	metrics.SetReady(false)
	return nil
}

// monitorWorkPathHealth periodically publishes freshness of completed owner work cycles to business metrics, not HTTP readiness.
// RU: monitorWorkPathHealth периодически публикует свежесть завершённых owner-циклов в бизнесовые метрики, не меняя HTTP readiness.
// Its tolerance includes the full cycle budget, readiness interval and five seconds; cancellation stops the ticker and worker.
// RU: Допуск включает полный бюджет цикла, интервал проверки и пять секунд; отмена останавливает ticker и worker.
func monitorWorkPathHealth(workHealth *workCycleHealth, business *businessmetrics.Metrics, config Config) serviceruntime.Worker {
	return func(ctx context.Context) error {
		ticker := time.NewTicker(config.ReadinessInterval)
		defer ticker.Stop()
		for {
			business.WorkPathReady(workHealth.ready(time.Now(), integrationCycleBudget(config)+5*time.Second+config.ReadinessInterval))
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-ticker.C:
			}
		}
	}
}

// runIntegrationLoop runs bounded sequential claim cycles, records health and metrics, and logs only degradation or recovery transitions.
// RU: runIntegrationLoop выполняет ограниченные последовательные claim-циклы, учитывает здоровье и метрики, журналирует только деградацию и восстановление.
// Productive successful cycles reset idle backoff; errors or idle cycles increase it, while cancellation interrupts the wait.
// RU: Успешный цикл с работой сбрасывает паузу простоя; ошибка или отсутствие работы увеличивают её, а отмена прерывает ожидание.
func runIntegrationLoop(control *controlplaneclient.Client, adapter *integration.Adapter, workHealth *workCycleHealth, metrics *businessmetrics.Metrics, logger *slog.Logger, config Config, sshWorker *sshComposeWorker, brokerConsumers *brokerIdentityConsumers) serviceruntime.Worker {
	return func(ctx context.Context) error {
		idleBackoff := serviceruntime.NewIdleBackoff(config.PollInterval, 5*time.Second)
		degraded := false
		var personal personalProbeWorker
		for {
			cycle, cancel := context.WithTimeout(ctx, integrationCycleBudget(config))
			processed, err := personal.processIntegrationWork(cycle, control, adapter, metrics, logger, config, brokerConsumers, sshWorker)
			cancel()
			workHealth.record(time.Now(), err)
			if err != nil {
				metrics.WorkPathReady(false)
			}
			metrics.Cycle(err)
			if errors.Is(err, errBrokerIdentityDeliveryUnresolved) {
				return err
			}
			if err != nil && !degraded {
				degraded = true
				logger.With(errorclass.Cause(err)).WarnContext(ctx, "integration work delivery degraded", "error_class", "control_plane_or_adapter")
			} else if err == nil && degraded {
				degraded = false
				logger.InfoContext(ctx, "integration work delivery restored")
			}
			timer := time.NewTimer(idleBackoff.Next(err == nil && processed > 0))
			select {
			case <-ctx.Done():
				if !timer.Stop() {
					<-timer.C
				}
				return ctx.Err()
			case <-timer.C:
			}
		}
	}
}

// processIntegrationWork processes personal credential probes, shared connection tests, invocations, configuration work, bundle publications and workflow deliveries, returning completed work even on a later error.
// RU: processIntegrationWork последовательно обрабатывает личные проверки ключей, общие проверки подключений, вызовы, конфигурацию, публикации и доставку результатов процессов, сохраняя счётчик завершённого при последующей ошибке.
// Invocation mode selects read-only recovery or execution; insufficient remaining lease time prevents either provider call.
// RU: Режим вызова выбирает read-only восстановление либо исполнение; нехватка остатка аренды запрещает оба обращения к провайдеру.
// External-operation metrics are recorded before owner completion, and an unknown provider outcome remains explicit rather than retried here.
// RU: Метрики внешней операции учитываются до owner completion; неопределённый результат сохраняется явно и здесь не повторяется.
func (worker *personalProbeWorker) processIntegrationWork(ctx context.Context, control *controlplaneclient.Client, adapter *integration.Adapter, metrics *businessmetrics.Metrics, logger *slog.Logger, config Config, brokerConsumers *brokerIdentityConsumers, sshWorkers ...*sshComposeWorker) (int, error) {
	processed, err := worker.processPersonalCredentialTests(ctx, control.PersonalCredentials, adapter, config, func(success bool) { metrics.Operation(true, success, false) }, brokerConsumers)
	if err != nil {
		return processed, err
	}
	tests, err := control.Runtime.ClaimIntegrationConnectionTests(ctx, &controlplanev1.ClaimIntegrationConnectionTestsRequest{WorkloadInstance: config.InstanceID, Limit: config.ClaimLimit})
	if err != nil {
		return processed, err
	}
	for _, claim := range tests.GetClaims() {
		kind, err := healthClaimRepresentation(claim)
		if err != nil {
			return processed, err
		}
		if kind == controlplanev1.IntegrationCredentialDeliveryKind_INTEGRATION_CREDENTIAL_DELIVERY_KIND_BROKER_IDENTITY {
			completed, err := runBrokerIdentityProbe(ctx, brokerConsumers, claim, false, config, func(success bool) { metrics.Operation(true, success, false) })
			processed += completed
			if err != nil {
				return processed, err
			}
			continue
		}
		operation, cancel := context.WithTimeout(ctx, config.OperationTimeout)
		var result string
		var operationErr error
		var githubObservation integration.GitHubSharedConnectionTestObservation
		if claim.GetDefinitionKey() == "ssh-compose" {
			if len(sshWorkers) != 1 || sshWorkers[0] == nil {
				operationErr = errors.New("SSH worker unavailable")
			} else {
				result, operationErr = sshWorkers[0].test(operation, claim)
			}
		} else if claim.GetDefinitionKey() == "github" {
			result, githubObservation, operationErr = adapter.TestSharedGitHubConnection(operation, integration.RequestFromTest(claim))
		} else {
			result, operationErr = adapter.Test(operation, integration.RequestFromTest(claim))
		}
		cancel()
		metrics.Operation(true, operationErr == nil, false)
		if err := completeTest(ctx, control, claim, result, githubObservation, operationErr); err != nil {
			return processed, err
		}
		processed++
	}
	invocations, adopted, err := claimIntegrationInvocationDelivery(ctx, control.Runtime, brokerConsumers, config.InstanceID, config.ClaimLimit, func(progress brokerIdentityInvocationProgress) {
		metrics.Operation(false, progress.RemoteOutcome == "SUCCEEDED", progress.RemoteOutcome == "UNKNOWN")
	})
	processed += adopted
	if err != nil {
		return processed, err
	}
	for _, claim := range invocations {
		execution, err := executeInvocationClaim(ctx, control.PersonalCredentials, control.Runtime, adapter, claim, config)
		if err != nil {
			return processed, err
		}
		if !execution.executed {
			continue
		}
		claim, result, operationErr := execution.claim, execution.result, execution.operationErr
		metrics.Operation(false, operationErr == nil, integration.IsUnknownOutcome(operationErr))
		logInvocationOutcome(ctx, logger, operationErr)
		if err := completeInvocation(ctx, control, claim, result, operationErr); err != nil {
			return processed, err
		}
		processed++
	}
	sources, err := processConfigurationSourceWork(ctx, control.ConfigurationSources, adapter, metrics, config)
	processed += sources
	if err != nil {
		return processed, err
	}
	writebacks, err := processConfigurationWriteBackWork(ctx, control.ConfigurationWriteBacks, adapter, metrics, config)
	processed += writebacks
	if err != nil {
		return processed, err
	}
	bundles, err := processRepositoryBundleWork(ctx, control.RepositoryBundles, adapter, metrics, config)
	processed += bundles
	if err != nil {
		return processed, err
	}
	deliveries, err := processWorkflowDelivery(ctx, control.WorkflowDeliveries, config, adapter.SendWorkflowDelivery, func(success, unknown bool) {
		metrics.Operation(false, success, unknown)
	})
	return processed + deliveries, err
}

// logInvocationOutcome records one closed failure class and an observed numeric HTTP status at the worker boundary.
// Provider bodies, headers and wrapped error strings are never logged; unknown effects retain their existing warning and cannot authorize a resend.
// logInvocationOutcome записывает один закрытый класс отказа и наблюдённый числовой HTTP-статус на границе worker.
// Тела, заголовки и строки обёрнутых ошибок не логируются; неизвестный эффект сохраняет прежнее предупреждение и не разрешает повтор.
func logInvocationOutcome(ctx context.Context, logger *slog.Logger, operationErr error) {
	if operationErr == nil {
		return
	}
	if integration.IsUnknownOutcome(operationErr) {
		logger.With(errorclass.Cause(operationErr)).WarnContext(ctx, "integration invocation outcome unknown", "error_class", "integration_outcome_unknown", "stage", integration.UnknownOutcomeStage(operationErr))
		return
	}
	_, code := integration.Outcome(operationErr)
	level := slog.LevelWarn
	switch code {
	case "INTEGRATION_REQUEST_REJECTED", "INTEGRATION_AUTH_REJECTED", "INTEGRATION_RATE_LIMITED", "INTEGRATION_CONFIGURATION_INVALID", "INTEGRATION_CAPABILITY_UNSUPPORTED":
		level = slog.LevelInfo
	case "INTEGRATION_UNAVAILABLE", "INTEGRATION_RESPONSE_INVALID":
	default:
		if integrationpackage.CrawlReadFailure(integrationpackage.CrawlReadOperation, code) {
			level = slog.LevelInfo
		} else {
			code = "INTEGRATION_UNAVAILABLE"
		}
	}
	logger.Log(ctx, level, "integration invocation failed", "error_class", code, "provider_http_status", integration.ObservedProviderHTTPStatus(operationErr))
}

// completeTest reports the adapter's classified outcome with the exact test lease, fence and generation, rejecting a missing lease locally.
// RU: completeTest передаёт классифицированный результат адаптера с точными lease, fence и generation проверки, локально отклоняя отсутствующую аренду.
// The idempotency key includes lease generation; owner validation and the RPC error remain authoritative, with no retry here.
// RU: Ключ идемпотентности включает поколение аренды; owner-проверка и RPC-ошибка остаются авторитетными, повтора здесь нет.
func completeTest(ctx context.Context, control *controlplaneclient.Client, claim *controlplanev1.IntegrationConnectionTestClaim, result string, githubObservation integration.GitHubSharedConnectionTestObservation, operationErr error) error {
	lease := claim.GetLease()
	if lease == nil {
		return errors.New("integration test lease is missing")
	}
	success, code := integration.Outcome(operationErr)
	_, err := control.Runtime.CompleteIntegrationConnectionTest(ctx, &controlplanev1.CompleteIntegrationConnectionTestRequest{Mutation: &controlplanev1.MutationContext{IdempotencyKey: stableKey(claim.GetTestRef(), fmt.Sprintf("complete:%d", lease.GetGeneration()))}, TestRef: claim.GetTestRef(), LeaseRef: lease.GetRef(), Fence: lease.GetFence(), Generation: lease.GetGeneration(), Success: success, ResultSummary: result, SafeErrorCode: code,
		GithubDiscovery: githubDiscoveryProto(githubObservation.Discovery), GithubSelectionDigest: githubObservation.SelectionDigest})
	return err
}

// completeInvocation reports exact claim pins, the safe classified outcome and unknown-outcome flag to the owner without retrying completion.
// RU: completeInvocation передаёт владельцу точные привязки claim, безопасный классифицированный результат и признак неопределённости без повтора completion.
// Only success includes the adapter's effect receipt; failed or uncertain work never receives a fabricated successful receipt.
// RU: Только успех включает квитанцию эффекта адаптера; ошибка и неопределённость не получают выдуманную успешную квитанцию.
// Owner completion idempotency is partitioned by lease generation; exact reports in the same generation replay the same receipt, while provider effect identity remains unchanged.
// RU: Идемпотентность завершения у владельца разделяется по поколению аренды; точный отчёт того же поколения повторяет прежнюю квитанцию, а идентичность внешнего эффекта сохраняется.
func completeInvocation(ctx context.Context, control *controlplaneclient.Client, claim *controlplanev1.IntegrationInvocationClaim, result integration.Result, operationErr error) error {
	lease := claim.GetLease()
	if lease == nil {
		return errors.New("integration invocation lease is missing")
	}
	success, code := integration.Outcome(operationErr)
	request := &controlplanev1.CompleteIntegrationInvocationRequest{
		Mutation:      &controlplanev1.MutationContext{IdempotencyKey: stableKey(claim.GetInvocationRef(), fmt.Sprintf("complete:%d", lease.GetGeneration()))},
		InvocationRef: claim.GetInvocationRef(), LeaseRef: lease.GetRef(), Fence: lease.GetFence(),
		Generation: lease.GetGeneration(), Success: success, UnknownOutcome: integration.IsUnknownOutcome(operationErr), ResultSummary: result.Summary, SafeErrorCode: code,
	}
	if success {
		request.EffectReceipt = &controlplanev1.IntegrationEffectReceipt{
			EffectKey: result.Receipt.EffectKey, InputDigest: result.Receipt.InputDigest,
			ProviderEffectRef: result.Receipt.ProviderEffectRef, ResponseDigest: result.Receipt.ResponseDigest,
			ResultSummary: result.Summary,
		}
	}
	_, err := control.Runtime.CompleteIntegrationInvocation(ctx, request)
	return err
}

// stableKey derives a deterministic namespaced UUID from NUL-separated components for idempotency, not authorization.
// RU: stableKey выводит детерминированный UUID с пространством имён из разделённых NUL компонентов для идемпотентности, а не авторизации.
func stableKey(left, right string) string {
	return uuid.NewSHA1(uuid.NameSpaceOID, []byte(left+"\x00"+right)).String()
}
