package app

import (
	"errors"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/caarlos0/env/v11"
	"github.com/codex-k8s/kodex/libs/go/internalrpcauth/authorityclient"
	"github.com/codex-k8s/kodex/libs/go/objectstorage"
	"github.com/codex-k8s/kodex/libs/go/oidcverifier"
	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

const (
	// providerTarget pins the secret-broker gRPC DNS endpoint accepted by startup validation;
	// it is a service address, not evidence of peer identity.
	// providerTarget закрепляет DNS-адрес gRPC secret-broker, допустимый при запуске;
	// адрес сервиса сам по себе не подтверждает личность узла.
	providerTarget = "dns:///secret-broker.kodex-system.svc:8443"
	// providerTLSServerName pins the expected secret-broker certificate name separately from routing.
	// providerTLSServerName закрепляет ожидаемое имя сертификата secret-broker отдельно от маршрутизации.
	providerTLSServerName = "secret-broker.kodex-system.svc.cluster.local"
	// providerAuthorityResolverTarget keeps provider authority resolution on the local control-plane endpoint,
	// rather than reusing the credential broker address.
	// providerAuthorityResolverTarget направляет разрешение полномочий провайдера в локальный control-plane,
	// а не на адрес брокера учётных данных.
	providerAuthorityResolverTarget = "dns:///127.0.0.1:8443"
	// providerAuthorityResolverSNI selects the control-plane certificate name for the local resolver;
	// it deliberately differs from the secret-broker name.
	// providerAuthorityResolverSNI задаёт имя сертификата control-plane для локального разрешителя;
	// оно намеренно отличается от имени secret-broker.
	providerAuthorityResolverSNI = "control-plane.kodex-system.svc.cluster.local"
)

// Config collects control-plane environment settings, credential metadata, trusted file paths and bounded worker budgets.
// Parsing these fields does not read the referenced credentials or establish remote readiness.
// Config объединяет настройки control-plane из окружения, метаданные учётных данных, доверенные пути и бюджеты работников.
// Разбор полей не читает указанные учётные данные и не подтверждает готовность удалённых сервисов.
type Config struct {
	SSHComposeLocalTarget string `env:"KODEX_SSH_COMPOSE_LOCAL_TARGET"`
	SSHComposeLocalSHA256 string `env:"KODEX_SSH_COMPOSE_LOCAL_SHA256"`

	InteractionPublicOrigin         string        `env:"INTERACTION_PUBLIC_ORIGIN"`
	SSHComposeSigningKeyFile        string        `env:"CONTROL_PLANE_SSH_COMPOSE_SIGNING_KEY_FILE"`
	RPCProfile                      string        `env:"KODEX_RPC_PROFILE"`
	ClamAVMirrors                   string        `env:"CONTROL_PLANE_CLAMAV_MIRRORS"`
	ArtifactAntivirusMode           string        `env:"CONTROL_PLANE_ARTIFACT_ANTIVIRUS_MODE"`
	SkillScannerSocket              string        `env:"CONTROL_PLANE_SKILL_SCANNER_SOCKET"`
	SkillScannerTimeout             time.Duration `env:"CONTROL_PLANE_SKILL_SCANNER_TIMEOUT"`
	GRPCListen                      string        `env:"CONTROL_PLANE_GRPC_LISTEN"`
	TechnicalListen                 string        `env:"CONTROL_PLANE_TECHNICAL_LISTEN"`
	ServerCertificateFile           string        `env:"CONTROL_PLANE_TLS_CERTIFICATE_FILE"`
	ServerPrivateKeyFile            string        `env:"CONTROL_PLANE_TLS_PRIVATE_KEY_FILE"`
	ClientCAFile                    string        `env:"CONTROL_PLANE_TLS_CLIENT_CA_FILE"`
	PostgresDSNFile                 string        `env:"CONTROL_PLANE_POSTGRES_DSN_FILE"`
	PostgresCAFile                  string        `env:"CONTROL_PLANE_POSTGRES_CA_FILE"`
	PostgresTLSServerName           string        `env:"CONTROL_PLANE_POSTGRES_TLS_SERVER_NAME"`
	PostgresMaxConnections          int32         `env:"CONTROL_PLANE_POSTGRES_MAX_CONNECTIONS"`
	ObjectStorageEndpoint           string        `env:"CONTROL_PLANE_OBJECT_STORAGE_ENDPOINT"`
	ObjectStorageRegion             string        `env:"CONTROL_PLANE_OBJECT_STORAGE_REGION"`
	KubernetesCaptureSpoolRoot      string        `env:"CONTROL_PLANE_KUBERNETES_CAPTURE_SPOOL_ROOT"`
	ObjectStorageBucket             string        `env:"CONTROL_PLANE_OBJECT_STORAGE_BUCKET"`
	SessionArchiveStorageBucket     string        `env:"CONTROL_PLANE_SESSION_ARCHIVE_STORAGE_BUCKET"`
	ObjectStorageAccessKeyFile      string        `env:"CONTROL_PLANE_OBJECT_STORAGE_ACCESS_KEY_FILE"`
	ObjectStorageSecretKeyFile      string        `env:"CONTROL_PLANE_OBJECT_STORAGE_SECRET_KEY_FILE"`
	ObjectStorageUsePathStyle       bool          `env:"CONTROL_PLANE_OBJECT_STORAGE_USE_PATH_STYLE"`
	ObjectStorageAllowInsecureLocal bool          `env:"CONTROL_PLANE_OBJECT_STORAGE_ALLOW_INSECURE_LOCAL"`
	NATSURL                         string        `env:"CONTROL_PLANE_NATS_URL"`
	NATSTLSServerName               string        `env:"CONTROL_PLANE_NATS_TLS_SERVER_NAME"`
	NATSCAFile                      string        `env:"CONTROL_PLANE_NATS_CA_FILE"`
	NATSCertificateFile             string        `env:"CONTROL_PLANE_NATS_CERTIFICATE_FILE"`
	NATSPrivateKeyFile              string        `env:"CONTROL_PLANE_NATS_PRIVATE_KEY_FILE"`
	NATSCredentialsFile             string        `env:"CONTROL_PLANE_NATS_CREDENTIALS_FILE"`
	NATSStream                      string        `env:"CONTROL_PLANE_NATS_STREAM"`
	NATSReplicas                    int           `env:"CONTROL_PLANE_NATS_REPLICAS"`
	NATSMaxBytes                    int64         `env:"CONTROL_PLANE_NATS_MAX_BYTES"`
	InstanceID                      string        `env:"POD_UID"`
	DefaultRuntimeProvider          string        `env:"CONTROL_PLANE_DEFAULT_RUNTIME_PROVIDER"`
	DefaultRuntimeModel             string        `env:"CONTROL_PLANE_DEFAULT_RUNTIME_MODEL"`
	ModelProviderConfigurationFile  string        `env:"CONTROL_PLANE_MODEL_PROVIDER_CONFIGURATION_FILE"`
	KubernetesOperatorRegistryFile  string        `env:"CONTROL_PLANE_KUBERNETES_OPERATOR_REGISTRY_FILE"`
	KubernetesOperatorRegistryHash  string        `env:"CONTROL_PLANE_KUBERNETES_OPERATOR_REGISTRY_SHA256"`
	ModelProviderDefaultModel       string        `env:"CONTROL_PLANE_MODEL_PROVIDER_DEFAULT_MODEL"`
	DefaultProviderSecretName       string        `env:"CONTROL_PLANE_DEFAULT_PROVIDER_SECRET_NAME"`
	DefaultProviderSecretUID        string        `env:"CONTROL_PLANE_DEFAULT_PROVIDER_SECRET_UID"`
	DefaultProviderSecretVersion    string        `env:"CONTROL_PLANE_DEFAULT_PROVIDER_SECRET_RESOURCE_VERSION"`
	DefaultProviderCredentialSHA256 string        `env:"CONTROL_PLANE_DEFAULT_PROVIDER_CREDENTIAL_SHA256"`
	IntegrationCredentialNamespace  string        `env:"CONTROL_PLANE_INTEGRATION_CREDENTIAL_NAMESPACE"`
	IntegrationCredentialSecretName string        `env:"CONTROL_PLANE_INTEGRATION_CREDENTIAL_SECRET_NAME"`
	SSHIdentityUploadOrigin         string        `env:"CONTROL_PLANE_SSH_IDENTITY_UPLOAD_ORIGIN"`
	SSHIdentityUploadTLSServerName  string        `env:"CONTROL_PLANE_SSH_IDENTITY_UPLOAD_TLS_SERVER_NAME"`
	RuntimeSecretNamespace          string        `env:"CONTROL_PLANE_RUNTIME_SECRET_NAMESPACE"`
	RuntimeSecretStagingNamespace   string        `env:"CONTROL_PLANE_RUNTIME_SECRET_STAGING_NAMESPACE"`
	MaintenanceChannelEnabled       bool          `env:"CONTROL_PLANE_MAINTENANCE_CHANNEL_ENABLED"`
	KubernetesAPITimeout            time.Duration `env:"CONTROL_PLANE_KUBERNETES_API_TIMEOUT"`
	SecretBrokerTarget              string        `env:"CONTROL_PLANE_SECRET_BROKER_TARGET"`
	SecretBrokerTLSServerName       string        `env:"CONTROL_PLANE_SECRET_BROKER_TLS_SERVER_NAME"`
	ProviderResolverTarget          string        `env:"CONTROL_PLANE_PROVIDER_AUTHORITY_RESOLVER_TARGET"`
	ProviderResolverTLSServerName   string        `env:"CONTROL_PLANE_PROVIDER_AUTHORITY_RESOLVER_TLS_SERVER_NAME"`
	ProviderResolverCAFile          string        `env:"CONTROL_PLANE_PROVIDER_AUTHORITY_RESOLVER_CA_FILE"`
	ProviderApplicationGrantFile    string        `env:"CONTROL_PLANE_PROVIDER_APPLICATION_GRANT_FILE"`
	ProviderIssuerUID               uint32        `env:"CONTROL_PLANE_PROVIDER_AUTHORITY_ISSUER_UID"`
	ProviderIssuerGID               uint32        `env:"CONTROL_PLANE_PROVIDER_AUTHORITY_ISSUER_GID"`
	AuthorityVerifierSocket         string        `env:"CONTROL_PLANE_AUTHORITY_VERIFIER_SOCKET"`
	AuthorityVerifierUID            uint32        `env:"CONTROL_PLANE_AUTHORITY_VERIFIER_UID"`
	AuthorityVerifierGID            uint32        `env:"CONTROL_PLANE_AUTHORITY_VERIFIER_GID"`
	AuthorityPolicyFile             string        `env:"CONTROL_PLANE_AUTHORITY_POLICY_FILE"`
	ProofSignerFile                 string        `env:"CONTROL_PLANE_AUTHORITY_PROOF_SIGNER_FILE"`
	ProofSignerTrustFile            string        `env:"CONTROL_PLANE_AUTHORITY_PROOF_TRUST_FILE"`
	AutomationGrantTrustFile        string        `env:"CONTROL_PLANE_AUTOMATION_GRANT_TRUST_FILE"`
	SessionArchiveGrantTrustFile    string        `env:"CONTROL_PLANE_SESSION_ARCHIVE_GRANT_TRUST_FILE"`
	ArtifactRetentionGrantTrustFile string        `env:"CONTROL_PLANE_ARTIFACT_RETENTION_GRANT_TRUST_FILE"`
	IntegrationGrantTrustFile       string        `env:"CONTROL_PLANE_INTEGRATION_GRANT_TRUST_FILE"`
	InteractionGrantTrustFile       string        `env:"CONTROL_PLANE_INTERACTION_GRANT_TRUST_FILE"`
	EmailGrantTrustFile             string        `env:"CONTROL_PLANE_EMAIL_GRANT_TRUST_FILE"`
	EmailConfigurationFile          string        `env:"CONTROL_PLANE_EMAIL_CONFIGURATION_FILE"`
	EmailGatewayPolicyDigest        string        `env:"CONTROL_PLANE_EMAIL_GATEWAY_POLICY_DIGEST"`
	RuntimeGrantTrustFile           string        `env:"CONTROL_PLANE_RUNTIME_GRANT_TRUST_FILE"`
	RoleImageBuilderGrantTrustFile  string        `env:"CONTROL_PLANE_ROLE_IMAGE_BUILDER_GRANT_TRUST_FILE"`
	ImageAdmissionGrantTrustFile    string        `env:"CONTROL_PLANE_IMAGE_ADMISSION_GRANT_TRUST_FILE"`
	ImagePromotionGrantTrustFile    string        `env:"CONTROL_PLANE_IMAGE_PROMOTION_GRANT_TRUST_FILE"`
	SecretBrokerGrantTrustFile      string        `env:"CONTROL_PLANE_SECRET_BROKER_GRANT_TRUST_FILE"`
	ControlPlaneGrantTrustFile      string        `env:"CONTROL_PLANE_SELF_GRANT_TRUST_FILE"`
	LeaseSigningKeyFile             string        `env:"CONTROL_PLANE_LEASE_SIGNING_KEY_FILE"`
	ApplicationBuilderImage         string        `env:"CONTROL_PLANE_APPLICATION_BUILDER_IMAGE"`
	ApplicationStagingRepository    string        `env:"CONTROL_PLANE_APPLICATION_STAGING_REPOSITORY"`
	ApplicationPromotedRepository   string        `env:"CONTROL_PLANE_APPLICATION_PROMOTED_REPOSITORY"`
	ApplicationSignerSHA256         string        `env:"CONTROL_PLANE_APPLICATION_SIGNER_SHA256"`
	ImagePolicyRevision             uint64        `env:"CONTROL_PLANE_IMAGE_POLICY_REVISION"`
	ImagePolicySHA256               string        `env:"CONTROL_PLANE_IMAGE_POLICY_SHA256"`
	ImageBuildLeaseDuration         time.Duration `env:"CONTROL_PLANE_IMAGE_BUILD_LEASE_DURATION"`
	ImageAdmissionClaimTTL          time.Duration `env:"CONTROL_PLANE_IMAGE_ADMISSION_CLAIM_TTL"`
	ImagePromotionClaimTTL          time.Duration `env:"CONTROL_PLANE_IMAGE_PROMOTION_CLAIM_TTL"`
	ImageMaximumAttempts            uint32        `env:"CONTROL_PLANE_IMAGE_MAXIMUM_ATTEMPTS"`
	StagingImageRepository          string        `env:"CONTROL_PLANE_STAGING_IMAGE_REPOSITORY"`
	PromotedImageRepository         string        `env:"CONTROL_PLANE_PROMOTED_IMAGE_REPOSITORY"`
	RoleImageInputRepository        string        `env:"CONTROL_PLANE_ROLE_IMAGE_INPUT_REPOSITORY"`
	RoleEnvironmentCatalogFile      string        `env:"CONTROL_PLANE_ROLE_ENVIRONMENT_CATALOG_FILE"`
	RoleImageBuilderSHA256          string        `env:"CONTROL_PLANE_ROLE_IMAGE_BUILDER_SHA256"`
	RoleImageFrontendSHA256         string        `env:"CONTROL_PLANE_ROLE_IMAGE_FRONTEND_SHA256"`
	RoleImageToolchainSHA256        string        `env:"CONTROL_PLANE_ROLE_IMAGE_TOOLCHAIN_SHA256"`
	TrustedRoleBaseRepository       string        `env:"CONTROL_PLANE_TRUSTED_ROLE_BASE_REPOSITORY"`
	TrustedRoleBaseDigest           string        `env:"CONTROL_PLANE_TRUSTED_ROLE_BASE_DIGEST"`
	DefaultRoleImageReference       string        `env:"CONTROL_PLANE_DEFAULT_ROLE_IMAGE_REFERENCE"`
	RoleRuntimeContractRevision     uint64        `env:"CONTROL_PLANE_ROLE_RUNTIME_CONTRACT_REVISION"`
	RoleRuntimeContractSHA256       string        `env:"CONTROL_PLANE_ROLE_RUNTIME_CONTRACT_SHA256"`
	WorkspaceStorageProfile         string        `env:"SESSION_WORKSPACE_STORAGE_PROFILE"`
	OIDCIssuer                      string        `env:"CONTROL_PLANE_OIDC_ISSUER"`
	OIDCAuthorityMode               string        `env:"CONTROL_PLANE_OIDC_AUTHORITY_MODE"`
	OIDCIdentityPolicyFile          string        `env:"CONTROL_PLANE_OIDC_IDENTITY_POLICY_FILE"`
	OIDCAudience                    string        `env:"CONTROL_PLANE_OIDC_AUDIENCE"`
	OIDCJWKSURL                     string        `env:"CONTROL_PLANE_OIDC_JWKS_URL"`
	OIDCConnectAddress              string        `env:"CONTROL_PLANE_OIDC_CONNECT_ADDRESS"`
	OIDCTLSServerName               string        `env:"CONTROL_PLANE_OIDC_TLS_SERVER_NAME"`
	OIDCCAFile                      string        `env:"CONTROL_PLANE_OIDC_CA_FILE"`
	OIDCRefreshInterval             time.Duration `env:"CONTROL_PLANE_OIDC_REFRESH_INTERVAL"`
	ReleaseUpdateStatusFile         string        `env:"CONTROL_PLANE_RELEASE_UPDATE_STATUS_FILE"`
	StartupTimeout                  time.Duration `env:"CONTROL_PLANE_STARTUP_TIMEOUT"`
	ReadinessTimeout                time.Duration `env:"CONTROL_PLANE_READINESS_TIMEOUT"`
	ReadinessInterval               time.Duration `env:"CONTROL_PLANE_READINESS_INTERVAL"`
	ShutdownTimeout                 time.Duration `env:"CONTROL_PLANE_SHUTDOWN_TIMEOUT"`
	RelayPollInterval               time.Duration `env:"CONTROL_PLANE_RELAY_POLL_INTERVAL"`
	RelayLeaseDuration              time.Duration `env:"CONTROL_PLANE_RELAY_LEASE_DURATION"`
	RelayPublishTimeout             time.Duration `env:"CONTROL_PLANE_RELAY_PUBLISH_TIMEOUT"`
	RelayFinalizeTimeout            time.Duration `env:"CONTROL_PLANE_RELAY_FINALIZE_TIMEOUT"`
	ProviderCleanupBatchSize        int32         `env:"CONTROL_PLANE_PROVIDER_CREDENTIAL_CLEANUP_BATCH_SIZE"`
	ProviderCleanupPollInterval     time.Duration `env:"CONTROL_PLANE_PROVIDER_CREDENTIAL_CLEANUP_POLL_INTERVAL"`
	ProviderCleanupTimeout          time.Duration `env:"CONTROL_PLANE_PROVIDER_CREDENTIAL_CLEANUP_OPERATION_TIMEOUT"`
}

// loadConfig initializes service defaults, applies the process environment and validates the resulting configuration.
// It returns no usable configuration on failure and does not load dotenv files.
// loadConfig задаёт исходные настройки сервиса, применяет окружение процесса и проверяет результат.
// При ошибке пригодная конфигурация не возвращается; файлы dotenv не загружаются.
func loadConfig() (Config, error) {
	config := Config{
		SkillScannerSocket:    "/run/kodex-skill-scanner/clamd.sock",
		SkillScannerTimeout:   time.Minute,
		ArtifactAntivirusMode: "required",
		GRPCListen:            ":8443", TechnicalListen: ":9090",
		ServerCertificateFile:           "/var/run/secrets/kodex/control-plane/workload-tls/tls.crt",
		ServerPrivateKeyFile:            "/var/run/secrets/kodex/control-plane/workload-tls/tls.key",
		ClientCAFile:                    "/var/run/config/kodex/control-plane/internal-ca/ca.pem",
		PostgresDSNFile:                 "/var/run/secrets/kodex/control-plane/postgres-runtime/dsn",
		PostgresCAFile:                  "/var/run/config/kodex/control-plane/postgres/ca.pem",
		PostgresTLSServerName:           "control-plane-postgresql-rw.kodex-system.svc.cluster.local",
		PostgresMaxConnections:          16,
		ObjectStorageRegion:             "us-east-1",
		ObjectStorageBucket:             "kodex-artifacts",
		SessionArchiveStorageBucket:     "kodex-session-archives",
		ObjectStorageAccessKeyFile:      "/var/run/secrets/kodex/control-plane/object-storage/access-key-id",
		ObjectStorageSecretKeyFile:      "/var/run/secrets/kodex/control-plane/object-storage/secret-access-key",
		ObjectStorageUsePathStyle:       true,
		NATSURL:                         "tls://nats.kodex-system.svc:4222",
		NATSTLSServerName:               "nats.kodex-system.svc.cluster.local",
		NATSCAFile:                      "/var/run/config/kodex/control-plane/nats/ca.pem",
		NATSCertificateFile:             "/var/run/secrets/kodex/control-plane/nats-client/tls.crt",
		NATSPrivateKeyFile:              "/var/run/secrets/kodex/control-plane/nats-client/tls.key",
		NATSCredentialsFile:             "/var/run/secrets/kodex/control-plane/nats/user.creds",
		NATSStream:                      "CONTROL_PLANE",
		NATSReplicas:                    3,
		NATSMaxBytes:                    32 << 30,
		DefaultRuntimeProvider:          "opencode",
		DefaultRuntimeModel:             "gpt-6.1-sol",
		IntegrationCredentialNamespace:  "kodex-system",
		IntegrationCredentialSecretName: "kodex-integration-credentials",
		RuntimeSecretNamespace:          "kodex-runtime",
		RuntimeSecretStagingNamespace:   "kodex-secret-drafts",
		KubernetesAPITimeout:            3 * time.Second,
		SecretBrokerTarget:              providerTarget,
		SecretBrokerTLSServerName:       providerTLSServerName,
		ProviderResolverTarget:          providerAuthorityResolverTarget,
		ProviderResolverTLSServerName:   providerAuthorityResolverSNI,
		ProviderResolverCAFile:          "/var/run/config/kodex/control-plane/internal-ca/ca.pem",
		ProviderApplicationGrantFile:    "/var/run/secrets/kodex/control-plane/application-grant/application-grant.jws",
		ProviderIssuerUID:               29001,
		ProviderIssuerGID:               29000,
		AuthorityVerifierSocket:         authorityclient.VerifierSocketPath,
		AuthorityVerifierUID:            29002, AuthorityVerifierGID: 29000,
		AuthorityPolicyFile:            "/var/run/config/kodex/control-plane/authority/policy.json",
		ProofSignerFile:                "/var/run/secrets/kodex/internal-rpc-authority/proof-signer/private.jwk",
		ProofSignerTrustFile:           "/var/run/config/kodex/internal-rpc-authority/authority-proof-trust/jwks.json",
		AutomationGrantTrustFile:       "/var/run/config/kodex/control-plane/application-grants/automation-scheduler.platform-worker.public.jwk",
		SessionArchiveGrantTrustFile:   "/var/run/config/kodex/control-plane/application-grants/session-archive.platform-worker.public.jwk",
		IntegrationGrantTrustFile:      "/var/run/config/kodex/control-plane/application-grants/integration-gateway.platform-worker.public.jwk",
		InteractionGrantTrustFile:      "",
		RuntimeGrantTrustFile:          "/var/run/config/kodex/control-plane/application-grants/runtime-controller.platform-worker.public.jwk",
		RoleImageBuilderGrantTrustFile: "/var/run/config/kodex/control-plane/application-grants/role-image-builder.platform-worker.public.jwk",
		ImageAdmissionGrantTrustFile:   "/var/run/config/kodex/control-plane/application-grants/image-admission.platform-worker.public.jwk",
		ImagePromotionGrantTrustFile:   "/var/run/config/kodex/control-plane/application-grants/image-promotion.platform-worker.public.jwk",
		SecretBrokerGrantTrustFile:     "/var/run/config/kodex/control-plane/application-grants/secret-broker.platform-worker.public.jwk",
		ControlPlaneGrantTrustFile:     "/var/run/config/kodex/control-plane/application-grants/control-plane.platform-worker.public.jwk",
		LeaseSigningKeyFile:            "/var/run/secrets/kodex/control-plane/lease-signing/key",
		ImageBuildLeaseDuration:        5 * time.Minute,
		ImageAdmissionClaimTTL:         30 * time.Minute,
		ImagePromotionClaimTTL:         15 * time.Minute,
		ImageMaximumAttempts:           3,
		RoleEnvironmentCatalogFile:     "/var/run/config/kodex/control-plane/role-environments/catalog.json",
		OIDCAudience:                   "kodex-control-api", OIDCCAFile: "/var/run/config/kodex/control-plane/oidc/ca.pem",
		OIDCRefreshInterval: 30 * time.Second,
		StartupTimeout:      20 * time.Second, ReadinessTimeout: 2 * time.Second,
		ReadinessInterval: 2 * time.Second, ShutdownTimeout: 10 * time.Second,
		RelayPollInterval: 250 * time.Millisecond, RelayLeaseDuration: 10 * time.Second,
		RelayPublishTimeout: 2 * time.Second, RelayFinalizeTimeout: 2 * time.Second,
		ProviderCleanupBatchSize:    16,
		ProviderCleanupPollInterval: 250 * time.Millisecond,
		ProviderCleanupTimeout:      10 * time.Second,
	}
	if err := env.Parse(&config); err != nil {
		return Config{}, startupFailure(stageParseControlPlaneEnvironment, nil)
	}
	if err := config.validate(); err != nil {
		return Config{}, err
	}
	return config, nil
}

// validate checks fixed RPC and identity boundaries, path syntax, storage/OIDC settings and bounded service budgets.
// In the ordinary RPC profile it also inspects the authority socket directory; other referenced files and remote peers are not probed.
// validate проверяет фиксированные границы RPC и идентичности, синтаксис путей, настройки хранилища/OIDC и бюджеты сервиса.
// В обычном профиле RPC также проверяется каталог сокета полномочий; остальные указанные файлы и удалённые узлы не опрашиваются.
func (config Config) validate() error {
	if path := config.ReleaseUpdateStatusFile; path != "" && (!filepath.IsAbs(path) || filepath.Clean(path) != path || strings.ContainsAny(path, "\x00\r\n")) {
		return errors.New("control-plane release update status file path is invalid")
	}
	if config.KubernetesCaptureSpoolRoot != "" && (!filepath.IsAbs(config.KubernetesCaptureSpoolRoot) || filepath.Clean(config.KubernetesCaptureSpoolRoot) != config.KubernetesCaptureSpoolRoot) {
		return errors.New("control-plane Kubernetes capture spool path is invalid")
	}

	if !validSSHIdentitySetupConfiguration(config) {
		return value.ErrSSHIdentityUploadEndpointInvalid
	}
	mode, valid := oidcverifier.ParseAuthorityMode(config.OIDCAuthorityMode)
	if !valid || mode == oidcverifier.PlatformManagedAuthorityMode &&
		(!filepath.IsAbs(config.OIDCIdentityPolicyFile) || filepath.Clean(config.OIDCIdentityPolicyFile) != config.OIDCIdentityPolicyFile || strings.ContainsAny(config.OIDCIdentityPolicyFile, "\x00\r\n")) ||
		mode == oidcverifier.ClaimsAuthorityMode && config.OIDCIdentityPolicyFile != "" {
		return errors.New("OIDC authority configuration is invalid")
	}
	if config.SSHComposeSigningKeyFile != "" && (!filepath.IsAbs(config.SSHComposeSigningKeyFile) || filepath.Clean(config.SSHComposeSigningKeyFile) != config.SSHComposeSigningKeyFile) {
		return errors.New("SSH Compose signing key path is invalid")
	}
	if config.RPCProfile != "" && config.RPCProfile != "trusted-cluster" {
		return startupFailure(stageControlPlaneRPCProfileIsInvalid, nil)
	}
	if config.ArtifactAntivirusMode != "required" && config.ArtifactAntivirusMode != "disabled" {
		return errors.New("artifact antivirus mode is invalid")
	}
	if !filepath.IsAbs(config.SkillScannerSocket) || filepath.Clean(config.SkillScannerSocket) != config.SkillScannerSocket || strings.ContainsAny(config.SkillScannerSocket, "\x00\n\r") || config.SkillScannerTimeout < time.Second || config.SkillScannerTimeout > time.Minute {
		return startupFailure(stageControlPlaneSkillScannerConfigurationIsInvalid, nil)
	}
	for _, address := range []string{config.GRPCListen, config.TechnicalListen} {
		if _, _, err := net.SplitHostPort(address); err != nil {
			return startupFailure(stageControlPlaneListenAddressIsInvalid, nil)
		}
	}
	for _, path := range []string{config.ServerCertificateFile, config.ServerPrivateKeyFile, config.ClientCAFile, config.PostgresDSNFile, config.PostgresCAFile, config.ObjectStorageAccessKeyFile, config.ObjectStorageSecretKeyFile, config.NATSCAFile, config.NATSCertificateFile, config.NATSPrivateKeyFile, config.NATSCredentialsFile, config.ProviderResolverCAFile, config.ProviderApplicationGrantFile, config.AuthorityVerifierSocket, config.AuthorityPolicyFile, config.ProofSignerFile, config.ProofSignerTrustFile, config.AutomationGrantTrustFile, config.SessionArchiveGrantTrustFile, config.IntegrationGrantTrustFile, config.RuntimeGrantTrustFile, config.RoleImageBuilderGrantTrustFile, config.ImageAdmissionGrantTrustFile, config.ImagePromotionGrantTrustFile, config.SecretBrokerGrantTrustFile, config.ControlPlaneGrantTrustFile, config.LeaseSigningKeyFile, config.RoleEnvironmentCatalogFile, config.OIDCCAFile} {
		if !filepath.IsAbs(path) || filepath.Clean(path) != path {
			return startupFailure(stageControlPlaneFilePathIsInvalid, nil)
		}
	}
	if config.InteractionGrantTrustFile != "" && (!filepath.IsAbs(config.InteractionGrantTrustFile) || filepath.Clean(config.InteractionGrantTrustFile) != config.InteractionGrantTrustFile) {
		return startupFailure(stageControlPlaneInteractionGrantTrustPathIsInvalid, nil)
	}
	if path := config.ArtifactRetentionGrantTrustFile; path != "" && (!filepath.IsAbs(path) || filepath.Clean(path) != path) {
		return startupFailure(stageControlPlaneFilePathIsInvalid, nil)
	}
	if config.EmailGrantTrustFile != "" && (!filepath.IsAbs(config.EmailGrantTrustFile) || filepath.Clean(config.EmailGrantTrustFile) != config.EmailGrantTrustFile) {
		return startupFailure(stageControlPlaneEmailGrantTrustPathIsInvalid, nil)
	}
	if config.EmailConfigurationFile != "" && (!filepath.IsAbs(config.EmailConfigurationFile) || filepath.Clean(config.EmailConfigurationFile) != config.EmailConfigurationFile) {
		return startupFailure(stageControlPlaneEmailConfigurationPathIsInvalid, nil)
	}
	if !validModelProviderInput(config) {
		return errors.New("model provider configuration input is invalid")
	}
	if !validKubernetesOperatorInput(config) {
		return value.ErrKubernetesOperator
	}
	if config.PostgresTLSServerName == "" || net.ParseIP(config.PostgresTLSServerName) != nil ||
		config.NATSTLSServerName == "" || net.ParseIP(config.NATSTLSServerName) != nil || config.NATSURL == "" ||
		config.PostgresMaxConnections < 2 || config.PostgresMaxConnections > 64 ||
		config.NATSStream != "CONTROL_PLANE" || config.NATSReplicas < 1 || config.NATSReplicas > 5 || config.NATSMaxBytes < 256<<20 ||
		config.InstanceID == "" || len(config.InstanceID) > 128 ||
		config.DefaultRuntimeProvider != "opencode" || !validRuntimeIdentifier(config.DefaultRuntimeModel) ||
		!validBootstrapProviderCredentialConfig(config) ||
		config.IntegrationCredentialNamespace != "kodex-system" || config.IntegrationCredentialSecretName != "kodex-integration-credentials" ||
		!validDNSLabel(config.RuntimeSecretNamespace) ||
		!validDNSLabel(config.RuntimeSecretStagingNamespace) || config.RuntimeSecretNamespace == config.RuntimeSecretStagingNamespace ||
		config.KubernetesAPITimeout < 500*time.Millisecond || config.KubernetesAPITimeout > 10*time.Second ||
		!validProviderCredentialBoundary(config) ||
		config.ProviderIssuerUID == 0 || config.ProviderIssuerGID == 0 ||
		!validApplicationProfile(config) || config.ImagePolicyRevision == 0 || !validSHA256(config.ImagePolicySHA256) ||
		config.ImageBuildLeaseDuration < 30*time.Second || config.ImageBuildLeaseDuration > 30*time.Minute ||
		config.ImageAdmissionClaimTTL < time.Minute || config.ImageAdmissionClaimTTL > time.Hour ||
		config.ImagePromotionClaimTTL < time.Minute || config.ImagePromotionClaimTTL > time.Hour ||
		config.ImageMaximumAttempts < 1 || config.ImageMaximumAttempts > 10 ||
		!validImageRepository(config.StagingImageRepository) || !validImageRepository(config.PromotedImageRepository) ||
		!validImageRepository(config.RoleImageInputRepository) || !validImageRepository(config.TrustedRoleBaseRepository) ||
		!validManifestDigest(config.TrustedRoleBaseDigest) || !validPinnedImageReference(config.DefaultRoleImageReference) ||
		!validSHA256(config.RoleImageBuilderSHA256) || !validSHA256(config.RoleImageFrontendSHA256) ||
		!validSHA256(config.RoleImageToolchainSHA256) ||
		config.RoleRuntimeContractRevision == 0 || !validSHA256(config.RoleRuntimeContractSHA256) ||
		config.WorkspaceStorageProfile != "" && config.WorkspaceStorageProfile != runtimecontract.WorkspaceStorageProfile ||
		config.WorkspaceStorageProfile == runtimecontract.WorkspaceStorageProfile && config.RoleRuntimeContractRevision != runtimecontract.WorkspaceStorageRuntimeContractRevision ||
		config.AuthorityVerifierUID == 0 || config.AuthorityVerifierGID == 0 ||
		config.OIDCAudience != "kodex-control-api" || config.OIDCTLSServerName == "" || net.ParseIP(config.OIDCTLSServerName) != nil ||
		config.OIDCRefreshInterval < 10*time.Second || config.OIDCRefreshInterval > time.Minute ||
		config.StartupTimeout < time.Second || config.StartupTimeout > time.Minute ||
		config.ReadinessTimeout < 100*time.Millisecond || config.ReadinessTimeout > 10*time.Second ||
		config.ReadinessInterval < 500*time.Millisecond || config.ReadinessInterval > time.Minute ||
		config.ShutdownTimeout < time.Second || config.ShutdownTimeout > time.Minute ||
		config.RelayPollInterval < 50*time.Millisecond || config.RelayLeaseDuration < time.Second ||
		config.RelayPublishTimeout <= 0 || config.RelayFinalizeTimeout <= 0 || config.RelayPublishTimeout+config.RelayFinalizeTimeout >= config.RelayLeaseDuration ||
		!validProviderCredentialCleanupConfig(config) {
		return startupFailure(stageControlPlaneBoundedConfigurationIsInvalid, nil)
	}
	issuer, issuerErr := url.Parse(config.OIDCIssuer)
	jwks, jwksErr := url.Parse(config.OIDCJWKSURL)
	connectHost, connectPort, connectErr := net.SplitHostPort(config.OIDCConnectAddress)
	if issuerErr != nil || issuer.Scheme != "https" || issuer.Hostname() != config.OIDCTLSServerName || issuer.User != nil || issuer.RawQuery != "" || issuer.Fragment != "" ||
		jwksErr != nil || jwks.Scheme != "https" || jwks.Hostname() != issuer.Hostname() || jwks.User != nil || jwks.RawQuery != "" || jwks.Fragment != "" || jwks.Path == "" ||
		connectErr != nil || connectHost == "" || net.ParseIP(connectHost) != nil || connectPort != "443" {
		return startupFailure(stageControlPlaneOIDCBoundaryIsInvalid, nil)
	}
	if !validObjectStorageBoundary(config) {
		return startupFailure(stageControlPlaneObjectStorageBoundaryIsInvalid, nil)
	}
	if config.RPCProfile != "trusted-cluster" {
		if info, err := os.Lstat(filepath.Dir(config.AuthorityVerifierSocket)); err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return startupFailure(stageControlPlaneAuthoritySocketDirectoryIsInvalid, nil)
		}
	}
	return nil
}

// validBootstrapProviderCredentialConfig permits all bootstrap credential fields to be absent,
// but requires valid name, UID, version and digest metadata when any field is supplied.
// validBootstrapProviderCredentialConfig допускает отсутствие всех полей начальных учётных данных,
// но при наличии любого требует корректных метаданных имени, UID, версии и дайджеста.
func validBootstrapProviderCredentialConfig(config Config) bool {
	if config.DefaultProviderSecretName == "" && config.DefaultProviderSecretUID == "" &&
		config.DefaultProviderSecretVersion == "" && config.DefaultProviderCredentialSHA256 == "" {
		return true
	}
	return validDNSLabel(config.DefaultProviderSecretName) && validUUID(config.DefaultProviderSecretUID) &&
		config.DefaultProviderSecretVersion != "" && len(config.DefaultProviderSecretVersion) <= 128 &&
		validSHA256(config.DefaultProviderCredentialSHA256)
}

// validProviderCredentialCleanupConfig bounds cleanup batch size, polling and operation duration
// without starting a worker or inspecting cleanup state.
// validProviderCredentialCleanupConfig ограничивает размер пакета очистки, период опроса и длительность операции,
// не запуская работника и не проверяя состояние очистки.
func validProviderCredentialCleanupConfig(config Config) bool {
	return config.ProviderCleanupBatchSize >= 1 && config.ProviderCleanupBatchSize <= 16 &&
		config.ProviderCleanupPollInterval >= 50*time.Millisecond &&
		config.ProviderCleanupPollInterval <= time.Minute &&
		config.ProviderCleanupTimeout >= 100*time.Millisecond &&
		config.ProviderCleanupTimeout <= 30*time.Second
}

// validProviderCredentialBoundary checks the exact broker and local authority-resolver endpoints,
// their distinct certificate names and the configured CA relationship, without making connections.
// validProviderCredentialBoundary проверяет точные адреса брокера и локального разрешителя полномочий,
// раздельные имена сертификатов и связь настроенных CA без установления соединений.
func validProviderCredentialBoundary(config Config) bool {
	return config.SecretBrokerTarget == providerTarget &&
		config.SecretBrokerTLSServerName == providerTLSServerName &&
		config.ProviderResolverTarget == providerAuthorityResolverTarget &&
		config.ProviderResolverTLSServerName == providerAuthorityResolverSNI &&
		config.ProviderResolverCAFile == config.ClientCAFile &&
		config.SecretBrokerTarget != config.ProviderResolverTarget &&
		config.SecretBrokerTLSServerName != config.ProviderResolverTLSServerName
}

// validObjectStorageBoundary checks endpoint syntax against the exact opted-in local origin and validates region and both bucket names.
// RU: validObjectStorageBoundary проверяет синтаксис адреса с точным явно включённым локальным исключением, а также регион и имена обоих бакетов.
// The caller supplies the opt-in flag; this predicate neither selects an environment nor performs storage or network access.
// RU: Флаг явного разрешения передаёт вызывающая сторона; этот предикат не выбирает среду и не обращается к хранилищу или сети.
func validObjectStorageBoundary(config Config) bool {
	return objectstorage.ValidEndpoint(config.ObjectStorageEndpoint, objectstorage.EndpointPolicy{
		UsePathStyle:      config.ObjectStorageUsePathStyle,
		AllowPlaintext:    config.ObjectStorageAllowInsecureLocal,
		PlaintextHostname: "seaweedfs-s3.kodex-system.svc.cluster.local", PlaintextPort: "8333",
	}) &&
		validRuntimeIdentifier(config.ObjectStorageRegion) && validDNSLabel(config.ObjectStorageBucket) && validDNSLabel(config.SessionArchiveStorageBucket)
}

// validDNSLabel applies the shared single-label ASCII grammar to configured storage/resource names
// without resolving a host, checking a bucket or granting access to an existing object.
// validDNSLabel применяет общую ASCII-грамматику одной метки к настроенным именам хранилища и ресурсов
// без разрешения узла, проверки бакета или выдачи доступа к существующему объекту.
func validDNSLabel(value string) bool {
	return runtimecontract.ValidDNSLabel(value)
}

// validUUID accepts only the 36-byte lowercase hexadecimal and hyphen layout;
// it does not restrict UUID version, variant or the all-zero value.
// validUUID принимает только 36-байтовую запись со строчными шестнадцатеричными символами и дефисами;
// версия, вариант UUID и полностью нулевое значение не ограничиваются.
func validUUID(value string) bool {
	if len(value) != 36 {
		return false
	}
	for index, character := range value {
		if index == 8 || index == 13 || index == 18 || index == 23 {
			if character != '-' {
				return false
			}
			continue
		}
		if (character < '0' || character > '9') && (character < 'a' || character > 'f') {
			return false
		}
	}
	return true
}

// validSHA256 recognizes exactly 64 lowercase hexadecimal bytes; it checks representation, not file content.
// validSHA256 распознаёт ровно 64 строчных шестнадцатеричных байта; проверяется запись, а не содержимое файла.
func validSHA256(value string) bool {
	return runtimecontract.ValidSHA256Text(value)
}

// validManifestDigest requires the sha256 prefix followed by the exact lowercase digest grammar.
// It neither downloads a manifest nor checks its provenance.
// validManifestDigest требует префикс sha256 и точную строчную запись дайджеста.
// Манифест не загружается, его происхождение не проверяется.
func validManifestDigest(value string) bool {
	return len(value) == 71 && value[:7] == "sha256:" && validSHA256(value[7:])
}

// validImageRepository bounds the repository text, requires a slash and excludes digest separators and whitespace;
// this lexical filter is not a complete OCI reference parser.
// validImageRepository ограничивает длину репозитория, требует косую черту и исключает разделитель дайджеста и пробельные символы;
// этот лексический фильтр не является полным разборщиком ссылок OCI.
func validImageRepository(value string) bool {
	return value != "" && len(value) <= 500 && !strings.ContainsAny(value, "@ \t\r\n") && strings.Contains(value, "/")
}

// validApplicationProfile requires all installation pins together and separates role and application destinations.
// validApplicationProfile требует полного набора привязок установки и разделяет назначения ролей и приложений.
func validApplicationProfile(config Config) bool {
	if config.ApplicationBuilderImage == "" && config.ApplicationStagingRepository == "" && config.ApplicationPromotedRepository == "" && config.ApplicationSignerSHA256 == "" {
		return true
	}
	return validPinnedImageReference(config.ApplicationBuilderImage) &&
		strings.HasPrefix(config.ApplicationBuilderImage, "kodex-image-registry.kodex-system.svc.cluster.local:5000/kodex/application-builder@sha256:") &&
		config.ApplicationStagingRepository == "kodex-image-registry-push.kodex-system.svc.cluster.local:5001/staging/applications" &&
		config.ApplicationPromotedRepository == "kodex-image-registry.kodex-system.svc.cluster.local:5000/kodex/applications" &&
		validSHA256(config.ApplicationSignerSHA256) &&
		config.ApplicationStagingRepository != config.StagingImageRepository && config.ApplicationStagingRepository != config.PromotedImageRepository &&
		config.ApplicationPromotedRepository != config.StagingImageRepository && config.ApplicationPromotedRepository != config.PromotedImageRepository
}

// validPinnedImageReference splits at the last at-sign and checks repository and manifest-digest syntax.
// A matching string does not establish image admission, signature or availability.
// validPinnedImageReference разделяет строку по последному знаку @ и проверяет синтаксис репозитория и дайджеста.
// Соответствие строки не подтверждает допуск образа, подпись или доступность.
func validPinnedImageReference(value string) bool {
	separator := strings.LastIndex(value, "@")
	return separator > 0 && validImageRepository(value[:separator]) && validManifestDigest(value[separator+1:])
}

// validRuntimeIdentifier accepts 1..128 ASCII letters, digits, dots, underscores and hyphens
// for configured runtime names, without resolving a resource or granting access.
// validRuntimeIdentifier принимает от 1 до 128 букв ASCII, цифр, точек, подчёркиваний и дефисов
// в настроенных именах выполнения, не разрешая ресурс и не предоставляя доступ.
func validRuntimeIdentifier(value string) bool {
	if value == "" || len(value) > 128 {
		return false
	}
	for _, character := range value {
		if (character < 'a' || character > 'z') && (character < 'A' || character > 'Z') && (character < '0' || character > '9') && character != '.' && character != '_' && character != '-' {
			return false
		}
	}
	return true
}
