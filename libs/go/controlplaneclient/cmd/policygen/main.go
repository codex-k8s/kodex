// Команда policygen материализует единственную web-first machine policy для
// внутренних RPC. Списки операций импортируются из того же закрытого реестра,
// который используют generated clients.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"sort"
	"strings"

	controlplanev1 "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/libs/go/controlplaneclient"
	"github.com/codex-k8s/kodex/libs/go/internalrpcauth/policydeclaration"
)

// Endpoint constants pin the identities and methods emitted into the machine policy.
// Константы endpoint закрепляют удостоверения и методы создаваемой машинной политики.
const (
	resolverMethod       = "/internalrpcauthority.v1.AuthorityProofResolverService/ResolveAuthorityProof"
	controlPlaneID       = "control-plane"
	controlPlanePeer     = "spiffe://kodex.local/ns/kodex-system/sa/control-plane"
	controlPlaneTLS      = "control-plane.kodex-system.svc.cluster.local"
	controlPlaneAudience = "urn:kodex:internal-rpc:control-plane"
	secretBrokerID       = "secret-broker"
	secretBrokerPeer     = "spiffe://kodex.local/ns/kodex-system/sa/secret-broker"
	secretBrokerTLS      = "secret-broker.kodex-system.svc.cluster.local"
	secretBrokerAudience = "urn:kodex:internal-rpc:secret-broker"
	sttID                = "stt-tts-service"
	sttPeer              = "spiffe://kodex.local/ns/kodex-system/sa/stt-tts-service"
	sttTLS               = "stt-tts-service.kodex-system.svc.cluster.local"
	sttAudience          = "urn:kodex:internal-rpc:stt-tts-service"
	sttTranscribeMethod  = "/stt.v1.SpeechToTextService/Transcribe"
)

// predecessorPolicyRevision preserves the signed source bytes used to admit existing installations.
// predecessorPolicyRevision сохраняет исходные байты подписанной политики для допуска существующих установок.
const predecessorPolicyRevision uint64 = 110

// fileCleanupRepairPolicyRevision identifies the candidate policy that adds the bounded FILE cleanup command.
// fileCleanupRepairPolicyRevision задаёт ревизию проверяемой политики с ограниченной командой очистки FILE.
const fileCleanupRepairPolicyRevision uint64 = 111

// brandingPolicyRevision adds the exact branding methods without changing published predecessor bytes.
// brandingPolicyRevision добавляет точные методы оформления без изменения опубликованных байтов предшественника.
const brandingPolicyRevision uint64 = 112

// personalTelegramPolicyRevision adds only the three project-scoped operations for an owner's destination.
// personalTelegramPolicyRevision добавляет только три проектные операции с собственным адресом.
const personalTelegramPolicyRevision uint64 = 113

// maintenancePolicyRevision adds only the installation administration command.
// maintenancePolicyRevision добавляет только административную команду управления допуском.
const maintenancePolicyRevision uint64 = 114

// operationApprovalPolicyRevision adds only the connection operation approval configuration method.
// operationApprovalPolicyRevision добавляет только метод настройки согласований операций подключения.
const operationApprovalPolicyRevision uint64 = 115

// integrationGitPreviewPolicyRevision adds only the dedicated apply command for integration Git previews.
// integrationGitPreviewPolicyRevision добавляет только команду применения предпросмотра интеграции из Git.
const integrationGitPreviewPolicyRevision uint64 = 116

// runFileReadPreviewPolicyRevision adds only the owner-verified fragment read method.
// runFileReadPreviewPolicyRevision добавляет только чтение проверенного владельцем фрагмента.
const runFileReadPreviewPolicyRevision uint64 = 117

// chatPinsPolicyRevision adds only the authenticated subject's chat preference operations.
// chatPinsPolicyRevision добавляет операции закреплений проверенного субъекта.
const chatPinsPolicyRevision uint64 = 118

// providerModelOffersPolicyRevision introduces owner-scoped model metadata commands.
// providerModelOffersPolicyRevision добавляет проверяемые владельцем команды метаданных моделей.
const providerModelOffersPolicyRevision uint64 = 123

// chatResourceIconsPolicyRevision adds the exact versioned project and workflow icon commands.
// chatResourceIconsPolicyRevision добавляет точные версионные команды иконок проекта и процесса.
const chatResourceIconsPolicyRevision uint64 = 119

// workMessagePolicyRevision adds authenticated work messages and fenced runtime receipts.
// workMessagePolicyRevision добавляет сообщения работы и квитанции среды исполнения.
const workMessagePolicyRevision uint64 = 120

// workMessageNativeAccessPolicyRevision adds exact model and checkpoint inbox authority.
// workMessageNativeAccessPolicyRevision добавляет проверку допуска к модели и очереди сессии.
const workMessageNativeAccessPolicyRevision uint64 = 121

// artifactScanningPolicyRevision introduces only the installation scanner settings update.
// artifactScanningPolicyRevision добавляет только изменение настроек сканера установки.
const artifactScanningPolicyRevision uint64 = 122

// runtimeInspectionPolicyRevision enables the exact diagnostic query and Mattermost notification subscription commands.
// runtimeInspectionPolicyRevision добавляет точное чтение диагностики и команды подписки Mattermost.
const runtimeInspectionPolicyRevision uint64 = 123

// runtimeWebReadPolicyRevision adds one lease-bound owner read for runtime-controller.
// runtimeWebReadPolicyRevision добавляет одно чтение владельца по аренде для runtime-controller.
const runtimeWebReadPolicyRevision uint64 = 124

// providerRouteRegistrationPolicyRevision adds only application request, list and withdrawal rights.
// providerRouteRegistrationPolicyRevision добавляет только прикладные права подачи, чтения и отзыва заявки.
const providerRouteRegistrationPolicyRevision uint64 = 125

// searchServicesPolicyRevision authorizes only search discovery and versioned scaling.
// searchServicesPolicyRevision добавляет только чтение состояния поиска и версионное изменение числа реплик.
const searchServicesPolicyRevision uint64 = 126

// routeDecisionPolicyRevision binds the two user decisions to separate authenticated RPCs.
// routeDecisionPolicyRevision связывает два решения пользователя с разными защищёнными RPC.
const routeDecisionPolicyRevision uint64 = 127

// nodeRetryPolicyRevision permits only the inspection and explicit retry of one coordinator node.
// nodeRetryPolicyRevision разрешает проверку и явный повтор одного узла координатора.
const nodeRetryPolicyRevision uint64 = 133

// workflowPolicyRevision introduces owner-fenced delivery of terminal workflow results.
// workflowPolicyRevision добавляет доставку результатов завершённых процессов с проверкой аренды владельцем.
const workflowPolicyRevision uint64 = 132

// roomsPolicyRevision registers project chats and support views.
// roomsPolicyRevision регистрирует общие беседы и просмотр от имени участника.
const roomsPolicyRevision uint64 = 131

// sharingPolicyRevision registers read-only chat sharing and the author-only audience command.
// sharingPolicyRevision регистрирует чтение общих чатов и управление аудиторией автором.
const sharingPolicyRevision uint64 = 130

// installationAvailabilityPolicyRevision separates deployment preparation from database backups.
// installationAvailabilityPolicyRevision отделяет подготовку служб от резервного копирования.
const installationAvailabilityPolicyRevision uint64 = 129

// installationBackupPolicyRevision isolates the owner confirmation from admission changes.
// installationBackupPolicyRevision отделяет подтверждение владельца от смены допуска.
const installationBackupPolicyRevision uint64 = 128

// document is the versioned policy envelope written as JSON.
// document задаёт версионированную оболочку политики в JSON.
type document struct {
	Version        int    `json:"v"`
	PolicyRevision uint64 `json:"policy_revision"`
	Policy         policy `json:"policy"`
}

// policy holds closed proof-producer and operation-binding registries.
// policy содержит закрытые реестры источников доказательств и привязок операций.
type policy struct {
	AuthorityABIVersion     uint32     `json:"authority_abi_version"`
	TrustDomain             string     `json:"trust_domain"`
	DefaultDecision         string     `json:"default_decision"`
	TokenTTLSeconds         int64      `json:"token_ttl_seconds"`
	AllowedClockSkewSeconds int64      `json:"allowed_clock_skew_seconds"`
	MaxCompactJWSBytes      int        `json:"max_compact_jws_bytes"`
	ProofProducers          []producer `json:"authority_proof_producers"`
	OperationBindings       []binding  `json:"operation_bindings"`
}

// producer keeps the generator's nominal policy record while inheriting the
// common proof-producer field layout; encoding does not authenticate the data.
// producer сохраняет именованную запись генератора с общей формой полей
// производителя доказательств; сериализация не удостоверяет данные.
type producer policydeclaration.ProofProducer

// binding pins one operation to its caller, target, permission, and request profile.
// binding закрепляет операцию за вызывающим субъектом, целью, правом и профилем запроса.
type binding struct {
	OperationID         string               `json:"operation_id"`
	CallerWorkloadID    string               `json:"caller_workload_id"`
	CallerSPIFFEID      string               `json:"caller_spiffe_id"`
	Issuer              string               `json:"issuer"`
	TargetWorkloadID    string               `json:"target_workload_id"`
	TargetSPIFFEID      string               `json:"target_spiffe_id"`
	Audience            string               `json:"audience"`
	FullMethod          string               `json:"full_method"`
	TargetTLSServerName string               `json:"target_tls_server_name"`
	TargetTrustBundleID string               `json:"target_trust_bundle_id"`
	Permission          string               `json:"permission"`
	ProofProducerID     string               `json:"authority_proof_producer_id,omitempty"`
	AuthoritySources    []string             `json:"authority_sources"`
	ProjectRequired     bool                 `json:"project_required"`
	LocalCaller         localPeer            `json:"local_caller"`
	LocalTarget         localPeer            `json:"local_target"`
	RequestProfile      requestProfile       `json:"request_profile"`
	Continuation        *continuationProfile `json:"continuation,omitempty"`
}

// requestProfile defines which request pins must be supplied for an operation.
// requestProfile задаёт обязательные поля привязки запроса для операции.
type requestProfile policydeclaration.RequestProfile

// continuationProfile pins a delegated operation to its parent operation.
// continuationProfile привязывает делегированную операцию к родительской.
type continuationProfile policydeclaration.ContinuationProfile

// localPeer records the expected Unix identity on the local transport.
// localPeer хранит ожидаемую Unix-идентичность локального соединения.
type localPeer policydeclaration.LocalPeer

// profile collects one workload's proof and target binding inputs before emission.
// profile собирает исходные параметры доказательства и цели одной нагрузки.
type profile struct {
	ProducerID, WorkloadID, Credential, CredentialIssuer, CredentialAudience, CredentialTrust  string
	TargetWorkloadID, TargetSPIFFEID, TargetAudience, TargetTLSServerName, TargetTrustBundleID string
	Operations                                                                                 map[string]string
	ProjectRequired                                                                            map[string]struct{}
	AuthoritySources                                                                           []string
	Continuation                                                                               *continuationProfile
}

// main validates generator inputs and writes a deterministically ordered policy.
// main проверяет параметры генератора и записывает детерминированную политику.
func main() {
	output := flag.String("output", "", "path to the resulting authority-policy.json")
	oidcIssuer := flag.String("oidc-issuer", "", "exact OIDC issuer for this installation")
	oidcAudience := flag.String("oidc-audience", "kodex-control-api", "exact Control Center OIDC audience")
	policyRevision := flag.Uint64("policy-revision", nodeRetryPolicyRevision, "version of the authority policy to generate")
	flag.Parse()
	if *output == "" || *oidcIssuer == "" || *oidcAudience == "" {
		fatal("output path, OIDC issuer and audience are required")
	}
	if *policyRevision < predecessorPolicyRevision || *policyRevision > nodeRetryPolicyRevision {
		fatal("unsupported authority policy revision")
	}
	gatewayOperations := controlplaneclient.ControlAPIGatewayOperations()
	interactionOperations := controlplaneclient.InteractionGatewayOperations()
	builderOperations := controlplaneclient.RoleImageBuilderOperations()
	admissionOperations := controlplaneclient.ImageAdmissionOperations()
	promotionOperations := controlplaneclient.ImagePromotionOperations()
	runtimeOperations := controlplaneclient.RuntimeOperations()
	integrationOperations := controlplaneclient.IntegrationGatewayOperations()
	if *policyRevision < nodeRetryPolicyRevision {
		delete(gatewayOperations, "platform.command.runs.node.retry")
		delete(gatewayOperations, "platform.query.runs.node-retry.get")
	}
	if *policyRevision < workflowPolicyRevision {
		for _, operations := range []map[string]string{gatewayOperations, interactionOperations} {
			for operationID := range operations {
				if strings.HasPrefix(operationID, "platform.command.automations.") || strings.HasPrefix(operationID, "platform.query.automations.") || strings.HasPrefix(operationID, "platform.interactions.automations.") {
					delete(operations, operationID)
				}
			}
		}
		for _, operations := range []map[string]string{integrationOperations, runtimeOperations, builderOperations, admissionOperations, promotionOperations} {
			for operationID := range operations {
				if strings.HasPrefix(operationID, "platform.application-releases.") || strings.HasPrefix(operationID, "platform.workspace-git.") {
					delete(operations, operationID)
				}
			}
		}
		delete(integrationOperations, "platform.workflow-deliveries.work.claim")
		delete(integrationOperations, "platform.workflow-deliveries.work.begin")
		delete(integrationOperations, "platform.workflow-deliveries.work.complete")
	}
	if *policyRevision < roomsPolicyRevision {
		delete(gatewayOperations, controlplaneclient.ListChatRoomsOperation)
		delete(gatewayOperations, controlplaneclient.CreateChatRoomOperation)
		delete(gatewayOperations, controlplaneclient.ReadChatRoomOperation)
		delete(gatewayOperations, controlplaneclient.ReplaceChatRoomMembersOperation)
		delete(gatewayOperations, controlplaneclient.SendChatRoomMessageOperation)
		delete(gatewayOperations, controlplaneclient.GetSupportViewOperation)
		delete(gatewayOperations, controlplaneclient.StartSupportViewOperation)
		delete(gatewayOperations, controlplaneclient.StopSupportViewOperation)
	}
	if *policyRevision < sharingPolicyRevision {
		delete(gatewayOperations, controlplaneclient.ListSharedChatsOperation)
		delete(gatewayOperations, controlplaneclient.ReadSharedChatOperation)
		delete(gatewayOperations, controlplaneclient.GetChatShareOperation)
		delete(gatewayOperations, controlplaneclient.ReplaceChatShareOperation)
	}
	if *policyRevision < installationAvailabilityPolicyRevision {
		delete(gatewayOperations, controlplaneclient.RequestInstallationAvailabilityOperation)
	}
	if *policyRevision < installationBackupPolicyRevision {
		delete(gatewayOperations, controlplaneclient.RequestInstallationBackupOperation)
	}
	if *policyRevision < routeDecisionPolicyRevision {
		delete(gatewayOperations, controlplaneclient.ApproveProviderRouteRegistrationOperation)
		delete(gatewayOperations, controlplaneclient.DeclineProviderRouteRegistrationOperation)
	}
	if *policyRevision < searchServicesPolicyRevision {
		delete(gatewayOperations, controlplaneclient.ListSearchServicesOperation)
		delete(gatewayOperations, controlplaneclient.SetSearchServiceOperation)
	}
	if *policyRevision < runtimeInspectionPolicyRevision {
		delete(gatewayOperations, "platform.query.run-model-inputs.get")
		delete(gatewayOperations, "platform.query.mattermost-subscription.get")
		delete(gatewayOperations, "platform.command.mattermost-subscription.configure")
	}
	if *policyRevision < artifactScanningPolicyRevision {
		delete(gatewayOperations, controlplaneclient.SetArtifactScanningOperation)
	}
	if *policyRevision < runtimeWebReadPolicyRevision {
		delete(runtimeOperations, controlplaneclient.AuthorizeRuntimeWebReadOperation)
	}
	if *policyRevision < workMessageNativeAccessPolicyRevision {
		delete(runtimeOperations, controlplaneclient.AuthorizeSessionDeliveriesOperation)
	}
	if *policyRevision < workMessagePolicyRevision {
		delete(gatewayOperations, controlplaneclient.ListWorkMessagesOperation)
		delete(gatewayOperations, controlplaneclient.SendWorkMessageOperation)
		delete(gatewayOperations, controlplaneclient.CancelWorkMessageOperation)
		delete(runtimeOperations, controlplaneclient.ClaimSessionDeliveryOperation)
		delete(runtimeOperations, controlplaneclient.RecordSessionDeliveryOperation)
	}
	if *policyRevision < brandingPolicyRevision {
		delete(gatewayOperations, controlplaneclient.ReadBrandingOperation)
		delete(gatewayOperations, controlplaneclient.UpdateBrandingOperation)
	}
	if *policyRevision < personalTelegramPolicyRevision {
		delete(gatewayOperations, controlplaneclient.ReadPersonalTelegramDestinationOperation)
		delete(gatewayOperations, controlplaneclient.ConfigurePersonalTelegramDestinationOperation)
		delete(gatewayOperations, controlplaneclient.RevokePersonalTelegramDestinationOperation)
	}
	if *policyRevision < maintenancePolicyRevision {
		delete(gatewayOperations, controlplaneclient.SetMaintenanceModeOperation)
	}
	if *policyRevision < operationApprovalPolicyRevision {
		delete(gatewayOperations, controlplaneclient.SetIntegrationOperationApprovalsOperation)
	}
	if *policyRevision < integrationGitPreviewPolicyRevision {
		delete(gatewayOperations, controlplaneclient.ApplyIntegrationGitSourcePreviewOperation)
	}
	if *policyRevision < runFileReadPreviewPolicyRevision {
		delete(gatewayOperations, controlplaneclient.PreviewRunFileReadOperation)
	}
	if *policyRevision < chatResourceIconsPolicyRevision {
		delete(gatewayOperations, controlplaneclient.SetProjectIconOperation)
		delete(gatewayOperations, controlplaneclient.SetWorkflowIconOperation)
	}
	if *policyRevision < chatPinsPolicyRevision {
		delete(gatewayOperations, controlplaneclient.ListChatPinsOperation)
		delete(gatewayOperations, controlplaneclient.ReplaceChatPinsOperation)
	}
	if *policyRevision < providerRouteRegistrationPolicyRevision {
		delete(gatewayOperations, controlplaneclient.ListProviderRouteRegistrationsOperation)
		delete(gatewayOperations, controlplaneclient.SubmitProviderRouteRegistrationOperation)
		delete(gatewayOperations, controlplaneclient.CancelProviderRouteRegistrationOperation)
	}
	if *policyRevision < providerModelOffersPolicyRevision {
		delete(gatewayOperations, controlplaneclient.ListProviderModelOffersOperation)
		delete(gatewayOperations, controlplaneclient.CreateProviderModelOfferOperation)
		delete(gatewayOperations, controlplaneclient.UpdateProviderModelOfferOperation)
	}
	if *policyRevision >= fileCleanupRepairPolicyRevision {
		gatewayOperations[controlplaneclient.KubernetesFileCleanupRepairOperation] = controlplanev1.ManagedKubernetesFileService_RepairManagedKubernetesFileCleanup_FullMethodName
	}
	profiles := []profile{
		{
			ProducerID: "control-plane.oidc", WorkloadID: "control-api-gateway", Credential: "OIDC_BEARER",
			CredentialIssuer: *oidcIssuer, CredentialAudience: *oidcAudience,
			CredentialTrust: "kodex-oidc-signers-g1", Operations: gatewayOperations,
			ProjectRequired: controlplaneclient.ControlAPIGatewayProjectRequiredOperations(), AuthoritySources: []string{"OIDC_SESSION", "DOMAIN_STATE"},
		},
		{
			ProducerID: "control-plane.oidc-stt", WorkloadID: "control-api-gateway", Credential: "OIDC_BEARER",
			CredentialIssuer: *oidcIssuer, CredentialAudience: *oidcAudience, CredentialTrust: "kodex-oidc-signers-g1",
			Operations:       controlplaneclient.STTGatewayOperations(),
			AuthoritySources: []string{"OIDC_SESSION", "DOMAIN_STATE"}, TargetWorkloadID: sttID,
			TargetSPIFFEID: sttPeer, TargetAudience: sttAudience, TargetTLSServerName: sttTLS,
		},
		worker("runtime-controller", "control-plane.runtime-controller", runtimeOperations),
		worker("automation-scheduler", "control-plane.automation", controlplaneclient.AutomationSchedulerOperations()),
		worker("session-archive", "control-plane.session-archive", controlplaneclient.SessionArchiveOperations()),
		worker("artifact-retention", "control-plane.artifact-retention", controlplaneclient.ArtifactRetentionCaptureOperations()),
		worker("integration-gateway", "control-plane.integration-gateway", integrationOperations),
		worker("interaction-gateway", "control-plane.interaction-gateway", interactionOperations),
		worker("email-bridge", "control-plane.email-bridge", controlplaneclient.EmailBridgeOperations()),
		worker("role-image-builder", "control-plane.role-image-builder", builderOperations),
		worker("image-admission", "control-plane.image-admission", admissionOperations),
		// Controller owner reads реализованы только в trusted-cluster. Запись
		// signed producer без protected identity/key delivery не выдаёт права.
		worker("image-promotion", "control-plane.image-promotion", promotionOperations),
		worker("secret-broker", "control-plane.secret-broker", controlplaneclient.SecretBrokerOperations()),
		managedKubernetesBrokerProfile(),
		targetedWorker("integration-gateway", "secret-broker.managed-ssh", controlplaneclient.SSHIdentityBrokerOperations(), secretBrokerID, secretBrokerPeer, secretBrokerAudience, secretBrokerTLS),
		targetedWorker("integration-gateway", "secret-broker.ssh-compose-projection", controlplaneclient.SSHComposeCredentialProjectionOperations(), secretBrokerID, secretBrokerPeer, secretBrokerAudience, secretBrokerTLS),
		targetedWorker(
			controlPlaneID,
			"secret-broker.provider-credential-materializer",
			controlplaneclient.ProviderCredentialMaterializerOperations(),
			secretBrokerID,
			secretBrokerPeer,
			secretBrokerAudience,
			secretBrokerTLS,
		),
		delegatedTargetedWorker(
			"runtime-controller",
			"secret-broker.runtime-credential-projection",
			controlplaneclient.RuntimeCredentialProjectionOperations(),
			secretBrokerID,
			secretBrokerPeer,
			secretBrokerAudience,
			secretBrokerTLS,
		),
		continuationWorker("control-plane.stt-policy", controlplaneclient.STTPolicyProjectionOperations(), controlPlaneID, controlPlanePeer, controlPlaneAudience, controlPlaneTLS),
		continuationWorker("secret-broker.stt-credential", controlplaneclient.STTCredentialProjectionOperations(), secretBrokerID, secretBrokerPeer, secretBrokerAudience, secretBrokerTLS),
	}
	profiles = append(profiles, profile{
		ProducerID: "control-plane.oidc-secret-draft", WorkloadID: "control-api-gateway", Credential: "OIDC_BEARER",
		CredentialIssuer: *oidcIssuer, CredentialAudience: *oidcAudience, CredentialTrust: "kodex-oidc-signers-g1",
		Operations: controlplaneclient.SecretDraftGatewayOperations(), AuthoritySources: []string{"OIDC_SESSION", "DOMAIN_STATE"},
		TargetWorkloadID: secretBrokerID, TargetSPIFFEID: secretBrokerPeer, TargetAudience: secretBrokerAudience, TargetTLSServerName: secretBrokerTLS,
	})
	value := document{Version: 1, PolicyRevision: *policyRevision, Policy: policy{
		AuthorityABIVersion: 2,
		TrustDomain:         "kodex.local", DefaultDecision: "DENY", TokenTTLSeconds: 30,
		AllowedClockSkewSeconds: 5, MaxCompactJWSBytes: 8192,
	}}
	for _, item := range profiles {
		peer := workloadSPIFFE(item.WorkloadID)
		targetWorkloadID := item.TargetWorkloadID
		if targetWorkloadID == "" {
			targetWorkloadID = controlPlaneID
		}
		targetSPIFFEID := item.TargetSPIFFEID
		if targetSPIFFEID == "" {
			targetSPIFFEID = controlPlanePeer
		}
		targetAudience := item.TargetAudience
		if targetAudience == "" {
			targetAudience = controlPlaneAudience
		}
		targetTLSServerName := item.TargetTLSServerName
		if targetTLSServerName == "" {
			targetTLSServerName = controlPlaneTLS
		}
		targetTrustBundleID := item.TargetTrustBundleID
		if targetTrustBundleID == "" {
			targetTrustBundleID = "kodex-internal-ca-g1"
		}
		operations := sortedKeys(item.Operations)
		if item.Continuation == nil {
			value.Policy.ProofProducers = append(value.Policy.ProofProducers, producer{
				ProducerID: item.ProducerID, CallerWorkloadID: item.WorkloadID, CallerSPIFFEID: peer,
				OwnerWorkloadID: controlPlaneID, OwnerSPIFFEID: controlPlanePeer, FullMethod: resolverMethod,
				TLSServerName: controlPlaneTLS, TransportTrustBundleID: "kodex-internal-ca-g1",
				ApplicationCredential: item.Credential, ApplicationCredentialMetadata: "authorization",
				ApplicationCredentialIssuer: item.CredentialIssuer, ApplicationCredentialAudience: item.CredentialAudience,
				ApplicationCredentialTrustBundleID: item.CredentialTrust,
				AuthorityProofIssuer:               controlPlanePeer,
				AuthorityProofAudience:             "urn:kodex:internal-rpc-authority-issuer:" + item.WorkloadID,
				AuthorityProofTrustBundleID:        "control-plane-authority-proof-g1", AuthorityProofMaxAgeSeconds: 15,
				DeadlineMilliseconds: 2000, MaxAttempts: 2, RetryableGRPCCodes: []string{"UNAVAILABLE", "DEADLINE_EXCEEDED"},
				IdempotencyScope: "credential-subject-digest+caller-workload+operation+idempotency-key",
				AuthoritySources: item.AuthoritySources, AllowedOperationIDs: operations,
				ServerResolvedFields: []string{"actor", "tenant", "project", "ownership", "provenance"},
			})
		}
		for _, operationID := range operations {
			_, projectRequired := item.ProjectRequired[operationID]
			proofProducerID := item.ProducerID
			if item.Continuation != nil {
				proofProducerID = ""
			}
			value.Policy.OperationBindings = append(value.Policy.OperationBindings, binding{
				OperationID: operationID, CallerWorkloadID: item.WorkloadID, CallerSPIFFEID: peer, Issuer: peer,
				TargetWorkloadID: targetWorkloadID, TargetSPIFFEID: targetSPIFFEID, Audience: targetAudience,
				FullMethod: item.Operations[operationID], TargetTLSServerName: targetTLSServerName,
				TargetTrustBundleID: targetTrustBundleID, Permission: permissionForOperation(operationID),
				ProofProducerID: proofProducerID, AuthoritySources: item.AuthoritySources, ProjectRequired: projectRequired,
				LocalCaller:    localPeer{UID: 10001, PrimaryGID: 10001, SharedFSGID: 29000},
				LocalTarget:    localPeer{UID: 10001, PrimaryGID: 10001, SharedFSGID: 29000},
				RequestProfile: operationRequestProfile(operationID, item.Operations[operationID]),
				Continuation:   item.Continuation,
			})
		}
	}
	sort.Slice(value.Policy.ProofProducers, func(left, right int) bool {
		return value.Policy.ProofProducers[left].ProducerID < value.Policy.ProofProducers[right].ProducerID
	})
	sort.Slice(value.Policy.OperationBindings, func(left, right int) bool {
		return value.Policy.OperationBindings[left].OperationID < value.Policy.OperationBindings[right].OperationID
	})
	// Keep the published predecessors byte-exact. The current policy shares a ConfigMap with the target registry.
	// Сохраняем точные байты предшественников. Текущая политика размещена в одной ConfigMap с реестром получателей.
	encode := json.Marshal
	if value.PolicyRevision < nodeRetryPolicyRevision {
		encode = func(v any) ([]byte, error) { return json.MarshalIndent(v, "", "  ") }
	}
	raw, err := encode(value)
	if err != nil {
		fatal("encode policy: %v", err)
	}
	raw = append(raw, '\n')
	if err := os.WriteFile(*output, raw, 0o600); err != nil {
		fatal("write policy: %v", err)
	}
}

// continuationWorker binds STT continuation operations to their signed parent.
// continuationWorker связывает продолжение STT с подписанной родительской операцией.
func continuationWorker(producerID string, operations map[string]string, targetID, targetPeer, targetAudience, targetTLS string) profile {
	result := targetedWorker(sttID, producerID, operations, targetID, targetPeer, targetAudience, targetTLS)
	result.AuthoritySources = []string{"DOMAIN_STATE", "OIDC_SESSION", "RUNTIME_EXECUTION"}
	result.ProjectRequired = map[string]struct{}{}
	result.Continuation = &continuationProfile{ParentOperationID: "platform.stt.transcribe", ParentFullMethod: sttTranscribeMethod}
	return result
}

// requiredProjects marks every supplied operation as requiring a project reference.
// requiredProjects отмечает каждую операцию как требующую ссылку на проект.
func requiredProjects(operations map[string]string) map[string]struct{} {
	result := make(map[string]struct{}, len(operations))
	for operation := range operations {
		result[operation] = struct{}{}
	}
	return result
}

// operationRequestProfile selects exact pin requirements before generic fallback rules.
// operationRequestProfile выбирает точные требования привязки перед общими правилами.
func operationRequestProfile(operationID, fullMethod string) requestProfile {
	if result, ok := managedKubernetesRequestProfile(operationID); ok {
		return result
	}
	switch operationID {
	case controlplaneclient.ListSearchServicesOperation, controlplaneclient.ListProviderRouteRegistrationsOperation:
		return requestProfile{Mode: "UNARY_PROTO_SHA256", Resource: "FORBIDDEN", Version: "FORBIDDEN", Attempt: "FORBIDDEN", Idempotency: "FORBIDDEN"}
	case controlplaneclient.SubmitProviderRouteRegistrationOperation:
		return requestProfile{Mode: "UNARY_PROTO_SHA256", Resource: "FORBIDDEN", Version: "FORBIDDEN", Attempt: "FORBIDDEN", Idempotency: "REQUIRED"}
	case controlplaneclient.CancelProviderRouteRegistrationOperation, controlplaneclient.ApproveProviderRouteRegistrationOperation, controlplaneclient.DeclineProviderRouteRegistrationOperation:
		return requestProfile{Mode: "UNARY_PROTO_SHA256", Resource: "REQUIRED", Version: "REQUIRED", Attempt: "FORBIDDEN", Idempotency: "REQUIRED"}
	case controlplaneclient.ListProviderModelOffersOperation:
		return requestProfile{Mode: "UNARY_PROTO_SHA256", Resource: "REQUIRED", Version: "FORBIDDEN", Attempt: "FORBIDDEN", Idempotency: "FORBIDDEN"}
	case controlplaneclient.CreateProviderModelOfferOperation:
		return requestProfile{Mode: "UNARY_PROTO_SHA256", Resource: "REQUIRED", Version: "FORBIDDEN", Attempt: "FORBIDDEN", Idempotency: "REQUIRED"}
	case controlplaneclient.UpdateProviderModelOfferOperation:
		return requestProfile{Mode: "UNARY_PROTO_SHA256", Resource: "REQUIRED", Version: "REQUIRED", Attempt: "FORBIDDEN", Idempotency: "REQUIRED"}
	case "platform.query.run-model-inputs.get", controlplaneclient.ListWorkMessagesOperation, controlplaneclient.ClaimSessionDeliveryOperation,
		controlplaneclient.RecordSessionDeliveryOperation, controlplaneclient.AuthorizeSessionDeliveriesOperation,
		controlplaneclient.AuthorizeRuntimeWebReadOperation:
		return requestProfile{Mode: "UNARY_PROTO_SHA256", Resource: "REQUIRED", Version: "FORBIDDEN", Attempt: "FORBIDDEN", Idempotency: "FORBIDDEN"}
	case controlplaneclient.SendWorkMessageOperation:
		return requestProfile{Mode: "UNARY_PROTO_SHA256", Resource: "REQUIRED", Version: "FORBIDDEN", Attempt: "FORBIDDEN", Idempotency: "REQUIRED"}
	case controlplaneclient.CancelWorkMessageOperation:
		return requestProfile{Mode: "UNARY_PROTO_SHA256", Resource: "REQUIRED", Version: "REQUIRED", Attempt: "FORBIDDEN", Idempotency: "REQUIRED"}
	case controlplaneclient.SetProjectIconOperation, controlplaneclient.SetWorkflowIconOperation:
		return requestProfile{Mode: "UNARY_PROTO_SHA256", Resource: "REQUIRED", Version: "REQUIRED", Attempt: "FORBIDDEN", Idempotency: "REQUIRED"}
	case controlplaneclient.ListChatRoomsOperation, controlplaneclient.ReadChatRoomOperation, controlplaneclient.GetSupportViewOperation, controlplaneclient.ReadBrandingOperation, controlplaneclient.ListChatPinsOperation, controlplaneclient.ListSharedChatsOperation, controlplaneclient.ReadSharedChatOperation, controlplaneclient.GetChatShareOperation:
		return requestProfile{Mode: "UNARY_PROTO_SHA256", Resource: "FORBIDDEN", Version: "FORBIDDEN", Attempt: "FORBIDDEN", Idempotency: "FORBIDDEN"}
	case controlplaneclient.CreateChatRoomOperation, controlplaneclient.ReplaceChatRoomMembersOperation, controlplaneclient.SendChatRoomMessageOperation, controlplaneclient.StartSupportViewOperation, controlplaneclient.StopSupportViewOperation, controlplaneclient.ReplaceChatShareOperation, controlplaneclient.RequestInstallationAvailabilityOperation, controlplaneclient.RequestInstallationBackupOperation, controlplaneclient.UpdateBrandingOperation, controlplaneclient.SetMaintenanceModeOperation, controlplaneclient.ReplaceChatPinsOperation,
		controlplaneclient.SetSearchServiceOperation, controlplaneclient.SetArtifactScanningOperation:
		return requestProfile{Mode: "UNARY_PROTO_SHA256", Resource: "FORBIDDEN", Version: "REQUIRED", Attempt: "FORBIDDEN", Idempotency: "REQUIRED"}
	case "platform.integrations.ssh.setup.begin", "platform.integrations.ssh.setup.get", "platform.integrations.ssh.setup.cancel",
		"platform.runtime.ssh.setup.resolve", "platform.runtime.ssh.setup.claim", "platform.runtime.ssh.setup.complete",
		"platform.runtime.ssh.health.begin", "platform.runtime.ssh.health.complete",
		"platform.runtime.ssh.execution.begin", "platform.runtime.ssh.execution.complete", "platform.runtime.ssh.execution.get",
		"platform.runtime.ssh.invocation.read", "ssh.health.probe", "ssh.execute", "ssh.reconcile":
		// The complete request digest binds nested OCC, idempotency and claim fields.
		// Хеш полного запроса закрепляет вложенные OCC, ключ идемпотентности и claim.
		return requestProfile{Mode: "UNARY_PROTO_SHA256", Resource: "FORBIDDEN", Version: "FORBIDDEN", Attempt: "FORBIDDEN", Idempotency: "FORBIDDEN"}
	case "platform.email-mailboxes.mine.list", "platform.email-mailboxes.receipts.read":
		// Receipt selectors are read-only and remain inside the canonical request digest; they cannot create or retry an effect.
		// Read-only selectors квитанции остаются внутри canonical digest запроса; они не создают и не повторяют эффект.
		return requestProfile{Mode: "UNARY_PROTO_SHA256", Resource: "FORBIDDEN", Version: "FORBIDDEN", Attempt: "FORBIDDEN", Idempotency: "FORBIDDEN"}
	case "platform.email-mailboxes.mine.create":
		// The owner assigns a fresh Connection; no caller-provided existing resource or version is accepted.
		// Владелец назначает новый Connection; caller не задаёт существующий ресурс либо его версию.
		return requestProfile{Mode: "UNARY_PROTO_SHA256", Resource: "FORBIDDEN", Version: "FORBIDDEN", Attempt: "FORBIDDEN", Idempotency: "REQUIRED"}
	case "platform.email-mailboxes.ownership.read":
		return requestProfile{Mode: "UNARY_PROTO_SHA256", Resource: "REQUIRED", Version: "FORBIDDEN", Attempt: "FORBIDDEN", Idempotency: "FORBIDDEN"}
	case "platform.email-mailboxes.ownership.configure", "platform.email-mailboxes.ownership.revoke":
		return requestProfile{Mode: "UNARY_PROTO_SHA256", Resource: "REQUIRED", Version: "REQUIRED", Attempt: "FORBIDDEN", Idempotency: "REQUIRED"}
	case "platform.query.mattermost-subscription.get", "platform.query.telegram-subscription.get", "platform.query.interaction-deliveries.list", "platform.interactions.deliveries.begin",
		controlplaneclient.ReadPersonalTelegramDestinationOperation:
		return requestProfile{Mode: "UNARY_PROTO_SHA256", Resource: "FORBIDDEN", Version: "FORBIDDEN", Attempt: "FORBIDDEN", Idempotency: "FORBIDDEN"}
	case "platform.command.mattermost-subscription.configure", "platform.command.telegram-subscription.configure", controlplaneclient.ConfigurePersonalTelegramDestinationOperation,
		controlplaneclient.RevokePersonalTelegramDestinationOperation:
		// First creation and OCC updates share one owner command; the complete nested proposal/version is pinned by the canonical Proto digest.
		// Первое создание и OCC updates используют одну owner команду; полные nested proposal/version закреплены canonical Proto digest.
		return requestProfile{Mode: "UNARY_PROTO_SHA256", Resource: "FORBIDDEN", Version: "FORBIDDEN", Attempt: "FORBIDDEN", Idempotency: "REQUIRED"}
	case "platform.personal-integrations.list", "platform.integration-approval-consents.list":
		return requestProfile{Mode: "UNARY_PROTO_SHA256", Resource: "FORBIDDEN", Version: "FORBIDDEN", Attempt: "FORBIDDEN", Idempotency: "FORBIDDEN"}
	case "platform.personal-integration-tests.claim", "platform.personal-integration-tests.begin", "platform.personal-integration-calls.begin":
		return requestProfile{Mode: "UNARY_PROTO_SHA256", Resource: "FORBIDDEN", Version: "FORBIDDEN", Attempt: "FORBIDDEN", Idempotency: "FORBIDDEN"}
	case "platform.personal-integration-tests.complete":
		return requestProfile{Mode: "UNARY_PROTO_SHA256", Resource: "FORBIDDEN", Version: "FORBIDDEN", Attempt: "FORBIDDEN", Idempotency: "REQUIRED"}
	case "platform.personal-integrations.get":
		return requestProfile{Mode: "UNARY_PROTO_SHA256", Resource: "REQUIRED", Version: "FORBIDDEN", Attempt: "FORBIDDEN", Idempotency: "FORBIDDEN"}
	case "platform.personal-integrations.create":
		return requestProfile{Mode: "UNARY_PROTO_SHA256", Resource: "REQUIRED", Version: "FORBIDDEN", Attempt: "FORBIDDEN", Idempotency: "REQUIRED"}
	case "platform.integration-approval-consents.revoke", "platform.personal-integrations.configure", "platform.personal-integrations.revoke", "platform.personal-integrations.test", "platform.integrations.credential-policy.set",
		controlplaneclient.SetIntegrationOperationApprovalsOperation:
		return requestProfile{Mode: "UNARY_PROTO_SHA256", Resource: "REQUIRED", Version: "REQUIRED", Attempt: "FORBIDDEN", Idempotency: "REQUIRED"}
	}
	// Полный nested execution/catalog pin покрывается canonical Proto digest.
	// Отдельные resource/version/attempt headers здесь не назначают полномочия.
	switch operationID {
	case "platform.oidc.session.resolve", "platform.oidc.session.closure.get", "platform.oidc.session.revoke":
		return requestProfile{Mode: "UNARY_PROTO_SHA256", Resource: "FORBIDDEN", Version: "FORBIDDEN", Attempt: "FORBIDDEN", Idempotency: "FORBIDDEN"}
	case "platform.workspace-volumes.tasks.claim", "platform.workspace-volumes.tasks.complete", "platform.workspace-volumes.tasks.fail":
		// Receipt key is explicit; exact task/attempt pins remain inside the canonical request digest.
		// Receipt key задан явно; точные task/attempt pins остаются внутри canonical request digest.
		return requestProfile{Mode: "UNARY_PROTO_SHA256", Resource: "FORBIDDEN", Version: "FORBIDDEN", Attempt: "FORBIDDEN", Idempotency: "REQUIRED"}
	case "platform.workspace-volumes.tasks.renew":
		// Renewal only checks the existing lease; no new attempt or receipt is assigned.
		// Продление проверяет существующий lease; новая attempt или receipt не назначается.
		return requestProfile{Mode: "UNARY_PROTO_SHA256", Resource: "FORBIDDEN", Version: "FORBIDDEN", Attempt: "FORBIDDEN", Idempotency: "FORBIDDEN"}
	case "platform.provider-accounts.credential.renew", "platform.provider-accounts.credential.renewal.observe", "platform.provider-accounts.credential.renewal.authorize", "platform.provider-accounts.credential.renewal.validate", "platform.provider-accounts.credential.renewal.work.check":
		// Все pins вложены в binding и закреплены digest; authority выдаёт owner task.
		return requestProfile{Mode: "UNARY_PROTO_SHA256", Resource: "FORBIDDEN", Version: "FORBIDDEN", Attempt: "FORBIDDEN", Idempotency: "FORBIDDEN"}
	case "platform.query.artifact-revisions.list", "platform.query.artifact-revisions.get":
		// Exact Artifact и revision locator покрываются запросом; head OCC
		// не подменяет immutable revision pin исторического чтения.
		return requestProfile{Mode: "UNARY_PROTO_SHA256", Resource: "REQUIRED", Version: "FORBIDDEN", Attempt: "FORBIDDEN", Idempotency: "FORBIDDEN"}
	case "platform.query.organization.role-images.vulnerability-report.get", "platform.query.role-images.vulnerability-report.get":
		// Полный report locator и filters закреплены canonical Proto; scope назначает owner.
		return requestProfile{Mode: "UNARY_PROTO_SHA256", Resource: "REQUIRED", Version: "FORBIDDEN", Attempt: "FORBIDDEN", Idempotency: "FORBIDDEN"}
	case "platform.command.organization.role-images.risk.decide", "platform.command.role-images.risk.decide":
		// Human admin authority проверяется owner до OCC/replay; project header не заменяет её.
		return requestProfile{Mode: "UNARY_PROTO_SHA256", Resource: "REQUIRED", Version: "REQUIRED", Attempt: "FORBIDDEN", Idempotency: "REQUIRED"}
	case "platform.role-images.admission.fail", "platform.role-images.admission.expire", "platform.role-images.admission.terminal.get", "platform.role-images.admission.recovery-terminal.get", "platform.role-images.supply-work.get":
		// Полный exact claim tuple и OCC охватывает canonical Proto digest; authority назначает owner.
		return requestProfile{Mode: "UNARY_PROTO_SHA256", Resource: "FORBIDDEN", Version: "FORBIDDEN", Attempt: "FORBIDDEN", Idempotency: "FORBIDDEN"}
	case "platform.query.integration-grant-candidates.connections.list", "platform.query.integration-grant-candidates.projects.list", "platform.query.integration-grant-candidates.recipients.list", "platform.query.integration-grant-candidates.capabilities.list", "platform.query.system-assistant.integration-grant-candidates.get", "platform.query.project-assistant.integration-grant-candidates.get":
		return requestProfile{Mode: "UNARY_PROTO_SHA256", Resource: "FORBIDDEN", Version: "FORBIDDEN", Attempt: "FORBIDDEN", Idempotency: "FORBIDDEN"}
	case "platform.runtime.files.search", "platform.runtime.files.metadata", "platform.runtime.files.preview", "platform.runtime.files.manifest", "platform.runtime.execution.artifact.stream", "platform.runtime.assistant.resources.search":
		return requestProfile{Mode: "UNARY_PROTO_SHA256", Resource: "FORBIDDEN", Version: "FORBIDDEN", Attempt: "FORBIDDEN", Idempotency: "FORBIDDEN"}
	}
	mode := "UNARY_PROTO_SHA256"
	if operationID == "platform.command.system-assistant.integration-grants.change" {
		return requestProfile{Mode: mode, Resource: "FORBIDDEN", Version: "REQUIRED", Attempt: "FORBIDDEN", Idempotency: "REQUIRED"}
	}
	if operationID == "platform.query.provider-accounts.blockers.list" {
		return requestProfile{Mode: mode, Resource: "REQUIRED", Version: "FORBIDDEN", Attempt: "FORBIDDEN", Idempotency: "FORBIDDEN"}
	}
	if operationID == "platform.command.provider-accounts.queued-work.cancel" || operationID == "platform.command.provider-accounts.concurrency.set" {
		return requestProfile{Mode: mode, Resource: "REQUIRED", Version: "REQUIRED", Attempt: "FORBIDDEN", Idempotency: "REQUIRED"}
	}
	if strings.HasPrefix(operationID, "platform.application-releases.") || strings.HasPrefix(operationID, "platform.workspace-git.") {
		idempotency := "FORBIDDEN"
		switch operationID {
		case "platform.workspace-git.fetch.stage", "platform.workspace-git.push.stage",
			"platform.application-releases.source.register", "platform.application-releases.build.complete",
			"platform.application-releases.admission.complete", "platform.application-releases.promotion.authorize",
			"platform.application-releases.promotion.complete":
			idempotency = "REQUIRED"
		}
		return requestProfile{Mode: mode, Resource: "FORBIDDEN", Version: "FORBIDDEN", Attempt: "FORBIDDEN", Idempotency: idempotency}
	}
	if operationID == "platform.workflow-deliveries.work.complete" {
		return requestProfile{Mode: mode, Resource: "FORBIDDEN", Version: "FORBIDDEN", Attempt: "FORBIDDEN", Idempotency: "REQUIRED"}
	}
	if strings.HasPrefix(operationID, "platform.workflow-deliveries.work.") || strings.HasPrefix(operationID, "platform.repository-bundles.") || strings.HasPrefix(operationID, "platform.runtime-secret-drafts.") || strings.HasPrefix(operationID, "platform.configuration-sources.work.") || strings.HasPrefix(operationID, "platform.configuration-writebacks.work.") {
		return requestProfile{Mode: mode, Resource: "FORBIDDEN", Version: "FORBIDDEN", Attempt: "FORBIDDEN", Idempotency: "FORBIDDEN"}
	}
	if operationID == "platform.command.runtime-secret-drafts.save" || operationID == "platform.command.organization.runtime-secret-drafts.create" || operationID == "platform.command.organization.runtime-environment-drafts.create" {
		return requestProfile{Mode: mode, Resource: "FORBIDDEN", Version: "FORBIDDEN", Attempt: "FORBIDDEN", Idempotency: "REQUIRED"}
	}
	if fullMethod == sttTranscribeMethod || strings.Contains(fullMethod, "/Upload") || strings.Contains(fullMethod, "/DownloadArtifact") {
		mode = "STREAM_SESSION"
	}
	required := func(value bool) string {
		if value {
			return "REQUIRED"
		}
		return "FORBIDDEN"
	}
	switch operationID {
	case "platform.organization.role-images.recipes.list", "platform.query.organization.runtime-secrets.list":
		return requestProfile{Mode: mode, Resource: "FORBIDDEN", Version: "FORBIDDEN", Attempt: "FORBIDDEN", Idempotency: "FORBIDDEN"}
	case "platform.organization.role-images.recipes.get", "platform.organization.role-images.recipe-revisions.list":
		return requestProfile{Mode: mode, Resource: "REQUIRED", Version: "FORBIDDEN", Attempt: "FORBIDDEN", Idempotency: "FORBIDDEN"}
	case "platform.organization.role-images.recipes.manage":
		return requestProfile{Mode: mode, Resource: "FORBIDDEN", Version: "FORBIDDEN", Attempt: "FORBIDDEN", Idempotency: "REQUIRED"}
	case "platform.command.organization.role-images.promote":
		return requestProfile{Mode: mode, Resource: "REQUIRED", Version: "REQUIRED", Attempt: "FORBIDDEN", Idempotency: "REQUIRED"}
	case "platform.assistant.project.create":
		return requestProfile{Mode: mode, Resource: "REQUIRED", Version: "FORBIDDEN", Attempt: "FORBIDDEN", Idempotency: "REQUIRED"}
	case "platform.assistant.project.get":
		return requestProfile{Mode: mode, Resource: "REQUIRED", Version: "FORBIDDEN", Attempt: "FORBIDDEN", Idempotency: "FORBIDDEN"}
	case "platform.assistant.conversations.archive", "platform.assistant.conversations.restore", "platform.assistant.conversations.purge":
		return requestProfile{Mode: mode, Resource: "REQUIRED", Version: "REQUIRED", Attempt: "FORBIDDEN", Idempotency: "REQUIRED"}
	case "platform.assistant.conversations.project.move":
		return requestProfile{Mode: mode, Resource: "REQUIRED", Version: "FORBIDDEN", Attempt: "FORBIDDEN", Idempotency: "FORBIDDEN"}
	case "platform.command.projects.trash", "platform.command.projects.restore", "platform.command.projects.purge", "platform.command.projects.purge-recovery.resolve":
		return requestProfile{Mode: mode, Resource: "REQUIRED", Version: "REQUIRED", Attempt: "FORBIDDEN", Idempotency: "REQUIRED"}
	case "platform.query.projects.purge-recovery.get":
		return requestProfile{Mode: mode, Resource: "REQUIRED", Version: "FORBIDDEN", Attempt: "FORBIDDEN", Idempotency: "FORBIDDEN"}
	case "platform.command.environment-draft-impact.prepare", "platform.command.instructions-impact.prepare", "platform.command.prompt-template-impact.prepare":
		return requestProfile{Mode: mode, Resource: "REQUIRED", Version: "REQUIRED", Attempt: "FORBIDDEN", Idempotency: "REQUIRED"}
	case "platform.query.artifact-binding-targets.list", "platform.query.run-attachment-eligibility.get":
		return requestProfile{Mode: mode, Resource: "REQUIRED", Version: "FORBIDDEN", Attempt: "FORBIDDEN", Idempotency: "FORBIDDEN"}
	case "platform.query.configuration-writebacks.get", "platform.query.configuration-writebacks.list":
		return requestProfile{Mode: mode, Resource: "REQUIRED", Version: "FORBIDDEN", Attempt: "FORBIDDEN", Idempotency: "FORBIDDEN"}
	case "platform.command.role-image-writebacks.prepare", "platform.command.integration-definition-writebacks.prepare", "platform.command.configuration-writebacks.approve", "platform.command.configuration-writebacks.reject", "platform.command.configuration-writebacks.cancel":
		return requestProfile{Mode: mode, Resource: "REQUIRED", Version: "REQUIRED", Attempt: "FORBIDDEN", Idempotency: "REQUIRED"}
	case "platform.query.config-overlays.revisions.list", "platform.query.config-overlays.revisions.get":
		return requestProfile{Mode: mode, Resource: "REQUIRED", Version: "FORBIDDEN", Attempt: "FORBIDDEN", Idempotency: "FORBIDDEN"}
	case "platform.command.role-image-sources.configure", "platform.command.role-image-sources.refresh", "platform.command.integration-definition-sources.configure", "platform.command.integration-definition-sources.refresh",
		controlplaneclient.ApplyIntegrationGitSourcePreviewOperation:
		return requestProfile{Mode: mode, Resource: "REQUIRED", Version: "REQUIRED", Attempt: "FORBIDDEN", Idempotency: "REQUIRED"}
	case "platform.provider-accounts.model-catalog.observe", "platform.stt.model-catalog.get", "platform.email.configuration.report",
		"platform.query.email-mailbox.configurations.list", "platform.query.email-mailbox.configurations.preview", "platform.query.email-mailbox.credentials.list":
		return requestProfile{Mode: mode, Resource: "FORBIDDEN", Version: "FORBIDDEN", Attempt: "FORBIDDEN", Idempotency: "FORBIDDEN"}
	case "platform.query.email-mailbox.configurations.get", "platform.query.email-mailbox.credential-receipts.get":
		return requestProfile{Mode: mode, Resource: "REQUIRED", Version: "FORBIDDEN", Attempt: "FORBIDDEN", Idempotency: "FORBIDDEN"}
	case "platform.command.email-mailbox.drafts.create":
		return requestProfile{Mode: mode, Resource: "FORBIDDEN", Version: "FORBIDDEN", Attempt: "FORBIDDEN", Idempotency: "REQUIRED"}
	case "platform.command.email-mailbox.drafts.save", "platform.command.email-mailbox.drafts.validate", "platform.command.email-mailbox.drafts.publish", "platform.command.email-mailbox.drafts.discard",
		"platform.command.email-mailbox.configurations.bind", "platform.command.email-mailbox.configurations.unbind":
		return requestProfile{Mode: mode, Resource: "REQUIRED", Version: "REQUIRED", Attempt: "FORBIDDEN", Idempotency: "REQUIRED"}
	case "platform.email.effect-receipts.report":
		return requestProfile{Mode: mode, Resource: "FORBIDDEN", Version: "FORBIDDEN", Attempt: "FORBIDDEN", Idempotency: "REQUIRED"}
	case "platform.command.email-effects.reconcile":
		return requestProfile{Mode: mode, Resource: "REQUIRED", Version: "REQUIRED", Attempt: "FORBIDDEN", Idempotency: "REQUIRED"}
	case "platform.stt.transcribe":
		return requestProfile{Mode: mode, Resource: "FORBIDDEN", Version: "FORBIDDEN", Attempt: "FORBIDDEN", Idempotency: "REQUIRED"}
	case "platform.stt.policy.resolve", "platform.stt.credential.project":
		return requestProfile{Mode: mode, Resource: "REQUIRED", Version: "REQUIRED", Attempt: "FORBIDDEN", Idempotency: "REQUIRED"}
	case "platform.command.role-images.archive-configuration", "platform.command.integration-definitions.archive":
		return requestProfile{Mode: mode, Resource: "REQUIRED", Version: "REQUIRED", Attempt: "FORBIDDEN", Idempotency: "REQUIRED"}
	case "platform.provider-credentials.device-authorize.start":
		return requestProfile{Mode: mode, Resource: "REQUIRED", Version: "FORBIDDEN", Attempt: "REQUIRED", Idempotency: "REQUIRED"}
	case "platform.provider-credentials.device-authorize.get":
		return requestProfile{Mode: mode, Resource: "REQUIRED", Version: "FORBIDDEN", Attempt: "REQUIRED", Idempotency: "FORBIDDEN"}
	}
	if strings.HasPrefix(operationID, "platform.command.automations.") {
		byID := !strings.HasSuffix(operationID, ".create")
		return requestProfile{Mode: "UNARY_PROTO_SHA256", Resource: required(byID), Version: required(byID), Attempt: "FORBIDDEN", Idempotency: "REQUIRED"}
	}
	if strings.HasPrefix(operationID, "platform.query.automations.") || strings.HasPrefix(operationID, "platform.interactions.automations.") {
		return requestProfile{Mode: "UNARY_PROTO_SHA256", Resource: "FORBIDDEN", Version: "FORBIDDEN", Attempt: "FORBIDDEN", Idempotency: required(operationID == "platform.interactions.automations.receive")}
	}
	resource := operationID == "platform.command.role-image-impact-plans.prepare" || operationID == "platform.command.runtime-secret-drafts.impact.prepare" || operationID == "platform.query.runtime-revisions.diff" || strings.Contains(operationID, ".get") || strings.Contains(operationID, ".update") || strings.Contains(operationID, ".delete") ||
		strings.Contains(operationID, ".save") || strings.Contains(operationID, ".discard") ||
		strings.Contains(operationID, ".validate") || strings.Contains(operationID, ".publish") || strings.Contains(operationID, ".rebind") ||
		strings.Contains(operationID, ".detach") || strings.Contains(operationID, ".copy") || strings.Contains(operationID, "device-")
	version := strings.HasPrefix(operationID, "platform.command.") && !strings.Contains(operationID, ".create") && !strings.Contains(operationID, ".upload")
	attempt := strings.Contains(operationID, ".claim") || strings.Contains(operationID, ".complete") || strings.Contains(operationID, ".recover")
	idempotency := strings.HasPrefix(operationID, "platform.command.") || strings.Contains(operationID, ".claim") || strings.Contains(operationID, ".complete")
	return requestProfile{Mode: mode, Resource: required(resource), Version: required(version), Attempt: required(attempt), Idempotency: required(idempotency)}
}

// permissionForOperation maps exceptional operations to their canonical permission.
// permissionForOperation сопоставляет особые операции с каноническим правом.
func permissionForOperation(operationID string) string {
	permissions := map[string]string{
		"platform.stt.model-catalog.get":                       "system.configuration.manage",
		"platform.command.agents.avatar.upload":                "agent.avatar.manage",
		"platform.command.organization-artifacts.upload":       "platform.command.artifacts.upload",
		"platform.command.organization-attachment-sets.create": "platform.command.attachment-sets.create-draft",
		"platform.query.runtime-secrets.list":                  "secret.view",
		"platform.query.organization.runtime-secrets.list":     "secret.view",
		"platform.query.runtime-secrets.get":                   "secret.view",
		"platform.command.runtime-secrets.create":              "secret.create",
		"platform.command.runtime-secrets.rotate":              "secret.rotate",
		"platform.command.runtime-secrets.reveal":              "secret.reveal",
		"platform.command.runtime-secrets.revoke":              "secret.revoke",
		"platform.runtime-secrets.materialization.recover":     "platform.runtime-secrets.operations.recover",
	}
	if permission := permissions[operationID]; permission != "" {
		return permission
	}
	return operationID
}

// worker creates a platform-grant producer profile for one workload.
// worker создаёт профиль нагрузки с платформенным грантом.
func worker(workloadID, producerID string, operations map[string]string) profile {
	return profile{
		ProducerID: producerID, WorkloadID: workloadID, Credential: "PLATFORM_WORKER_GRANT",
		CredentialIssuer:   "https://control-plane.kodex-system.svc.cluster.local/authority/platform-worker/" + workloadID,
		CredentialAudience: "urn:kodex:platform-worker:" + workloadID,
		CredentialTrust:    workloadID + "-platform-worker-grants-g1", Operations: operations,
		ProjectRequired: map[string]struct{}{}, AuthoritySources: []string{"DOMAIN_STATE"},
	}
}

// targetedWorker redirects a worker profile to a pinned downstream workload.
// targetedWorker направляет профиль нагрузки к закреплённому целевому сервису.
func targetedWorker(
	workloadID string,
	producerID string,
	operations map[string]string,
	targetWorkloadID string,
	targetSPIFFEID string,
	targetAudience string,
	targetTLSServerName string,
) profile {
	result := worker(workloadID, producerID, operations)
	result.TargetWorkloadID = targetWorkloadID
	result.TargetSPIFFEID = targetSPIFFEID
	result.TargetAudience = targetAudience
	result.TargetTLSServerName = targetTLSServerName
	result.TargetTrustBundleID = "kodex-internal-ca-g1"
	return result
}

// delegatedTargetedWorker adds domain and session authority to a targeted worker.
// delegatedTargetedWorker добавляет целевому worker полномочия домена и сессии.
func delegatedTargetedWorker(
	workloadID string,
	producerID string,
	operations map[string]string,
	targetWorkloadID string,
	targetSPIFFEID string,
	targetAudience string,
	targetTLSServerName string,
) profile {
	result := targetedWorker(workloadID, producerID, operations, targetWorkloadID, targetSPIFFEID, targetAudience, targetTLSServerName)
	result.AuthoritySources = []string{"DOMAIN_STATE", "OIDC_SESSION", "RUNTIME_EXECUTION"}
	result.ProjectRequired = make(map[string]struct{}, len(operations))
	for operation := range operations {
		if operation == "platform.runtime.credentials.materialize" {
			result.ProjectRequired[operation] = struct{}{}
		}
	}
	return result
}

// workloadSPIFFE derives the in-cluster SPIFFE identifier for a workload.
// workloadSPIFFE формирует внутрикластерный SPIFFE-идентификатор нагрузки.
func workloadSPIFFE(workloadID string) string {
	return "spiffe://kodex.local/ns/kodex-system/sa/" + workloadID
}

// sortedKeys returns stable operation ordering for deterministic policy output.
// sortedKeys возвращает стабильный порядок операций для политики.
func sortedKeys(values map[string]string) []string {
	result := make([]string, 0, len(values))
	for key := range values {
		result = append(result, key)
	}
	sort.Strings(result)
	return result
}

// fatal reports a generation failure on stderr and exits unsuccessfully.
// fatal сообщает об ошибке генерации и завершает процесс с отказом.
func fatal(format string, values ...any) {
	_, _ = fmt.Fprintf(os.Stderr, "authority policy generation failed: "+format+"\n", values...)
	os.Exit(1)
}
