package grpc

import (
	"context"
	"io"
	"log/slog"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/codex-k8s/kodex/libs/go/modelmeasurementwire"

	controlplanev1 "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/libs/go/integrationpackage"
	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/libs/go/runtimepolicywire"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// maximumExecutionArtifactBytes bounds execution artifact reads using the shared runtime
// skill-file byte limit.
// maximumExecutionArtifactBytes ограничивает чтение артефактов исполнения общим runtime-лимитом
// размера файла навыка.
const maximumExecutionArtifactBytes = runtimecontract.MaximumSkillFileBytes

// warmRuntimeReconcileRejectedMessage names the fixed warning emitted when the domain rejects
// warm-runtime reconciliation.
// warmRuntimeReconcileRejectedMessage задаёт постоянный текст предупреждения при отказе домена в
// согласовании тёплого runtime.
const warmRuntimeReconcileRejectedMessage = "warm runtime reconciliation rejected"

// mapString returns a string-typed map value or an empty string when the key is absent or has
// another type.
// mapString возвращает строковое значение карты либо пустую строку при отсутствии ключа или другом
// типе.
func mapString(values map[string]any, key string) string {
	value, _ := values[key].(string)
	return value
}

// mapInt64 converts supported numeric map values, rejects overflowing unsigned integers and
// returns zero for unsupported types.
// mapInt64 преобразует поддерживаемые числа карты, отклоняет переполнение беззнаковых целых и
// возвращает ноль для прочих типов.
func mapInt64(values map[string]any, key string) int64 {
	switch value := values[key].(type) {
	case int64:
		return value
	case int32:
		return int64(value)
	case int:
		return int64(value)
	case uint64:
		if value > math.MaxInt64 {
			return 0
		}
		return int64(value)
	case uint32:
		return int64(value)
	case uint:
		if uint64(value) > math.MaxInt64 {
			return 0
		}
		return int64(value)
	case float64:
		return int64(value)
	default:
		return 0
	}
}

// mapTime passes a time.Time map value, or its zero fallback, through the shared timestamp caster.
// mapTime передаёт значение time.Time из карты либо его нулевую замену общему преобразователю
// времени.
func mapTime(values map[string]any, key string) *timestamppb.Timestamp {
	value, _ := values[key].(time.Time)
	return timestamp(value)
}

// mapStrings returns a string slice directly or filters string elements from an any slice, using
// nil for other types.
// mapStrings возвращает список строк напрямую либо выбирает строки из списка any, используя nil
// для прочих типов.
func mapStrings(values map[string]any, key string) []string {
	if value, ok := values[key].([]string); ok {
		return value
	}
	if value, ok := values[key].([]any); ok {
		result := make([]string, 0, len(value))
		for _, item := range value {
			if text, ok := item.(string); ok {
				result = append(result, text)
			}
		}
		return result
	}
	return nil
}

// castLease projects lease reference, fence, generation and expiry from the supplied owner result
// without authenticating the tuple.
// castLease преобразует ссылку lease, fence, поколение и срок из результата владельца без
// аутентификации этого набора.
func castLease(values map[string]any) *controlplanev1.WorkLease {
	return &controlplanev1.WorkLease{Ref: mapString(values, "leaseRef"), Fence: mapString(values, "fence"), Generation: mapInt64(values, "generation"), ExpiresAt: mapTime(values, "expiresAt")}
}

// castRuntimeRevision projects the supplied owner snapshot and version pins, rejecting invalid
// context, file, deadline or prompt-contract projections.
// castRuntimeRevision преобразует переданный снимок владельца и привязки версий, отклоняя неверные
// проекции контекста, файлов, срока или контракта промпта.
func castRuntimeRevision(values map[string]any) *controlplanev1.RuntimeRevisionSnapshot {
	if values == nil {
		return nil
	}
	instructions := mapString(values, "instructions")
	if instructions == "" {
		instructions = mapString(values, "corePrompt")
	}
	agentRef := mapString(values, "agentRef")
	if agentRef == "" {
		agentRef = mapString(values, "assistantRef")
	}
	result := &controlplanev1.RuntimeRevisionSnapshot{Ref: mapString(values, "runtimeRevisionRef"), Version: mapInt64(values, "runtimeRevisionVersion"), OrganizationRef: mapString(values, "organizationRef"), RunRef: mapString(values, "runRef"), NodeRef: mapString(values, "nodeRef"), SessionRef: mapString(values, "sessionRef"), TurnRef: mapString(values, "turnRef"), Attempt: int32(mapInt64(values, "attempt")), AgentRef: agentRef, Instructions: instructions, InputDigest: mapString(values, "inputDigest"), RevisionDigest: mapString(values, "revisionDigest"),
		AssistantScope: controlplanev1.AssistantScope(controlplanev1.AssistantScope_value["ASSISTANT_SCOPE_"+mapString(values, "assistantScope")]), AssistantProfileRef: mapString(values, "assistantProfileRef")}
	result.RootInitiatorRef = mapString(values, "rootInitiatorRef")
	result.WorkMessagePump, _ = values["workMessagePump"].(bool)
	result.RoleDefinitionRef = mapString(values, "roleDefinitionRef")
	result.EffectiveReasoningEffort = mapString(values, "effectiveReasoningEffort")
	result.ReasoningMode = controlplanev1.RuntimeReasoningMode(controlplanev1.RuntimeReasoningMode_value["RUNTIME_REASONING_MODE_"+mapString(values, "reasoningMode")])
	if !castRuntimeContext(result, values["contextSnapshot"], mapString(values, "projectRef")) {
		return nil
	}
	fileCatalog, validFileCatalog := castRuntimeFileCatalog(values["fileCatalog"])
	if !validFileCatalog {
		return nil
	}
	result.FileCatalog = fileCatalog
	deadline, validDeadline := castRuntimeExecutionDeadline(values["executionDeadline"])
	if !validDeadline {
		return nil
	}
	result.ExecutionDeadline = deadline
	result.InstructionRef = mapString(values, "instructionRef")
	result.InstructionDigest = mapString(values, "instructionDigest")
	result.PromptTemplateRef = mapString(values, "promptTemplateRef")
	result.PromptTemplateDigest = mapString(values, "promptTemplateDigest")
	result.PromptMaterializationDigest = mapString(values, "promptMaterializationDigest")
	if runtimecontract.PromptRuntimeContractVersion(values["promptRuntimeContractVersion"]) {
		result.PromptServiceTemplateRevision = mapString(values, "promptServiceTemplateRevision")
		result.PromptServiceTemplateDigest = mapString(values, "promptServiceTemplateDigest")
		result.PromptTargetKind = mapString(values, "promptTargetKind")
		if result.PromptServiceTemplateRevision != runtimecontract.PromptServiceRevision || result.PromptServiceTemplateDigest == "" || result.PromptTargetKind == "" {
			return nil
		}
	} else if _, present := values["promptRuntimeContractVersion"]; present {
		return nil
	}
	result.SystemSttConfigurationRef = mapString(values, "systemSTTConfigurationRef")
	result.SystemSttConfigurationRevisionRef = mapString(values, "systemSTTConfigurationRevisionRef")
	result.SystemSttConfigurationVersion = mapInt64(values, "systemSTTConfigurationVersion")
	result.SystemSttConfigurationDigest = mapString(values, "systemSTTConfigurationDigest")
	result.RoleImageRecipeRef = mapString(values, "roleImageRecipeRef")
	result.RoleImageArtifactRef = mapString(values, "roleImageArtifactRef")
	result.RoleImageRecipeGeneration = mapInt64(values, "roleImageRecipeGeneration")
	result.ImageReference = mapString(values, "imageReference")
	result.ImageManifestDigest = mapString(values, "imageManifestDigest")
	result.RoleRuntimeContractRevision = uint64(mapInt64(values, "roleRuntimeContractRevision"))
	result.RoleRuntimeContractSha256 = mapString(values, "roleRuntimeContractSHA256")
	result.ProviderCredential = castProviderCredential(values)
	result.RuntimeConfigRef = mapString(values, "runtimeConfigRef")
	result.RuntimeConfigVersion = mapInt64(values, "runtimeConfigVersion")
	result.RuntimeConfigDigest = mapString(values, "runtimeConfigDigest")
	result.ProviderPolicyRef = mapString(values, "providerPolicyRef")
	result.ProviderPolicyVersion = mapInt64(values, "providerPolicyVersion")
	result.ProviderPolicyDigest = mapString(values, "providerPolicyDigest")
	result.ConfigOverlayRef = mapString(values, "configOverlayRef")
	result.ConfigOverlayVersion = mapInt64(values, "configOverlayVersion")
	result.ConfigOverlayDigest = mapString(values, "configOverlayDigest")
	result.ConfigOverlay = mapString(values, "configOverlay")
	result.RuntimeEnvironmentRef = mapString(values, "runtimeEnvironmentRef")
	result.RuntimeEnvironmentVersion = mapInt64(values, "runtimeEnvironmentVersion")
	result.RuntimeEnvironmentDigest = mapString(values, "runtimeEnvironmentDigest")
	result.EnvironmentBindingRef = mapString(values, "environmentBindingRef")
	result.EnvironmentBindingVersion = mapInt64(values, "environmentBindingVersion")
	result.EnvironmentBindingDigest = mapString(values, "environmentBindingDigest")
	result.AttachmentSetRef = mapString(values, "attachmentSetRef")
	result.AttachmentSetManifestDigest = mapString(values, "attachmentSetManifestDigest")
	result.AttachmentContext = mapString(values, "attachmentContext")
	if sets, ok := values["attachmentSets"].([]map[string]string); ok {
		for _, set := range sets {
			result.AttachmentSets = append(result.AttachmentSets, &controlplanev1.RuntimeAttachmentSet{
				Ref: set["ref"], ManifestDigest: set["manifestDigest"], Purpose: set["purpose"],
				Scope: set["scope"], Provenance: set["provenance"], TurnRef: set["turnRef"],
			})
		}
	}
	if environmentValues, ok := values["environmentValues"].([]runtimecontract.RuntimeEnvironmentValue); ok {
		for _, item := range environmentValues {
			result.EnvironmentValues = append(result.EnvironmentValues, &controlplanev1.RuntimeEnvironmentValue{Name: item.Name, Value: item.Value})
		}
	}
	if secretProjections, ok := values["secretProjections"].([]runtimecontract.RuntimeSecretProjection); ok {
		for _, item := range secretProjections {
			result.SecretProjections = append(result.SecretProjections, &controlplanev1.RuntimeSecretDescriptor{
				Name: item.Name, SecretName: item.SecretName, SecretKey: item.SecretKey,
				SecretUid: item.SecretUID, SecretResourceVersion: item.SecretResourceVersion,
				ContentSha256: item.ContentSHA256,
			})
		}
	}
	if tools, ok := values["environmentTools"].([]runtimecontract.RuntimeEnvironmentTool); ok {
		for _, item := range tools {
			result.EnvironmentTools = append(result.EnvironmentTools, &controlplanev1.RuntimeEnvironmentTool{
				Name: item.Name, Command: item.Command, Description: item.Description, UsageHint: item.UsageHint,
			})
		}
	}
	if policy, ok := values["environmentPolicy"].(runtimecontract.RuntimeEnvironmentPolicy); ok {
		result.EnvironmentPolicy = castRuntimeEnvironmentPolicy(policy)
	}
	if access, ok := values["effectiveKubernetesAccess"].(runtimecontract.RuntimeKubernetesAccess); ok {
		result.EffectiveKubernetesAccess = &controlplanev1.RuntimeKubernetesAccess{
			Profile: &controlplanev1.RuntimeKubernetesAccessProfile{
				Kind: castRuntimeKubernetesAccessKind(access.Profile.Kind), Namespace: access.Profile.Namespace,
			}, ServiceAccountName: access.ServiceAccountName, Digest: access.Digest,
		}
		for _, rule := range access.Rules {
			result.EffectiveKubernetesAccess.Rules = append(result.EffectiveKubernetesAccess.Rules,
				&controlplanev1.RuntimeKubernetesRule{ApiGroup: rule.APIGroup, Resource: rule.Resource,
					Verbs: append([]string(nil), rule.Verbs...), ResourceNames: append([]string(nil), rule.ResourceNames...)})
		}
	}
	if policy, ok := values["workspacePolicy"].(entity.RuntimeWorkspacePolicy); ok {
		result.WorkspacePolicy = &controlplanev1.RuntimeWorkspacePolicy{
			Revision: policy.Revision, Root: policy.Root, MaximumWritableBytes: policy.MaximumWritableBytes,
			MaximumFileCount: policy.MaximumFileCount, Digest: policy.Digest,
		}
		for _, rule := range policy.Rules {
			result.WorkspacePolicy.Rules = append(result.WorkspacePolicy.Rules, &controlplanev1.RuntimeWorkspacePathRule{
				Path:   rule.Path,
				Access: controlplanev1.RuntimeWorkspaceAccess(controlplanev1.RuntimeWorkspaceAccess_value["RUNTIME_WORKSPACE_ACCESS_"+rule.Access]),
			})
		}
		for _, reason := range policy.DenialReasons {
			result.WorkspacePolicy.DenialReasons = append(result.WorkspacePolicy.DenialReasons,
				controlplanev1.RuntimeWorkspaceDenialReason(controlplanev1.RuntimeWorkspaceDenialReason_value["RUNTIME_WORKSPACE_DENIAL_REASON_"+reason]))
		}
	}
	if !castRuntimeWorkspace(result, values) {
		return nil
	}
	profileRevision := mapString(values, "profileRevision")
	if profileRevision == "" {
		profileRevision = mapString(values, "runtimeRevision")
	}
	result.Runtime = &controlplanev1.RuntimeSelection{Ref: mapString(values, "runtimeKey"), Revision: profileRevision, Provider: mapString(values, "runtimeProvider"), Model: mapString(values, "runtimeModel"), Ready: true}
	modelProvider, validModelProvider := castSnapshotModelProvider(values)
	if !validModelProvider {
		return nil
	}
	result.Runtime.ModelProvider = modelProvider
	nativeSession, validNativeSession := castNativeSession(values)
	if !validNativeSession {
		return nil
	}
	result.NativeSession = nativeSession
	for _, key := range mapStrings(values, "capabilities") {
		result.Capabilities = append(result.Capabilities, &controlplanev1.PlatformCapability{Key: key, Name: key})
	}
	if grants, ok := values["integrationGrants"].([]map[string]string); ok {
		for _, grant := range grants {
			grantVersion, _ := strconv.ParseInt(grant["grantVersion"], 10, 64)
			connectionVersion, _ := strconv.ParseInt(grant["connectionVersion"], 10, 64)
			result.IntegrationGrants = append(result.IntegrationGrants, &controlplanev1.IntegrationGrant{
				Version: grantVersion, ConnectionVersion: connectionVersion,
				ApprovalPolicy: controlplanev1.IntegrationApprovalPolicy(controlplanev1.IntegrationApprovalPolicy_value["INTEGRATION_APPROVAL_POLICY_"+grant["approvalPolicy"]]),
				Ref:            grant["ref"], ConnectionRef: grant["connectionRef"], DefinitionKey: grant["definitionKey"],
				DefinitionVersion: grant["definitionVersion"], DefinitionDigest: grant["definitionDigest"],
				ConnectionName: grant["connectionName"], CapabilityKey: grant["capabilityKey"],
				CapabilityName: grant["capabilityName"], CapabilityDescription: grant["capabilityDescription"],
				Operation: grant["operation"], InputSchema: grant["inputSchema"], InputSchemaSha256: grant["inputSchemaSha256"],
				Risk: grant["risk"], Enabled: true,
			})
		}
	}
	if profiles, ok := values["managedMCPProfiles"].([]runtimecontract.ManagedMCPProfile); ok {
		for _, item := range profiles {
			health := item.Health
			result.ManagedMcpProfiles = append(result.ManagedMcpProfiles, &controlplanev1.ManagedMCPProfile{
				Provider: item.Provider, Version: uint32(item.Version), Namespace: item.Namespace, Required: item.Required,
				ScopeKind: controlplanev1.ManagedMCPScopeKind(controlplanev1.ManagedMCPScopeKind_value["MANAGED_MCP_SCOPE_KIND_"+item.ScopeKind]),
				ScopeRef:  item.ScopeRef, ResolveGrantRef: item.ResolveGrantRef, QueryGrantRef: item.QueryGrantRef, Digest: item.Digest,
				Health: &controlplanev1.ManagedMCPHealthProof{TestRef: health.TestRef, Generation: health.Generation,
					ConnectionRef: health.ConnectionRef, ConnectionVersion: health.ConnectionVersion, ConfigurationSha256: health.ConfigurationSHA256,
					CredentialRevisionRef: health.CredentialRevisionRef, CredentialRevision: health.CredentialRevision, CredentialSha256: health.CredentialSHA256,
					DefinitionKey: health.DefinitionKey, DefinitionVersion: health.DefinitionVersion, DefinitionDigest: health.DefinitionDigest,
					CheckedAt: timestamppb.New(health.CheckedAt), Probe: health.Probe},
			})
		}
	}
	if artifacts, ok := values["artifacts"].([]map[string]any); ok {
		for _, artifact := range artifacts {
			item := &controlplanev1.Artifact{
				Ref:       mapString(artifact, "ref"),
				FileName:  mapString(artifact, "fileName"),
				MediaType: mapString(artifact, "mediaType"),
				SizeBytes: mapInt64(artifact, "sizeBytes"),
				Digest:    mapString(artifact, "digest"),
				Revision:  int32(mapInt64(artifact, "revision")),
				Version:   mapInt64(artifact, "version"),
				ScanState: controlplanev1.ArtifactScanState_ARTIFACT_SCAN_STATE_CLEAN,
				Source:    artifactSource(mapString(artifact, "source")),
			}
			result.Artifacts = append(result.Artifacts, item)
			result.InputArtifacts = append(result.InputArtifacts, &controlplanev1.RuntimeInputArtifact{
				Artifact: item, Scope: mapString(artifact, "scope"), Position: mapInt64(artifact, "position"),
				AttachmentSetRef:  mapString(artifact, "attachmentSetRef"),
				AttachmentPurpose: mapString(artifact, "attachmentPurpose"),
				Provenance:        mapString(artifact, "provenance"),
			})
		}
	}
	if targets, ok := values["delegationTargets"].([]map[string]string); ok {
		for _, target := range targets {
			result.DelegationTargets = append(result.DelegationTargets, &controlplanev1.DelegationTarget{Ref: target["ref"], Name: target["name"], Purpose: target["purpose"], RoleDescription: target["roleDescription"], WorkflowStepKey: target["workflowStepKey"], WorkflowStepName: target["workflowStepName"], Instructions: target["instructions"], ExpectedResult: target["expectedResult"]})
		}
	}
	if messages, ok := values["sessionContext"].([]map[string]string); ok {
		for _, message := range messages {
			result.SessionContext = append(result.SessionContext, &controlplanev1.SessionContextMessage{Role: message["role"], Content: message["content"]})
		}
	}
	result.CallbackEdgeRef = mapString(values, "callbackEdgeRef")
	if boundedInput, ok := values["input"].(map[string]any); ok {
		result.BoundedInput = structure(boundedInput)
	}
	if context, ok := values["assistantContext"].(map[string]any); ok {
		result.AssistantContext = &controlplanev1.AssistantContextDescriptor{Route: mapString(context, "route"),
			EntityKind: mapString(context, "entityKind"), EntityRef: mapString(context, "entityRef"),
			EntityName: mapString(context, "entityName"), AllowedOperations: []controlplanev1.AssistantPlanOperation_Type{}}
		if version := mapInt64(context, "entityVersion"); version > 0 {
			result.AssistantContext.EntityVersion = &version
		}
		for _, operation := range mapStrings(context, "allowedOperations") {
			result.AssistantContext.AllowedOperations = append(result.AssistantContext.AllowedOperations,
				controlplanev1.AssistantPlanOperation_Type(controlplanev1.AssistantPlanOperation_Type_value["TYPE_"+operation]))
		}
	}
	return result
}

// castClaim projects the owner claim as a running run and agent node together with its revision,
// lease and task.
// castClaim преобразует claim владельца в работающие запуск и узел агента вместе с ревизией, lease
// и задачей.
func castClaim(values map[string]any) *controlplanev1.ClaimedExecution {
	run := &controlplanev1.Run{Ref: mapString(values, "runRef"), ProjectRef: mapString(values, "projectRef"), SessionRef: mapString(values, "sessionRef"), State: controlplanev1.RunState_RUN_STATE_RUNNING}
	node := &controlplanev1.RunNode{Ref: mapString(values, "nodeRef"), RunRef: mapString(values, "runRef"), AgentRef: mapString(values, "agentRef"), TurnRef: mapString(values, "turnRef"), Type: controlplanev1.RunNodeType_RUN_NODE_TYPE_AGENT_EXECUTION, State: controlplanev1.RunNodeState_RUN_NODE_STATE_RUNNING}
	return &controlplanev1.ClaimedExecution{Run: run, Node: node, Revision: castRuntimeRevision(values), Lease: castLease(values), Task: mapString(values, "task")}
}

// assistantRuntimeState maps the supported wire states to domain runtime states and returns an
// empty string for every other enum value.
// assistantRuntimeState переводит поддерживаемые состояния протокола в доменные состояния runtime
// и возвращает пустую строку для прочих enum.
func assistantRuntimeState(input controlplanev1.AssistantRuntimeState) string {
	switch input {
	case controlplanev1.AssistantRuntimeState_ASSISTANT_RUNTIME_STATE_PROVISIONING:
		return "STARTING"
	case controlplanev1.AssistantRuntimeState_ASSISTANT_RUNTIME_STATE_READY:
		return "READY"
	case controlplanev1.AssistantRuntimeState_ASSISTANT_RUNTIME_STATE_BUSY:
		return "BUSY"
	case controlplanev1.AssistantRuntimeState_ASSISTANT_RUNTIME_STATE_RECOVERING:
		return "RECOVERING"
	case controlplanev1.AssistantRuntimeState_ASSISTANT_RUNTIME_STATE_FAILED:
		return "UNAVAILABLE"
	default:
		return ""
	}
}

// ClaimExecution passes workload and limit to the dedicated claim command and projects every
// returned execution claim.
// ClaimExecution передаёт workload и лимит отдельной команде получения работы и преобразует каждый
// возвращённый claim исполнения.
func (server *Server) ClaimExecution(ctx context.Context, request *controlplanev1.ClaimExecutionRequest) (*controlplanev1.ClaimExecutionResponse, error) {
	payload := command.LeaseInput{WorkloadInstance: request.GetWorkloadInstance(), Limit: request.GetLimit(),
		ImagePreparationScheduling: request.GetImagePreparationScheduling(), ImagePreparationSupported: request.GetImagePreparationSupported(), ImagePreparationFence: request.GetImagePreparationFence(),
		PreviousImagePreparationRef: request.GetPreviousImagePreparationRef()}
	if observed := request.GetImagePreparationObservation(); observed != nil {
		value, valid := runtimepolicywire.ImagePreparationObservationFromProto(observed)
		if !payload.ImagePreparationSupported || !valid || payload.ImagePreparationFence == "" {
			return nil, transportError(errs.ErrInvalid)
		}
		payload.ImagePreparation = &value
	} else if payload.ImagePreparationFence != "" {
		return nil, transportError(errs.ErrInvalid)
	}
	if capacity := request.GetSchedulingCapacity(); capacity != nil {
		if capacity.GetObservedAt() == nil || capacity.GetObservedAt().CheckValid() != nil || len(capacity.GetNodes()) > 512 {
			return nil, transportError(errs.ErrInvalid)
		}
		payload.SchedulingCapacity = &command.RuntimeSchedulingCapacity{ObservedAt: capacity.GetObservedAt().AsTime(), Overhead: castSchedulingBudget(capacity.GetOverhead())}
		for _, node := range capacity.GetNodes() {
			payload.SchedulingCapacity.Nodes = append(payload.SchedulingCapacity.Nodes, castSchedulingBudget(node))
		}
	}
	result, err := execute(ctx, server.service, controlplanev1.RuntimeWorkService_ClaimExecution_FullMethodName, command.ClaimExecution, nil, payload)
	if err != nil {
		return nil, err
	}
	response := &controlplanev1.ClaimExecutionResponse{PreviousImagePreparationRetired: result.PreviousImagePreparationRetired}
	for _, item := range result.RuntimeItems {
		execution := castClaim(item)
		if observation, ok := item["preparedImages"].(runtimecontract.RuntimeImagePreparationObservation); ok {
			execution.PreparedImages = runtimepolicywire.ImagePreparationObservationToProto(observation)
		}
		response.Executions = append(response.Executions, execution)
	}
	if result.ImagePreparation != nil {
		response.ImagePreparation = runtimepolicywire.ImagePreparationToProto(*result.ImagePreparation)
		response.ImagePreparationFence = result.ImagePreparationFence
		response.ImagePreparationExpiresAt = timestamp(result.ImagePreparationExpiresAt)
	}
	return response, nil
}

// ReadExecutionArtifact reads through the authorized lease path, closes the reader and rejects
// read errors, oversized content or size mismatch.
// ReadExecutionArtifact читает через авторизованный путь lease, закрывает reader и отклоняет
// ошибки чтения, превышение лимита либо несовпадение размера.
func (server *Server) ReadExecutionArtifact(ctx context.Context, request *controlplanev1.ReadExecutionArtifactRequest) (*controlplanev1.ReadExecutionArtifactResponse, error) {
	p, err := principal(ctx, controlplanev1.RuntimeWorkService_ReadExecutionArtifact_FullMethodName)
	if err != nil {
		return nil, err
	}
	download, err := server.service.ReadExecutionArtifact(ctx, p, request.GetLeaseRef(), request.GetFence(), request.GetGeneration(), request.GetArtifactRef())
	if err != nil {
		return nil, transportError(err)
	}
	defer download.Reader.Close()
	content, err := io.ReadAll(io.LimitReader(download.Reader, maximumExecutionArtifactBytes+1))
	if err != nil || int64(len(content)) > maximumExecutionArtifactBytes || int64(len(content)) != download.Artifact.SizeBytes {
		return nil, transportError(errs.ErrUnavailable)
	}
	return &controlplanev1.ReadExecutionArtifactResponse{Artifact: castArtifact(download.Artifact), Content: content}, nil
}

// SearchAssistantResources selects task-session, configuration, integration-definition or ordinary
// resource reads under the verified principal and lease tuple.
// SearchAssistantResources выбирает чтение сессии задачи, конфигурации, определений интеграций
// либо обычных ресурсов с проверенными principal и набором lease.
func (server *Server) SearchAssistantResources(ctx context.Context, request *controlplanev1.SearchAssistantResourcesRequest) (*controlplanev1.SearchAssistantResourcesResponse, error) {
	p, err := principal(ctx, controlplanev1.RuntimeWorkService_SearchAssistantResources_FullMethodName)
	if err != nil {
		return nil, err
	}
	if request.GetAssistantTaskSessionRead() != nil {
		return server.readAssistantTaskSession(ctx, p, request)
	}
	if catalog := request.GetAssistantConfigurationCatalog(); catalog != nil {
		if len(request.ProtoReflect().GetUnknown()) != 0 || len(catalog.ProtoReflect().GetUnknown()) != 0 || request.GetQuery() != "" || request.GetIntegrationDefinitionCatalog() || request.GetDefinitionQuery() != "" || request.GetDefinitionOffset() != 0 {
			return nil, transportError(errs.ErrInvalid)
		}
		kind := strings.TrimPrefix(catalog.GetKind().String(), "ASSISTANT_CONFIGURATION_CATALOG_KIND_")
		result, err := server.service.ListAssistantConfigurationCatalog(ctx, p, request.GetLeaseRef(), request.GetFence(), request.GetGeneration(), entity.AssistantConfigurationCatalogRequest{Kind: kind, AssistantRef: catalog.GetAssistantRef(), Query: catalog.GetQuery(), Offset: catalog.GetOffset(), AccountRef: catalog.GetAccountRef(), RuntimeProfileRef: catalog.GetRuntimeProfileRef(), EntityKind: catalog.GetEntityKind(), EntityRef: catalog.GetEntityRef()})
		if err != nil {
			return nil, assistantCatalogTransportError(catalog.GetKind(), err)
		}
		response := &controlplanev1.AssistantConfigurationCatalogResponse{Kind: catalog.GetKind(), AssistantRef: result.AssistantRef, ScopeKind: result.ScopeKind, OrganizationRef: result.OrganizationRef, ProjectRef: result.ProjectRef, AssistantProfileRef: result.AssistantProfileRef, NextOffset: result.NextOffset}
		if agent := result.AgentRuntimeConfiguration; agent != nil {
			response.AgentRuntimeConfiguration = &controlplanev1.AssistantAgentRuntimeConfiguration{AgentRef: agent.AgentRef, ProjectRef: agent.ProjectRef, Version: agent.Version, ConfigurationJson: agent.ConfigurationJSON, ConfigurationSha256: agent.ConfigurationSHA256}
		}
		if agent := result.AgentConfiguration; agent != nil {
			response.AgentConfiguration = &controlplanev1.AssistantAgentConfiguration{AgentRef: agent.AgentRef, ProjectRef: agent.ProjectRef, Version: agent.Version, ConfigurationJson: agent.ConfigurationJSON, ConfigurationSha256: agent.ConfigurationSHA256}
		}
		if workflow := result.WorkflowConfiguration; workflow != nil {
			response.WorkflowConfiguration = &controlplanev1.AssistantWorkflowConfiguration{WorkflowRef: workflow.WorkflowRef, ProjectRef: workflow.ProjectRef, Version: workflow.Version, ConfigurationJson: workflow.ConfigurationJSON, ConfigurationSha256: workflow.ConfigurationSHA256}
		}
		if recipient := result.RecipientIntegrationGrants; recipient != nil {
			response.RecipientIntegrationGrants = &controlplanev1.AssistantRecipientIntegrationGrantCatalog{RecipientKind: recipient.RecipientKind, RecipientRef: recipient.RecipientRef, RecipientName: recipient.RecipientName, RecipientVersion: recipient.RecipientVersion, ProjectVersion: recipient.ProjectVersion, ContextEntityKind: recipient.ContextEntityKind, ContextEntityRef: recipient.ContextEntityRef, ContextEntityVersion: recipient.ContextEntityVersion}
			for _, entry := range recipient.Entries {
				candidate, err := castAssistantIntegrationGrantCandidate(entry.Grant.Candidate)
				if err != nil {
					return nil, transportError(err)
				}
				response.RecipientIntegrationGrants.Entries = append(response.RecipientIntegrationGrants.Entries, &controlplanev1.AssistantRecipientIntegrationGrantCatalogEntry{
					Grant: &controlplanev1.ProjectAssistantIntegrationGrantCatalogEntry{ConnectionRef: entry.Grant.ConnectionRef, ConnectionName: entry.Grant.ConnectionName, ConnectionVersion: entry.Grant.ConnectionVersion, DefinitionVersion: entry.Grant.DefinitionVersion, DefinitionDigest: entry.Grant.DefinitionDigest, Candidate: candidate}, Pins: castIntegrationCandidatePins(entry.Pins)})
			}
		}
		if result.CurrentConfiguration != nil {
			response.CurrentConfiguration, err = castAssistantCurrentConfiguration(*result.CurrentConfiguration)
			if err != nil {
				return nil, assistantCatalogTransportError(catalog.GetKind(), errs.WithAssistantCurrentConfigurationStage(err, errs.AssistantCurrentTemplateProjection))
			}
		}
		for _, entry := range result.Entries {
			item := &controlplanev1.AssistantConfigurationCatalogEntry{Ref: entry.Ref, Name: entry.Name, Provider: entry.Provider, Model: entry.Model, Version: entry.Version, RecipeGeneration: entry.RecipeGeneration, Reference: entry.Reference, ManifestDigest: entry.ManifestDigest, CatalogRevision: entry.CatalogRevision, CatalogDigest: entry.CatalogDigest, ReasoningEfforts: entry.ReasoningEfforts, DefaultReasoningEffort: entry.DefaultReasoningEffort, ScopeKind: entry.ScopeKind, OrganizationRef: entry.OrganizationRef, ProjectRef: entry.ProjectRef, AssistantProfileRef: entry.AssistantProfileRef, RuntimeEnvironmentRef: entry.RuntimeEnvironmentRef,
				AdmissionVerdict: entry.AdmissionVerdict, PromotionState: entry.PromotionState, EnvironmentKey: entry.EnvironmentKey}
			if kind == "IMAGE_ARTIFACTS" {
				item.VerifiedToolInventory = castImageToolInventory(entry.ToolInventory, entry.ToolInventorySHA256)
			}
			response.Entries = append(response.Entries, item)
		}
		for _, entry := range result.ProjectIntegrationGrants {
			candidate, err := castAssistantIntegrationGrantCandidate(entry.Candidate)
			if err != nil {
				return nil, transportError(err)
			}
			response.ProjectIntegrationGrants = append(response.ProjectIntegrationGrants, &controlplanev1.ProjectAssistantIntegrationGrantCatalogEntry{
				ConnectionRef: entry.ConnectionRef, ConnectionName: entry.ConnectionName, ConnectionVersion: entry.ConnectionVersion,
				DefinitionVersion: entry.DefinitionVersion, DefinitionDigest: entry.DefinitionDigest, Candidate: candidate})
		}
		return &controlplanev1.SearchAssistantResourcesResponse{AssistantConfigurationCatalog: response}, nil
	}
	if request.GetIntegrationDefinitionCatalog() {
		if request.GetQuery() != "" {
			return nil, transportError(errs.ErrInvalid)
		}
		definitions, next, err := server.service.ListAssistantIntegrationDefinitions(ctx, p, request.GetLeaseRef(), request.GetFence(), request.GetGeneration(), request.GetDefinitionQuery(), request.GetDefinitionOffset())
		if err != nil {
			return nil, transportError(err)
		}
		response := &controlplanev1.SearchAssistantResourcesResponse{NextDefinitionOffset: next}
		for _, item := range definitions {
			definition := &controlplanev1.AssistantIntegrationDefinition{Key: item.Key, Name: item.Name,
				Description: item.Description, Category: item.Category, Adapter: item.Adapter,
				CredentialSecretKey: item.CredentialSecretKey, CapabilityKeys: item.CapabilityKeys, Origin: item.Origin}
			for _, field := range item.ConfigurationFields {
				definition.ConfigurationFields = append(definition.ConfigurationFields, castIntegrationField(field))
			}
			response.Definitions = append(response.Definitions, definition)
		}
		return response, nil
	}
	if request.GetDefinitionQuery() != "" || request.GetDefinitionOffset() != 0 {
		return nil, transportError(errs.ErrInvalid)
	}
	items, truncated, err := server.service.SearchAssistantResources(ctx, p, request.GetLeaseRef(), request.GetFence(), request.GetGeneration(), request.GetQuery())
	if err != nil {
		return nil, transportError(err)
	}
	response := &controlplanev1.SearchAssistantResourcesResponse{Truncated: truncated}
	response.Results = castResponseItems(items, castSearchResult)
	return response, nil
}

// assistantCatalogTransportError adds a closed diagnostic stage only to unavailable
// current-configuration reads, preserving other mapped errors.
// assistantCatalogTransportError добавляет закрытый этап диагностики только к unavailable-чтению
// текущей конфигурации, сохраняя остальные преобразованные ошибки.
func assistantCatalogTransportError(kind controlplanev1.AssistantConfigurationCatalogKind, err error) error {
	result := transportError(err)
	if kind != controlplanev1.AssistantConfigurationCatalogKind_ASSISTANT_CONFIGURATION_CATALOG_KIND_CURRENT_CONFIGURATION || status.Code(result) != codes.Unavailable {
		return result
	}
	return statusErrorWithReason(codes.Unavailable, status.Convert(result).Message(), errs.AssistantCurrentConfigurationStage(err))
}

// assistantPlanTransportError adds matching plan diagnostics and bounded metadata to mapped status
// errors, falling back if detail encoding fails.
// assistantPlanTransportError добавляет согласованную диагностику плана и ограниченные метаданные
// к status-ошибкам, сохраняя исходную ошибку при сбое кодирования деталей.
func assistantPlanTransportError(err error) error {
	result := transportError(err)
	stage, category, index, ok := errs.AssistantPlanDiagnostic(err)
	if !ok || category == "INVALID" && status.Code(result) != codes.InvalidArgument || category != "INVALID" && status.Code(result) != codes.Aborted {
		return result
	}
	metadata := map[string]string{"category": category}
	if index > 0 {
		metadata["operation_index"] = strconv.Itoa(index)
	}
	if field := errs.AssistantPlanField(err); category == "INVALID" && field != "" {
		metadata["field"] = field
	}
	withDetails, detailErr := status.Convert(result).WithDetails(&errdetails.ErrorInfo{Domain: controlPlaneErrorDomain, Reason: stage, Metadata: metadata})
	if detailErr != nil {
		return result
	}
	return withDetails.Err()
}

// RenewExecution passes the exact lease reference, fence and generation through the dedicated
// renew command and projects its lease.
// RenewExecution передаёт точные ссылку lease, fence и поколение отдельной команде продления и
// преобразует полученную lease.
func (server *Server) RenewExecution(ctx context.Context, request *controlplanev1.RenewExecutionRequest) (*controlplanev1.RenewExecutionResponse, error) {
	payload := command.LeaseInput{LeaseRef: request.GetLeaseRef(), Fence: request.GetFence(), Generation: request.GetGeneration()}
	return executeResponse(ctx, server.service, controlplanev1.RuntimeWorkService_RenewExecution_FullMethodName, command.RenewExecution, nil, payload, func(result command.Result) *controlplanev1.RenewExecutionResponse {
		return &controlplanev1.RenewExecutionResponse{Lease: castLease(result.Runtime)}
	})
}

// ReportExecutionProgress converts optional financial and ordinary-message observations and
// projects the command run, event and matching node.
// ReportExecutionProgress преобразует необязательные финансовое наблюдение и обычное сообщение,
// затем возвращает запуск, событие и соответствующий узел команды.
func (server *Server) ReportExecutionProgress(ctx context.Context, request *controlplanev1.ReportExecutionProgressRequest) (*controlplanev1.ReportExecutionProgressResponse, error) {
	payload := command.LeaseInput{LeaseRef: request.GetLeaseRef(), Fence: request.GetFence(), Generation: request.GetGeneration(), Progress: request.GetProgress(), ModelMeasurement: modelmeasurementwire.FromProto(request.GetModelMeasurement()), ModelInput: modelmeasurementwire.InputFromProto(request.GetModelInput())}
	if deadline := request.GetStageDeadlineAt(); deadline != nil {
		if deadline.CheckValid() != nil || request.GetModelInput() != nil || request.GetModelMeasurement() != nil {
			return nil, status.Error(codes.InvalidArgument, "invalid stage deadline")
		}
		value := deadline.AsTime()
		payload.StageDeadlineAt = &value
	}
	if financial := request.GetFinancial(); financial != nil {
		payload.Financial = &entity.ProviderFinancialSummary{Observation: financialObservation(financial)}
	}
	if message := request.GetMessage(); message != nil {
		payload.Message = &entity.RunMessage{Ref: message.GetRef(), Phase: enumSuffix(message.GetPhase(), "RUN_MESSAGE_PHASE_"), Revision: message.GetRevision(), Text: message.GetText(), Source: entity.MessageSource{Origin: "ORDINARY"}}
	}
	result, err := execute(ctx, server.service, controlplanev1.RuntimeWorkService_ReportExecutionProgress_FullMethodName, command.ReportExecutionProgress, nil, payload)
	if err != nil {
		return nil, err
	}
	if payload.ModelInput != nil {
		return &controlplanev1.ReportExecutionProgressResponse{}, nil
	}
	response := &controlplanev1.ReportExecutionProgressResponse{Run: castRun(*result.Run), Event: castEvent(*result.Event)}
	for _, node := range result.Graph.Nodes {
		if node.Ref == result.Event.NodeRef {
			response.Node = castNode(node)
			break
		}
	}
	return response, nil
}

// CommitProviderCredentialRefresh passes credential refresh CAS and lease bindings to the
// dedicated mutation command and projects the returned binding.
// CommitProviderCredentialRefresh передаёт CAS-привязки обновления credential и lease отдельной
// команде изменения и преобразует возвращённую привязку.
func (server *Server) CommitProviderCredentialRefresh(ctx context.Context, request *controlplanev1.CommitProviderCredentialRefreshRequest) (*controlplanev1.CommitProviderCredentialRefreshResponse, error) {
	payload := providerCredentialRefreshInput(request)
	return executeResponse(ctx, server.service, controlplanev1.RuntimeWorkService_CommitProviderCredentialRefresh_FullMethodName, command.CommitProviderCredentialRefresh, request.GetMutation(), payload, func(result command.Result) *controlplanev1.CommitProviderCredentialRefreshResponse {
		return &controlplanev1.CommitProviderCredentialRefreshResponse{ProviderCredential: castProviderCredential(result.Runtime)}
	})
}

// providerCredentialRefreshInput copies lease, previous revision and exact Secret identity,
// version and digest fields without transporting secret values.
// providerCredentialRefreshInput копирует lease, прежнюю ревизию и точные identity, версию и
// digest Secret без передачи значений секретов.
func providerCredentialRefreshInput(request *controlplanev1.CommitProviderCredentialRefreshRequest) command.ProviderCredentialRefreshInput {
	return command.ProviderCredentialRefreshInput{
		LeaseRef: request.GetLeaseRef(), Fence: request.GetFence(), Generation: request.GetGeneration(),
		PreviousCredentialRevisionRef: request.GetPreviousCredentialRevisionRef(),
		PreviousContentSHA256:         request.GetPreviousContentSha256(), SecretName: request.GetSecretName(),
		SecretUID: request.GetSecretUid(), SecretResourceVersion: request.GetSecretResourceVersion(),
		ContentSHA256: request.GetContentSha256(),
	}
}

// castProviderCredential projects account, credential revision and exact Secret identity, resource
// version and digest from owner result metadata.
// castProviderCredential преобразует аккаунт, ревизию credential и точные identity, resource
// version и digest Secret из метаданных результата владельца.
func castProviderCredential(values map[string]any) *controlplanev1.ProviderCredentialBinding {
	return &controlplanev1.ProviderCredentialBinding{
		AccountRef:            mapString(values, "providerAccountRef"),
		CredentialRevisionRef: mapString(values, "providerCredentialRevisionRef"),
		CredentialRevision:    mapInt64(values, "providerCredentialRevisionNumber"),
		SecretName:            mapString(values, "providerSecretName"), SecretUid: mapString(values, "providerSecretUID"),
		SecretResourceVersion: mapString(values, "providerSecretResourceVersion"),
		ContentSha256:         mapString(values, "providerCredentialSHA256"),
	}
}

// CompleteExecution converts outcome, usage, archive metadata and artifact content before
// executing the dedicated completion command.
// CompleteExecution преобразует исход, использование, метаданные архива и содержимое артефактов до
// отдельной команды завершения.
func (server *Server) CompleteExecution(ctx context.Context, request *controlplanev1.CompleteExecutionRequest) (*controlplanev1.CompleteExecutionResponse, error) {
	payload := command.CompleteExecutionInput{LeaseRef: request.GetLeaseRef(), Fence: request.GetFence(), Generation: request.GetGeneration(), Success: request.GetSuccess(), ResultSummary: request.GetResultSummary(), SafeErrorCode: request.GetSafeErrorCode(), Usage: usageFromProto(request.GetUsage())}
	native, err := nativeCompletionFromProto(request.GetNativeSession())
	if err != nil {
		return nil, transportError(errs.ErrInvalid)
	}
	payload.NativeSession = native
	if len(request.GetArtifacts()) > runtimecontract.MaximumCompletionFiles {
		return nil, transportError(errs.ErrInvalid)
	}
	for _, item := range request.GetArtifacts() {
		if folder := item.GetFolderPath(); folder != "" && (!request.GetSuccess() || strings.TrimSpace(request.GetResultSummary()) == "" || !runtimecontract.ValidResultFolder(folder)) {
			return nil, transportError(errs.ErrInvalid)
		}
		payload.Artifacts = append(payload.Artifacts, command.CompletedArtifact{FolderPath: item.GetFolderPath(), FileName: item.GetFileName(), MediaType: item.GetMediaType(), SizeBytes: item.GetSizeBytes(), Content: item.GetContent(), SHA256: item.GetSha256()})
	}
	return executeResponse(ctx, server.service, controlplanev1.RuntimeWorkService_CompleteExecution_FullMethodName, command.CompleteExecution, request.GetMutation(), payload, func(result command.Result) *controlplanev1.CompleteExecutionResponse {
		return &controlplanev1.CompleteExecutionResponse{Run: castRun(*result.Run), Graph: castGraph(*result.Graph)}
	})
}

// DelegateExecution passes the parent lease and requested target to the dedicated delegation
// command and returns the child, root graph and callback edge.
// DelegateExecution передаёт родительскую lease и запрошенную цель отдельной команде делегирования
// и возвращает потомка, корневой граф и ребро ответа.
func (server *Server) DelegateExecution(ctx context.Context, request *controlplanev1.DelegateExecutionRequest) (*controlplanev1.DelegateExecutionResponse, error) {
	payload := command.DelegateInput{LeaseRef: request.GetLeaseRef(), Fence: request.GetFence(), Generation: request.GetGeneration(), TargetAgentRef: request.GetTargetAgentRef(), WorkflowStepKey: request.GetWorkflowStepKey(), Task: request.GetTask(), Input: asMap(request.GetInput())}
	return executeResponse(ctx, server.service, controlplanev1.RuntimeWorkService_DelegateExecution_FullMethodName, command.DelegateExecution, request.GetMutation(), payload, func(result command.Result) *controlplanev1.DelegateExecutionResponse {
		return &controlplanev1.DelegateExecutionResponse{ChildRun: castRun(*result.Run), RootGraph: castGraph(*result.Graph), CallbackEdgeRef: mapString(result.Runtime, "callbackEdgeRef")}
	})
}

// ProposeAssistantPlan rejects nil or unspecified operations before passing the proposal and lease
// bindings to the dedicated command.
// ProposeAssistantPlan отклоняет nil либо неопределённые операции до передачи предложения и
// привязок lease отдельной команде.
func (server *Server) ProposeAssistantPlan(ctx context.Context, request *controlplanev1.ProposeAssistantPlanRequest) (*controlplanev1.ProposeAssistantPlanResponse, error) {
	operations := make([]entity.AssistantPlanOperation, 0, len(request.GetOperations()))
	for _, item := range request.GetOperations() {
		if item == nil || item.GetType() == controlplanev1.AssistantPlanOperation_TYPE_UNSPECIFIED {
			return nil, transportError(errs.ErrInvalid)
		}
		operations = append(operations, assistantOperation(item))
	}
	payload := command.ProposeAssistantPlanInput{LeaseRef: request.GetLeaseRef(), Fence: request.GetFence(), Generation: request.GetGeneration(), Summary: request.GetSummary(), Operations: operations}
	return executeResponse(ctx, server.service, controlplanev1.RuntimeWorkService_ProposeAssistantPlan_FullMethodName, command.ProposeAssistantPlan, request.GetMutation(), payload, func(result command.Result) *controlplanev1.ProposeAssistantPlanResponse {
		return &controlplanev1.ProposeAssistantPlanResponse{Plan: castPlan(result.Plan), Conversation: castConversation(*result.Conversation)}
	})
}

// ProposeAssistantMetadata passes a proposed conversation title with exact lease bindings through
// the dedicated assistant metadata command.
// ProposeAssistantMetadata передаёт предлагаемый заголовок беседы с точными привязками lease
// отдельной команде метаданных ассистента.
func (server *Server) ProposeAssistantMetadata(ctx context.Context, request *controlplanev1.ProposeAssistantMetadataRequest) (*controlplanev1.ProposeAssistantMetadataResponse, error) {
	payload := command.ProposeAssistantMetadataInput{LeaseRef: request.GetLeaseRef(), Fence: request.GetFence(), Generation: request.GetGeneration(), Title: request.GetTitle()}
	return executeResponse(ctx, server.service, controlplanev1.RuntimeWorkService_ProposeAssistantMetadata_FullMethodName, command.ProposeAssistantMetadata, request.GetMutation(), payload, func(result command.Result) *controlplanev1.ProposeAssistantMetadataResponse {
		return &controlplanev1.ProposeAssistantMetadataResponse{Conversation: castConversation(*result.Conversation)}
	})
}

// ProposeRunMetadata passes a proposed run title with exact lease bindings through the dedicated
// run metadata command.
// ProposeRunMetadata передаёт предлагаемый заголовок запуска с точными привязками lease отдельной
// команде метаданных запуска.
func (server *Server) ProposeRunMetadata(ctx context.Context, request *controlplanev1.ProposeRunMetadataRequest) (*controlplanev1.ProposeRunMetadataResponse, error) {
	payload := command.ProposeRunMetadataInput{LeaseRef: request.GetLeaseRef(), Fence: request.GetFence(), Generation: request.GetGeneration(), Title: request.GetTitle(), ActivitySummary: request.GetActivitySummary()}
	return executeResponse(ctx, server.service, controlplanev1.RuntimeWorkService_ProposeRunMetadata_FullMethodName, command.ProposeRunMetadata, request.GetMutation(), payload, func(result command.Result) *controlplanev1.ProposeRunMetadataResponse {
		return &controlplanev1.ProposeRunMetadataResponse{Run: castRun(*result.Run), Event: castEvent(*result.Event)}
	})
}

// RecordRunToolCall converts tool-call locators, state, revision and safe result fields before
// executing the dedicated recording command.
// RecordRunToolCall преобразует ссылки вызова инструмента, состояние, ревизию и безопасные поля
// результата до отдельной команды записи.
func (server *Server) RecordRunToolCall(ctx context.Context, request *controlplanev1.RecordRunToolCallRequest) (*controlplanev1.RecordRunToolCallResponse, error) {
	payload := command.RunToolCallInput{LeaseRef: request.GetLeaseRef(), Fence: request.GetFence(), Generation: request.GetGeneration(),
		CallRef: request.GetCallRef(), Tool: request.GetTool(), SafeParameters: asMap(request.GetSafeParameters()),
		CapabilityRef: request.GetCapabilityRef(), GrantRef: request.GetGrantRef(), State: enumSuffix(request.GetState(), "RUN_TOOL_CALL_STATE_"),
		DurationMS: request.GetDurationMs(), SafeResult: request.GetSafeResult(), Revision: request.GetRevision()}
	return executeResponse(ctx, server.service, controlplanev1.RuntimeWorkService_RecordRunToolCall_FullMethodName, command.RecordRunToolCall, request.GetMutation(), payload, func(result command.Result) *controlplanev1.RecordRunToolCallResponse {
		return &controlplanev1.RecordRunToolCallResponse{Event: castEvent(*result.Event)}
	})
}

// assistantOperations preserves operation order while omitting nil entries and converting the
// remaining operations individually.
// assistantOperations сохраняет порядок операций, пропуская nil-элементы и преобразуя остальные
// операции по отдельности.
func assistantOperations(items []*controlplanev1.AssistantPlanOperation) []entity.AssistantPlanOperation {
	result := make([]entity.AssistantPlanOperation, 0, len(items))
	for _, item := range items {
		if item != nil {
			result = append(result, assistantOperation(item))
		}
	}
	return result
}

// assistantOperation copies operation fields and optional versions, using bounded input only when
// parameters are absent.
// assistantOperation копирует поля операции и необязательные версии, используя bounded input
// только при отсутствии parameters.
func assistantOperation(item *controlplanev1.AssistantPlanOperation) entity.AssistantPlanOperation {
	parameters := asMap(item.GetParameters())
	if item.GetParameters() == nil {
		parameters = asMap(item.GetBoundedInput())
	}
	return entity.AssistantPlanOperation{
		Key: item.GetRef(), Type: enumSuffix(item.GetType(), "TYPE_"), Action: enumSuffix(item.GetAction(), "ACTION_"),
		Title: item.GetTitle(), Summary: item.GetSummary(), Parameters: parameters, Before: asMap(item.GetBefore()), After: asMap(item.GetAfter()),
		Target:          entity.AssistantPlanTarget{Kind: item.GetTargetKind(), Ref: item.GetTargetRef(), Name: item.GetTargetName(), Version: item.TargetVersion},
		ExpectedVersion: item.ExpectedVersion, Selected: item.GetSelected(),
	}
}

// ReconcileWarmRuntime reads the desired runtime through the verified workload path and logs only
// the closed failure stage and mapped code on rejection.
// ReconcileWarmRuntime читает желаемый runtime через проверенный путь workload и при отказе пишет
// только закрытый этап и преобразованный код ошибки.
func (server *Server) ReconcileWarmRuntime(ctx context.Context, request *controlplanev1.ReconcileWarmRuntimeRequest) (*controlplanev1.ReconcileWarmRuntimeResponse, error) {
	p, err := principal(ctx, controlplanev1.RuntimeWorkService_ReconcileWarmRuntime_FullMethodName)
	if err != nil {
		return nil, err
	}
	assistant, desired, required, err := server.service.ReconcileWarmRuntime(ctx, p, request.GetWorkloadInstance())
	if err != nil {
		slog.WarnContext(ctx, warmRuntimeReconcileRejectedMessage, "stage", errs.WarmRuntimeStage(err), "grpc_code", status.Code(transportError(err)).String())
		return nil, transportError(err)
	}
	return &controlplanev1.ReconcileWarmRuntimeResponse{Assistant: castAssistant(assistant), DesiredRevision: castRuntimeRevision(desired), MaterializationRequired: required}, nil
}

// ReportWarmRuntime maps the reported runtime state and passes workload, revision and safe error
// code to the authorized domain report.
// ReportWarmRuntime преобразует сообщённое состояние runtime и передаёт workload, ревизию и
// безопасный код ошибки авторизованному доменному отчёту.
func (server *Server) ReportWarmRuntime(ctx context.Context, request *controlplanev1.ReportWarmRuntimeRequest) (*controlplanev1.ReportWarmRuntimeResponse, error) {
	p, err := principal(ctx, controlplanev1.RuntimeWorkService_ReportWarmRuntime_FullMethodName)
	if err != nil {
		return nil, err
	}
	payload := command.WarmRuntimeInput{WorkloadInstance: request.GetWorkloadInstance(), RuntimeRevision: request.GetRuntimeRevision(), State: assistantRuntimeState(request.GetState()), SafeErrorCode: request.GetSafeErrorCode()}
	assistant, err := server.service.ReportWarmRuntime(ctx, p, payload)
	if err != nil {
		return nil, transportError(err)
	}
	return &controlplanev1.ReportWarmRuntimeResponse{Assistant: castAssistant(assistant)}, nil
}

// ClaimDueSchedules projects authorized due-schedule claims with exact occurrence, lease,
// revision, target and prompt input pins.
// ClaimDueSchedules преобразует авторизованные claims наступивших расписаний с точными привязками
// срабатывания, lease, ревизии, цели и входов промпта.
func (server *Server) ClaimDueSchedules(ctx context.Context, request *controlplanev1.ClaimDueSchedulesRequest) (*controlplanev1.ClaimDueSchedulesResponse, error) {
	p, err := principal(ctx, controlplanev1.RuntimeWorkService_ClaimDueSchedules_FullMethodName)
	if err != nil {
		return nil, err
	}
	items, err := server.service.ClaimDueSchedules(ctx, p, request.GetWorkloadInstance(), request.GetLimit())
	if err != nil {
		return nil, transportError(err)
	}
	response := &controlplanev1.ClaimDueSchedulesResponse{}
	for _, item := range items {
		response.Claims = append(response.Claims, &controlplanev1.ScheduleClaim{
			Schedule:      &controlplanev1.Schedule{Ref: mapString(item, "scheduleRef"), Version: mapInt64(item, "scheduleVersion")},
			OccurrenceRef: mapString(item, "occurrenceRef"), Lease: castLease(item), ScheduledFor: mapTime(item, "scheduledFor"),
			InputDigest: mapString(item, "inputDigest"), ScheduleRevisionRef: mapString(item, "scheduleRevisionRef"),
			ScheduleRevision: mapInt64(item, "scheduleRevision"), ScheduleRevisionDigest: mapString(item, "scheduleRevisionDigest"),
			Attempt: int32(mapInt64(item, "attempt")), TargetRef: mapString(item, "targetRef"),
			TargetVersion: mapInt64(item, "targetVersion"), TargetDigest: mapString(item, "targetDigest"),
			AutomationTextDigest: mapString(item, "automationTextDigest"), PromptInputsDigest: mapString(item, "promptInputsDigest"),
		})
	}
	return response, nil
}

// MaterializeScheduleOccurrence passes occurrence and exact lease bindings through the dedicated
// materialization command and projects run and schedule.
// MaterializeScheduleOccurrence передаёт срабатывание и точные привязки lease отдельной команде
// материализации и преобразует запуск и расписание.
func (server *Server) MaterializeScheduleOccurrence(ctx context.Context, request *controlplanev1.MaterializeScheduleOccurrenceRequest) (*controlplanev1.MaterializeScheduleOccurrenceResponse, error) {
	payload := command.OccurrenceInput{OccurrenceRef: request.GetOccurrenceRef(), LeaseRef: request.GetLeaseRef(), Fence: request.GetFence(), Generation: request.GetGeneration()}
	return executeResponse(ctx, server.service, controlplanev1.RuntimeWorkService_MaterializeScheduleOccurrence_FullMethodName, command.MaterializeOccurrence, request.GetMutation(), payload, func(result command.Result) *controlplanev1.MaterializeScheduleOccurrenceResponse {
		return &controlplanev1.MaterializeScheduleOccurrenceResponse{Run: castRun(*result.Run), Schedule: castSchedule(*result.Schedule)}
	})
}

// RenewScheduleOccurrence renews the occurrence lease through the verified domain method and
// projects the returned lease metadata.
// RenewScheduleOccurrence продлевает lease срабатывания через проверенный доменный метод и
// преобразует возвращённые метаданные lease.
func (server *Server) RenewScheduleOccurrence(ctx context.Context, request *controlplanev1.RenewScheduleOccurrenceRequest) (*controlplanev1.RenewScheduleOccurrenceResponse, error) {
	p, err := principal(ctx, controlplanev1.RuntimeWorkService_RenewScheduleOccurrence_FullMethodName)
	if err != nil {
		return nil, err
	}
	result, err := server.service.RenewScheduleOccurrence(ctx, p, command.OccurrenceInput{
		OccurrenceRef: request.GetOccurrenceRef(), LeaseRef: request.GetLeaseRef(), Fence: request.GetFence(), Generation: request.GetGeneration(),
	})
	if err != nil {
		return nil, transportError(err)
	}
	return &controlplanev1.RenewScheduleOccurrenceResponse{Lease: castLease(result)}, nil
}

// FailScheduleOccurrence passes occurrence, lease, safe error and retryability to the failure
// command and returns its state and attempt.
// FailScheduleOccurrence передаёт срабатывание, lease, безопасную ошибку и возможность повтора
// команде отказа и возвращает состояние и попытку.
func (server *Server) FailScheduleOccurrence(ctx context.Context, request *controlplanev1.FailScheduleOccurrenceRequest) (*controlplanev1.FailScheduleOccurrenceResponse, error) {
	payload := command.OccurrenceInput{
		OccurrenceRef: request.GetOccurrenceRef(), LeaseRef: request.GetLeaseRef(), Fence: request.GetFence(),
		Generation: request.GetGeneration(), SafeErrorCode: request.GetSafeErrorCode(), Retryable: request.GetRetryable(),
	}
	return executeResponse(ctx, server.service, controlplanev1.RuntimeWorkService_FailScheduleOccurrence_FullMethodName, command.FailScheduleOccurrence, request.GetMutation(), payload, func(result command.Result) *controlplanev1.FailScheduleOccurrenceResponse {
		return &controlplanev1.FailScheduleOccurrenceResponse{State: mapString(result.Runtime, "state"), Attempt: int32(mapInt64(result.Runtime, "attempt"))}
	})
}

// ClaimIntegrationConnectionTests reads authorized connection-test claims for the workload and
// casts each with its typed test-claim projection.
// ClaimIntegrationConnectionTests читает авторизованные claims проверок подключения для workload и
// преобразует каждый типизированным преобразователем проверки.
func (server *Server) ClaimIntegrationConnectionTests(ctx context.Context, request *controlplanev1.ClaimIntegrationConnectionTestsRequest) (*controlplanev1.ClaimIntegrationConnectionTestsResponse, error) {
	p, err := principal(ctx, controlplanev1.RuntimeWorkService_ClaimIntegrationConnectionTests_FullMethodName)
	if err != nil {
		return nil, err
	}
	items, err := server.service.ClaimIntegrationConnectionTests(ctx, p, request.GetWorkloadInstance(), request.GetLimit())
	if err != nil {
		return nil, transportError(err)
	}
	response := &controlplanev1.ClaimIntegrationConnectionTestsResponse{}
	for _, item := range items {
		response.Claims = append(response.Claims, CastIntegrationConnectionTestClaim(item))
	}
	return response, nil
}

// CompleteIntegrationConnectionTest passes test outcome and exact lease bindings to the dedicated
// completion command and returns the resulting connection.
// CompleteIntegrationConnectionTest передаёт исход проверки и точные привязки lease отдельной
// команде завершения и возвращает полученное подключение.
func (server *Server) CompleteIntegrationConnectionTest(ctx context.Context, request *controlplanev1.CompleteIntegrationConnectionTestRequest) (*controlplanev1.CompleteIntegrationConnectionTestResponse, error) {
	discovery, valid := parseGitHubDiscovery(request.GetGithubDiscovery())
	if !valid {
		return nil, transportError(errs.ErrInvalid)
	}
	payload := command.IntegrationConnectionTestInput{TestRef: request.GetTestRef(), LeaseRef: request.GetLeaseRef(), Fence: request.GetFence(), Generation: request.GetGeneration(), Success: request.GetSuccess(), ResultSummary: request.GetResultSummary(), SafeErrorCode: request.GetSafeErrorCode(),
		GitHubDiscovery: discovery, GitHubSelectionDigest: request.GetGithubSelectionDigest()}
	return executeResponse(ctx, server.service, controlplanev1.RuntimeWorkService_CompleteIntegrationConnectionTest_FullMethodName, command.CompleteConnectionTest, request.GetMutation(), payload, func(result command.Result) *controlplanev1.CompleteIntegrationConnectionTestResponse {
		return &controlplanev1.CompleteIntegrationConnectionTestResponse{Connection: castConnection(*result.Connection)}
	})
}

// ResolveIntegrationInvocation passes invocation locators and bounded input to the authorized
// owner method and projects the resulting grant and resource scope.
// ResolveIntegrationInvocation передаёт ссылки вызова и ограниченный ввод авторизованному методу
// владельца и преобразует полученные grant и область ресурсов.
func (server *Server) ResolveIntegrationInvocation(ctx context.Context, request *controlplanev1.ResolveIntegrationInvocationRequest) (*controlplanev1.ResolveIntegrationInvocationResponse, error) {
	p, err := principal(ctx, controlplanev1.RuntimeWorkService_ResolveIntegrationInvocation_FullMethodName)
	if err != nil {
		return nil, err
	}
	result, err := server.service.ResolveIntegrationInvocation(ctx, p, map[string]string{"run_ref": request.GetRunRef(), "node_ref": request.GetNodeRef(), "connection_ref": request.GetConnectionRef(), "capability_key": request.GetCapabilityKey(), "idempotency_key": request.GetIdempotencyKey()}, asMap(request.GetBoundedInput()))
	if err != nil {
		return nil, transportError(err)
	}
	resourceScope, _ := result["resourceScope"].(map[string]string)
	return &controlplanev1.ResolveIntegrationInvocationResponse{
		InvocationRef: mapString(result, "invocationRef"), GrantRef: mapString(result, "grantRef"),
		Operation: mapString(result, "operation"), State: mapString(result, "state"), GateRef: mapString(result, "gateRef"),
		Risk: integrationRisk(mapString(result, "risk")), ResourceScope: &controlplanev1.IntegrationResourceScope{
			Kind: integrationResourceKind(mapString(result, "resourceKind")), Values: resourceScope,
			Digest: mapString(result, "resourceScopeDigest"),
		},
	}, nil
}

// ClaimIntegrationInvocations reads authorized invocation claims for the workload and returns
// their typed invocation projections.
// ClaimIntegrationInvocations читает авторизованные claims вызовов для workload и возвращает их
// типизированные представления вызова.
func (server *Server) ClaimIntegrationInvocations(ctx context.Context, request *controlplanev1.ClaimIntegrationInvocationsRequest) (*controlplanev1.ClaimIntegrationInvocationsResponse, error) {
	p, err := principal(ctx, controlplanev1.RuntimeWorkService_ClaimIntegrationInvocations_FullMethodName)
	if err != nil {
		return nil, err
	}
	var items []map[string]any
	if request.GetCapacity() != nil {
		if !managedKubernetesWireValid(request) {
			return nil, transportError(errs.ErrInvalid)
		}
		capacity := request.GetCapacity()
		items, err = server.service.ClaimIntegrationInvocationsWithCapacity(ctx, p, request.GetWorkloadInstance(), request.GetLimit(), value.IntegrationInvocationDeliveryCapacity{Ordinary: capacity.GetOrdinary(), Kubernetes: capacity.GetKubernetes(), SSH: capacity.GetSsh()})
	} else {
		items, err = server.service.ClaimIntegrationInvocations(ctx, p, request.GetWorkloadInstance(), request.GetLimit())
	}
	if err != nil {
		return nil, transportError(err)
	}
	response := &controlplanev1.ClaimIntegrationInvocationsResponse{}
	for _, item := range items {
		response.Claims = append(response.Claims, CastIntegrationInvocationClaim(item))
	}
	return response, nil
}

// GetIntegrationInvocation reads invocation state through the verified principal and returns safe
// outcome and effect-receipt locators.
// GetIntegrationInvocation читает состояние вызова с проверенным principal и возвращает безопасный
// исход и ссылки квитанции эффекта.
func (server *Server) GetIntegrationInvocation(ctx context.Context, request *controlplanev1.GetIntegrationInvocationRequest) (*controlplanev1.GetIntegrationInvocationResponse, error) {
	return queryResponse(ctx, controlplanev1.RuntimeWorkService_GetIntegrationInvocation_FullMethodName, func(p value.Principal) (*controlplanev1.GetIntegrationInvocationResponse, error) {
		result, err := server.service.GetIntegrationInvocation(ctx, p, request.GetInvocationRef())
		if err != nil {
			return nil, err
		}
		return castIntegrationInvocation(result)
	})
}

// CompleteIntegrationInvocation preserves unknown outcome and optional effect-receipt fields
// before executing completion with the exact lease tuple.
// CompleteIntegrationInvocation сохраняет неизвестный исход и поля необязательной квитанции
// эффекта до завершения с точным набором lease.
func (server *Server) CompleteIntegrationInvocation(ctx context.Context, request *controlplanev1.CompleteIntegrationInvocationRequest) (*controlplanev1.CompleteIntegrationInvocationResponse, error) {
	payload := command.IntegrationInvocationInput{InvocationRef: request.GetInvocationRef(), LeaseRef: request.GetLeaseRef(), Fence: request.GetFence(), Generation: request.GetGeneration(), Success: request.GetSuccess(), UnknownOutcome: request.GetUnknownOutcome(), ResultSummary: request.GetResultSummary(), SafeErrorCode: request.GetSafeErrorCode()}
	if receipt := request.GetEffectReceipt(); receipt != nil {
		payload.ReceiptRef = receipt.GetRef()
		payload.EffectKey = receipt.GetEffectKey()
		payload.InputDigest = receipt.GetInputDigest()
		payload.ProviderEffectRef = receipt.GetProviderEffectRef()
		payload.ResponseDigest = receipt.GetResponseDigest()
	}
	return executeResponse(ctx, server.service, controlplanev1.RuntimeWorkService_CompleteIntegrationInvocation_FullMethodName, command.CompleteIntegrationInvocation, request.GetMutation(), payload, func(result command.Result) *controlplanev1.CompleteIntegrationInvocationResponse {
		return &controlplanev1.CompleteIntegrationInvocationResponse{Run: castRun(*result.Run), Graph: castGraph(*result.Graph)}
	})
}

// CastIntegrationConnectionTestClaim projects exact definition and lease pins, package bytes and
// an optional typed credential revision from the owner claim.
// CastIntegrationConnectionTestClaim преобразует точные привязки определения и lease, байты пакета
// и необязательную типизированную ревизию credential из claim владельца.
func CastIntegrationConnectionTestClaim(item map[string]any) *controlplanev1.IntegrationConnectionTestClaim {
	configuration, _ := item["configuration"].(map[string]any)
	claim := &controlplanev1.IntegrationConnectionTestClaim{
		TestRef: mapString(item, "testRef"), ConnectionRef: mapString(item, "connectionRef"),
		DefinitionKey: mapString(item, "definitionKey"), PublicConfiguration: structure(configuration), Lease: castLease(item),
		DefinitionVersion: mapString(item, "definitionVersion"), DefinitionDigest: mapString(item, "definitionDigest"),
	}
	if page, ok := item["githubDiscoveryPage"].(int); ok {
		claim.GithubDiscoveryPage = int32(page)
	}
	claim.DefinitionPackage, _ = item["definitionPackage"].([]byte)
	if kind, exists := controlplanev1.IntegrationCredentialDeliveryKind_value["INTEGRATION_CREDENTIAL_DELIVERY_KIND_"+mapString(item, "credentialDeliveryKind")]; exists {
		claim.CredentialDeliveryKind = controlplanev1.IntegrationCredentialDeliveryKind(kind)
	}
	claim.BrokerIdentityPurpose = castIntegrationClaimBrokerPurpose(item)
	claim.BrokerIdentityRef, claim.BrokerIdentityRevision = mapString(item, "brokerIdentityRef"), mapInt64(item, "brokerIdentityRevision")
	claim.InputDigest = mapString(item, "inputDigest")
	keys, _ := item["personalReadProbeCapabilityKeys"].([]string)
	claim.PersonalReadProbeCapabilityKeys = append([]string(nil), keys...)
	profiles, _ := item["personalObservationProfiles"].([]string)
	for _, profile := range profiles {
		value := controlplanev1.PersonalIntegrationCredentialObservationProfile_PERSONAL_INTEGRATION_CREDENTIAL_OBSERVATION_PROFILE_UNSPECIFIED
		if profile == "GITLAB_PROJECT_WRITE_SCOPE_V1" {
			value = controlplanev1.PersonalIntegrationCredentialObservationProfile_PERSONAL_INTEGRATION_CREDENTIAL_OBSERVATION_PROFILE_GITLAB_PROJECT_WRITE_SCOPE_V1
		}
		if profile == integrationpackage.CredentialObservationGrafanaPermissionsV1 {
			value = controlplanev1.PersonalIntegrationCredentialObservationProfile_PERSONAL_INTEGRATION_CREDENTIAL_OBSERVATION_PROFILE_GRAFANA_CURRENT_PERMISSIONS_V1
		}
		if profile == integrationpackage.CredentialObservationSentryScopesV1 {
			value = controlplanev1.PersonalIntegrationCredentialObservationProfile_PERSONAL_INTEGRATION_CREDENTIAL_OBSERVATION_PROFILE_SENTRY_TOKEN_SCOPES_V1
		}
		claim.PersonalObservationProfiles = append(claim.PersonalObservationProfiles, value)
	}
	deniedKeys, _ := item["personalDeniedWriteCapabilityKeys"].([]string)
	claim.PersonalDeniedWriteCapabilityKeys = append([]string(nil), deniedKeys...)
	if credential, ok := item["credential"].(entity.IntegrationCredentialRevision); ok {
		claim.CredentialRevision = castIntegrationCredential(credential)
	}
	return claim
}

// CastIntegrationInvocationClaim projects exact definition, grant, resource-scope, effect and
// lease pins with optional typed credential metadata.
// CastIntegrationInvocationClaim преобразует точные привязки определения, grant, области ресурсов,
// эффекта и lease с необязательными типизированными метаданными credential.
func CastIntegrationInvocationClaim(item map[string]any) *controlplanev1.IntegrationInvocationClaim {
	configuration, _ := item["configuration"].(map[string]any)
	boundedInput, _ := item["boundedInput"].(map[string]any)
	resourceScope, _ := item["resourceScope"].(map[string]string)
	claim := &controlplanev1.IntegrationInvocationClaim{
		InvocationRef: mapString(item, "invocationRef"), DefinitionKey: mapString(item, "definitionKey"),
		ConnectionRef: mapString(item, "connectionRef"), CapabilityKey: mapString(item, "capabilityKey"),
		PublicConfiguration: structure(configuration), BoundedInput: structure(boundedInput), Lease: castLease(item),
		DefinitionVersion: mapString(item, "definitionVersion"), DefinitionDigest: mapString(item, "definitionDigest"),
		Operation: mapString(item, "operation"), Risk: integrationRisk(mapString(item, "risk")),
		ApprovalPolicy: integrationApprovalPolicy(mapString(item, "approvalPolicy")),
		GrantRef:       mapString(item, "grantRef"), GrantVersion: mapInt64(item, "grantVersion"),
		ResourceScope: &controlplanev1.IntegrationResourceScope{
			Kind: integrationResourceKind(mapString(item, "resourceKind")), Values: resourceScope,
			Digest: mapString(item, "resourceScopeDigest"),
		},
		EffectKey: mapString(item, "effectKey"), InputDigest: mapString(item, "inputDigest"),
		WorkMode: controlplanev1.IntegrationInvocationWorkMode(controlplanev1.IntegrationInvocationWorkMode_value["INTEGRATION_INVOCATION_WORK_MODE_"+mapString(item, "workMode")]),
	}
	claim.DefinitionPackage, _ = item["definitionPackage"].([]byte)
	if kind, exists := controlplanev1.IntegrationCredentialDeliveryKind_value["INTEGRATION_CREDENTIAL_DELIVERY_KIND_"+mapString(item, "credentialDeliveryKind")]; exists {
		claim.CredentialDeliveryKind = controlplanev1.IntegrationCredentialDeliveryKind(kind)
	}
	claim.BrokerIdentityPurpose = castIntegrationClaimBrokerPurpose(item)
	claim.BrokerIdentityRef, claim.BrokerIdentityRevision = mapString(item, "brokerIdentityRef"), mapInt64(item, "brokerIdentityRevision")
	claim.SshComposeSnapshot, _ = item["sshSnapshot"].([]byte)
	claim.CredentialAdmissionRequired, _ = item["credentialAdmissionRequired"].(bool)
	claim.ResourcePermissionProfile = castIntegrationResourcePermissionProfile(mapString(item, "resourcePermissionProfile"))
	claim.SshComposePermit, _ = item["sshPermit"].([]byte)
	if credential, ok := item["credential"].(entity.IntegrationCredentialRevision); ok {
		claim.CredentialRevision = castIntegrationCredential(credential)
	}
	return claim
}

// castIntegrationClaimBrokerPurpose preserves absent metadata as unspecified while refusing explicit malformed or future purpose values.
// An unknown purpose must not disappear into TOKEN/NONE when the gateway checks the closed union.
// castIntegrationClaimBrokerPurpose сохраняет absent metadata как unspecified, отклоняя explicit malformed либо future purpose.
// Unknown purpose не исчезает внутри TOKEN/NONE при проверке closed union в gateway.
func castIntegrationClaimBrokerPurpose(item map[string]any) controlplanev1.IntegrationBrokerIdentityPurpose {
	raw, present := item["brokerIdentityPurpose"]
	if !present {
		return 0
	}
	purpose, valid := raw.(string)
	if !valid {
		return controlplanev1.IntegrationBrokerIdentityPurpose(-1)
	}
	if purpose == "" {
		return 0
	}
	value, known := controlplanev1.IntegrationBrokerIdentityPurpose_value["INTEGRATION_BROKER_IDENTITY_PURPOSE_"+purpose]
	if !known || value == 0 {
		return controlplanev1.IntegrationBrokerIdentityPurpose(-1)
	}
	return controlplanev1.IntegrationBrokerIdentityPurpose(value)
}

// castIntegrationResourcePermissionProfile preserves unknown owner metadata as an invalid enum,
// so a mismatched consumer cannot silently downgrade a mandatory check to the legacy profile.
// castIntegrationResourcePermissionProfile сохраняет неизвестные owner metadata неверным enum,
// чтобы несовместимый consumer не понизил обязательную проверку до прежнего профиля.
func castIntegrationResourcePermissionProfile(profile string) controlplanev1.IntegrationCredentialResourcePermissionProfile {
	if profile == "" {
		return controlplanev1.IntegrationCredentialResourcePermissionProfile_INTEGRATION_CREDENTIAL_RESOURCE_PERMISSION_PROFILE_UNSPECIFIED
	}
	value, exists := controlplanev1.IntegrationCredentialResourcePermissionProfile_value["INTEGRATION_CREDENTIAL_RESOURCE_PERMISSION_PROFILE_"+profile]
	if !exists || value == 0 {
		return controlplanev1.IntegrationCredentialResourcePermissionProfile(-1)
	}
	return controlplanev1.IntegrationCredentialResourcePermissionProfile(value)
}

// castSchedulingBudget copies scalar resource observations; owner validation remains mandatory.
// It never reads names, configuration or credential contents from Kubernetes.
// castSchedulingBudget копирует числовые наблюдения ресурсов; проверка владельцем обязательна.
// Имена, конфигурация и содержимое credentials Kubernetes не читаются.
func castSchedulingBudget(node *controlplanev1.RuntimeNodeCapacity) command.RuntimeNodeCapacity {
	return command.RuntimeNodeCapacity{CPU: node.GetCpuMilli(), Memory: node.GetMemoryBytes(), Ephemeral: node.GetEphemeralStorageBytes(), Pods: node.GetPodSlots(), TotalCPU: node.GetTotalCpuMilli(), TotalMemory: node.GetTotalMemoryBytes(), TotalEphemeral: node.GetTotalEphemeralStorageBytes(), TotalPods: node.GetTotalPodSlots()}
}
