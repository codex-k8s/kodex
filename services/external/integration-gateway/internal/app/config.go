package app

import (
	"errors"
	"net"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"github.com/caarlos0/env/v11"
	"github.com/codex-k8s/kodex/libs/go/internalrpcauth/transportprofile"
	"github.com/codex-k8s/kodex/services/external/integration-gateway/internal/integration"
)

const (
	// serviceName identifies this workload in telemetry and the protected RPC caller profile; it grants no authority by itself.
	// RU: serviceName обозначает workload в телеметрии и защищённом RPC-профиле вызывающего, сам по себе не выдавая полномочий.
	serviceName = "integration-gateway"
	// metricsSubsystem namespaces the gateway's shared process collectors independently of individual integration providers.
	// RU: metricsSubsystem задаёт пространство общих метрик процесса шлюза независимо от отдельных провайдеров интеграций.
	metricsSubsystem = "integration_gateway"
)

// Config holds process endpoints, projected credential paths and lifecycle budgets; it contains no raw connection secrets.
// RU: Config хранит адреса процесса, пути спроецированных credentials и бюджеты жизненного цикла, не содержа сырых секретов подключений.
// loadConfig applies deployment environment overrides before validation; integration-specific policy remains in owner claims and adapters.
// RU: loadConfig применяет переменные развёртывания до валидации; политика конкретной интеграции остаётся в owner claims и адаптерах.
type Config struct {
	SSHComposeLocalTarget string `env:"KODEX_SSH_COMPOSE_LOCAL_TARGET"`
	SSHComposeLocalSHA256 string `env:"KODEX_SSH_COMPOSE_LOCAL_SHA256"`

	ApplicationReadEnabled           bool          `env:"INTEGRATION_GATEWAY_APPLICATION_READ_ENABLED"`
	SSHInvocationCapacity            uint32        `env:"INTEGRATION_GATEWAY_SSH_INVOCATION_CAPACITY"`
	SecretBrokerTarget               string        `env:"INTEGRATION_GATEWAY_SECRET_BROKER_TARGET"`
	SecretBrokerTLSServerName        string        `env:"INTEGRATION_GATEWAY_SECRET_BROKER_TLS_SERVER_NAME"`
	RPCProfile                       string        `env:"KODEX_RPC_PROFILE"`
	Environment                      string        `env:"DEPLOYMENT_ENVIRONMENT"`
	TechnicalListen                  string        `env:"INTEGRATION_GATEWAY_TECHNICAL_LISTEN"`
	ControlPlaneTarget               string        `env:"INTEGRATION_GATEWAY_CONTROL_PLANE_TARGET"`
	ControlPlaneTLSServerName        string        `env:"INTEGRATION_GATEWAY_CONTROL_PLANE_TLS_SERVER_NAME"`
	ControlPlaneCAFile               string        `env:"INTEGRATION_GATEWAY_CONTROL_PLANE_CA_FILE"`
	ControlPlaneCertificateFile      string        `env:"INTEGRATION_GATEWAY_CONTROL_PLANE_CERTIFICATE_FILE"`
	ControlPlanePrivateKeyFile       string        `env:"INTEGRATION_GATEWAY_CONTROL_PLANE_PRIVATE_KEY_FILE"`
	ApplicationGrantFile             string        `env:"INTEGRATION_GATEWAY_APPLICATION_GRANT_FILE"`
	InstanceID                       string        `env:"INTEGRATION_GATEWAY_INSTANCE_ID"`
	CredentialDirectory              string        `env:"INTEGRATION_GATEWAY_CREDENTIAL_DIRECTORY"`
	EgressProxyURL                   string        `env:"INTEGRATION_GATEWAY_EGRESS_PROXY_URL"`
	OpenAPIProxyURL                  string        `env:"INTEGRATION_GATEWAY_OPENAPI_PROXY_URL"`
	NativeProxyURL                   string        `env:"INTEGRATION_GATEWAY_NATIVE_PROXY_URL"`
	ObservabilityQualificationFile   string        `env:"INTEGRATION_GATEWAY_OBSERVABILITY_QUALIFICATION_FILE"`
	ObservabilityQualificationSHA256 string        `env:"INTEGRATION_GATEWAY_OBSERVABILITY_QUALIFICATION_SHA256"`
	SyntheticBaseURL                 string        `env:"INTEGRATION_GATEWAY_SYNTHETIC_BASE_URL"`
	LocalOpenAPIBaseURL              string        `env:"INTEGRATION_GATEWAY_LOCAL_OPENAPI_BASE_URL"`
	LocalOpenAPICAFile               string        `env:"INTEGRATION_GATEWAY_LOCAL_OPENAPI_CA_FILE"`
	StartupTimeout                   time.Duration `env:"INTEGRATION_GATEWAY_STARTUP_TIMEOUT"`
	ShutdownTimeout                  time.Duration `env:"INTEGRATION_GATEWAY_SHUTDOWN_TIMEOUT"`
	RequestTimeout                   time.Duration `env:"INTEGRATION_GATEWAY_REQUEST_TIMEOUT"`
	OperationTimeout                 time.Duration `env:"INTEGRATION_GATEWAY_OPERATION_TIMEOUT"`
	PollInterval                     time.Duration `env:"INTEGRATION_GATEWAY_POLL_INTERVAL"`
	ReadinessInterval                time.Duration `env:"INTEGRATION_GATEWAY_READINESS_INTERVAL"`
	ClaimLimit                       int32         `env:"INTEGRATION_GATEWAY_CLAIM_LIMIT"`
}

// loadConfig parses typed environment overrides onto fixed service defaults and returns a zero configuration on parse or validation failure.
// RU: loadConfig накладывает типизированные переменные окружения на фиксированные настройки сервиса и возвращает нулевую конфигурацию при ошибке разбора или проверки.
// Defaults do not supply the required deployment environment or make credential files valid or available.
// RU: Значения по умолчанию не задают обязательное окружение развёртывания и не подтверждают корректность либо доступность credential-файлов.
func loadConfig() (Config, error) {
	config := Config{
		SecretBrokerTarget: "secret-broker.kodex-system.svc:8443", SecretBrokerTLSServerName: "secret-broker.kodex-system.svc.cluster.local",
		TechnicalListen: ":9090", ControlPlaneTarget: "control-plane.kodex-system.svc:8443",
		ControlPlaneTLSServerName:   "control-plane.kodex-system.svc.cluster.local",
		ControlPlaneCAFile:          "/var/run/config/kodex/integration-gateway/control-plane/ca.pem",
		ControlPlaneCertificateFile: "/var/run/secrets/kodex/integration-gateway/workload-tls/tls.crt",
		ControlPlanePrivateKeyFile:  "/var/run/secrets/kodex/integration-gateway/workload-tls/tls.key",
		ApplicationGrantFile:        "/var/run/secrets/kodex/integration-gateway/application-grant/application-grant.jws",
		InstanceID:                  "integration-gateway-0", CredentialDirectory: "/var/run/secrets/kodex/integration-connections",
		EgressProxyURL:   "http://egress-gateway.kodex-system.svc.cluster.local:8080",
		OpenAPIProxyURL:  "http://egress-gateway-openapi.kodex-system.svc.cluster.local:8083",
		SyntheticBaseURL: "http://integration-synthetic.kodex-system.svc.cluster.local:8080",
		StartupTimeout:   30 * time.Second, ShutdownTimeout: 20 * time.Second, RequestTimeout: 3 * time.Second,
		OperationTimeout: 20 * time.Second, PollInterval: 500 * time.Millisecond, ReadinessInterval: 10 * time.Second, ClaimLimit: 1,
	}
	if err := env.ParseWithOptions(&config, env.Options{}); err != nil {
		return Config{}, err
	}
	if err := config.validate(); err != nil {
		return Config{}, err
	}
	if config.ApplicationReadEnabled {
		if err := checkApplicationRegistry(config.RequestTimeout); err != nil {
			return Config{}, err
		}
	}
	return config, nil
}

// validate rejects unsupported RPC profiles, environments, endpoints, runtime paths and lifecycle budgets before dependencies are opened.
// RU: validate отклоняет неподдерживаемые RPC-профили, окружения, адреса, runtime-пути и бюджеты до открытия зависимостей.
// Work is limited to one claim with operation plus completion below the lease budget; proxies and synthetic routes use exact destinations.
// RU: Работа ограничена одним claim с операцией и завершением в пределах аренды; proxy и синтетические маршруты имеют точные назначения.
// The optional local OpenAPI route requires the trusted-cluster profile, its exact HTTPS host and a normalized absolute CA path.
// RU: Необязательный локальный OpenAPI-маршрут требует trusted-cluster профиля, точного HTTPS-хоста и нормализованного абсолютного пути CA.
func (config Config) validate() error {
	if config.SSHInvocationCapacity > 4 || (config.RPCProfile == transportprofile.TrustedCluster && config.SSHInvocationCapacity != 0) {
		return errors.New("SSH invocation capacity is invalid")
	}
	if err := integration.ValidateObservabilityQualificationConfiguration(config.ObservabilityQualificationFile, config.ObservabilityQualificationSHA256); err != nil {
		return err
	}
	if config.ObservabilityQualificationFile != "" && config.NativeProxyURL == "" {
		return errors.New("observability qualification native transport is required")
	}
	if config.SecretBrokerTarget != "secret-broker.kodex-system.svc:8443" || config.SecretBrokerTLSServerName != "secret-broker.kodex-system.svc.cluster.local" {
		return errors.New("SSH credential broker target is invalid")
	}
	if config.RPCProfile != "" && config.RPCProfile != transportprofile.TrustedCluster {
		return errors.New("integration-gateway RPC profile is invalid")
	}
	if config.ClaimLimit != 1 || config.OperationTimeout+config.RequestTimeout >= 28*time.Second {
		return errors.New("integration lease budget is invalid")
	}
	if config.Environment != "staging" && config.Environment != "production" {
		return errors.New("integration-gateway environment is invalid")
	}
	for _, endpoint := range []string{config.TechnicalListen, config.ControlPlaneTarget} {
		if _, _, err := net.SplitHostPort(endpoint); err != nil {
			return errors.New("integration-gateway endpoint is invalid")
		}
	}
	proxy, err := url.Parse(config.EgressProxyURL)
	if err != nil || proxy.Scheme != "http" || proxy.Host != "egress-gateway.kodex-system.svc.cluster.local:8080" || proxy.Path != "" || proxy.User != nil || proxy.RawQuery != "" {
		return errors.New("integration-gateway egress proxy is invalid")
	}
	openAPIProxy, err := url.Parse(config.OpenAPIProxyURL)
	if err != nil || openAPIProxy.Scheme != "http" || openAPIProxy.Host != "egress-gateway-openapi.kodex-system.svc.cluster.local:8083" || openAPIProxy.Path != "" || openAPIProxy.User != nil || openAPIProxy.RawQuery != "" {
		return errors.New("integration-gateway OpenAPI proxy is invalid")
	}
	if config.NativeProxyURL != "" && config.NativeProxyURL != "http://egress-gateway-native.kodex-system.svc.cluster.local:8085" {
		return errors.New("integration-gateway native proxy is invalid")
	}
	synthetic, err := url.Parse(config.SyntheticBaseURL)
	if err != nil || synthetic.Scheme != "http" || synthetic.Host != "integration-synthetic.kodex-system.svc.cluster.local:8080" ||
		synthetic.Path != "" || synthetic.User != nil || synthetic.RawQuery != "" {
		return errors.New("integration-gateway synthetic endpoint is invalid")
	}
	if (config.LocalOpenAPIBaseURL == "") != (config.LocalOpenAPICAFile == "") {
		return errors.New("integration-gateway local OpenAPI configuration is incomplete")
	}
	if config.LocalOpenAPIBaseURL != "" {
		localOpenAPI, localErr := url.Parse(config.LocalOpenAPIBaseURL)
		if config.RPCProfile != transportprofile.TrustedCluster || localErr != nil || localOpenAPI.Scheme != "https" ||
			localOpenAPI.Host != "integration-synthetic.kodex-system.svc.cluster.local" || localOpenAPI.Path != "" ||
			localOpenAPI.User != nil || localOpenAPI.RawQuery != "" || localOpenAPI.Fragment != "" {
			return errors.New("integration-gateway local OpenAPI endpoint is invalid")
		}
		if !filepath.IsAbs(config.LocalOpenAPICAFile) || filepath.Clean(config.LocalOpenAPICAFile) != config.LocalOpenAPICAFile {
			return errors.New("integration-gateway local OpenAPI CA path is invalid")
		}
	}
	if strings.TrimSpace(config.ControlPlaneTLSServerName) == "" || strings.ContainsAny(config.ControlPlaneTLSServerName, "*/") {
		return errors.New("integration-gateway control-plane TLS name is invalid")
	}
	for _, path := range []string{config.ControlPlaneCAFile, config.ControlPlaneCertificateFile, config.ControlPlanePrivateKeyFile, config.ApplicationGrantFile, config.CredentialDirectory} {
		if !filepath.IsAbs(path) || filepath.Clean(path) != path {
			return errors.New("integration-gateway runtime path is invalid")
		}
	}
	if config.InstanceID == "" || len(config.InstanceID) > 128 || config.StartupTimeout < 5*time.Second || config.StartupTimeout > 2*time.Minute || config.ShutdownTimeout < 5*time.Second || config.ShutdownTimeout > time.Minute || config.RequestTimeout < 500*time.Millisecond || config.RequestTimeout > 10*time.Second || config.OperationTimeout < time.Second || config.OperationTimeout > 2*time.Minute || config.PollInterval < 250*time.Millisecond || config.PollInterval > time.Minute || config.ReadinessInterval < time.Second || config.ReadinessInterval > time.Minute || config.ClaimLimit < 1 || config.ClaimLimit > 32 {
		return errors.New("integration-gateway lifecycle configuration is invalid")
	}
	return nil
}
