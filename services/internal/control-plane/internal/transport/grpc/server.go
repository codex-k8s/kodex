// Package grpc реализует внутренний gRPC transport web-first control-plane.
package grpc

import (
	"context"
	"errors"
	"fmt"
	"strings"

	controlplanev1 "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/libs/go/managedkubernetes"
	sttv1 "github.com/codex-k8s/kodex/libs/go/sttapi/gen/stt/v1"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/authorization"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	platformservice "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/platform"
	roleimageservice "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/roleimage"
	workflowservice "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/workflow"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/query"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/structpb"
)

const (
	// controlPlaneErrorDomain pins the ErrorInfo domain for the safe reason details emitted by this
	// transport.
	// controlPlaneErrorDomain закрепляет ErrorInfo domain безопасных reason details этого transport.
	controlPlaneErrorDomain = "kodex.control-plane"
	// freshAuthenticationRequiredReason names the closed fresh-authentication reason attached to a
	// PermissionDenied response.
	// freshAuthenticationRequiredReason обозначает закрытый fresh-authentication reason ответа
	// PermissionDenied.
	freshAuthenticationRequiredReason = "FRESH_AUTHENTICATION_REQUIRED"
	// resourceInUseReason names the closed resource-in-use reason attached to a FailedPrecondition
	// response.
	// resourceInUseReason обозначает закрытый resource-in-use reason ответа FailedPrecondition.
	resourceInUseReason = "RESOURCE_IN_USE"
)

// Server adapts generated control-plane RPCs to the platform and role-image domain services;
// embedded unimplemented servers preserve unsupported RPC behavior.
// Server адаптирует generated control-plane RPC к platform и role-image domain services;
// встроенные unimplemented servers сохраняют поведение неподдержанных RPC.
type Server struct {
	controlplanev1.UnimplementedManagedSSHIdentitySetupServiceServer
	controlplanev1.UnimplementedManagedSSHOwnerServiceServer
	controlplanev1.UnimplementedPersonalIntegrationCredentialServiceServer
	controlplanev1.UnimplementedApplicationReleaseServiceServer
	controlplanev1.UnimplementedPersonalEmailMailboxServiceServer
	controlplanev1.UnimplementedOIDCSessionServiceServer
	sttv1.UnimplementedTranscriptionAuthorityServiceServer
	sttv1.UnimplementedTranscriptionPolicyProjectionServiceServer
	controlplanev1.UnimplementedPlatformQueryServiceServer
	controlplanev1.UnimplementedPlatformCommandServiceServer
	controlplanev1.UnimplementedSystemAssistantServiceServer
	controlplanev1.UnimplementedRuntimeWorkServiceServer
	controlplanev1.UnimplementedWorkflowDeliveryServiceServer
	controlplanev1.UnimplementedManagedConfigurationSourceWorkServiceServer
	controlplanev1.UnimplementedManagedConfigurationGitWriteBackWorkServiceServer
	controlplanev1.UnimplementedRepositoryBundlePublicationServiceServer
	controlplanev1.UnimplementedRuntimeSecretWorkServiceServer
	controlplanev1.UnimplementedProviderCredentialRenewalWorkServiceServer
	controlplanev1.UnimplementedRuntimeSecretDraftWorkServiceServer
	controlplanev1.UnimplementedSessionArchiveWorkServiceServer
	controlplanev1.UnimplementedWorkspaceVolumeWorkServiceServer
	controlplanev1.UnimplementedManagedKubernetesFileServiceServer
	controlplanev1.UnimplementedManagedKubernetesOwnerServiceServer
	controlplanev1.UnimplementedManagedKubernetesIdentitySetupServiceServer
	controlplanev1.UnimplementedManagedKubernetesResourceMaterialServiceServer
	controlplanev1.UnimplementedManagedKubernetesStreamInputServiceServer
	controlplanev1.UnimplementedManagedKubernetesToolServiceServer
	controlplanev1.UnimplementedManagedKubernetesCaptureServiceServer
	controlplanev1.UnimplementedManagedKubernetesStreamOutputServiceServer
	controlplanev1.UnimplementedManagedKubernetesPortForwardConnectionServiceServer
	controlplanev1.UnimplementedInteractionWorkServiceServer
	controlplanev1.UnimplementedAccessServiceServer
	service         *platformservice.Service
	roleImages      *roleimageservice.Service
	completionSlots chan struct{}
}

// NewServer requires both domain services before constructing the transport without opening
// listeners or creating its own lifecycle.
// NewServer требует оба domain services до создания transport без открытия listeners либо
// собственного lifecycle.
func NewServer(service *platformservice.Service, roleImages *roleimageservice.Service) (*Server, error) {
	if service == nil || roleImages == nil {
		return nil, errors.New("platform and role image services are required")
	}
	return &Server{service: service, roleImages: roleImages, completionSlots: make(chan struct{}, 2)}, nil
}

// principal resolves the already verified exact-method domain principal and maps any
// missing/invalid authorization context to one fixed Unauthenticated error.
// principal разрешает уже проверенный доменный principal точного метода и отображает отсутствующий
// либо неверный authorization context в фиксированный Unauthenticated.
func principal(ctx context.Context, method string) (value.Principal, error) {
	result, err := authorization.Principal(ctx, method)
	if err != nil {
		return value.Principal{}, status.Error(codes.Unauthenticated, "verified authorization context is required")
	}
	return result, nil
}

// requestLocale accepts a single display hint from the verified web gateway, never a permission.
// requestLocale принимает единственную языковую подсказку проверенного веб-шлюза без влияния на права.
func requestLocale(ctx context.Context, workload string) string {
	if workload != "control-api-gateway" {
		return ""
	}
	values := metadata.ValueFromIncomingContext(ctx, "x-kodex-ui-locale")
	if len(values) == 1 && (values[0] == "ru" || values[0] == "en") {
		return values[0]
	}
	return ""
}

// mutation copies expected-version presence and trims the idempotency key; nil input yields an
// empty domain mutation without assigning authority.
// mutation копирует presence expected version и обрезает idempotency key; nil input даёт пустую
// доменную mutation без назначения полномочий.
func mutation(input *controlplanev1.MutationContext) value.Mutation {
	if input == nil {
		return value.Mutation{}
	}
	return value.Mutation{IdempotencyKey: strings.TrimSpace(input.GetIdempotencyKey()), ExpectedVersion: input.ExpectedVersion}
}

// page defaults nil or zero-sized pages to fifty while preserving the supplied token and leaving
// invalid nonzero size checks to the domain.
// page назначает размер пятьдесят для nil либо zero-sized page, сохраняя token и оставляя проверку
// неверного ненулевого размера домену.
func page(input *controlplanev1.PageRequest) query.Page {
	if input == nil {
		return query.Page{Size: 50}
	}
	size := input.GetPageSize()
	if size == 0 {
		size = 50
	}
	return query.Page{Size: size, Token: input.GetPageToken()}
}

// asMap converts a protobuf Struct to a domain map and returns a nonnil empty map for absent
// input.
// asMap преобразует protobuf Struct в доменную map и возвращает nonnil пустую map для
// отсутствующего input.
func asMap(input *structpb.Struct) map[string]any {
	if input == nil {
		return map[string]any{}
	}
	return input.AsMap()
}

// enumSuffix removes the requested generated enum prefix without validating the remaining value or
// inventing a fallback.
// enumSuffix снимает заданный generated enum prefix без проверки остатка либо назначения fallback.
func enumSuffix(value fmt.Stringer, prefix string) string {
	return strings.TrimPrefix(value.String(), prefix)
}

// domainProjectPermissions drops only UNSPECIFIED project permissions and preserves the order of
// remaining enum suffixes for domain validation.
// domainProjectPermissions отбрасывает только UNSPECIFIED project permissions и сохраняет порядок
// остальных enum suffixes для доменной проверки.
func domainProjectPermissions(values []controlplanev1.ProjectPermission) []string {
	result := make([]string, 0, len(values))
	for _, item := range values {
		if item == controlplanev1.ProjectPermission_PROJECT_PERMISSION_UNSPECIFIED {
			continue
		}
		result = append(result, enumSuffix(item, "PROJECT_PERMISSION_"))
	}
	return result
}

// runTarget maps only agent/workflow oneof targets with their display name, returning an empty
// target for absent or unsupported variants.
// runTarget преобразует только agent и workflow oneof targets с display name, возвращая пустую
// цель для отсутствующего либо неподдержанного варианта.
func runTarget(input *controlplanev1.RunTarget) entity.RunTarget {
	if input == nil {
		return entity.RunTarget{}
	}
	switch target := input.Target.(type) {
	case *controlplanev1.RunTarget_AgentRef:
		return entity.RunTarget{Type: "AGENT", Ref: target.AgentRef, Name: input.GetDisplayName()}
	case *controlplanev1.RunTarget_WorkflowRef:
		return entity.RunTarget{Type: "WORKFLOW", Ref: target.WorkflowRef, Name: input.GetDisplayName()}
	default:
		return entity.RunTarget{}
	}
}

// domainWorkflowVersion copies workflow draft fields, allocates missing input/step keys and
// derives sequential/parallel dependencies while leaving semantic graph and authority validation
// to the domain.
// domainWorkflowVersion копирует workflow draft fields, назначает недостающие input и step keys и
// выводит sequential и parallel dependencies, оставляя проверку семантики графа и полномочий
// домену.
func domainWorkflowVersion(input *controlplanev1.WorkflowVersion) *entity.WorkflowVersion {
	if input == nil {
		return nil
	}
	result := &entity.WorkflowVersion{
		Ref:                   input.GetRef(),
		Name:                  input.GetName(),
		Purpose:               input.GetPurpose(),
		CoordinatorAgentRef:   input.GetCoordinatorAgentRef(),
		VersionNumber:         input.GetRevision(),
		Concurrency:           input.GetMaxConcurrency(),
		TimeoutSeconds:        int64(input.GetTimeoutSeconds()),
		CompletionCriteria:    input.GetCompletionCriteria(),
		ExecutionMode:         input.GetExecutionMode(),
		ResultEvidenceProfile: input.GetResultEvidenceProfile(),
		ReworkPolicy:          input.GetReworkPolicy(),
	}
	knownInputKeys := make(map[string]struct{}, len(input.GetInputFields()))
	for _, item := range input.GetInputFields() {
		if item.GetKey() != "" {
			knownInputKeys[item.GetKey()] = struct{}{}
		}
	}
	nextInputKey := 1
	for _, item := range input.GetInputFields() {
		key := item.GetKey()
		if key == "" {
			for {
				key = fmt.Sprintf("field-%03d", nextInputKey)
				nextInputKey++
				if _, exists := knownInputKeys[key]; !exists {
					break
				}
			}
			knownInputKeys[key] = struct{}{}
		}
		result.Inputs = append(result.Inputs, entity.WorkflowInputField{Key: key, Label: item.GetLabel(), Type: item.GetValueType(), Help: item.GetDescription(), Required: item.GetRequired(), Options: append([]string(nil), item.GetOptions()...)})
	}
	parallelGroupDependencies := map[int32][]string{}
	frontier := []string{}
	for index, item := range input.GetSteps() {
		stepKey := item.GetRef()
		if stepKey == "" {
			stepKey = fmt.Sprintf("step-%03d", index+1)
		}
		dependencies := append([]string(nil), frontier...)
		if item.GetParallel() {
			if groupDependencies, exists := parallelGroupDependencies[item.GetParallelGroup()]; exists {
				dependencies = append([]string(nil), groupDependencies...)
			} else {
				parallelGroupDependencies[item.GetParallelGroup()] = append([]string(nil), frontier...)
				frontier = nil
			}
			frontier = append(frontier, stepKey)
		} else {
			parallelGroupDependencies = map[int32][]string{}
			frontier = []string{stepKey}
		}
		if input.GetExecutionMode() == workflowservice.ServerDAGV1 {
			dependencies = append([]string(nil), item.GetDependsOn()...)
		}
		step := entity.WorkflowStep{
			Key: stepKey, Position: item.GetPosition(), Name: item.GetName(), AgentRef: item.GetAgentRef(),
			Instructions: item.GetPurpose(), Parallel: item.GetParallel(), ParallelGroup: item.GetParallelGroup(),
			TimeoutSeconds: item.GetTimeoutSeconds(), ExpectedResult: item.GetExpectedResult(), HumanGateAfter: item.GetHumanGate(),
			DependsOn: dependencies, RequiredCapabilityKeys: append([]string(nil), item.GetRequiredCapabilityKeys()...),
			ApprovalTimeoutSeconds: item.ApprovalTimeoutSeconds,
		}
		for _, requirement := range item.GetResultRequirements() {
			step.ResultRequirements = append(step.ResultRequirements, entity.WorkflowResultRequirement{Branch: requirement.GetBranch(), EvidenceKey: requirement.GetEvidenceKey(), Key: requirement.GetKey(), Kind: requirement.GetKind(), FileName: requirement.GetFileName(), MediaType: requirement.GetMediaType(), Repository: requirement.GetRepository(), SubjectStepKey: requirement.GetSubjectStepKey(), SubjectResultKey: requirement.GetSubjectResultKey(), Operation: requirement.GetOperation(), TargetRef: requirement.GetTargetRef()})
		}
		for _, decision := range item.GetGateDecisions() {
			step.GateDecisions = append(step.GateDecisions, enumSuffix(decision, "OWNER_GATE_DECISION_"))
		}
		result.Steps = append(result.Steps, step)
		result.AgentRefs = append(result.AgentRefs, item.GetAgentRef())
	}
	return result
}

// execute binds the exact-method principal and mutation to a specialized command, supplies the
// bounded correlation-derived fallback idempotency key and maps domain errors without moving the
// owner transaction.
// execute связывает principal точного метода и mutation со специализированной командой, назначает
// ограниченный correlation-derived fallback idempotency key и преобразует доменные ошибки без
// переноса owner transaction.
func execute(ctx context.Context, service *platformservice.Service, method string, kind command.Kind, requestMutation *controlplanev1.MutationContext, payload any) (command.Result, error) {
	p, err := principal(ctx, method)
	if err != nil {
		return command.Result{}, err
	}
	ctx = value.WithPresentationLocale(ctx, requestLocale(ctx, p.CallerWorkload))
	commandMutation := mutation(requestMutation)
	if commandMutation.IdempotencyKey == "" {
		commandMutation.IdempotencyKey = "rpc-" + p.CorrelationRef
		if len(commandMutation.IdempotencyKey) > 128 {
			commandMutation.IdempotencyKey = commandMutation.IdempotencyKey[:128]
		}
	}
	result, err := service.Execute(ctx, command.Command{Kind: kind, Principal: p, Mutation: commandMutation, Payload: payload})
	if err != nil {
		if kind == command.CreateAgent {
			return command.Result{}, initialInstructionError(err)
		}
		if kind == command.ProposeAssistantPlan {
			return command.Result{}, assistantPlanTransportError(err)
		}
		return command.Result{}, transportError(err)
	}
	return result, nil
}

// transportError maps ordered context/domain error categories to fixed gRPC codes/messages and
// selected closed reasons, discarding arbitrary error text and using Internal for unknown errors.
// transportError отображает упорядоченные context и domain error categories в фиксированные gRPC
// codes и messages и выбранные закрытые reasons, отбрасывая произвольный error text и используя
// Internal для неизвестной ошибки.
func transportError(err error) error {
	var preflight *platformservice.IntegrationCredentialPreflightError
	var kubernetesApproval *platformservice.KubernetesApprovalRequiredError
	switch {
	case err == nil:
		return nil
	case errors.Is(err, errs.ErrArtifactScannerUnavailable):
		return statusErrorWithReason(codes.Unavailable, "artifact scanner is unavailable", "ARTIFACT_SCANNER_UNAVAILABLE")
	case errors.Is(err, context.Canceled):
		return status.Error(codes.Canceled, "request was canceled")
	case errors.Is(err, context.DeadlineExceeded):
		return status.Error(codes.DeadlineExceeded, "request deadline exceeded")
	case errors.Is(err, errs.ErrInvalid):
		return status.Error(codes.InvalidArgument, "request is invalid")
	case errors.Is(err, errs.ErrUnauthorized):
		return status.Error(codes.Unauthenticated, "authentication is required")
	case errors.Is(err, errs.ErrFreshAuthenticationRequired):
		return statusErrorWithReason(codes.PermissionDenied, "fresh authentication is required", freshAuthenticationRequiredReason)
	case errors.Is(err, errs.ErrForbidden):
		return status.Error(codes.PermissionDenied, "operation is not permitted")
	case errors.Is(err, errs.ErrNotFound):
		return status.Error(codes.NotFound, "resource was not found")
	case errors.Is(err, errs.ErrVersionMismatch):
		return status.Error(codes.Aborted, "resource version is stale")
	case errors.Is(err, errs.ErrIdempotencyReuse):
		return status.Error(codes.AlreadyExists, "idempotency key was reused with a different intent")
	case errors.Is(err, errs.ErrProtected):
		return status.Error(codes.FailedPrecondition, "protected system resource cannot be changed")
	case errors.Is(err, errs.ErrArtifactPurgeReconciliationRequired):
		return statusErrorWithReason(codes.FailedPrecondition, errs.ErrArtifactPurgeReconciliationRequired.Error(), errs.ArtifactPurgeReconciliationReason)
	case errors.Is(err, errs.ErrKubernetesStagingReconciliationRequired):
		return statusErrorWithReason(codes.FailedPrecondition, "Kubernetes staging reconciliation is required", managedkubernetes.ProjectStagingReconciliationReason)
	case errors.Is(err, errs.ErrResourceInUse):
		return statusErrorWithReason(codes.FailedPrecondition, "resource is in use", resourceInUseReason)
	case errors.Is(err, errs.ErrPersonalModelAccountRequired):
		return statusErrorWithReason(codes.FailedPrecondition, errs.ErrPersonalModelAccountRequired.Error(), "PERSONAL_MODEL_ACCOUNT_REQUIRED")
	case errors.Is(err, errs.ErrInstallationMaintenance):
		return statusErrorWithReason(codes.FailedPrecondition, errs.ErrInstallationMaintenance.Error(), "INSTALLATION_MAINTENANCE")
	case errors.Is(err, errs.ErrLaunchImageReview):
		return statusErrorWithReason(codes.FailedPrecondition, "role image requires review", errs.LaunchImageReview)
	case errors.Is(err, errs.ErrWorkspaceSnapshotFailed):
		return statusErrorWithReason(codes.FailedPrecondition, errs.ErrWorkspaceSnapshotFailed.Error(), errs.WorkspaceSnapshotFailedReason)
	case errors.Is(err, errs.ErrCapabilityRequired):
		return status.Error(codes.FailedPrecondition, "required capability is not enabled")
	case errors.Is(err, errs.ErrAlreadyResolved):
		return status.Error(codes.FailedPrecondition, "resource is already resolved")
	case errors.Is(err, errs.ErrUnavailable) && errors.As(err, &kubernetesApproval):
		return status.Error(codes.Unavailable, kubernetesApprovalUnavailableMessage)
	case errors.As(err, &kubernetesApproval):
		if !managedkubernetes.ValidLocator(kubernetesApproval.GateRef) || !managedkubernetes.ValidLocator(kubernetesApproval.ChildRef) || !managedkubernetes.ValidLocator(kubernetesApproval.PlanRef) || len(kubernetesApproval.GateRef) > 96 || len(kubernetesApproval.ChildRef) > 96 || len(kubernetesApproval.PlanRef) > 96 {
			return status.Error(codes.Unavailable, kubernetesApprovalUnavailableMessage)
		}
		base := status.New(codes.FailedPrecondition, platformservice.KubernetesApprovalRequiredMessage)
		withDetails, detailErr := base.WithDetails(&errdetails.ErrorInfo{Domain: controlPlaneErrorDomain, Reason: platformservice.KubernetesApprovalRequiredReason, Metadata: map[string]string{"gateRef": kubernetesApproval.GateRef, "childRef": kubernetesApproval.ChildRef, "planRef": kubernetesApproval.PlanRef}})
		if detailErr != nil {
			return status.Error(codes.Unavailable, kubernetesApprovalUnavailableMessage)
		}
		return withDetails.Err()
	case errors.Is(err, errs.ErrFileSizeLimitExceeded):
		return statusErrorWithReason(codes.ResourceExhausted, errs.ErrFileSizeLimitExceeded.Error(), "FILE_SIZE_LIMIT_EXCEEDED")
	case errors.Is(err, errs.ErrKubernetesStagingQuota):
		return statusErrorWithReason(codes.ResourceExhausted, errs.ErrKubernetesStagingQuota.Error(), managedkubernetes.ReasonStagingQuotaExceeded)
	case errors.Is(err, errs.ErrKubernetesConfigurationPlanUnsupported):
		return statusErrorWithReason(codes.FailedPrecondition, managedkubernetes.ConfigurationPlanUnsupportedMessage, managedkubernetes.ConfigurationPlanUnsupportedReason)
	case errors.Is(err, errs.ErrLegacyReworkScopeUnsupported):
		return statusErrorWithReason(codes.FailedPrecondition, "legacy rework operation scope is unsupported", "LEGACY_REWORK_SCOPE_UNSUPPORTED")
	case errors.Is(err, errs.ErrLegacyReworkWrite):
		return statusErrorWithReason(codes.FailedPrecondition, "legacy rework requires write reconciliation", "LEGACY_REWORK_WRITE_REQUIRES_RECONCILIATION")
	case errors.Is(err, errs.ErrLegacyReworkParentBusy):
		return statusErrorWithReason(codes.FailedPrecondition, "legacy rework coordinator is executing", "LEGACY_REWORK_PARENT_BUSY")
	case errors.Is(err, errs.ErrLegacyReworkDeliveryBlocked):
		return statusErrorWithReason(codes.FailedPrecondition, "legacy rework delivery is blocked", "LEGACY_REWORK_DELIVERY_BLOCKED")
	case errors.Is(err, errs.ErrLegacyReworkReadLimit):
		return statusErrorWithReason(codes.FailedPrecondition, "legacy rework exceeds readable input budget", "LEGACY_REWORK_READ_LIMIT")
	case errors.As(err, &preflight):
		return personalCredentialPreflightError(preflight)
	case errors.Is(err, errs.ErrConflict):
		return status.Error(codes.Aborted, "resource state changed")
	case errors.Is(err, errs.ErrProviderCatalogTooLarge):
		return statusErrorWithReason(codes.Unavailable, "provider catalog exceeds its bound", "PROVIDER_CATALOG_TOO_LARGE")
	case errors.Is(err, errs.ErrUnavailable):
		return status.Error(codes.Unavailable, "operation is temporarily unavailable")
	default:
		return status.Error(codes.Internal, "control-plane operation failed")
	}
}

// statusErrorWithReason attaches one domain-scoped ErrorInfo reason to a status and retains the
// base status if detail encoding fails.
// statusErrorWithReason прикрепляет один domain-scoped ErrorInfo reason к status и сохраняет base
// status при ошибке кодирования details.
func statusErrorWithReason(code codes.Code, message, reason string) error {
	base := status.New(code, message)
	withDetails, err := base.WithDetails(&errdetails.ErrorInfo{Reason: reason, Domain: controlPlaneErrorDomain})
	if err != nil {
		return base.Err()
	}
	return withDetails.Err()
}
