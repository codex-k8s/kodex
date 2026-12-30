package platform

import (
	"context"
	"errors"
	"strings"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/jackc/pgx/v5"
)

// authorizeCommand routes typed commands through specialized current owner boundaries before
// generic permission/target evaluation. Explicit runtime completion/claim kinds defer
// lease/fence/lifecycle authority to their handlers; nil here is not blanket execution permission.
// Generic denials hide resources, project-signed lifecycle stays scoped, and capability/grant
// enablement plus retry/publication/binding actions get fresh checks before receipt replay can
// preserve stale rights.
// authorizeCommand направляет typed commands через специализированные текущие owner boundaries до
// общей проверки permission/target. Явные runtime completion/claim kinds оставляют
// lease/fence/lifecycle authority своим handlers; nil здесь не даёт универсального права
// исполнения. Generic denials скрывают ресурсы, project-signed lifecycle сохраняет scope,
// capability/grant enablement и retry/publication/binding действия проходят свежие проверки до
// сохранения устаревших прав receipt replay.
func (repository *Repository) authorizeCommand(ctx context.Context, tx pgx.Tx, current scope, input command.Command) error {
	if a, ok := input.Payload.(command.AutomationInput); ok {
		return repository.authorizeAutomation(ctx, tx, current, input, a)
	}
	if input.Kind == command.SubmitProviderRouteRegistration || input.Kind == command.CancelProviderRouteRegistration ||
		input.Kind == command.ApproveProviderRouteRegistration || input.Kind == command.DeclineProviderRouteRegistration {
		return repository.authorizeProviderRouteRegistration(ctx, tx, current, input)
	}
	if input.Kind == command.RequestInstallationBackup {
		return repository.authorizeInstallationOperation(ctx, tx, current, input, "platform.command.maintenance.backup")
	}
	if input.Kind == command.RequestInstallationAvailability {
		return repository.authorizeInstallationOperation(ctx, tx, current, input, "platform.command.maintenance.availability")
	}
	if input.Kind == command.SetMaintenanceMode {
		return repository.authorizeMaintenanceChange(ctx, tx, current, input)
	}
	if input.Kind == command.UpdateBranding {
		if input.Principal.CallerWorkload != "control-api-gateway" || input.Principal.Permission != "platform.command.branding.update" || current.authorityProjectID != "" {
			return errs.ErrForbidden
		}
		return repository.requireAccess(ctx, tx, current, "organization.manage", organizationTarget(current.organizationRef))
	}
	if payload, ok := input.Payload.(command.ProviderAccountInput); ok {
		if input.Kind == command.CreateProviderAccount {
			if profile := repository.configuredModelProvider(payload.DefinitionKey); profile != nil && runtimecontract.IsLocalModelProviderURL(profile.BaseURL) {
				if input.Principal.CallerWorkload != "control-api-gateway" || input.Principal.Permission != "platform.command.provider-accounts.create" ||
					payload.Personal || current.authorityProjectID != "" || payload.ExpectedRegistrationSHA256 == "" {
					return errs.ErrForbidden
				}
				if err := repository.requireRouteDecision(ctx, tx, current); err != nil {
					return err
				}
			}
			if payload.Personal {
				if input.Principal.CallerWorkload != "control-api-gateway" || current.authorityProjectID != "" || current.role == "SYSTEM" {
					return errs.ErrForbidden
				}
				return nil
			}
		} else if payload.AccountRef != "" {
			personal, err := personalModelAccount(ctx, tx, current, payload.AccountRef)
			if err != nil {
				return err
			}
			if personal {
				if input.Principal.CallerWorkload != "control-api-gateway" {
					return errs.ErrNotFound
				}
				switch input.Kind {
				case command.AuthorizeProviderAPIKey, command.VerifyProviderAuthorization,
					command.RevokeProviderAccount, command.DeleteProviderAccount, command.SetProviderAccountEnabled:
					return nil
				default:
					return errs.ErrForbidden
				}
			}
		}
	}
	if input.Kind == command.CreatePersonalEmailMailboxConnection {
		return authorizePersonalEmailConnectionTx(ctx, tx, current, input)
	}
	if input.Kind == command.ConfigureEmailCredential {
		if input.Principal.CallerWorkload != "control-api-gateway" || input.Principal.Permission != "platform.command.email-mailbox.configure-credential" || current.authorityProjectID != "" {
			return errs.ErrForbidden
		}
		payload, ok := input.Payload.(command.EmailCredentialInput)
		if !ok || payload.OwnerGeneration < 1 {
			return errs.ErrInvalid
		}
		if err := repository.requireAccess(ctx, tx, current, "integration.manage", entity.AccessScope{Kind: "RESOURCE_INSTANCE", ResourceKind: "INTEGRATION", ResourceRef: payload.ConnectionRef}); err != nil {
			return errs.ErrNotFound
		}
		owner, err := requireEmailMailboxManagerTx(ctx, tx, current, payload.ConnectionRef)
		if err != nil {
			return err
		}
		if owner.state != "ACTIVE" || owner.owner.Generation != payload.OwnerGeneration {
			return errs.ErrForbidden
		}
		return nil
	}
	if emailMailboxOwnershipCommand(input.Kind) {
		return repository.authorizeEmailMailboxOwnershipTx(ctx, tx, current, input)
	}
	// Личная настройка закрепляет владельца до чтения командной квитанции.
	if input.Kind == command.ConfigurePersonalTelegramDestination || input.Kind == command.RevokePersonalTelegramDestination {
		return repository.authorizePersonalTelegramDestinationTx(ctx, tx, current, input)
	}
	if input.Kind == command.ConfigureMattermostSubscription {
		return repository.authorizeMattermostSubscription(ctx, tx, current, input)
	}
	if input.Kind == command.ConfigureTelegramSubscription {
		return repository.authorizeTelegramSubscriptionTx(ctx, tx, current, input)
	}
	if input.Kind == command.RevokeIntegrationApprovalConsent {
		return repository.authorizeIntegrationApprovalRevokeTx(ctx, tx, current, input)
	}
	if input.Kind == command.CompletePersonalIntegrationCredentialTest {
		return repository.authorizePersonalCredentialTestCompletion(ctx, tx, current, input)
	}
	if input.Kind == command.SetIntegrationCredentialPolicy {
		return repository.authorizeIntegrationCredentialPolicy(ctx, tx, current, input)
	}
	if input.Kind == command.SetIntegrationOperationApprovals {
		return repository.authorizeIntegrationOperationApprovals(ctx, tx, current, input)
	}
	if personalCredentialCommand(input.Kind) {
		return repository.authorizePersonalCredentialCommand(ctx, tx, current, input)
	}
	if cfgLifecycleCommand(input.Kind) {
		return repository.authorizeCFGLifecycle(ctx, tx, current, input)
	}
	if err := repository.authorizeAssistantContextCommand(ctx, tx, current, input); err != nil {
		return err
	}
	if err := repository.authorizeManagedRoleImageSource(ctx, tx, current, input); err != nil {
		return err
	}
	switch input.Kind {
	case command.ClaimWorkspaceVolumeTasks:
		if current.authorityProjectID != "" || input.Principal.CallerWorkload != "session-archive" || input.Principal.Permission != command.WorkspaceVolumeCommandPermission(input.Kind) {
			return errs.ErrForbidden
		}
		payload, ok := input.Payload.(command.WorkspaceVolumeClaimInput)
		if !ok || input.Mutation.ExpectedVersion != nil || payload.Limit < 1 || payload.Limit > 16 || strings.TrimSpace(payload.WorkloadInstance) == "" || len(payload.WorkloadInstance) > 256 {
			return errs.ErrInvalid
		}
		return nil
	case command.CompleteWorkspaceVolumeTask, command.FailWorkspaceVolumeTask:
		if current.authorityProjectID != "" || input.Principal.CallerWorkload != "session-archive" ||
			input.Principal.Permission != command.WorkspaceVolumeCommandPermission(input.Kind) {
			return errs.ErrForbidden
		}
		payload, ok := input.Payload.(command.WorkspaceVolumeTaskInput)
		if !ok || input.Mutation.ExpectedVersion != nil {
			return errs.ErrInvalid
		}
		args, err := workspaceVolumeFenceArgs(current, payload)
		if err != nil {
			return err
		}
		var rootID string
		if err := tx.QueryRow(ctx, queryWorkspaceVolumeReportOrigin, args).Scan(&rootID); errors.Is(err, pgx.ErrNoRows) {
			return errs.ErrForbidden
		} else if err != nil {
			return errs.ErrUnavailable
		}
		return nil
	case command.ObserveWorkspace:
		if input.Principal.CallerWorkload != "runtime-controller" || input.Principal.Permission != runtimecontract.WorkspaceObservationOperation {
			return errs.ErrForbidden
		}
		return repository.authorizeWorkspaceObservationTx(ctx, tx, current, input)
	case command.LaunchWorkflowExecution:
		return repository.validateWorkflowLaunchAuthority(ctx, tx, current, input)
	case command.CreateProjectAssistantIntegrationConnection:
		payload, valid := input.Payload.(command.ProjectAssistantConnectionInput)
		if !valid {
			return errs.ErrInvalid
		}
		return repository.authorizeProjectAssistantConnection(ctx, tx, current, payload, true)
	case command.ResolveOwnerGate:
		return repository.authorizeOwnerGateCommand(ctx, tx, current, input.Payload)
	case command.RetryRunNode:
		p, ok := input.Payload.(command.RunNodeRetryInput)
		if !ok || !p.EffectsReviewed || input.Mutation.ExpectedVersion == nil {
			return errs.ErrInvalid
		}
		return repository.authorizeCoordinatorRetry(ctx, tx, current, p.RunRef, p.NodeRef)
	case command.RetryRun:
		if handled, err := repository.authorizeAssistantRetry(ctx, tx, current, input); handled {
			return err
		}
	case command.SetProviderAccountConcurrency:
		permission, target, err := repository.commandAccessTarget(ctx, tx, current, input)
		if err != nil {
			return err
		}
		if err := repository.requireAccess(ctx, tx, current, permission, target); err != nil {
			return errs.ErrNotFound
		}
		if current.role != "OWNER" && current.role != "ADMINISTRATOR" {
			return errs.ErrForbidden
		}
		return nil
	case command.CreateAssistantRoleImageRecipe:
		payload, ok := input.Payload.(command.AssistantRoleImageRecipeInput)
		if !ok {
			return errs.ErrInvalid
		}
		return repository.authorizeAssistantRoleImage(ctx, tx, current, payload)
	case command.CreateSystemAssistantRoleImageRecipe, command.UpdateSystemAssistantRoleImageRecipe:
		payload, ok := input.Payload.(command.SystemAssistantRoleImageInput)
		if !ok {
			return errs.ErrInvalid
		}
		_, err := repository.authorizeSystemAssistantImage(ctx, tx, current, payload, input.Kind == command.UpdateSystemAssistantRoleImageRecipe)
		return err
	case command.PublishAssistantRuntimeConfig, command.PublishPreparedAgentRuntimeConfig:
		payload, ok := input.Payload.(command.AssistantRuntimeConfigurationInput)
		if !ok {
			return errs.ErrInvalid
		}
		_, err := repository.authorizeAssistantRuntimeConfiguration(ctx, tx, current, payload)
		return err
	case command.UpdateAssistantRoleImageRecipe:
		payload, ok := input.Payload.(command.AssistantRoleImageUpdateInput)
		if !ok {
			return errs.ErrInvalid
		}
		_, _, err := repository.assistantRoleImageUpdateInput(ctx, tx, current, input.Mutation, payload)
		if err != nil {
			return err
		}
		if !exactSHA256(payload.SpecSHA256) {
			return errs.ErrInvalid
		}
		return nil
	case command.ResolveProjectPurgeRecovery:
		payload, ok := input.Payload.(command.ProjectPurgeRecoveryInput)
		if current.authorityProjectID != "" || current.role != "OWNER" && current.role != "ADMINISTRATOR" || input.Principal.CallerWorkload != "control-api-gateway" {
			return errs.ErrNotFound
		}
		if !ok || payload.Ref == "" || !exactSHA256(payload.SnapshotDigest) || !payload.AcknowledgeUnknownOutcome || input.Mutation.ExpectedVersion == nil {
			return errs.ErrInvalid
		}
		return repository.authorizeProjectPurgeRecovery(ctx, tx, current, payload.Ref)
	case command.TrashProject, command.RestoreProject, command.PurgeProject:
		_, ok := input.Payload.(command.ProjectLifecycleInput)
		if !ok {
			return errs.ErrInvalid
		}
		if current.role != "OWNER" && current.role != "ADMINISTRATOR" {
			return errs.ErrNotFound
		}
		return nil
	case command.ChangeIntegrationGrant:
		payload, ok := input.Payload.(command.IntegrationGrantInput)
		if !ok {
			return errs.ErrInvalid
		}
		return repository.authorizeIntegrationGrant(ctx, tx, current, payload)
	case command.ChangeProjectAssistantIntegrationGrant:
		_, _, err := repository.projectAssistantIntegrationGrantInput(ctx, tx, current, input.Payload)
		return err
	case command.ChangeSystemAssistantIntegrationGrant:
		_, _, err := repository.systemAssistantIntegrationGrantInput(ctx, tx, current, input.Payload)
		return err
	case command.PrepareRoleImageImpactPlan, command.RebindRoleImage:
		return repository.authorizeRoleImageImpact(ctx, tx, current, input)
	case command.PrepareRoleImageGitWriteBack, command.PrepareIntegrationDefinitionGitWriteBack, command.ApproveManagedConfigurationGitWriteBack, command.RejectManagedConfigurationGitWriteBack, command.CancelManagedConfigurationGitWriteBack:
		_, err := repository.writeBackCommandAuthority(ctx, tx, current, input)
		return err
	case command.ConfigureRoleImageGitSource, command.ConfigureIntegrationDefinitionGitSource, command.RefreshRoleImageGitSource, command.RefreshIntegrationDefinitionGitSource, command.ApplyIntegrationDefinitionGitSourcePreview:
		_, err := repository.configurationSourceAuthority(ctx, tx, current, input)
		return err
	case command.ReportEmailEffect:
		_, _, _, err := repository.authorizeEmailReport(ctx, tx, current, input)
		return err
	case command.ArchiveAssistantConversation, command.RestoreAssistantConversation, command.PurgeAssistantConversation:
		_, err := repository.authorizeAssistantArchive(ctx, tx, current, input)
		return err
	case command.MoveAssistantConversationToProject:
		_, _, err := repository.authorizeAssistantProjectMove(ctx, tx, current, input)
		return err
	case command.ReconcileEmailEffect:
		_, err := repository.authorizeEmailReconciliation(ctx, tx, current, input)
		return err
	case command.ClaimExecution, command.RenewExecution, command.ReportExecutionProgress, command.CommitProviderCredentialRefresh,
		command.CompleteExecution,
		command.DelegateExecution, command.ProposeAssistantPlan, command.ProposeAssistantMetadata,
		command.ProposeRunMetadata, command.RecordRunToolCall, command.MaterializeOccurrence, command.FailScheduleOccurrence,
		command.CompleteSessionSnapshot, command.CompleteSessionRestore,
		command.CompleteSessionPVCDeletion, command.CompleteSessionObjectDeletion,
		command.FailSessionArchiveTask,
		command.CompleteInteractionDelivery:
		return nil
	case command.CompleteIntegrationInvocation:
		return repository.authorizeIntegrationCompletion(ctx, tx, current, input)
	case command.CompleteConnectionTest:
		return repository.authorizeIntegrationTestCompletion(ctx, tx, current, input)
	case command.AcceptInteractionMessage:
		payload, ok := input.Payload.(command.InteractionMessageInput)
		if !ok {
			return errs.ErrInvalid
		}
		human, err := repository.resolveInteractionIdentity(ctx, tx, current, payload, input.Mutation.ExpectedVersion)
		if err != nil {
			return err
		}
		if payload.Decision != "" {
			return repository.requireAccess(ctx, tx, human, "gate.resolve", entity.AccessScope{Kind: "RESOURCE_INSTANCE", ResourceKind: "OWNER_GATE", ResourceRef: payload.GateRef})
		}
		return nil
	case command.CreateAccessRole, command.CreateAccessRoleVersion, command.ArchiveAccessRole,
		command.CreateAccessBinding, command.ChangeAccessBinding, command.RevokeAccessBinding:
		return repository.requireAccess(ctx, tx, current, "access.manage", organizationTarget(current.organizationRef))
	}
	permission, target, err := repository.commandAccessTarget(ctx, tx, current, input)
	if err != nil {
		return err
	}
	if permission == "" {
		return errs.ErrNotFound
	}
	// Project-signed bearer не получает глобальный lifecycle Run, даже если
	// actor имеет OWNER. Boundary проверяется до OCC и idempotency receipt.
	if (input.Kind == command.ResolveOwnerGate || input.Kind == command.CancelRun || input.Kind == command.RetryRun) && current.authorityProjectID != "" && current.authorityProjectID != target.projectID {
		return errs.ErrNotFound
	}
	if err := repository.requireAccess(ctx, tx, current, permission, target); err != nil {
		return errs.ErrNotFound
	}
	if err := repository.authorizeSystemAssistantIntegrationGrantPlan(ctx, tx, current, input); err != nil {
		return err
	}
	if input.Kind == command.ArchiveAgent {
		payload, ok := input.Payload.(command.AgentInput)
		if !ok {
			return errs.ErrInvalid
		}
		return repository.rejectAssistantAgentArchive(ctx, tx, current, payload.Ref)
	}
	if input.Kind == command.CreateAgent {
		payload, ok := input.Payload.(command.AgentInput)
		if !ok {
			return errs.ErrInvalid
		}
		return repository.authorizeInitialAgentCapabilities(ctx, tx, current, payload.ProjectRef, payload.InitialCapabilities)
	}
	if input.Kind == command.RetryRun {
		return repository.authorizeRetryTarget(ctx, tx, current, input)
	}
	if input.Kind == command.AddSessionTurn {
		return repository.authorizeSessionTurnTarget(ctx, tx, current, input)
	}
	if input.Kind == command.PrepareEnvironmentDraftImpact || input.Kind == command.PublishRuntimeEnvironmentDraft {
		return repository.authorizeEnvironmentDraftImpact(ctx, tx, current, input)
	}
	if input.Kind == command.PublishInstructions {
		return repository.authorizeInstructionsImpactPublish(ctx, tx, current, input)
	}
	if input.Kind == command.PublishPromptTemplateDraft {
		return repository.authorizePromptImpactPublish(ctx, tx, current, input)
	}
	if input.Kind == command.ChangeArtifactBinding {
		payload, ok := input.Payload.(command.ArtifactBindingInput)
		if !ok {
			return errs.ErrInvalid
		}
		return repository.authorizeFileBindingTarget(ctx, tx, current, payload)
	}
	// Receipt не сохраняет отозванное право выдавать capability.
	if input.Kind == command.ChangeAgentCapability || input.Kind == command.ChangeAgentGrant {
		payload, ok := input.Payload.(command.AgentBindingInput)
		if !ok {
			return errs.ErrInvalid
		}
		if input.Kind == command.ChangeAgentGrant {
			return repository.requireAgentIntegrationGrantAuthority(ctx, tx, current, payload.AgentRef, payload.BindingRef)
		}
		if payload.Enabled {
			if !validCapabilityKey(payload.BindingRef) {
				return errs.ErrInvalid
			}
			var key string
			if err := tx.QueryRow(ctx, queryCommandsChangeagentbindingSelectEnabledCapability, payload.BindingRef).Scan(&key); errors.Is(err, pgx.ErrNoRows) {
				return errs.ErrNotFound
			} else if err != nil {
				return errs.ErrUnavailable
			}
			return repository.requireCapabilityGrantAuthority(ctx, tx, current, target.scope.ProjectRef, payload.AgentRef, key)
		}
	}
	return nil
}

// commandAccessTarget selects permission and owner-resolved target from supported typed payloads,
// deriving existing project/resource ownership from DB rather than trusting request refs.
// Specialized environment/secret/memory/skill/provider/mailbox branches add their own checks;
// local OWNER lookup copies do not change the actor used for final authorization. Unknown payloads
// return an empty permission for caller rejection. It is a routing step, not universal command
// validation.
// commandAccessTarget выбирает permission и owner-resolved target по поддержанным typed payloads,
// выводя существующую project/resource ownership из БД вместо доверия refs запроса.
// Специализированные environment/secret/memory/skill/provider/mailbox ветки добавляют проверки;
// локальные OWNER lookup copies не меняют actor итоговой авторизации. Неизвестный payload даёт
// пустой permission для отказа caller. Это routing, а не универсальная проверка команды.
func (repository *Repository) commandAccessTarget(ctx context.Context, tx pgx.Tx, current scope, input command.Command) (string, resolvedAccessTarget, error) {
	organization := resolvedAccessTarget{scope: organizationTarget(current.organizationRef)}
	if input.Kind == command.RecoverAssistant {
		if _, ok := input.Payload.(struct{}); !ok {
			return "", resolvedAccessTarget{}, errs.ErrInvalid
		}
		if current.authorityProjectID != "" {
			return "", resolvedAccessTarget{}, errs.ErrForbidden
		}
		return "organization.manage", organization, nil
	}
	switch payload := input.Payload.(type) {
	case command.InteractionIdentityInput:
		if current.authorityProjectID != "" {
			return "", resolvedAccessTarget{}, errs.ErrForbidden
		}
		connectionRef := payload.ConnectionRef
		if input.Kind == command.RevokeInteractionIdentity {
			identity, err := scanInteractionIdentity(tx.QueryRow(ctx, queryInteractionIdentityGet, current.organizationID, payload.IdentityRef))
			if err != nil {
				return "", resolvedAccessTarget{}, err
			}
			connectionRef = identity.ConnectionRef
		}
		if err := repository.requireAccess(ctx, tx, current, "integration.manage", entity.AccessScope{Kind: "RESOURCE_INSTANCE", ResourceKind: "INTEGRATION", ResourceRef: connectionRef}); err != nil {
			return "", resolvedAccessTarget{}, err
		}
		return "access.manage", organization, nil
	case command.ProjectIconInput:
		return repository.resolveCommandTarget(ctx, tx, current, "project.manage", "PROJECT", payload.ProjectRef, payload.ProjectRef)
	case command.WorkflowIconInput:
		return repository.resolveCommandTarget(ctx, tx, current, "workflow.manage", "WORKFLOW", payload.WorkflowRef, payload.ProjectRef)
	case command.ProjectInput:
		if input.Kind == command.CreateProject {
			return "project.create", organization, nil
		}
		return repository.resolveCommandTarget(ctx, tx, current, "project.manage", "PROJECT", payload.Ref, payload.Ref)
	case command.ProjectFileInput:
		return repository.resolveCommandTarget(ctx, tx, current, "artifact.upload", "PROJECT", payload.ProjectRef, payload.ProjectRef)
	case command.ProjectFileRevisionInput:
		for _, permission := range []string{"artifact.view", "artifact.download"} {
			_, target, err := repository.resolveCommandTarget(ctx, tx, current, permission, "ARTIFACT", payload.ArtifactRef, "")
			if err != nil {
				return "", resolvedAccessTarget{}, err
			}
			if err := repository.requireAccess(ctx, tx, current, permission, target); err != nil {
				return "", resolvedAccessTarget{}, errs.ErrNotFound
			}
		}
		return repository.resolveCommandTarget(ctx, tx, current, "artifact.revision.create", "ARTIFACT", payload.ArtifactRef, "")
	case command.PlatformMembershipInput:
		return "access.manage", organization, nil
	case command.MembershipInput:
		return repository.resolveCommandTarget(ctx, tx, current, "access.manage", "PROJECT", payload.ProjectRef, payload.ProjectRef)
	case command.AgentInput:
		if input.Kind == command.CreateAgent {
			return repository.resolveCommandTarget(ctx, tx, current, "project.manage", "PROJECT", payload.ProjectRef, payload.ProjectRef)
		}
		return repository.resolveCommandTarget(ctx, tx, current, "agent.manage", "AGENT", payload.Ref, payload.ProjectRef)
	case command.ProjectAssistantInput:
		return repository.resolveCommandTarget(ctx, tx, current, "project.manage", "PROJECT", payload.ProjectRef, payload.ProjectRef)
	case command.AgentAvatarInput:
		return repository.resolveCommandTarget(ctx, tx, current, "agent.manage", "AGENT", payload.AgentRef, "")
	case command.AgentBindingInput:
		return repository.resolveCommandTarget(ctx, tx, current, "agent.manage", "AGENT", payload.AgentRef, "")
	case command.AgentRuntimeConfigurationInput:
		return repository.resolveRuntimeConfigurationTarget(ctx, tx, current, "agent.manage", payload.AgentRef)
	case command.ConfigOverlayInput:
		return repository.resolveRuntimeConfigurationTarget(ctx, tx, current, "agent.manage", payload.AgentRef)
	case command.RuntimeEnvironmentBindingInput:
		return repository.resolveRuntimeConfigurationTarget(ctx, tx, current, "agent.manage", payload.AgentRef)
	case command.RuntimeEnvironmentRebindInput:
		lookup := current
		lookup.role = "OWNER"
		environment, err := repository.getRuntimeEnvironmentTx(ctx, tx, lookup, payload.EnvironmentRef)
		if err != nil {
			return "", resolvedAccessTarget{}, err
		}
		if err := repository.authorizeRuntimeEnvironmentConsumers(ctx, tx, current, environment, payload.Consumers); err != nil {
			return "", resolvedAccessTarget{}, err
		}
		if environment.ScopeKind == "ORGANIZATION" {
			if err := repository.requireRuntimeEnvironmentOwnerAccess(ctx, tx, current, environment.ScopeKind, environment.ProjectRef); err != nil {
				return "", resolvedAccessTarget{}, err
			}
			return "organization.manage", organization, nil
		}
		return repository.resolveCommandTarget(ctx, tx, current, "project.manage", "PROJECT", environment.ProjectRef, environment.ProjectRef)
	case command.RuntimeSecretRebindInput:
		secret, err := repository.authorizeRuntimeSecretSelections(ctx, tx, current, payload.SecretRef, payload.Revision, payload.Selections)
		if err != nil {
			return "", resolvedAccessTarget{}, err
		}
		if secret.scopeKind == "ORGANIZATION" {
			return "secret.rotate", organization, nil
		}
		return repository.resolveCommandTarget(ctx, tx, current, "secret.rotate", "SECRET", payload.SecretRef, "")
	case command.RuntimeEnvironmentLifecycleInput:
		permission := "runtime.environment.disable"
		if input.Kind == command.DeleteRuntimeEnvironment {
			permission = "runtime.environment.delete"
		}
		return repository.resolveCommandTarget(ctx, tx, current, permission, "RUNTIME_ENVIRONMENT", payload.EnvironmentRef, "")
	case command.RuntimeEnvironmentInput:
		if input.Kind == command.CreateRuntimeEnvironment {
			if payload.ScopeKind == "ORGANIZATION" {
				return "", resolvedAccessTarget{}, errs.ErrInvalid
			}
			return repository.resolveCommandTarget(ctx, tx, current, "project.manage", "PROJECT", payload.ProjectRef, payload.ProjectRef)
		}
		if payload.Ref == "" {
			return "", resolvedAccessTarget{}, errs.ErrInvalid
		}
		lookupScope := current
		lookupScope.role = "OWNER"
		environment, err := repository.getRuntimeEnvironmentTx(ctx, tx, lookupScope, payload.Ref)
		if err != nil {
			return "", resolvedAccessTarget{}, err
		}
		if environment.ScopeKind == "ORGANIZATION" {
			if err := repository.requireRuntimeEnvironmentOwnerAccess(ctx, tx, current, environment.ScopeKind, environment.ProjectRef); err != nil {
				return "", resolvedAccessTarget{}, err
			}
			return "organization.manage", organization, nil
		}
		return repository.resolveCommandTarget(ctx, tx, current, "project.manage", "PROJECT", environment.ProjectRef, environment.ProjectRef)
	case command.RuntimeEnvironmentDraftInput:
		projectRef := payload.ProjectRef
		scopeKind := "PROJECT"
		if input.Kind == command.CreateOrganizationRuntimeEnvironmentDraft {
			scopeKind = "ORGANIZATION"
			if projectRef != "" {
				return "", resolvedAccessTarget{}, errs.ErrInvalid
			}
		} else if input.Kind != command.CreateRuntimeEnvironmentDraft {
			draft, err := scanEnvironmentDraft(tx.QueryRow(ctx, queryEnvironmentDraftGet, current.organizationID, payload.DraftRef))
			if err != nil {
				return "", resolvedAccessTarget{}, err
			}
			projectRef = draft.ProjectRef
			scopeKind = draft.ScopeKind
			if err := repository.requireRuntimeEnvironmentOwnerAccess(ctx, tx, current, scopeKind, projectRef); err != nil {
				return "", resolvedAccessTarget{}, err
			}
			if input.Kind == command.ValidateRuntimeEnvironmentDraft || input.Kind == command.PublishRuntimeEnvironmentDraft || input.Kind == command.PrepareEnvironmentDraftImpact {
				if _, err := repository.admitRuntimeEnvironmentPolicy(ctx, tx, current, projectRef, draft.EnvironmentRef, draft.Specification.Policy); errors.Is(err, errs.ErrFreshAuthenticationRequired) || errors.Is(err, errs.ErrForbidden) || errors.Is(err, errs.ErrNotFound) {
					return "", resolvedAccessTarget{}, err
				}
			}
		}
		if scopeKind == "ORGANIZATION" {
			if err := repository.requireRuntimeEnvironmentOwnerAccess(ctx, tx, current, scopeKind, projectRef); err != nil {
				return "", resolvedAccessTarget{}, err
			}
			return "organization.manage", organization, nil
		}
		if scopeKind != "PROJECT" {
			return "", resolvedAccessTarget{}, errs.ErrNotFound
		}
		return repository.resolveCommandTarget(ctx, tx, current, "project.manage", "PROJECT", projectRef, projectRef)
	case command.MemoryRecordInput:
		projectRef, agentRef := payload.ProjectRef, payload.AgentRef
		if input.Kind != command.CreateMemoryRecord {
			record, err := scanMemoryRecord(tx.QueryRow(ctx, queryMemoryRecordGet, current.organizationID, payload.RecordRef))
			if err != nil {
				return "", resolvedAccessTarget{}, err
			}
			projectRef, agentRef = record.ProjectRef, record.AgentRef
		}
		if payload.Specification.SourceRunRef != "" {
			if err := repository.requireAccess(ctx, tx, current, "run.view", entity.AccessScope{Kind: "RESOURCE_INSTANCE", ResourceKind: "RUN", ResourceRef: payload.Specification.SourceRunRef}); err != nil {
				return "", resolvedAccessTarget{}, err
			}
		}
		if agentRef != "" {
			return repository.resolveCommandTarget(ctx, tx, current, "agent.manage", "AGENT", agentRef, projectRef)
		}
		return repository.resolveCommandTarget(ctx, tx, current, "project.manage", "PROJECT", projectRef, projectRef)
	case command.AgentContextBindingInput:
		if err := repository.authorizeContextResource(ctx, tx, current, input, payload); err != nil {
			return "", resolvedAccessTarget{}, err
		}
		return repository.resolveCommandTarget(ctx, tx, current, "agent.manage", "AGENT", payload.AgentRef, "")
	case command.SkillBundleInput:
		projectRef := payload.ProjectRef
		if payload.BundleRef != "" {
			bundle, err := scanSkillBundle(tx.QueryRow(ctx, querySkillBundleGet, current.organizationID, payload.BundleRef))
			if err != nil {
				return "", resolvedAccessTarget{}, err
			}
			if projectRef != "" && projectRef != bundle.ProjectRef {
				return "", resolvedAccessTarget{}, errs.ErrForbidden
			}
			projectRef = bundle.ProjectRef
		}
		for _, file := range payload.Specification.Files {
			if err := repository.requireAccess(ctx, tx, current, "artifact.view", entity.AccessScope{Kind: "RESOURCE_INSTANCE", ResourceKind: "ARTIFACT", ResourceRef: file.ArtifactRef}); err != nil {
				return "", resolvedAccessTarget{}, err
			}
		}
		return repository.resolveCommandTarget(ctx, tx, current, "project.manage", "PROJECT", projectRef, projectRef)
	case command.WorkflowInput:
		if input.Kind == command.CreateWorkflow {
			return repository.resolveCommandTarget(ctx, tx, current, "project.manage", "PROJECT", payload.ProjectRef, payload.ProjectRef)
		}
		return repository.resolveCommandTarget(ctx, tx, current, "workflow.manage", "WORKFLOW", payload.Ref, payload.ProjectRef)
	case command.LaunchRunInput:
		if payload.SessionRef != "" {
			session, err := repository.resolveAccessTarget(ctx, tx, current.organizationID, entity.AccessScope{
				Kind: "RESOURCE_INSTANCE", ResourceKind: "SESSION", ResourceRef: payload.SessionRef, ProjectRef: payload.ProjectRef,
			})
			if err != nil {
				return "", resolvedAccessTarget{}, err
			}
			if err := requirePrivateChatAccess(ctx, tx, current.organizationID, current.actorID, session); err != nil {
				return "", resolvedAccessTarget{}, err
			}
		}
		permission := "agent.launch"
		if payload.Target.Type == "WORKFLOW" {
			permission = "workflow.launch"
		} else if payload.Target.Type != "AGENT" {
			return "", resolvedAccessTarget{}, errs.ErrInvalid
		}
		return repository.resolveCommandTarget(ctx, tx, current, permission, payload.Target.Type, payload.Target.Ref, payload.ProjectRef)
	case command.SessionTurnInput:
		if payload.RunRef == "" {
			return "organization.view", organization, nil
		}
		return repository.resolveCommandTarget(ctx, tx, current, "run.view", "RUN", payload.RunRef, "")
	case command.RunCommandInput:
		permission := "run.cancel"
		if input.Kind == command.RetryRun {
			permission = "run.view"
		}
		return repository.resolveCommandTarget(ctx, tx, current, permission, "RUN", payload.RunRef, "")
	case command.GateResolutionInput:
		return repository.resolveCommandTarget(ctx, tx, current, "gate.resolve", "OWNER_GATE", payload.GateRef, "")
	case command.ArtifactBindingInput:
		return repository.resolveCommandTarget(ctx, tx, current, "artifact.bind", "ARTIFACT", payload.ArtifactRef, "")
	case command.ArtifactLifecycleInput:
		permission := ""
		switch input.Kind {
		case command.DeleteArtifact:
			permission = "artifact.delete"
		case command.RestoreArtifact:
			permission = "artifact.restore"
		case command.PurgeArtifact:
			permission = "artifact.purge"
		default:
			return "", resolvedAccessTarget{}, errs.ErrInvalid
		}
		return repository.resolveCommandTarget(ctx, tx, current, permission, "ARTIFACT", payload.ArtifactRef, "")
	case command.AttachmentSetDraftInput:
		projectRef := payload.ProjectRef
		if input.Kind != command.CreateAttachmentSetDraft {
			set, _, err := visibleAttachmentSet(ctx, tx, current, payload.AttachmentSetRef)
			if err != nil {
				return "", resolvedAccessTarget{}, err
			}
			projectRef = set.ProjectRef
		}
		if projectRef == "" {
			return "organization.view", organization, nil
		}
		return repository.resolveCommandTarget(ctx, tx, current, "project.view", "PROJECT", projectRef, projectRef)
	case command.ScheduleInput:
		if input.Kind == command.SaveScheduleDraft || input.Kind == command.PublishScheduleDraft || input.Kind == command.RestoreSchedule {
			if payload.ProjectRef == "" || current.authorityProjectID == "" {
				return "", resolvedAccessTarget{}, errs.ErrForbidden
			}
		}
		if input.Kind == command.CreateSchedule || input.Kind == command.RestoreSchedule {
			if payload.ProjectRef == "" {
				return "", resolvedAccessTarget{}, errs.ErrInvalid
			}
			target, err := repository.resolveAccessQueryTarget(ctx, tx, current, entity.AccessScope{
				Kind: "RESOURCE_KIND", ResourceKind: "SCHEDULE", ProjectRef: payload.ProjectRef,
			})
			if err != nil || input.Kind == command.CreateSchedule {
				return "schedule.manage", target, err
			}
			// Копия требует доступа как к классу расписаний, так и к конкретной записи архива.
			if err := repository.requireAccess(ctx, tx, current, "schedule.manage", target); err != nil {
				return "", resolvedAccessTarget{}, err
			}
		}
		return repository.resolveCommandTarget(ctx, tx, current, "schedule.manage", "SCHEDULE", payload.Ref, payload.ProjectRef)
	case command.ProviderAccountInput:
		if input.Kind == command.CreateProviderAccount {
			return "provider.account.manage", resolvedAccessTarget{scope: providerAccountCollectionTarget()}, nil
		}
		permission := "provider.account.manage"
		switch input.Kind {
		case command.CancelProviderAccountQueuedWork:
			permission = "provider.account.view"
		case command.StartProviderDeviceAuth, command.AuthorizeProviderAPIKey, command.RefreshProviderAuthorization, command.VerifyProviderAuthorization:
			permission = "provider.account.authorize"
		case command.RevokeProviderAccount, command.DeleteProviderAccount:
			permission = "provider.account.revoke"
		}
		return repository.resolveCommandTarget(ctx, tx, current, permission, "PROVIDER_ACCOUNT", payload.AccountRef, "")
	case command.ConnectionInput:
		if payload.Ref == "" {
			return "organization.manage", organization, nil
		}
		return repository.resolveCommandTarget(ctx, tx, current, "integration.manage", "INTEGRATION", payload.Ref, "")
	case command.EmailCredentialInput:
		return repository.resolveCommandTarget(ctx, tx, current, "integration.manage", "INTEGRATION", payload.ConnectionRef, "")
	case command.EmailMailboxInput:
		connectionRef := payload.ConnectionRef
		if payload.Managed.ConfigurationRef != "" {
			var mailboxRef string
			if err := tx.QueryRow(ctx, queryEmailMailboxConfigurationOwner, current.organizationID, payload.Managed.ConfigurationRef).Scan(&connectionRef, &mailboxRef); err != nil {
				return "", resolvedAccessTarget{}, errs.ErrNotFound
			}
			if payload.ConnectionRef != "" && payload.ConnectionRef != connectionRef {
				return "", resolvedAccessTarget{}, errs.ErrNotFound
			}
		}
		if _, err := requireEmailMailboxManagerTx(ctx, tx, current, connectionRef); err != nil {
			return "", resolvedAccessTarget{}, err
		}
		return repository.resolveCommandTarget(ctx, tx, current, "integration.manage", "INTEGRATION", connectionRef, "")
	case command.IntegrationGrantInput:
		if payload.AgentRef != "" {
			return repository.resolveCommandTarget(ctx, tx, current, "agent.manage", "AGENT", payload.AgentRef, "")
		}
		return repository.resolveCommandTarget(ctx, tx, current, "workflow.manage", "WORKFLOW", payload.WorkflowRef, "")
	case command.AssistantConversationInput:
		if payload.ProjectRef == "" {
			return "organization.view", organization, nil
		}
		return repository.resolveCommandTarget(ctx, tx, current, "project.view", "PROJECT", payload.ProjectRef, payload.ProjectRef)
	case command.AssistantTurnInput:
		return repository.assistantCommandTarget(ctx, tx, current, payload.ConversationRef, "", "agent.launch")
	case command.AssistantTurnCancellationInput:
		return repository.assistantCommandTarget(ctx, tx, current, payload.ConversationRef, "", "agent.launch")
	case command.AssistantConversationTitleInput:
		return repository.assistantCommandTarget(ctx, tx, current, payload.ConversationRef, "", "project.view")
	case command.AssistantPlanInput:
		return repository.assistantCommandTarget(ctx, tx, current, "", payload.PlanRef, "project.manage")
	case command.AssistantPlanDraftInput:
		return repository.assistantCommandTarget(ctx, tx, current, "", payload.PlanRef, "project.manage")
	case command.AssistantInstructionsInput:
		return "organization.manage", organization, nil
	case command.ManagedConfigurationInput:
		if input.Kind == command.CreateSystemSTTDraft {
			return "organization.manage", organization, nil
		}
		if input.Kind == command.CreateIntegrationDefinition && payload.ConfigurationRef == "" {
			return "organization.manage", organization, nil
		}
		if (input.Kind == command.CreatePromptTemplateDraft || input.Kind == command.CreateRoleImageRevisionDraft) && payload.ConfigurationRef == "" {
			return repository.resolveCommandTarget(ctx, tx, current, "project.manage", "PROJECT", payload.ProjectRef, payload.ProjectRef)
		}
		if payload.ConfigurationRef != "" {
			var projectRef, configurationKind string
			if err := tx.QueryRow(ctx, queryManagedConfigurationAccessTarget, pgx.StrictNamedArgs{
				"organization_id": current.organizationID, "configuration_ref": payload.ConfigurationRef,
			}).Scan(&projectRef, &configurationKind); errors.Is(err, pgx.ErrNoRows) {
				return "", resolvedAccessTarget{}, errs.ErrNotFound
			} else if err != nil {
				return "", resolvedAccessTarget{}, errs.ErrUnavailable
			}
			if configurationKind == "EMAIL_MAILBOX" {
				var connectionRef, mailboxRef string
				if err := tx.QueryRow(ctx, queryEmailMailboxConfigurationOwner, current.organizationID, payload.ConfigurationRef).Scan(&connectionRef, &mailboxRef); err != nil {
					return "", resolvedAccessTarget{}, errs.ErrNotFound
				}
				if _, err := requireEmailMailboxManagerTx(ctx, tx, current, connectionRef); err != nil {
					return "", resolvedAccessTarget{}, err
				}
				return repository.resolveCommandTarget(ctx, tx, current, "integration.manage", "INTEGRATION", connectionRef, "")
			}
			if projectRef != "" {
				return repository.resolveCommandTarget(ctx, tx, current, "project.manage", "PROJECT", projectRef, projectRef)
			}
		}
		// Точный set и его tenant повторно разрешаются под блокировкой внутри
		// owner-транзакции; непривилегированному actor ресурс не раскрывается.
		return "organization.manage", organization, nil
	default:
		if input.Kind == command.CompleteOnboarding {
			return "organization.manage", organization, nil
		}
		return "", resolvedAccessTarget{}, nil
	}
}

// resolveCommandTarget resolves an exact tenant resource/project access target and returns it with
// the requested permission and original lookup error. It does not itself evaluate that permission
// or treat caller projectRef as proof of ownership.
// resolveCommandTarget разрешает точный tenant resource/project access target и возвращает его с
// запрошенным permission и исходной lookup error. Сам не оценивает permission и не считает
// projectRef caller доказательством владения.
func (repository *Repository) resolveCommandTarget(ctx context.Context, tx pgx.Tx, current scope, permission, resourceKind, resourceRef, projectRef string) (string, resolvedAccessTarget, error) {
	resolved, err := repository.resolveAccessTarget(ctx, tx, current.organizationID, entity.AccessScope{
		ProjectRef: projectRef, ResourceKind: resourceKind, ResourceRef: resourceRef,
	})
	return permission, resolved, err
}

// requireProjectPermission supports legacy query compatibility through exact active
// tenant/project/actor membership permission. Query failure is Unavailable and denial NotFound;
// new command/access policy uses authoritative access evaluation instead of this legacy helper.
// requireProjectPermission поддерживает совместимость legacy queries через точное active
// tenant/project/actor membership permission. Query failure даёт Unavailable, отказ — NotFound;
// новая command/access policy использует авторитетную оценку доступа вместо legacy helper.
func requireProjectPermission(ctx context.Context, tx pgx.Tx, current scope, projectID, permission string) error {
	var allowed bool
	if err := tx.QueryRow(ctx, queryPermissionsRequireprojectpermissionSelectMembershipsOrganizationIdProjectIdSubjectId,
		current.organizationID, projectID, current.actorID, permission).Scan(&allowed); err != nil {
		return errs.ErrUnavailable
	}
	if !allowed {
		return errs.ErrNotFound
	}
	return nil
}

// projectIDByResource chooses an embedded lookup from a closed table-name registry and resolves
// one tenant/ref project ID. Unknown table is Invalid, missing row NotFound and query/scan failure
// Unavailable. It uses no dynamic SQL and does not authorize access or prove current resource
// lifecycle eligibility.
// projectIDByResource выбирает embedded lookup из закрытого реестра table names и разрешает
// project ID точных tenant/ref. Неизвестная таблица даёт Invalid, отсутствие строки — NotFound,
// query/scan failure — Unavailable. Не использует dynamic SQL, не разрешает доступ и не доказывает
// текущую lifecycle допустимость ресурса.
func projectIDByResource(ctx context.Context, tx pgx.Tx, organizationID, table, ref string) (string, error) {
	queries := map[string]string{
		"projects":                 queryPermissionsProjectidbyresourceSelectProjectsOrganizationIdRef,
		"agents":                   queryPermissionsProjectidbyresourceSelectAgentsOrganizationIdRef,
		"workflows":                queryPermissionsProjectidbyresourceSelectWorkflowsOrganizationIdRef,
		"sessions":                 queryPermissionsProjectidbyresourceSelectSessionsOrganizationIdRef,
		"runs":                     queryPermissionsProjectidbyresourceSelectRunsOrganizationIdRef,
		"owner_gates":              queryPermissionsProjectidbyresourceSelectOwnerGatesOrganizationIdRef,
		"artifacts":                queryPermissionsProjectidbyresourceSelectArtifactsOrganizationIdRef,
		"schedules":                queryPermissionsProjectidbyresourceSelectSchedulesOrganizationIdRef,
		"assistant_conversations":  queryPermissionsProjectidbyresourceSelectAssistantConversationsOrganizationIdRef,
		"runtime_environment_sets": queryPermissionsProjectidbyresourceSelectRuntimeEnvironmentSetsOrganizationIdRef,
	}
	query := queries[table]
	if query == "" {
		return "", errs.ErrInvalid
	}
	var projectID string
	if err := tx.QueryRow(ctx, query, organizationID, ref).Scan(&projectID); errors.Is(err, pgx.ErrNoRows) {
		return "", errs.ErrNotFound
	} else if err != nil {
		return "", errs.ErrUnavailable
	}
	return projectID, nil
}
