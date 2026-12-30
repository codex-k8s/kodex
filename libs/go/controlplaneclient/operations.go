package controlplaneclient

import (
	"maps"

	controlplanev1 "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
)

// EmailBridgeOperations registers only configuration, authorization and effect-receipt RPCs used by the managed mail bridge.
// EmailBridgeOperations регистрирует только RPC конфигурации, авторизации и квитанций эффекта управляемого почтового моста.
func EmailBridgeOperations() map[string]string {
	return map[string]string{
		"platform.email.configuration.report":   controlplanev1.RuntimeWorkService_ReportEmailConfigurationReadback_FullMethodName,
		"platform.email.authorization.resolve":  controlplanev1.RuntimeWorkService_ResolveEmailAuthorization_FullMethodName,
		"platform.email.effect-receipts.report": controlplanev1.RuntimeWorkService_ReportEmailEffectReceipt_FullMethodName,
		"platform.email.reconciliation.resolve": controlplanev1.RuntimeWorkService_ResolveEmailReconciliation_FullMethodName,
	}
}

// STTGatewayOperations exposes transcription and model-catalog methods to the gateway's explicit operation registry.
// STTGatewayOperations открывает методы транскрипции и каталога моделей для явного реестра операций шлюза.
func STTGatewayOperations() map[string]string {
	return map[string]string{
		"platform.stt.transcribe":        "/stt.v1.SpeechToTextService/Transcribe",
		"platform.stt.model-catalog.get": "/stt.v1.SpeechToTextService/GetModelCatalog",
	}
}

// SecretDraftGatewayOperations lists the draft save, validation, publication, discard and readiness methods of the broker.
// SecretDraftGatewayOperations перечисляет методы broker для сохранения, проверки, публикации, отмены и readiness черновика.
func SecretDraftGatewayOperations() map[string]string {
	return map[string]string{
		"platform.runtime-secret-drafts.save":      "/secretbroker.v1.SecretBrokerService/SaveSecretDraft",
		"platform.runtime-secret-drafts.validate":  "/secretbroker.v1.SecretBrokerService/ValidateSecretDraft",
		"platform.runtime-secret-drafts.publish":   "/secretbroker.v1.SecretBrokerService/PublishSecretDraft",
		"platform.runtime-secret-drafts.discard":   "/secretbroker.v1.SecretBrokerService/DiscardSecretDraft",
		"platform.runtime-secret-drafts.readiness": "/secretbroker.v1.SecretBrokerService/CheckSecretDraftReadiness",
	}
}

// STTPolicyProjectionOperations registers the exact read method for resolving one transcription policy.
// STTPolicyProjectionOperations регистрирует точный метод чтения политики одной транскрипции.
func STTPolicyProjectionOperations() map[string]string {
	return map[string]string{"platform.stt.policy.resolve": "/stt.v1.TranscriptionPolicyProjectionService/ResolveTranscriptionPolicy"}
}

// KubernetesFileCleanupRepairOperation identifies the owner's command to reconcile exhausted FILE cleanup.
// KubernetesFileCleanupRepairOperation обозначает команду владельца для сверки исчерпанной очистки FILE.
const KubernetesFileCleanupRepairOperation = "platform.integrations.kubernetes.file.cleanup.repair"

// ReadBrandingOperation selects the authenticated organization branding read.
// ReadBrandingOperation выбирает чтение оформления организации проверенного субъекта.
const ReadBrandingOperation = "platform.query.branding.get"

// UpdateBrandingOperation selects the versioned organization branding replacement.
// UpdateBrandingOperation выбирает версионную замену оформления организации.
const UpdateBrandingOperation = "platform.command.branding.update"

// ListChatRoomsOperation Lists accessible rooms and eligible members for a selected project.
// ListChatRoomsOperation Возвращает доступные беседы и участников выбранного проекта.
const ListChatRoomsOperation = "platform.query.chat-rooms.list"

// CreateChatRoomOperation Creates a project conversation with its author as a member.
// CreateChatRoomOperation Создаёт беседу проекта с обязательным участием автора.
const CreateChatRoomOperation = "platform.command.chat-rooms.create"

// ReadChatRoomOperation Reads one window after checking room membership.
// ReadChatRoomOperation Возвращает страницу сообщений после проверки состава беседы.
const ReadChatRoomOperation = "platform.query.chat-room.read"

// ReplaceChatRoomMembersOperation Replaces the audience at an exact version.
// ReplaceChatRoomMembersOperation Заменяет состав беседы по версии.
const ReplaceChatRoomMembersOperation = "platform.command.chat-room.members.replace"

// SendChatRoomMessageOperation Saves a message and dispatches explicitly addressed agents once.
// SendChatRoomMessageOperation Сохраняет сообщение и однократно запускает адресованных сотрудников.
const SendChatRoomMessageOperation = "platform.command.chat-room.message.send"

// GetSupportViewOperation Checks the active support session and its remaining lifetime.
// GetSupportViewOperation Проверяет действующий режим просмотра и срок действия.
const GetSupportViewOperation = "platform.query.support-view.get"

// StartSupportViewOperation Starts audited read-only access after fresh authentication.
// StartSupportViewOperation Открывает просмотр с аудитом после повторной аутентификации.
const StartSupportViewOperation = "platform.command.support-view.start"

// StopSupportViewOperation Ends the current support session without acting as its subject.
// StopSupportViewOperation Закрывает просмотр от имени исходной учётной записи.
const StopSupportViewOperation = "platform.command.support-view.stop"

// ListSharedChatsOperation returns only personal chats currently shared with the actor.
// ListSharedChatsOperation возвращает только личные чаты, доступные читателю.
const ListSharedChatsOperation = "platform.query.shared-chats.list"

// ReadSharedChatOperation reads a page of conversation text without granting execution access.
// ReadSharedChatOperation читает страницу переписки без прав на исполнение.
const ReadSharedChatOperation = "platform.query.shared-chat.read"

// GetChatShareOperation reads the audience of the author's personal chat.
// GetChatShareOperation показывает автору аудиторию личного чата.
const GetChatShareOperation = "platform.query.chat-share.get"

// ReplaceChatShareOperation replaces an author's audience at the expected version.
// ReplaceChatShareOperation заменяет аудиторию автора по ожидаемой версии.
const ReplaceChatShareOperation = "platform.command.chat-share.replace"

// ListChatPinsOperation binds personal chat preferences to the signed current actor.
// ListChatPinsOperation связывает персональные закрепления с проверенным субъектом.
const ListChatPinsOperation = "platform.query.chat-pins.list"

// ReplaceChatPinsOperation allows replacing only the actor's current version of chat pins.
// ReplaceChatPinsOperation допускает замену версии закреплений текущего субъекта.
const ReplaceChatPinsOperation = "platform.command.chat-pins.replace"

// ListProviderModelOffersOperation reads descriptive model offers for one authorized account.
// ListProviderModelOffersOperation читает справочные предложения моделей одного доступного аккаунта.
const ListProviderModelOffersOperation = "platform.query.provider-model-offers.list"

// CreateProviderModelOfferOperation registers a manual or imported offer without modifying runtime routes.
// CreateProviderModelOfferOperation регистрирует ручное или импортированное предложение без изменения маршрутов исполнения.
const CreateProviderModelOfferOperation = "platform.command.provider-model-offers.create"

// UpdateProviderModelOfferOperation appends an exact version of an account's model offer.
// UpdateProviderModelOfferOperation добавляет точную редакцию предложения модели аккаунта.
const UpdateProviderModelOfferOperation = "platform.command.provider-model-offers.update"

// ListProviderRouteRegistrationsOperation reads an organization's route requests.
// ListProviderRouteRegistrationsOperation читает заявки организации на модельные маршруты.
const ListProviderRouteRegistrationsOperation = "platform.query.provider-route-registrations.list"

// SubmitProviderRouteRegistrationOperation submits a proposed route for an installation decision.
// SubmitProviderRouteRegistrationOperation подаёт проект маршрута для принятия установочного решения.
const SubmitProviderRouteRegistrationOperation = "platform.command.provider-route-registrations.submit"

// ApproveProviderRouteRegistrationOperation confirms only a versioned operator-verified installation plan.
// ApproveProviderRouteRegistrationOperation подтверждает только версионный план, проверенный установщиком.
const ApproveProviderRouteRegistrationOperation = "platform.command.provider-route-registrations.approve"

// DeclineProviderRouteRegistrationOperation rejects a pending version without granting any network access.
// DeclineProviderRouteRegistrationOperation отклоняет ожидающую редакцию без изменения сетевого доступа.
const DeclineProviderRouteRegistrationOperation = "platform.command.provider-route-registrations.decline"

// CancelProviderRouteRegistrationOperation withdraws a still pending version of a route request.
// CancelProviderRouteRegistrationOperation отзывает ожидающую редакцию заявки на маршрут.
const CancelProviderRouteRegistrationOperation = "platform.command.provider-route-registrations.cancel"

// ListWorkMessagesOperation binds message history to an authorized work.
// ListWorkMessagesOperation связывает историю сообщений с доступной работой.
const ListWorkMessagesOperation = "platform.query.work-messages.list"

// SendWorkMessageOperation admits one immutable input under the authenticated actor.
// SendWorkMessageOperation принимает неизменяемое сообщение от проверенного субъекта.
const SendWorkMessageOperation = "platform.command.work-messages.send"

// CancelWorkMessageOperation requests versioned, author-bound cancellation.
// CancelWorkMessageOperation запрашивает отмену автора по точной версии.
const CancelWorkMessageOperation = "platform.command.work-messages.cancel"

// ClaimSessionDeliveryOperation serves an input only to the active runner lease.
// ClaimSessionDeliveryOperation выдаёт ввод только действующей аренде исполнения.
const ClaimSessionDeliveryOperation = "platform.runtime.session-deliveries.claim"

// RecordSessionDeliveryOperation binds native readback to a leased delivery.
// RecordSessionDeliveryOperation связывает нативное наблюдение с доставкой по аренде.
const RecordSessionDeliveryOperation = "platform.runtime.session-deliveries.record"

// AuthorizeSessionDeliveriesOperation rechecks a leased native batch before model or resume.
// AuthorizeSessionDeliveriesOperation проверяет нативный пакет текущей аренды перед моделью или возобновлением.
const AuthorizeSessionDeliveriesOperation = "platform.runtime.session-deliveries.authorize"

// AuthorizeRuntimeWebReadOperation verifies a single public GET destination on the active lease.
// AuthorizeRuntimeWebReadOperation проверяет одно назначение публичного GET по действующей аренде.
const AuthorizeRuntimeWebReadOperation = "platform.runtime.web-read.authorize"

// SetProjectIconOperation sets one versioned project icon in the caller's exact project scope.
// SetProjectIconOperation изменяет версионную иконку в точной области проекта.
const SetProjectIconOperation = "platform.command.projects.icon.set"

// SetWorkflowIconOperation selects one workflow icon mutation within its owning project.
// SetWorkflowIconOperation выбирает изменение иконки процесса в проекте-владельце.
const SetWorkflowIconOperation = "platform.command.workflows.icon.set"

// RequestInstallationAvailabilityOperation confirms one operator-proposed readiness plan.
// RequestInstallationAvailabilityOperation подтверждает один предложенный оператором план готовности.
const RequestInstallationAvailabilityOperation = "platform.command.maintenance.availability"

// RequestInstallationBackupOperation permits confirming a single installation backup offer.
// RequestInstallationBackupOperation разрешает подтверждение одного предложения копии установки.
const RequestInstallationBackupOperation = "platform.command.maintenance.backup"

// SetMaintenanceModeOperation identifies the installation administrator's versioned admission change.
// SetMaintenanceModeOperation обозначает версионное изменение допуска администратором установки.
const SetMaintenanceModeOperation = "platform.command.maintenance.set"

// ListSearchServicesOperation limits discovery to the two installation-managed services.
// ListSearchServicesOperation ограничивает просмотр двумя службами установки.
const ListSearchServicesOperation = "platform.query.search-services.list"

// SetSearchServiceOperation binds the versioned scale command to the installation administrator.
// SetSearchServiceOperation закрепляет версионную команду управления репликами за администратором установки.
const SetSearchServiceOperation = "platform.command.search-services.set"

// SetArtifactScanningOperation binds the installation administrator's versioned scanner settings.
// SetArtifactScanningOperation закрепляет версионные настройки сканера установки.
const SetArtifactScanningOperation = "platform.command.artifact-scanning.set"

// SetIntegrationOperationApprovalsOperation identifies the versioned connection approval settings command.
// SetIntegrationOperationApprovalsOperation обозначает версионную команду настройки подтверждений подключения.
const SetIntegrationOperationApprovalsOperation = "platform.integrations.operation-approvals.set"

// PreviewRunFileReadOperation names the user-bound read of a verified file slice from a run event.
// PreviewRunFileReadOperation обозначает чтение проверенного фрагмента по событию запуска с полномочиями пользователя.
const PreviewRunFileReadOperation = "platform.query.run-file-reads.get"

// ApplyIntegrationGitSourcePreviewOperation identifies the publication of a specific owner-verified Git preview.
// ApplyIntegrationGitSourcePreviewOperation обозначает публикацию конкретного проверенного владельцем Git-предпросмотра.
const ApplyIntegrationGitSourcePreviewOperation = "platform.command.integration-definition-sources.preview.apply"

// ReadPersonalTelegramDestinationOperation selects the owner-only project notification destination.
// ReadPersonalTelegramDestinationOperation выбирает собственный адрес уведомлений в проекте.
const ReadPersonalTelegramDestinationOperation = "platform.query.telegram-personal-destination.get"

// ConfigurePersonalTelegramDestinationOperation saves the active user's own bot and chat.
// ConfigurePersonalTelegramDestinationOperation сохраняет бота и чат текущего пользователя.
const ConfigurePersonalTelegramDestinationOperation = "platform.command.telegram-personal-destination.configure"

// RevokePersonalTelegramDestinationOperation disables the current version of the user's destination.
// RevokePersonalTelegramDestinationOperation отключает текущую версию адреса пользователя.
const RevokePersonalTelegramDestinationOperation = "platform.command.telegram-personal-destination.revoke"

// ControlAPIGatewayOperations returns the closed owner-facing operation-to-RPC map used by the control API gateway.
// ControlAPIGatewayOperations возвращает закрытое соответствие операций владельца и RPC для control API gateway.
func ControlAPIGatewayOperations() map[string]string {
	return map[string]string{
		ReadBrandingOperation:                                     controlplanev1.PlatformQueryService_GetBranding_FullMethodName,
		UpdateBrandingOperation:                                   controlplanev1.PlatformCommandService_UpdateBranding_FullMethodName,
		ListChatRoomsOperation:                                    controlplanev1.PlatformQueryService_ListChatRooms_FullMethodName,
		CreateChatRoomOperation:                                   controlplanev1.PlatformCommandService_CreateChatRoom_FullMethodName,
		ReadChatRoomOperation:                                     controlplanev1.PlatformQueryService_ReadChatRoom_FullMethodName,
		ReplaceChatRoomMembersOperation:                           controlplanev1.PlatformCommandService_ReplaceChatRoomMembers_FullMethodName,
		SendChatRoomMessageOperation:                              controlplanev1.PlatformCommandService_SendChatRoomMessage_FullMethodName,
		GetSupportViewOperation:                                   controlplanev1.PlatformQueryService_GetSupportView_FullMethodName,
		StartSupportViewOperation:                                 controlplanev1.PlatformCommandService_StartSupportView_FullMethodName,
		StopSupportViewOperation:                                  controlplanev1.PlatformCommandService_StopSupportView_FullMethodName,
		ListSharedChatsOperation:                                  controlplanev1.PlatformQueryService_ListSharedChats_FullMethodName,
		ReadSharedChatOperation:                                   controlplanev1.PlatformQueryService_ReadSharedChat_FullMethodName,
		GetChatShareOperation:                                     controlplanev1.PlatformQueryService_GetChatShare_FullMethodName,
		ReplaceChatShareOperation:                                 controlplanev1.PlatformCommandService_ReplaceChatShare_FullMethodName,
		ListChatPinsOperation:                                     controlplanev1.PlatformQueryService_ListChatPins_FullMethodName,
		ReplaceChatPinsOperation:                                  controlplanev1.PlatformCommandService_ReplaceChatPins_FullMethodName,
		ListProviderModelOffersOperation:                          controlplanev1.PlatformQueryService_ListProviderModelOffers_FullMethodName,
		CreateProviderModelOfferOperation:                         controlplanev1.PlatformCommandService_CreateProviderModelOffer_FullMethodName,
		UpdateProviderModelOfferOperation:                         controlplanev1.PlatformCommandService_UpdateProviderModelOffer_FullMethodName,
		ListProviderRouteRegistrationsOperation:                   controlplanev1.PlatformQueryService_ListProviderRouteRegistrations_FullMethodName,
		SubmitProviderRouteRegistrationOperation:                  controlplanev1.PlatformCommandService_SubmitProviderRouteRegistration_FullMethodName,
		CancelProviderRouteRegistrationOperation:                  controlplanev1.PlatformCommandService_CancelProviderRouteRegistration_FullMethodName,
		ApproveProviderRouteRegistrationOperation:                 controlplanev1.PlatformCommandService_ApproveProviderRouteRegistration_FullMethodName,
		DeclineProviderRouteRegistrationOperation:                 controlplanev1.PlatformCommandService_DeclineProviderRouteRegistration_FullMethodName,
		ListWorkMessagesOperation:                                 controlplanev1.PlatformQueryService_ListWorkMessages_FullMethodName,
		SendWorkMessageOperation:                                  controlplanev1.PlatformCommandService_SendWorkMessage_FullMethodName,
		CancelWorkMessageOperation:                                controlplanev1.PlatformCommandService_CancelWorkMessage_FullMethodName,
		SetProjectIconOperation:                                   controlplanev1.PlatformCommandService_SetProjectIcon_FullMethodName,
		SetWorkflowIconOperation:                                  controlplanev1.PlatformCommandService_SetWorkflowIcon_FullMethodName,
		RequestInstallationAvailabilityOperation:                  controlplanev1.PlatformCommandService_RequestInstallationAvailability_FullMethodName,
		RequestInstallationBackupOperation:                        controlplanev1.PlatformCommandService_RequestInstallationBackup_FullMethodName,
		SetMaintenanceModeOperation:                               controlplanev1.PlatformCommandService_SetMaintenanceMode_FullMethodName,
		ListSearchServicesOperation:                               controlplanev1.PlatformQueryService_ListSearchServices_FullMethodName,
		SetSearchServiceOperation:                                 controlplanev1.PlatformCommandService_SetSearchService_FullMethodName,
		SetArtifactScanningOperation:                              controlplanev1.PlatformCommandService_SetArtifactScanning_FullMethodName,
		ReadPersonalTelegramDestinationOperation:                  controlplanev1.PlatformQueryService_GetPersonalTelegramDestination_FullMethodName,
		ConfigurePersonalTelegramDestinationOperation:             controlplanev1.PlatformCommandService_ConfigurePersonalTelegramDestination_FullMethodName,
		RevokePersonalTelegramDestinationOperation:                controlplanev1.PlatformCommandService_RevokePersonalTelegramDestination_FullMethodName,
		"platform.integrations.kubernetes.file.list":              controlplanev1.ManagedKubernetesFileService_ListManagedKubernetesFileInputs_FullMethodName,
		"platform.integrations.kubernetes.file.get":               controlplanev1.ManagedKubernetesFileService_GetManagedKubernetesFileInput_FullMethodName,
		"platform.integrations.ssh.setup.begin":                   controlplanev1.ManagedSSHIdentitySetupService_BeginSSHIdentitySetup_FullMethodName,
		"platform.integrations.ssh.setup.get":                     controlplanev1.ManagedSSHIdentitySetupService_GetSSHIdentitySetup_FullMethodName,
		"platform.integrations.ssh.setup.cancel":                  controlplanev1.ManagedSSHIdentitySetupService_CancelSSHIdentitySetup_FullMethodName,
		"platform.integrations.kubernetes.output.read":            controlplanev1.ManagedKubernetesStreamOutputService_ReadManagedKubernetesStreamOutput_FullMethodName,
		"platform.integrations.kubernetes.tool.list":              controlplanev1.ManagedKubernetesToolService_ListManagedKubernetesTools_FullMethodName,
		"platform.integrations.kubernetes.capture.get":            controlplanev1.ManagedKubernetesCaptureService_GetManagedKubernetesCaptureStatus_FullMethodName,
		"platform.integrations.kubernetes.capture.list":           controlplanev1.ManagedKubernetesCaptureService_ListManagedKubernetesCaptures_FullMethodName,
		"platform.integrations.kubernetes.capture.cleanup.repair": controlplanev1.ManagedKubernetesCaptureService_RepairManagedKubernetesStagingCleanup_FullMethodName,
		"platform.integrations.kubernetes.capture.repair":         controlplanev1.ManagedKubernetesCaptureService_RepairManagedKubernetesCapture_FullMethodName,
		"platform.integrations.kubernetes.tool.get":               controlplanev1.ManagedKubernetesToolService_GetManagedKubernetesTool_FullMethodName,
		"platform.integrations.kubernetes.tool.stop":              controlplanev1.ManagedKubernetesToolService_StopManagedKubernetesTool_FullMethodName,
		"platform.integrations.kubernetes.input.stop":             controlplanev1.ManagedKubernetesStreamInputService_StopManagedKubernetesStream_FullMethodName,
		"platform.integrations.kubernetes.material.begin":         controlplanev1.ManagedKubernetesResourceMaterialService_BeginManagedKubernetesResourceMaterial_FullMethodName,
		"platform.integrations.kubernetes.material.get":           controlplanev1.ManagedKubernetesResourceMaterialService_GetManagedKubernetesResourceMaterial_FullMethodName,
		"platform.integrations.kubernetes.material.cancel":        controlplanev1.ManagedKubernetesResourceMaterialService_CancelManagedKubernetesResourceMaterial_FullMethodName,
		"platform.integrations.kubernetes.input.list":             controlplanev1.ManagedKubernetesStreamInputService_ListManagedKubernetesStreamInputs_FullMethodName,
		"platform.integrations.kubernetes.input.get":              controlplanev1.ManagedKubernetesStreamInputService_GetManagedKubernetesStreamInput_FullMethodName,
		"platform.integrations.kubernetes.input.submit":           controlplanev1.ManagedKubernetesStreamInputService_SubmitManagedKubernetesStreamInput_FullMethodName,
		"platform.integrations.kubernetes.setup.begin":            controlplanev1.ManagedKubernetesIdentitySetupService_BeginManagedKubernetesIdentitySetup_FullMethodName,
		"platform.integrations.kubernetes.setup.get":              controlplanev1.ManagedKubernetesIdentitySetupService_GetManagedKubernetesIdentitySetup_FullMethodName,
		"platform.integrations.kubernetes.setup.cancel":           controlplanev1.ManagedKubernetesIdentitySetupService_CancelManagedKubernetesIdentitySetup_FullMethodName,
		"platform.integration-approval-consents.list":             controlplanev1.PlatformQueryService_ListIntegrationApprovalConsents_FullMethodName,
		"platform.integration-approval-consents.revoke":           controlplanev1.PlatformCommandService_RevokeIntegrationApprovalConsent_FullMethodName,
		"platform.integrations.kubernetes.port-forward.open":      controlplanev1.ManagedKubernetesPortForwardConnectionService_OpenManagedKubernetesPortForwardConnection_FullMethodName,
		"platform.integrations.kubernetes.port-forward.get":       controlplanev1.ManagedKubernetesPortForwardConnectionService_GetManagedKubernetesPortForwardConnection_FullMethodName,
		"platform.integrations.kubernetes.port-forward.list":      controlplanev1.ManagedKubernetesPortForwardConnectionService_ListManagedKubernetesPortForwardConnections_FullMethodName,
		"platform.integrations.kubernetes.port-forward.close":     controlplanev1.ManagedKubernetesPortForwardConnectionService_CloseManagedKubernetesPortForwardConnection_FullMethodName,
		"platform.email-mailboxes.receipts.read":                  controlplanev1.PersonalEmailMailboxService_GetPersonalEmailMailboxMutationReceipt_FullMethodName,
		"platform.email-mailboxes.mine.create":                    controlplanev1.PersonalEmailMailboxService_CreatePersonalEmailMailboxConnection_FullMethodName,
		"platform.email-mailboxes.mine.list":                      controlplanev1.PersonalEmailMailboxService_ListMyEmailMailboxes_FullMethodName,
		"platform.email-mailboxes.ownership.read":                 controlplanev1.PersonalEmailMailboxService_GetEmailMailboxOwnership_FullMethodName,
		"platform.email-mailboxes.ownership.configure":            controlplanev1.PersonalEmailMailboxService_ConfigureEmailMailboxOwnership_FullMethodName,
		"platform.email-mailboxes.ownership.revoke":               controlplanev1.PersonalEmailMailboxService_RevokeEmailMailboxOwnership_FullMethodName,

		"platform.personal-integrations.test":                               controlplanev1.PersonalIntegrationCredentialService_TestPersonalIntegrationCredential_FullMethodName,
		"platform.personal-integrations.list":                               controlplanev1.PersonalIntegrationCredentialService_ListPersonalIntegrationConnections_FullMethodName,
		"platform.integrations.credential-policy.set":                       controlplanev1.PersonalIntegrationCredentialService_SetIntegrationCredentialPolicy_FullMethodName,
		SetIntegrationOperationApprovalsOperation:                           controlplanev1.PlatformCommandService_SetIntegrationOperationApprovals_FullMethodName,
		"platform.personal-integrations.get":                                controlplanev1.PersonalIntegrationCredentialService_GetPersonalIntegrationCredential_FullMethodName,
		"platform.personal-integrations.create":                             controlplanev1.PersonalIntegrationCredentialService_CreatePersonalIntegrationCredential_FullMethodName,
		"platform.personal-integrations.configure":                          controlplanev1.PersonalIntegrationCredentialService_ConfigurePersonalIntegrationCredential_FullMethodName,
		"platform.personal-integrations.revoke":                             controlplanev1.PersonalIntegrationCredentialService_RevokePersonalIntegrationCredential_FullMethodName,
		"platform.oidc.session.resolve":                                     controlplanev1.OIDCSessionService_ResolveOIDCSession_FullMethodName,
		"platform.oidc.session.closure.get":                                 controlplanev1.OIDCSessionService_GetOIDCSessionClosure_FullMethodName,
		"platform.oidc.session.revoke":                                      controlplanev1.OIDCSessionService_RevokeOIDCSession_FullMethodName,
		"platform.command.role-image-impact-plans.prepare":                  controlplanev1.PlatformCommandService_PrepareRoleImageImpactPlan_FullMethodName,
		"platform.command.environment-draft-impact.prepare":                 controlplanev1.PlatformCommandService_PrepareEnvironmentDraftImpact_FullMethodName,
		"platform.command.instructions-impact.prepare":                      controlplanev1.PlatformCommandService_PrepareInstructionsImpact_FullMethodName,
		"platform.command.prompt-template-impact.prepare":                   controlplanev1.PlatformCommandService_PreparePromptTemplateImpact_FullMethodName,
		"platform.query.revision-impact-plans.get":                          controlplanev1.PlatformQueryService_GetRevisionImpactPlan_FullMethodName,
		"platform.query.role-image-impact-plans.get":                        controlplanev1.PlatformQueryService_GetRoleImageImpactPlan_FullMethodName,
		"platform.command.role-image-writebacks.prepare":                    controlplanev1.PlatformCommandService_PrepareRoleImageGitWriteBack_FullMethodName,
		"platform.command.integration-definition-writebacks.prepare":        controlplanev1.PlatformCommandService_PrepareIntegrationDefinitionGitWriteBack_FullMethodName,
		"platform.command.configuration-writebacks.approve":                 controlplanev1.PlatformCommandService_ApproveManagedConfigurationGitWriteBack_FullMethodName,
		"platform.command.configuration-writebacks.reject":                  controlplanev1.PlatformCommandService_RejectManagedConfigurationGitWriteBack_FullMethodName,
		"platform.command.configuration-writebacks.cancel":                  controlplanev1.PlatformCommandService_CancelManagedConfigurationGitWriteBack_FullMethodName,
		"platform.repository-bundles.get":                                   controlplanev1.RepositoryBundlePublicationService_GetRepositoryBundlePublication_FullMethodName,
		"platform.query.configuration-writebacks.get":                       controlplanev1.PlatformQueryService_GetManagedConfigurationGitWriteBack_FullMethodName,
		"platform.query.configuration-writebacks.list":                      controlplanev1.PlatformQueryService_ListManagedConfigurationGitWriteBacks_FullMethodName,
		"platform.query.email-mailbox.configurations.list":                  controlplanev1.PlatformQueryService_ListEmailMailboxConfigurations_FullMethodName,
		"platform.query.email-mailbox.configurations.get":                   controlplanev1.PlatformQueryService_GetEmailMailboxConfiguration_FullMethodName,
		"platform.query.email-mailbox.configurations.preview":               controlplanev1.PlatformQueryService_PreviewEmailMailboxConfiguration_FullMethodName,
		"platform.query.email-mailbox.credentials.list":                     controlplanev1.PlatformQueryService_ListEmailMailboxCredentials_FullMethodName,
		"platform.query.email-mailbox.credential-receipts.get":              controlplanev1.PlatformQueryService_GetEmailMailboxCredentialReceipt_FullMethodName,
		"platform.command.email-mailbox.drafts.create":                      controlplanev1.PlatformCommandService_CreateEmailMailboxDraft_FullMethodName,
		"platform.command.email-mailbox.drafts.save":                        controlplanev1.PlatformCommandService_SaveEmailMailboxDraft_FullMethodName,
		"platform.command.email-mailbox.drafts.validate":                    controlplanev1.PlatformCommandService_ValidateEmailMailboxDraft_FullMethodName,
		"platform.command.email-mailbox.drafts.publish":                     controlplanev1.PlatformCommandService_PublishEmailMailboxDraft_FullMethodName,
		"platform.command.email-mailbox.drafts.discard":                     controlplanev1.PlatformCommandService_DiscardEmailMailboxDraft_FullMethodName,
		"platform.command.email-mailbox.configurations.bind":                controlplanev1.PlatformCommandService_BindEmailMailboxConfiguration_FullMethodName,
		"platform.command.email-mailbox.configurations.unbind":              controlplanev1.PlatformCommandService_UnbindEmailMailboxConfiguration_FullMethodName,
		"platform.command.runtime-secret-drafts.save":                       controlplanev1.PlatformCommandService_PrepareSaveRuntimeSecretDraft_FullMethodName,
		"platform.command.organization.runtime-secret-drafts.create":        controlplanev1.PlatformCommandService_PrepareOrganizationRuntimeSecretDraft_FullMethodName,
		"platform.command.organization.runtime-environment-drafts.create":   controlplanev1.PlatformCommandService_CreateOrganizationRuntimeEnvironmentDraft_FullMethodName,
		"platform.command.runtime-secret-drafts.impact.prepare":             controlplanev1.PlatformCommandService_PrepareRuntimeSecretDraftImpact_FullMethodName,
		"platform.query.runtime-secret-drafts.impact.get":                   controlplanev1.PlatformQueryService_GetRuntimeSecretDraftImpact_FullMethodName,
		"platform.command.runtime-secret-drafts.validate":                   controlplanev1.PlatformCommandService_PrepareValidateRuntimeSecretDraft_FullMethodName,
		"platform.command.runtime-secret-drafts.publish":                    controlplanev1.PlatformCommandService_PreparePublishRuntimeSecretDraft_FullMethodName,
		"platform.command.runtime-secret-drafts.discard":                    controlplanev1.PlatformCommandService_PrepareDiscardRuntimeSecretDraft_FullMethodName,
		"platform.query.runtime-secret-drafts.get":                          controlplanev1.PlatformQueryService_GetRuntimeSecretDraft_FullMethodName,
		"platform.command.prompt-templates.save-draft":                      controlplanev1.PlatformCommandService_SavePromptTemplateDraft_FullMethodName,
		"platform.command.prompt-templates.discard-draft":                   controlplanev1.PlatformCommandService_DiscardPromptTemplateDraft_FullMethodName,
		"platform.command.role-image-revisions.save-draft":                  controlplanev1.PlatformCommandService_SaveRoleImageRevisionDraft_FullMethodName,
		"platform.command.role-image-revisions.discard-draft":               controlplanev1.PlatformCommandService_DiscardRoleImageRevisionDraft_FullMethodName,
		"platform.command.integration-definitions.save-draft":               controlplanev1.PlatformCommandService_SaveIntegrationDefinitionDraft_FullMethodName,
		"platform.command.integration-definitions.discard-draft":            controlplanev1.PlatformCommandService_DiscardIntegrationDefinitionDraft_FullMethodName,
		"platform.command.system-stt.save-draft":                            controlplanev1.PlatformCommandService_SaveSystemSTTConfigurationDraft_FullMethodName,
		"platform.command.system-stt.discard-draft":                         controlplanev1.PlatformCommandService_DiscardSystemSTTConfigurationDraft_FullMethodName,
		"platform.query.email-effect-receipts.get":                          controlplanev1.PlatformQueryService_GetEmailEffectReceipt_FullMethodName,
		"platform.command.email-effects.reconcile":                          controlplanev1.PlatformCommandService_ReconcileEmailEffect_FullMethodName,
		"platform.command.email-mailbox.configure-credential":               controlplanev1.PlatformCommandService_ConfigureEmailMailboxCredential_FullMethodName,
		"platform.query.skill-bundles.list":                                 controlplanev1.PlatformQueryService_ListSkillBundles_FullMethodName,
		"platform.query.skill-bundles.get":                                  controlplanev1.PlatformQueryService_GetSkillBundle_FullMethodName,
		"platform.query.skill-bundle-revisions.list":                        controlplanev1.PlatformQueryService_ListSkillBundleRevisions_FullMethodName,
		"platform.query.memory-records.list":                                controlplanev1.PlatformQueryService_ListMemoryRecords_FullMethodName,
		"platform.query.memory-records.get":                                 controlplanev1.PlatformQueryService_GetMemoryRecord_FullMethodName,
		"platform.query.memory-record-revisions.list":                       controlplanev1.PlatformQueryService_ListMemoryRecordRevisions_FullMethodName,
		"platform.command.skill-bundle-drafts.create":                       controlplanev1.PlatformCommandService_CreateSkillBundleDraft_FullMethodName,
		"platform.command.skill-bundle-drafts.save":                         controlplanev1.PlatformCommandService_SaveSkillBundleDraft_FullMethodName,
		"platform.command.skill-bundle-drafts.validate":                     controlplanev1.PlatformCommandService_ValidateSkillBundleDraft_FullMethodName,
		"platform.command.skill-bundle-drafts.review":                       controlplanev1.PlatformCommandService_ReviewSkillBundleDraft_FullMethodName,
		"platform.command.skill-bundle-drafts.publish":                      controlplanev1.PlatformCommandService_PublishSkillBundleDraft_FullMethodName,
		"platform.command.skill-bundle-drafts.discard":                      controlplanev1.PlatformCommandService_DiscardSkillBundleDraft_FullMethodName,
		"platform.command.skill-bundles.archive":                            controlplanev1.PlatformCommandService_ArchiveSkillBundle_FullMethodName,
		"platform.command.skill-bundles.restore":                            controlplanev1.PlatformCommandService_RestoreSkillBundle_FullMethodName,
		"platform.command.skill-bundles.purge":                              controlplanev1.PlatformCommandService_PurgeSkillBundle_FullMethodName,
		"platform.command.agent-skill-bundles.bind":                         controlplanev1.PlatformCommandService_BindAgentSkillBundle_FullMethodName,
		"platform.command.agent-skill-bundles.unbind":                       controlplanev1.PlatformCommandService_UnbindAgentSkillBundle_FullMethodName,
		"platform.command.memory-records.create":                            controlplanev1.PlatformCommandService_CreateMemoryRecord_FullMethodName,
		"platform.command.memory-records.revise":                            controlplanev1.PlatformCommandService_ReviseMemoryRecord_FullMethodName,
		"platform.command.memory-records.archive":                           controlplanev1.PlatformCommandService_ArchiveMemoryRecord_FullMethodName,
		"platform.command.memory-records.restore":                           controlplanev1.PlatformCommandService_RestoreMemoryRecord_FullMethodName,
		"platform.command.memory-records.purge":                             controlplanev1.PlatformCommandService_PurgeMemoryRecord_FullMethodName,
		"platform.command.agent-memory-records.bind":                        controlplanev1.PlatformCommandService_BindAgentMemoryRecord_FullMethodName,
		"platform.command.agent-memory-records.unbind":                      controlplanev1.PlatformCommandService_UnbindAgentMemoryRecord_FullMethodName,
		"platform.query.bootstrap.get":                                      controlplanev1.PlatformQueryService_GetBootstrapState_FullMethodName,
		"platform.query.event-cursor.get":                                   controlplanev1.PlatformQueryService_GetPlatformEventCursor_FullMethodName,
		"platform.query.overview.get":                                       controlplanev1.PlatformQueryService_GetOverview_FullMethodName,
		"platform.query.capabilities.list":                                  controlplanev1.PlatformQueryService_ListPlatformCapabilities_FullMethodName,
		"platform.query.runtimes.list":                                      controlplanev1.PlatformQueryService_ListRuntimeSelections_FullMethodName,
		"platform.query.search":                                             controlplanev1.PlatformQueryService_SearchPlatform_FullMethodName,
		"platform.query.vfs.list":                                           controlplanev1.PlatformQueryService_ListVFSNodes_FullMethodName,
		"platform.query.vfs.search":                                         controlplanev1.PlatformQueryService_SearchVFS_FullMethodName,
		"platform.query.projects.list":                                      controlplanev1.PlatformQueryService_ListProjects_FullMethodName,
		"platform.query.projects.trash.list":                                controlplanev1.PlatformQueryService_ListTrashedProjects_FullMethodName,
		"platform.query.projects.purge-recovery.get":                        controlplanev1.PlatformQueryService_GetProjectPurgeRecovery_FullMethodName,
		"platform.query.projects.get":                                       controlplanev1.PlatformQueryService_GetProject_FullMethodName,
		"platform.query.organization-memberships.list":                      controlplanev1.PlatformQueryService_ListPlatformMemberships_FullMethodName,
		"platform.query.organization-membership-candidates.list":            controlplanev1.PlatformQueryService_ListPlatformMembershipCandidates_FullMethodName,
		"platform.query.memberships.list":                                   controlplanev1.PlatformQueryService_ListProjectMemberships_FullMethodName,
		"platform.query.runtime-environment-drafts.get":                     controlplanev1.PlatformQueryService_GetRuntimeEnvironmentDraft_FullMethodName,
		"platform.query.interaction-identities.list":                        controlplanev1.PlatformQueryService_ListInteractionIdentities_FullMethodName,
		"platform.command.interaction-identities.bind":                      controlplanev1.PlatformCommandService_BindInteractionIdentity_FullMethodName,
		"platform.command.interaction-identities.revoke":                    controlplanev1.PlatformCommandService_RevokeInteractionIdentity_FullMethodName,
		"platform.query.runtime-environments.impact":                        controlplanev1.PlatformQueryService_GetRuntimeEnvironmentImpact_FullMethodName,
		"platform.query.runtime-secrets.impact":                             controlplanev1.PlatformQueryService_GetRuntimeSecretImpact_FullMethodName,
		"platform.command.runtime-secrets.rebind":                           controlplanev1.PlatformCommandService_RebindRuntimeSecret_FullMethodName,
		"platform.command.runtime-environments.rebind":                      controlplanev1.PlatformCommandService_RebindRuntimeEnvironment_FullMethodName,
		"platform.command.runtime-environment-drafts.create":                controlplanev1.PlatformCommandService_CreateRuntimeEnvironmentDraft_FullMethodName,
		"platform.command.runtime-environment-drafts.save":                  controlplanev1.PlatformCommandService_SaveRuntimeEnvironmentDraft_FullMethodName,
		"platform.command.runtime-environment-drafts.validate":              controlplanev1.PlatformCommandService_ValidateRuntimeEnvironmentDraft_FullMethodName,
		"platform.command.runtime-environment-drafts.publish":               controlplanev1.PlatformCommandService_PublishRuntimeEnvironmentDraft_FullMethodName,
		"platform.command.runtime-environment-drafts.discard":               controlplanev1.PlatformCommandService_DiscardRuntimeEnvironmentDraft_FullMethodName,
		"platform.query.membership-candidates.list":                         controlplanev1.PlatformQueryService_ListProjectMembershipCandidates_FullMethodName,
		"platform.query.agents.list":                                        controlplanev1.PlatformQueryService_ListAgents_FullMethodName,
		"platform.query.agents.get":                                         controlplanev1.PlatformQueryService_GetAgent_FullMethodName,
		"platform.query.agent-instruction-versions.list":                    controlplanev1.PlatformQueryService_ListAgentInstructionVersions_FullMethodName,
		"platform.query.workflows.list":                                     controlplanev1.PlatformQueryService_ListWorkflows_FullMethodName,
		"platform.query.workflows.get":                                      controlplanev1.PlatformQueryService_GetWorkflow_FullMethodName,
		"platform.query.runs.list":                                          controlplanev1.PlatformQueryService_ListRuns_FullMethodName,
		"platform.query.runs.get":                                           controlplanev1.PlatformQueryService_GetRun_FullMethodName,
		"platform.query.runs.node-retry.get":                                controlplanev1.PlatformQueryService_GetRunNodeRetry_FullMethodName,
		PreviewRunFileReadOperation:                                         controlplanev1.PlatformQueryService_PreviewRunFileRead_FullMethodName,
		"platform.query.runtime-revisions.diff":                             controlplanev1.PlatformQueryService_GetRuntimeRevisionDiff_FullMethodName,
		"platform.query.run-graph.get":                                      controlplanev1.PlatformQueryService_GetRunGraph_FullMethodName,
		"platform.query.run-events.list":                                    controlplanev1.PlatformQueryService_ListRunEvents_FullMethodName,
		"platform.query.run-model-inputs.get":                               controlplanev1.PlatformQueryService_GetRunModelInputs_FullMethodName,
		"platform.query.owner-gates.list":                                   controlplanev1.PlatformQueryService_ListOwnerGates_FullMethodName,
		"platform.query.owner-gates.get":                                    controlplanev1.PlatformQueryService_GetOwnerGate_FullMethodName,
		"platform.query.artifacts.list":                                     controlplanev1.PlatformQueryService_ListArtifacts_FullMethodName,
		"platform.query.artifacts.get":                                      controlplanev1.PlatformQueryService_GetArtifact_FullMethodName,
		"platform.query.artifact-revisions.list":                            controlplanev1.PlatformQueryService_ListArtifactRevisions_FullMethodName,
		"platform.query.artifact-revisions.get":                             controlplanev1.PlatformQueryService_GetArtifactRevision_FullMethodName,
		"platform.query.artifacts.impact.get":                               controlplanev1.PlatformQueryService_GetArtifactImpact_FullMethodName,
		"platform.query.attachment-sets.get":                                controlplanev1.PlatformQueryService_GetAttachmentSet_FullMethodName,
		"platform.query.automations.rules.list":                             controlplanev1.PlatformQueryService_ListAutomationRules_FullMethodName,
		"platform.query.automations.rules.get":                              controlplanev1.PlatformQueryService_GetAutomationRule_FullMethodName,
		"platform.query.automations.revisions.list":                         controlplanev1.PlatformQueryService_ListAutomationRevisions_FullMethodName,
		"platform.query.automations.events.list":                            controlplanev1.PlatformQueryService_ListAutomationEvents_FullMethodName,
		"platform.query.automations.receivers.list":                         controlplanev1.PlatformQueryService_ListAutomationReceivers_FullMethodName,
		"platform.query.automations.rules.preview":                          controlplanev1.PlatformQueryService_PreviewAutomationRule_FullMethodName,
		"platform.query.schedules.list":                                     controlplanev1.PlatformQueryService_ListSchedules_FullMethodName,
		"platform.query.schedules.get":                                      controlplanev1.PlatformQueryService_GetSchedule_FullMethodName,
		"platform.query.schedule-revisions.list":                            controlplanev1.PlatformQueryService_ListScheduleRevisions_FullMethodName,
		"platform.query.schedule-runs.list":                                 controlplanev1.PlatformQueryService_ListScheduleRuns_FullMethodName,
		"platform.query.schedules.preview":                                  controlplanev1.PlatformQueryService_PreviewSchedule_FullMethodName,
		"platform.query.provider-definitions.list":                          controlplanev1.PlatformQueryService_ListProviderDefinitions_FullMethodName,
		"platform.query.model-discovery.list":                               controlplanev1.PlatformQueryService_ListModelDiscovery_FullMethodName,
		"platform.query.mattermost-subscription.get":                        controlplanev1.PlatformQueryService_GetMattermostSubscription_FullMethodName,
		"platform.query.telegram-subscription.get":                          controlplanev1.PlatformQueryService_GetTelegramSubscription_FullMethodName,
		"platform.query.interaction-deliveries.list":                        controlplanev1.PlatformQueryService_ListInteractionDeliveries_FullMethodName,
		"platform.query.models.list":                                        controlplanev1.PlatformQueryService_ListModelCapabilities_FullMethodName,
		"platform.query.provider-accounts.list":                             controlplanev1.PlatformQueryService_ListProviderAccounts_FullMethodName,
		"platform.query.provider-accounts.get":                              controlplanev1.PlatformQueryService_GetProviderAccount_FullMethodName,
		"platform.query.provider-accounts.blockers.list":                    controlplanev1.PlatformQueryService_ListProviderAccountBlockers_FullMethodName,
		"platform.query.integration-definitions.list":                       controlplanev1.PlatformQueryService_ListIntegrationDefinitions_FullMethodName,
		"platform.query.integration-connections.list":                       controlplanev1.PlatformQueryService_ListIntegrationConnections_FullMethodName,
		"platform.query.integration-grant-candidates.connections.list":      controlplanev1.PlatformQueryService_ListIntegrationGrantConnectionCandidates_FullMethodName,
		"platform.query.integration-grant-candidates.projects.list":         controlplanev1.PlatformQueryService_ListIntegrationGrantProjectCandidates_FullMethodName,
		"platform.query.integration-grant-candidates.recipients.list":       controlplanev1.PlatformQueryService_ListIntegrationGrantRecipientCandidates_FullMethodName,
		"platform.query.integration-grant-candidates.capabilities.list":     controlplanev1.PlatformQueryService_ListIntegrationGrantCapabilityCandidates_FullMethodName,
		"platform.query.system-assistant.integration-grant-candidates.get":  controlplanev1.PlatformQueryService_GetSystemAssistantIntegrationGrantCandidates_FullMethodName,
		"platform.query.project-assistant.integration-grant-candidates.get": controlplanev1.PlatformQueryService_GetProjectAssistantIntegrationGrantCandidates_FullMethodName,
		"platform.query.integration-connections.get":                        controlplanev1.PlatformQueryService_GetIntegrationConnection_FullMethodName,
		"platform.query.administration.get":                                 controlplanev1.PlatformQueryService_GetAdministration_FullMethodName,
		"platform.query.audit.list":                                         controlplanev1.PlatformQueryService_ListAuditEvents_FullMethodName,
		"platform.access.permissions.list":                                  controlplanev1.AccessService_ListPermissionRegistry_FullMethodName,
		"platform.access.subjects.list":                                     controlplanev1.AccessService_ListAccessSubjects_FullMethodName,
		"platform.access.oidc-groups.list":                                  controlplanev1.AccessService_ListOIDCGroups_FullMethodName,
		"platform.access.roles.list":                                        controlplanev1.AccessService_ListAccessRoles_FullMethodName,
		"platform.access.role-versions.list":                                controlplanev1.AccessService_ListAccessRoleVersions_FullMethodName,
		"platform.access.bindings.list":                                     controlplanev1.AccessService_ListAccessBindings_FullMethodName,
		"platform.access.effective.query":                                   controlplanev1.AccessService_QueryEffectiveAccess_FullMethodName,
		"platform.access.effective.explain":                                 controlplanev1.AccessService_ExplainAccess_FullMethodName,
		"platform.access.effective.simulate":                                controlplanev1.AccessService_SimulateAccess_FullMethodName,
		"platform.access.roles.create":                                      controlplanev1.AccessService_CreateAccessRole_FullMethodName,
		"platform.access.role-versions.create":                              controlplanev1.AccessService_CreateAccessRoleVersion_FullMethodName,
		"platform.access.roles.archive":                                     controlplanev1.AccessService_ArchiveAccessRole_FullMethodName,
		"platform.access.bindings.create":                                   controlplanev1.AccessService_CreateAccessBinding_FullMethodName,
		"platform.access.bindings.change":                                   controlplanev1.AccessService_ChangeAccessBinding_FullMethodName,
		"platform.access.bindings.revoke":                                   controlplanev1.AccessService_RevokeAccessBinding_FullMethodName,
		"platform.query.agent-runtime-configuration.get":                    controlplanev1.PlatformQueryService_GetAgentRuntimeConfiguration_FullMethodName,
		"platform.query.agent-effective-capabilities.get":                   controlplanev1.PlatformQueryService_GetAgentEffectiveCapabilities_FullMethodName,
		"platform.query.artifact-binding-targets.list":                      controlplanev1.PlatformQueryService_ListArtifactBindingTargets_FullMethodName,
		"platform.query.run-attachment-eligibility.get":                     controlplanev1.PlatformQueryService_GetRunAttachmentEligibility_FullMethodName,
		"platform.query.config-overlays.revisions.list":                     controlplanev1.PlatformQueryService_ListConfigOverlayRevisions_FullMethodName,
		"platform.query.config-overlays.revisions.get":                      controlplanev1.PlatformQueryService_GetConfigOverlayRevision_FullMethodName,
		"platform.query.agent-runtime-configuration-versions.list":          controlplanev1.PlatformQueryService_ListAgentRuntimeConfigurationVersions_FullMethodName,
		"platform.query.runtime-environments.list":                          controlplanev1.PlatformQueryService_ListRuntimeEnvironmentSets_FullMethodName,
		"platform.query.runtime-environments.get":                           controlplanev1.PlatformQueryService_GetRuntimeEnvironmentSet_FullMethodName,
		"platform.query.runtime-environment-versions.list":                  controlplanev1.PlatformQueryService_ListRuntimeEnvironmentVersions_FullMethodName,
		"platform.query.runtime-environments.readiness.get":                 controlplanev1.PlatformQueryService_GetRuntimeEnvironmentReadiness_FullMethodName,
		"platform.query.runtime-environments.agents.list":                   controlplanev1.PlatformQueryService_ListRuntimeEnvironmentAgents_FullMethodName,
		"platform.query.template-variables.list":                            controlplanev1.PlatformQueryService_ListTemplateVariables_FullMethodName,
		"platform.query.prompt-templates.validate":                          controlplanev1.PlatformQueryService_ValidatePromptTemplate_FullMethodName,
		"platform.query.prompt-templates.preview":                           controlplanev1.PlatformQueryService_PreviewPromptTemplate_FullMethodName,
		"platform.query.managed-configurations.history.list":                controlplanev1.PlatformQueryService_ListManagedConfigurationHistory_FullMethodName,
		"platform.query.managed-configurations.list":                        controlplanev1.PlatformQueryService_ListManagedConfigurations_FullMethodName,
		"platform.query.managed-configurations.impact.get":                  controlplanev1.PlatformQueryService_GetManagedConfigurationImpact_FullMethodName,
		"platform.query.system-stt.get":                                     controlplanev1.PlatformQueryService_GetSystemSTTConfiguration_FullMethodName,
		"platform.query.role-image-revisions.list":                          controlplanev1.PlatformQueryService_ListRoleImageRecipeRevisions_FullMethodName,
		"platform.query.runtime-secrets.list":                               controlplanev1.PlatformQueryService_ListRuntimeSecrets_FullMethodName,
		"platform.query.organization.runtime-secrets.list":                  controlplanev1.PlatformQueryService_ListOrganizationRuntimeSecrets_FullMethodName,
		"platform.query.runtime-secrets.get":                                controlplanev1.PlatformQueryService_GetRuntimeSecret_FullMethodName,
		"platform.role-images.environments.list":                            controlplanev1.RoleImageService_ListRoleEnvironments_FullMethodName,
		"platform.role-images.recipes.list":                                 controlplanev1.RoleImageService_ListRoleImageRecipes_FullMethodName,
		"platform.role-images.recipes.get":                                  controlplanev1.RoleImageService_GetRoleImageRecipe_FullMethodName,
		"platform.role-images.recipes.manage":                               controlplanev1.RoleImageService_ManageRoleImageRecipe_FullMethodName,
		"platform.organization.role-images.recipes.list":                    controlplanev1.RoleImageService_ListOrganizationRoleImageRecipes_FullMethodName,
		"platform.organization.role-images.recipes.get":                     controlplanev1.RoleImageService_GetOrganizationRoleImageRecipe_FullMethodName,
		"platform.organization.role-images.recipe-revisions.list":           controlplanev1.RoleImageService_ListOrganizationRoleImageRecipeRevisions_FullMethodName,
		"platform.organization.role-images.recipes.manage":                  controlplanev1.RoleImageService_ManageOrganizationRoleImageRecipe_FullMethodName,
		"platform.command.organization.role-images.promote":                 controlplanev1.RoleImageService_RequestOrganizationRoleImagePromotion_FullMethodName,
		"platform.query.organization.role-images.vulnerability-report.get":  controlplanev1.RoleImageService_GetOrganizationImageVulnerabilityReport_FullMethodName,
		"platform.query.role-images.vulnerability-report.get":               controlplanev1.RoleImageService_GetImageVulnerabilityReport_FullMethodName,
		"platform.command.organization.role-images.risk.decide":             controlplanev1.RoleImageService_DecideOrganizationImageAdmissionRisk_FullMethodName,
		"platform.command.role-images.risk.decide":                          controlplanev1.RoleImageService_DecideImageAdmissionRisk_FullMethodName,
		"platform.command.onboarding.complete":                              controlplanev1.PlatformCommandService_CompleteOnboarding_FullMethodName,
		"platform.command.projects.create":                                  controlplanev1.PlatformCommandService_CreateProject_FullMethodName,
		"platform.command.projects.update":                                  controlplanev1.PlatformCommandService_UpdateProject_FullMethodName,
		"platform.command.projects.trash":                                   controlplanev1.PlatformCommandService_TrashProject_FullMethodName,
		"platform.command.projects.restore":                                 controlplanev1.PlatformCommandService_RestoreProject_FullMethodName,
		"platform.command.projects.purge":                                   controlplanev1.PlatformCommandService_PurgeProject_FullMethodName,
		"platform.command.projects.purge-recovery.resolve":                  controlplanev1.PlatformCommandService_ResolveProjectPurgeRecovery_FullMethodName,
		"platform.command.organization-memberships.add":                     controlplanev1.PlatformCommandService_AddPlatformMembership_FullMethodName,
		"platform.command.organization-memberships.change":                  controlplanev1.PlatformCommandService_ChangePlatformMembership_FullMethodName,
		"platform.command.organization-memberships.remove":                  controlplanev1.PlatformCommandService_RemovePlatformMembership_FullMethodName,
		"platform.command.memberships.add":                                  controlplanev1.PlatformCommandService_AddProjectMembership_FullMethodName,
		"platform.command.memberships.change":                               controlplanev1.PlatformCommandService_ChangeProjectMembership_FullMethodName,
		"platform.command.memberships.remove":                               controlplanev1.PlatformCommandService_RemoveProjectMembership_FullMethodName,
		"platform.command.agents.create":                                    controlplanev1.PlatformCommandService_CreateAgent_FullMethodName,
		"platform.command.agents.update":                                    controlplanev1.PlatformCommandService_UpdateAgent_FullMethodName,
		"platform.command.agents.enable":                                    controlplanev1.PlatformCommandService_SetAgentEnabled_FullMethodName,
		"platform.command.agents.archive":                                   controlplanev1.PlatformCommandService_ArchiveAgent_FullMethodName,
		"platform.command.agents.avatar.set":                                controlplanev1.PlatformCommandService_SetAgentAvatar_FullMethodName,
		"platform.command.agents.avatar.remove":                             controlplanev1.PlatformCommandService_RemoveAgentAvatar_FullMethodName,
		"platform.command.instructions.create-draft":                        controlplanev1.PlatformCommandService_CreateInstructionDraft_FullMethodName,
		"platform.command.instructions.validate":                            controlplanev1.PlatformCommandService_ValidateInstructionDraft_FullMethodName,
		"platform.command.instructions.publish":                             controlplanev1.PlatformCommandService_PublishInstructionDraft_FullMethodName,
		"platform.command.instructions.rollback":                            controlplanev1.PlatformCommandService_RollbackInstructions_FullMethodName,
		"platform.command.agent-capabilities.change":                        controlplanev1.PlatformCommandService_ChangeAgentCapability_FullMethodName,
		"platform.command.agent-grants.change":                              controlplanev1.PlatformCommandService_ChangeAgentIntegrationGrant_FullMethodName,
		"platform.command.workflows.create":                                 controlplanev1.PlatformCommandService_CreateWorkflow_FullMethodName,
		"platform.command.workflows.update-draft":                           controlplanev1.PlatformCommandService_UpdateWorkflowDraft_FullMethodName,
		"platform.command.workflows.validate":                               controlplanev1.PlatformCommandService_ValidateWorkflowDraft_FullMethodName,
		"platform.command.workflows.publish":                                controlplanev1.PlatformCommandService_PublishWorkflowDraft_FullMethodName,
		"platform.command.workflows.archive":                                controlplanev1.PlatformCommandService_ArchiveWorkflow_FullMethodName,
		"platform.command.runs.launch":                                      controlplanev1.PlatformCommandService_LaunchRun_FullMethodName,
		"platform.command.sessions.add-turn":                                controlplanev1.PlatformCommandService_AddSessionTurn_FullMethodName,
		"platform.command.runs.cancel":                                      controlplanev1.PlatformCommandService_CancelRun_FullMethodName,
		"platform.command.runs.retry":                                       controlplanev1.PlatformCommandService_RetryRun_FullMethodName,
		"platform.command.runs.node.retry":                                  controlplanev1.PlatformCommandService_RetryRunNode_FullMethodName,
		"platform.command.owner-gates.resolve":                              controlplanev1.PlatformCommandService_ResolveOwnerGate_FullMethodName,
		"platform.command.agents.avatar.upload":                             controlplanev1.PlatformCommandService_UploadAgentAvatar_FullMethodName,
		"platform.command.artifacts.upload":                                 controlplanev1.PlatformCommandService_UploadArtifact_FullMethodName,
		"platform.command.organization-artifacts.upload":                    controlplanev1.PlatformCommandService_UploadOrganizationArtifact_FullMethodName,
		"platform.command.attachment-sets.create-draft":                     controlplanev1.PlatformCommandService_CreateAttachmentSetDraft_FullMethodName,
		"platform.command.organization-attachment-sets.create":              controlplanev1.PlatformCommandService_CreateOrganizationAttachmentSetDraft_FullMethodName,
		"platform.command.attachment-sets.add-items":                        controlplanev1.PlatformCommandService_AddAttachmentSetItems_FullMethodName,
		"platform.command.attachment-sets.remove-items":                     controlplanev1.PlatformCommandService_RemoveAttachmentSetItems_FullMethodName,
		"platform.command.attachment-sets.finalize":                         controlplanev1.PlatformCommandService_FinalizeAttachmentSet_FullMethodName,
		"platform.command.artifacts.download":                               controlplanev1.PlatformCommandService_DownloadArtifact_FullMethodName,
		"platform.command.artifact-revisions.download":                      controlplanev1.PlatformCommandService_DownloadArtifactRevision_FullMethodName,
		"platform.command.artifact-bindings.change":                         controlplanev1.PlatformCommandService_ChangeArtifactBinding_FullMethodName,
		"platform.command.artifacts.delete":                                 controlplanev1.PlatformCommandService_DeleteArtifact_FullMethodName,
		"platform.command.artifacts.restore":                                controlplanev1.PlatformCommandService_RestoreArtifact_FullMethodName,
		"platform.command.artifacts.purge":                                  controlplanev1.PlatformCommandService_PurgeArtifact_FullMethodName,
		"platform.command.automations.rules.create":                         controlplanev1.PlatformCommandService_CreateAutomationRule_FullMethodName,
		"platform.command.automations.rules.save":                           controlplanev1.PlatformCommandService_SaveAutomationDraft_FullMethodName,
		"platform.command.automations.rules.publish":                        controlplanev1.PlatformCommandService_PublishAutomationRule_FullMethodName,
		"platform.command.automations.rules.rotate":                         controlplanev1.PlatformCommandService_RotateAutomationKey_FullMethodName,
		"platform.command.automations.rules.pause":                          controlplanev1.PlatformCommandService_PauseAutomationRule_FullMethodName,
		"platform.command.automations.rules.resume":                         controlplanev1.PlatformCommandService_ResumeAutomationRule_FullMethodName,
		"platform.command.automations.rules.archive":                        controlplanev1.PlatformCommandService_ArchiveAutomationRule_FullMethodName,
		"platform.command.automations.rules.restore":                        controlplanev1.PlatformCommandService_RestoreAutomationRule_FullMethodName,
		"platform.command.automations.receivers.create":                     controlplanev1.PlatformCommandService_CreateAutomationReceiver_FullMethodName,
		"platform.command.automations.receivers.update":                     controlplanev1.PlatformCommandService_UpdateAutomationReceiver_FullMethodName,
		"platform.command.automations.receivers.enable":                     controlplanev1.PlatformCommandService_SetAutomationReceiverEnabled_FullMethodName,
		"platform.command.automations.receivers.test":                       controlplanev1.PlatformCommandService_TestAutomationReceiver_FullMethodName,
		"platform.command.automations.actions.retry":                        controlplanev1.PlatformCommandService_RetryAutomationAction_FullMethodName,
		"platform.command.automations.events.cancel":                        controlplanev1.PlatformCommandService_CancelAutomationEvent_FullMethodName,
		"platform.command.automations.events.reprocess":                     controlplanev1.PlatformCommandService_ReprocessAutomationEvent_FullMethodName,
		"platform.command.automations.calendar.save":                        controlplanev1.PlatformCommandService_SaveScheduleDraft_FullMethodName,
		"platform.command.automations.calendar.publish":                     controlplanev1.PlatformCommandService_PublishScheduleDraft_FullMethodName,
		"platform.command.automations.calendar.restore":                     controlplanev1.PlatformCommandService_RestoreSchedule_FullMethodName,
		"platform.command.schedules.create":                                 controlplanev1.PlatformCommandService_CreateSchedule_FullMethodName,
		"platform.command.schedules.update":                                 controlplanev1.PlatformCommandService_UpdateSchedule_FullMethodName,
		"platform.command.schedules.enable":                                 controlplanev1.PlatformCommandService_SetScheduleEnabled_FullMethodName,
		"platform.command.schedules.archive":                                controlplanev1.PlatformCommandService_ArchiveSchedule_FullMethodName,
		"platform.command.schedules.delete":                                 controlplanev1.PlatformCommandService_DeleteSchedule_FullMethodName,
		"platform.command.provider-accounts.create":                         controlplanev1.PlatformCommandService_CreateProviderAccount_FullMethodName,
		"platform.command.provider-accounts.device-authorize":               controlplanev1.PlatformCommandService_StartProviderAccountDeviceAuthorization_FullMethodName,
		"platform.command.provider-accounts.api-key-authorize":              controlplanev1.PlatformCommandService_AuthorizeProviderAccountAPIKey_FullMethodName,
		"platform.command.provider-accounts.authorization.refresh":          controlplanev1.PlatformCommandService_RefreshProviderAccountAuthorization_FullMethodName,
		"platform.command.provider-accounts.authorization.verify":           controlplanev1.PlatformCommandService_VerifyProviderAccountAuthorization_FullMethodName,
		"platform.command.provider-accounts.device-reauthorize":             controlplanev1.PlatformCommandService_ReauthorizeProviderAccountDeviceCode_FullMethodName,
		"platform.command.provider-accounts.revoke":                         controlplanev1.PlatformCommandService_RevokeProviderAccount_FullMethodName,
		"platform.command.provider-accounts.delete":                         controlplanev1.PlatformCommandService_DeleteProviderAccount_FullMethodName,
		"platform.command.provider-accounts.queued-work.cancel":             controlplanev1.PlatformCommandService_CancelProviderAccountQueuedWork_FullMethodName,
		"platform.command.provider-accounts.concurrency.set":                controlplanev1.PlatformCommandService_SetProviderAccountConcurrency_FullMethodName,
		"platform.command.provider-accounts.enable":                         controlplanev1.PlatformCommandService_SetProviderAccountEnabled_FullMethodName,
		"platform.command.integrations.create":                              controlplanev1.PlatformCommandService_CreateIntegrationConnection_FullMethodName,
		"platform.command.mattermost-subscription.configure":                controlplanev1.PlatformCommandService_ConfigureMattermostSubscription_FullMethodName,
		"platform.command.telegram-subscription.configure":                  controlplanev1.PlatformCommandService_ConfigureTelegramSubscription_FullMethodName,
		"platform.command.integrations.update":                              controlplanev1.PlatformCommandService_UpdateIntegrationConnection_FullMethodName,
		"platform.command.integrations.delete":                              controlplanev1.PlatformCommandService_DeleteIntegrationConnection_FullMethodName,
		"platform.command.integrations.configure-credential":                controlplanev1.PlatformCommandService_ConfigureIntegrationConnectionCredential_FullMethodName,
		"platform.command.integrations.test":                                controlplanev1.PlatformCommandService_TestIntegrationConnection_FullMethodName,
		"platform.command.integrations.enable":                              controlplanev1.PlatformCommandService_SetIntegrationConnectionEnabled_FullMethodName,
		"platform.command.integration-grants.change":                        controlplanev1.PlatformCommandService_ChangeIntegrationGrant_FullMethodName,
		"platform.command.system-assistant.integration-grants.change":       controlplanev1.PlatformCommandService_ChangeSystemAssistantIntegrationGrant_FullMethodName,
		"platform.command.agent-runtime-configuration.publish":              controlplanev1.PlatformCommandService_PublishAgentRuntimeConfiguration_FullMethodName,
		"platform.command.config-overlays.create-draft":                     controlplanev1.PlatformCommandService_CreateConfigOverlayDraft_FullMethodName,
		"platform.command.config-overlays.validate":                         controlplanev1.PlatformCommandService_ValidateConfigOverlayDraft_FullMethodName,
		"platform.command.config-overlays.publish":                          controlplanev1.PlatformCommandService_PublishConfigOverlayDraft_FullMethodName,
		"platform.command.config-overlays.rollback":                         controlplanev1.PlatformCommandService_RollbackConfigOverlay_FullMethodName,
		"platform.command.runtime-environments.create":                      controlplanev1.PlatformCommandService_CreateRuntimeEnvironmentSet_FullMethodName,
		"platform.command.prompt-templates.create-draft":                    controlplanev1.PlatformCommandService_CreatePromptTemplateDraft_FullMethodName,
		"platform.command.prompt-templates.validate":                        controlplanev1.PlatformCommandService_ValidatePromptTemplateDraft_FullMethodName,
		"platform.command.prompt-templates.publish":                         controlplanev1.PlatformCommandService_PublishPromptTemplateDraft_FullMethodName,
		"platform.command.prompt-templates.rebind":                          controlplanev1.PlatformCommandService_RebindPromptTemplateConsumers_FullMethodName,
		"platform.command.role-image-revisions.create-draft":                controlplanev1.PlatformCommandService_CreateRoleImageRevisionDraft_FullMethodName,
		"platform.command.role-image-revisions.validate":                    controlplanev1.PlatformCommandService_ValidateRoleImageRevisionDraft_FullMethodName,
		"platform.command.role-image-revisions.publish":                     controlplanev1.PlatformCommandService_PublishRoleImageRevisionDraft_FullMethodName,
		"platform.command.role-image-revisions.rebind":                      controlplanev1.PlatformCommandService_RebindRoleImageConsumers_FullMethodName,
		"platform.command.integration-definitions.create-draft":             controlplanev1.PlatformCommandService_CreateIntegrationDefinitionDraft_FullMethodName,
		"platform.command.integration-definitions.validate":                 controlplanev1.PlatformCommandService_ValidateIntegrationDefinitionDraft_FullMethodName,
		"platform.command.integration-definitions.publish":                  controlplanev1.PlatformCommandService_PublishIntegrationDefinitionDraft_FullMethodName,
		"platform.command.integration-definitions.rebind":                   controlplanev1.PlatformCommandService_RebindIntegrationDefinitionConsumers_FullMethodName,
		"platform.command.system-stt.create-draft":                          controlplanev1.PlatformCommandService_CreateSystemSTTConfigurationDraft_FullMethodName,
		"platform.command.system-stt.validate":                              controlplanev1.PlatformCommandService_ValidateSystemSTTConfigurationDraft_FullMethodName,
		"platform.command.system-stt.publish":                               controlplanev1.PlatformCommandService_PublishSystemSTTConfigurationDraft_FullMethodName,
		"platform.command.system-stt.rebind":                                controlplanev1.PlatformCommandService_RebindSystemSTTConsumers_FullMethodName,
		"platform.command.managed-configurations.detach":                    controlplanev1.PlatformCommandService_DetachGitManagedConfiguration_FullMethodName,
		"platform.command.role-image-sources.configure":                     controlplanev1.PlatformCommandService_ConfigureRoleImageGitSource_FullMethodName,
		"platform.command.role-image-sources.refresh":                       controlplanev1.PlatformCommandService_RefreshRoleImageGitSource_FullMethodName,
		"platform.command.integration-definition-sources.configure":         controlplanev1.PlatformCommandService_ConfigureIntegrationDefinitionGitSource_FullMethodName,
		"platform.command.integration-definition-sources.refresh":           controlplanev1.PlatformCommandService_RefreshIntegrationDefinitionGitSource_FullMethodName,
		ApplyIntegrationGitSourcePreviewOperation:                           controlplanev1.PlatformCommandService_ApplyIntegrationDefinitionGitSourcePreview_FullMethodName,
		"platform.command.managed-configurations.copy":                      controlplanev1.PlatformCommandService_CopyGitManagedConfiguration_FullMethodName,
		"platform.command.role-images.copy":                                 controlplanev1.PlatformCommandService_CopyRoleImageConfiguration_FullMethodName,
		"platform.command.integration-definitions.copy":                     controlplanev1.PlatformCommandService_CopyIntegrationDefinitionConfiguration_FullMethodName,
		"platform.command.role-images.archive-configuration":                controlplanev1.PlatformCommandService_ArchiveRoleImageConfiguration_FullMethodName,
		"platform.command.integration-definitions.archive":                  controlplanev1.PlatformCommandService_ArchiveIntegrationDefinitionConfiguration_FullMethodName,
		"platform.command.runtime-environments.publish":                     controlplanev1.PlatformCommandService_PublishRuntimeEnvironmentVersion_FullMethodName,
		"platform.command.runtime-environments.rollback":                    controlplanev1.PlatformCommandService_RollbackRuntimeEnvironment_FullMethodName,
		"platform.command.runtime-environments.enable":                      controlplanev1.PlatformCommandService_SetRuntimeEnvironmentEnabled_FullMethodName,
		"platform.command.runtime-environments.delete":                      controlplanev1.PlatformCommandService_DeleteRuntimeEnvironment_FullMethodName,
		"platform.command.role-images.promote":                              controlplanev1.PlatformCommandService_PromoteRoleImage_FullMethodName,
		"platform.command.agent-runtime-environment.bind":                   controlplanev1.PlatformCommandService_BindAgentRuntimeEnvironment_FullMethodName,
		"platform.command.runtime-secrets.create":                           controlplanev1.PlatformCommandService_PrepareCreateRuntimeSecret_FullMethodName,
		"platform.command.runtime-secrets.rotate":                           controlplanev1.PlatformCommandService_PrepareRotateRuntimeSecret_FullMethodName,
		"platform.command.runtime-secrets.reveal":                           controlplanev1.PlatformCommandService_PrepareRevealRuntimeSecret_FullMethodName,
		"platform.command.runtime-secrets.revoke":                           controlplanev1.PlatformCommandService_PrepareRevokeRuntimeSecret_FullMethodName,
		"platform.assistant.get":                                            controlplanev1.SystemAssistantService_GetSystemAssistant_FullMethodName,
		"platform.assistant.project.create":                                 controlplanev1.SystemAssistantService_CreateProjectAssistant_FullMethodName,
		"platform.assistant.project.get":                                    controlplanev1.SystemAssistantService_GetProjectAssistant_FullMethodName,
		"platform.assistant.conversations.list":                             controlplanev1.SystemAssistantService_ListAssistantConversations_FullMethodName,
		"platform.assistant.conversations.create":                           controlplanev1.SystemAssistantService_CreateAssistantConversation_FullMethodName,
		"platform.assistant.conversations.title.update":                     controlplanev1.SystemAssistantService_UpdateAssistantConversationTitle_FullMethodName,
		"platform.assistant.conversations.archive":                          controlplanev1.SystemAssistantService_ArchiveAssistantConversation_FullMethodName,
		"platform.assistant.conversations.restore":                          controlplanev1.SystemAssistantService_RestoreAssistantConversation_FullMethodName,
		"platform.assistant.conversations.purge":                            controlplanev1.SystemAssistantService_PurgeAssistantConversation_FullMethodName,
		"platform.assistant.conversations.project.move":                     controlplanev1.SystemAssistantService_MoveAssistantConversationToProject_FullMethodName,
		"platform.assistant.turns.add":                                      controlplanev1.SystemAssistantService_AddAssistantTurn_FullMethodName,
		"platform.assistant.turns.cancel":                                   controlplanev1.SystemAssistantService_CancelAssistantTurn_FullMethodName,
		"platform.assistant.plans.apply":                                    controlplanev1.SystemAssistantService_ApplyAssistantPlan_FullMethodName,
		"platform.assistant.plans.draft.update":                             controlplanev1.SystemAssistantService_UpdateAssistantPlanDraft_FullMethodName,
		"platform.assistant.plans.validate":                                 controlplanev1.SystemAssistantService_ValidateAssistantPlan_FullMethodName,
		"platform.assistant.plans.reject":                                   controlplanev1.SystemAssistantService_RejectAssistantPlan_FullMethodName,
		"platform.assistant.owner-instructions.update":                      controlplanev1.SystemAssistantService_UpdateAssistantOwnerInstructions_FullMethodName,
		"platform.assistant.recover":                                        controlplanev1.SystemAssistantService_RecoverSystemAssistant_FullMethodName,
	}
}

// SecretBrokerOperations supplies the same closed owner registry to the broker client and the authority generator.
// SecretBrokerOperations передаёт один закрытый реестр методов владельца клиенту брокера и генератору полномочий.
func SecretBrokerOperations() map[string]string {
	operations := map[string]string{
		"platform.runtime.kubernetes.file.prepare": controlplanev1.ManagedKubernetesOwnerService_PrepareManagedKubernetesFileInput_FullMethodName,
		"platform.runtime.ssh.setup.resolve":       controlplanev1.ManagedSSHIdentitySetupService_ResolveSSHIdentityUpload_FullMethodName,
		"platform.runtime.ssh.setup.claim":         controlplanev1.ManagedSSHIdentitySetupService_ClaimSSHIdentityUpload_FullMethodName,
		"platform.runtime.ssh.setup.complete":      controlplanev1.ManagedSSHIdentitySetupService_CompleteSSHIdentityUpload_FullMethodName,

		"platform.runtime.kubernetes.resolve":                      controlplanev1.ManagedKubernetesOwnerService_ResolveManagedKubernetesOperation_FullMethodName,
		"platform.runtime.kubernetes.children.prepare":             controlplanev1.ManagedKubernetesOwnerService_PrepareManagedKubernetesChildren_FullMethodName,
		"platform.runtime.kubernetes.effect.begin":                 controlplanev1.ManagedKubernetesOwnerService_BeginManagedKubernetesEffect_FullMethodName,
		"platform.runtime.kubernetes.effect.complete":              controlplanev1.ManagedKubernetesOwnerService_CompleteManagedKubernetesEffect_FullMethodName,
		"platform.runtime.kubernetes.stream.open":                  controlplanev1.ManagedKubernetesOwnerService_OpenManagedKubernetesStream_FullMethodName,
		"platform.runtime.kubernetes.stream.close":                 controlplanev1.ManagedKubernetesOwnerService_CloseManagedKubernetesStream_FullMethodName,
		"platform.runtime.kubernetes.frame.begin":                  controlplanev1.ManagedKubernetesOwnerService_BeginManagedKubernetesFrame_FullMethodName,
		"platform.runtime.kubernetes.frame.complete":               controlplanev1.ManagedKubernetesOwnerService_CompleteManagedKubernetesFrame_FullMethodName,
		"platform.runtime.kubernetes.health.begin":                 controlplanev1.ManagedKubernetesOwnerService_BeginManagedKubernetesHealthProbe_FullMethodName,
		"platform.runtime.kubernetes.health.complete":              controlplanev1.ManagedKubernetesOwnerService_CompleteManagedKubernetesHealthProbe_FullMethodName,
		"platform.runtime.kubernetes.setup.resolve":                controlplanev1.ManagedKubernetesIdentitySetupService_ResolveManagedKubernetesIdentityUpload_FullMethodName,
		"platform.runtime.kubernetes.setup.claim":                  controlplanev1.ManagedKubernetesIdentitySetupService_ClaimManagedKubernetesIdentityUpload_FullMethodName,
		"platform.runtime.kubernetes.setup.complete":               controlplanev1.ManagedKubernetesIdentitySetupService_CompleteManagedKubernetesIdentityUpload_FullMethodName,
		"platform.runtime.kubernetes.readiness":                    controlplanev1.ManagedKubernetesOwnerService_CheckManagedKubernetesOwnerReadiness_FullMethodName,
		"platform.provider-accounts.credential.renewal.work.check": controlplanev1.ProviderCredentialRenewalWorkService_CheckProviderCredentialRenewalWorkReadiness_FullMethodName,
		"platform.provider-accounts.credential.renewal.authorize":  controlplanev1.ProviderCredentialRenewalWorkService_AuthorizeProviderCredentialRenewal_FullMethodName,
		"platform.provider-accounts.credential.renewal.validate":   controlplanev1.ProviderCredentialRenewalWorkService_ValidateProviderCredentialRenewalObservation_FullMethodName,
		"platform.runtime-secret-drafts.readiness.check":           controlplanev1.RuntimeSecretDraftWorkService_CheckRuntimeSecretDraftWorkReadiness_FullMethodName,
		"platform.runtime-secret-drafts.operations.consume":        controlplanev1.RuntimeSecretDraftWorkService_ConsumeRuntimeSecretDraftOperation_FullMethodName,
		"platform.runtime-secret-drafts.operations.complete":       controlplanev1.RuntimeSecretDraftWorkService_CompleteRuntimeSecretDraftOperation_FullMethodName,
		"platform.runtime-secret-drafts.operations.fail":           controlplanev1.RuntimeSecretDraftWorkService_FailRuntimeSecretDraftOperation_FullMethodName,
		"platform.runtime-secret-drafts.operations.recover":        controlplanev1.RuntimeSecretDraftWorkService_ListRuntimeSecretDraftRecoveryWork_FullMethodName,
		"platform.runtime-secret-drafts.materialization.recover":   controlplanev1.RuntimeSecretDraftWorkService_RecoverRuntimeSecretDraftMaterialization_FullMethodName,
		"platform.runtime-secret-drafts.cleanup.complete":          controlplanev1.RuntimeSecretDraftWorkService_CompleteRuntimeSecretDraftCleanup_FullMethodName,
		"platform.runtime-secrets.readiness.check":                 controlplanev1.RuntimeSecretWorkService_CheckRuntimeSecretWorkReadiness_FullMethodName,
		"platform.credential-projections.readiness.check":          controlplanev1.RuntimeSecretWorkService_CheckCredentialProjectionWorkReadiness_FullMethodName,
		"platform.credential-projections.runtime.resolve":          controlplanev1.RuntimeSecretWorkService_ResolveRuntimeCredentialProjection_FullMethodName,
		"platform.credential-projections.runtime.validate":         controlplanev1.RuntimeSecretWorkService_ValidateRuntimeCredentialProjection_FullMethodName,
		"platform.credential-projections.stt.resolve":              controlplanev1.RuntimeSecretWorkService_ResolveTranscriptionCredentialProjection_FullMethodName,
		"platform.credential-projections.ssh-compose.resolve":      controlplanev1.RuntimeSecretWorkService_ResolveSSHComposeCredentialProjection_FullMethodName,
		"platform.runtime-secrets.operations.consume":              controlplanev1.RuntimeSecretWorkService_ConsumeRuntimeSecretOperation_FullMethodName,
		"platform.runtime-secrets.operations.complete":             controlplanev1.RuntimeSecretWorkService_CompleteRuntimeSecretOperation_FullMethodName,
		"platform.runtime-secrets.operations.fail":                 controlplanev1.RuntimeSecretWorkService_FailRuntimeSecretOperation_FullMethodName,
		"platform.runtime-secrets.operations.recover":              controlplanev1.RuntimeSecretWorkService_ListRuntimeSecretRecoveryWork_FullMethodName,
		"platform.runtime-secrets.materialization.recover":         controlplanev1.RuntimeSecretWorkService_RecoverRuntimeSecretMaterialization_FullMethodName,
	}
	maps.Copy(operations, SSHIdentityHealthOwnerOperations())
	maps.Copy(operations, SSHExecutionOwnerOperations())
	return operations
}

// ProviderCredentialMaterializerOperations registers only the isolated materializer's credential and catalog RPCs.
// ProviderCredentialMaterializerOperations регистрирует только RPC credentials и каталога изолированного materializer.
// The caller receives Secret descriptors rather than raw provider credentials from these operations.
// Вызывающий получает дескрипторы Secret, а не сырые credentials провайдера.
func ProviderCredentialMaterializerOperations() map[string]string {
	return map[string]string{
		"platform.provider-accounts.credential.renew":           controlplanev1.ProviderCredentialMaterializerService_RenewManagedProviderCredential_FullMethodName,
		"platform.provider-accounts.credential.renewal.observe": controlplanev1.ProviderCredentialMaterializerService_ObserveManagedProviderCredentialRenewal_FullMethodName,
		"platform.provider-accounts.model-catalog.observe":      controlplanev1.ProviderCredentialMaterializerService_ObserveProviderModelCatalog_FullMethodName,
		"platform.provider-credentials.readiness.check":         controlplanev1.ProviderCredentialMaterializerService_CheckProviderCredentialMaterializerReadiness_FullMethodName,
		"platform.provider-credentials.device-authorize.start":  controlplanev1.ProviderCredentialMaterializerService_StartDeviceAuthorization_FullMethodName,
		"platform.provider-credentials.device-authorize.get":    controlplanev1.ProviderCredentialMaterializerService_ObserveDeviceAuthorization_FullMethodName,
		"platform.provider-credentials.api-key.materialize":     controlplanev1.ProviderCredentialMaterializerService_MaterializeAPIKey_FullMethodName,
		"platform.provider-credentials.materialization.discard": controlplanev1.ProviderCredentialMaterializerService_DiscardProviderCredentialMaterialization_FullMethodName,
		"platform.provider-credentials.cleanup":                 controlplanev1.ProviderCredentialMaterializerService_CleanupProviderCredential_FullMethodName,
	}
}

// RuntimeCredentialProjectionOperations binds one execution lease to exact materialization and readiness broker methods.
// RuntimeCredentialProjectionOperations связывает одну execution lease с точными методами materialization и readiness broker.
func RuntimeCredentialProjectionOperations() map[string]string {
	return map[string]string{
		"platform.runtime.credentials.materialize":                  "/secretbroker.v1.RuntimeCredentialProjectionService/MaterializeRuntimeCredentials",
		"platform.runtime.credentials.system-assistant.materialize": "/secretbroker.v1.RuntimeCredentialProjectionService/MaterializeSystemAssistantCredentials",
		"platform.runtime.credentials.readiness.check":              "/secretbroker.v1.RuntimeCredentialProjectionService/CheckRuntimeCredentialProjectionReadiness",
	}
}

// STTCredentialProjectionOperations registers the credential projection method for a single protected STT request.
// STTCredentialProjectionOperations регистрирует метод проекции credentials для одного защищённого STT-запроса.
func STTCredentialProjectionOperations() map[string]string {
	return map[string]string{
		"platform.stt.credential.project": "/stt.v1.TranscriptionCredentialProjectionService/ProjectTranscriptionCredential",
	}
}

// SSHComposeCredentialProjectionOperations registers only the fenced SSH worker projection.
// SSHComposeCredentialProjectionOperations регистрирует только fenced SSH worker projection.
func SSHComposeCredentialProjectionOperations() map[string]string {
	return map[string]string{"platform.ssh-compose.credential.project": "/secretbroker.v1.RuntimeCredentialProjectionService/ProjectSSHComposeCredential"}
}

// ManagedKubernetesBrokerOperations registers only typed execution and bounded stream RPCs to the broker.
// ManagedKubernetesBrokerOperations регистрирует лишь typed execution и bounded stream RPC к broker.
func ManagedKubernetesBrokerOperations() map[string]string {
	return map[string]string{
		"kubernetes.execute":         "/secretbroker.v1.ManagedKubernetesService/ExecuteManagedKubernetesOperation",
		"kubernetes.stream.exchange": "/secretbroker.v1.ManagedKubernetesService/ExchangeManagedKubernetesStream",
		"kubernetes.cancel":          "/secretbroker.v1.ManagedKubernetesService/CancelManagedKubernetesOperation",
		"kubernetes.readiness":       "/secretbroker.v1.ManagedKubernetesService/CheckManagedKubernetesReadiness",
	}
}

// RuntimeOperations registers exact execution, file, assistant, integration and warm-runtime RPCs for runtime work clients.
// RuntimeOperations регистрирует точные RPC исполнения, файлов, помощника, интеграций и warm runtime для runtime-клиентов.
func RuntimeOperations() map[string]string {
	return map[string]string{
		"platform.runtime.ssh.invocation.read":                 controlplanev1.ManagedSSHOwnerService_ReadManagedSSHInvocation_FullMethodName,
		"platform.runtime.kubernetes.invocation.read":          controlplanev1.ManagedKubernetesOwnerService_ReadManagedKubernetesInvocation_FullMethodName,
		"platform.repository-bundles.prepare":                  controlplanev1.RepositoryBundlePublicationService_PrepareRepositoryBundlePublication_FullMethodName,
		"platform.runtime.execution.claim":                     controlplanev1.RuntimeWorkService_ClaimExecution_FullMethodName,
		"platform.runtime.role-image-configuration.get":        controlplanev1.RuntimeWorkService_GetRuntimeEnvironmentRoleImageConfiguration_FullMethodName,
		"platform.runtime.execution.artifact.read":             controlplanev1.RuntimeWorkService_ReadExecutionArtifact_FullMethodName,
		"platform.runtime.execution.artifact.stream":           controlplanev1.RuntimeWorkService_StreamExecutionArtifact_FullMethodName,
		"platform.runtime.files.search":                        controlplanev1.RuntimeWorkService_SearchExecutionFiles_FullMethodName,
		"platform.runtime.assistant.resources.search":          controlplanev1.RuntimeWorkService_SearchAssistantResources_FullMethodName,
		"platform.runtime.files.metadata":                      controlplanev1.RuntimeWorkService_GetExecutionFileMetadata_FullMethodName,
		"platform.runtime.files.preview":                       controlplanev1.RuntimeWorkService_PreviewExecutionFile_FullMethodName,
		"platform.runtime.files.manifest":                      controlplanev1.RuntimeWorkService_GetExecutionFileManifest_FullMethodName,
		"platform.runtime.execution.renew":                     controlplanev1.RuntimeWorkService_RenewExecution_FullMethodName,
		ClaimSessionDeliveryOperation:                          controlplanev1.RuntimeWorkService_ClaimSessionDelivery_FullMethodName,
		RecordSessionDeliveryOperation:                         controlplanev1.RuntimeWorkService_RecordSessionDelivery_FullMethodName,
		AuthorizeSessionDeliveriesOperation:                    controlplanev1.RuntimeWorkService_AuthorizeSessionDeliveries_FullMethodName,
		AuthorizeRuntimeWebReadOperation:                       controlplanev1.RuntimeWorkService_AuthorizeRuntimeWebRead_FullMethodName,
		"platform.runtime.execution.progress":                  controlplanev1.RuntimeWorkService_ReportExecutionProgress_FullMethodName,
		"platform.runtime.provider-credential.refresh.commit":  controlplanev1.RuntimeWorkService_CommitProviderCredentialRefresh_FullMethodName,
		"platform.runtime.execution.complete":                  controlplanev1.RuntimeWorkService_CompleteExecution_FullMethodName,
		"platform.runtime.workspace.observe":                   controlplanev1.RuntimeWorkService_ObserveWorkspace_FullMethodName,
		"platform.runtime.execution.delegate":                  controlplanev1.RuntimeWorkService_DelegateExecution_FullMethodName,
		"platform.runtime.execution.workflow.launch":           controlplanev1.RuntimeWorkService_LaunchWorkflowExecution_FullMethodName,
		"platform.runtime.execution.integration.outcomes.read": controlplanev1.RuntimeWorkService_GetExecutionIntegrationOutcomes_FullMethodName,
		"platform.runtime.execution.workflow.catalog":          controlplanev1.RuntimeWorkService_GetExecutionWorkflowCatalog_FullMethodName,
		"platform.runtime.assistant.metadata.propose":          controlplanev1.RuntimeWorkService_ProposeAssistantMetadata_FullMethodName,
		"platform.runtime.assistant.plan.propose":              controlplanev1.RuntimeWorkService_ProposeAssistantPlan_FullMethodName,
		"platform.runtime.run.metadata.propose":                controlplanev1.RuntimeWorkService_ProposeRunMetadata_FullMethodName,
		"platform.runtime.tool-call.record":                    controlplanev1.RuntimeWorkService_RecordRunToolCall_FullMethodName,
		"platform.runtime.warm.reconcile":                      controlplanev1.RuntimeWorkService_ReconcileWarmRuntime_FullMethodName,
		"platform.runtime.warm.report":                         controlplanev1.RuntimeWorkService_ReportWarmRuntime_FullMethodName,
		"platform.runtime.integration.resolve":                 controlplanev1.RuntimeWorkService_ResolveIntegrationInvocation_FullMethodName,
		"platform.workspace-git.push.stage":                    controlplanev1.RuntimeWorkService_StageWorkspaceGitPush_FullMethodName,
		"platform.workspace-git.fetch.read":                    controlplanev1.RuntimeWorkService_ReadWorkspaceGitFetch_FullMethodName,
		"platform.runtime.integration.get":                     controlplanev1.RuntimeWorkService_GetIntegrationInvocation_FullMethodName,
	}
}

// RoleImageBuilderOperations registers fenced image-build lifecycle methods without admission or promotion authority.
// RoleImageBuilderOperations регистрирует защищённые методы сборки образа без полномочий admission и promotion.
func RoleImageBuilderOperations() map[string]string {
	return map[string]string{
		"platform.application-releases.build.claim":    controlplanev1.ApplicationReleaseService_ClaimApplicationBuild_FullMethodName,
		"platform.application-releases.build.renew":    controlplanev1.ApplicationReleaseService_RenewApplicationBuild_FullMethodName,
		"platform.application-releases.build.complete": controlplanev1.ApplicationReleaseService_CompleteApplicationBuild_FullMethodName,
		"platform.role-images.builds.claim":            controlplanev1.RoleImageService_ClaimImageBuild_FullMethodName,
		"platform.role-images.builds.renew":            controlplanev1.RoleImageService_RenewImageBuild_FullMethodName,
		"platform.role-images.builds.progress":         controlplanev1.RoleImageService_ReportImageBuildProgress_FullMethodName,
		"platform.role-images.builds.complete":         controlplanev1.RoleImageService_CompleteImageBuild_FullMethodName,
		"platform.role-images.builds.fail":             controlplanev1.RoleImageService_FailImageBuild_FullMethodName,
	}
}

// ImageAdmissionOperations registers evidence-verification lifecycle methods separately from builder and promotion work.
// ImageAdmissionOperations регистрирует методы проверки evidence отдельно от сборки и promotion.
func ImageAdmissionOperations() map[string]string {
	return map[string]string{
		"platform.application-releases.admission.claim":    controlplanev1.ApplicationReleaseService_ClaimApplicationAdmission_FullMethodName,
		"platform.application-releases.admission.renew":    controlplanev1.ApplicationReleaseService_RenewApplicationAdmission_FullMethodName,
		"platform.application-releases.admission.complete": controlplanev1.ApplicationReleaseService_CompleteApplicationAdmission_FullMethodName,
		"platform.role-images.admission.claim":             controlplanev1.RoleImageService_ClaimImageAdmission_FullMethodName,
		"platform.role-images.admission.record":            controlplanev1.RoleImageService_RecordImageAdmission_FullMethodName,
		"platform.role-images.admission.fail":              controlplanev1.RoleImageService_FailImageAdmission_FullMethodName,
		"platform.role-images.admission.expire":            controlplanev1.RoleImageService_ExpireImageAdmissionClaim_FullMethodName,
		"platform.role-images.admission.terminal.get":      controlplanev1.RoleImageService_GetImageAdmissionTerminal_FullMethodName,
	}
}

// ImagePromotionOperations registers the claim, authorization and completion RPCs for promoting an admitted immutable image.
// ImagePromotionOperations регистрирует RPC claim, авторизации и завершения promotion допущенного неизменяемого образа.
func ImagePromotionOperations() map[string]string {
	return map[string]string{
		"platform.application-releases.promotion.claim":     controlplanev1.ApplicationReleaseService_ClaimApplicationPromotion_FullMethodName,
		"platform.application-releases.promotion.authorize": controlplanev1.ApplicationReleaseService_AuthorizeApplicationPromotion_FullMethodName,
		"platform.application-releases.promotion.complete":  controlplanev1.ApplicationReleaseService_CompleteApplicationPromotion_FullMethodName,
		"platform.role-images.promotion.claim":              controlplanev1.RoleImageService_ClaimImagePromotion_FullMethodName,
		"platform.role-images.promotion.authorize":          controlplanev1.RoleImageService_AuthorizeImagePromotion_FullMethodName,
		"platform.role-images.promotion.complete":           controlplanev1.RoleImageService_CompleteImagePromotion_FullMethodName,
	}
}

// ImageAdmissionControllerOperations exposes availability and terminal readback to the controller while leaving mutations to workers.
// ImageAdmissionControllerOperations открывает controller только availability и конечное чтение; изменения остаются у workers.
func ImageAdmissionControllerOperations() map[string]string {
	return map[string]string{
		"platform.role-images.supply-work.get":                 controlplanev1.RoleImageService_GetImageSupplyWorkAvailability_FullMethodName,
		"platform.role-images.admission.recovery-terminal.get": controlplanev1.RoleImageService_GetImageAdmissionRecoveryTerminal_FullMethodName,
	}
}

// AutomationSchedulerOperations registers the claim, renew, materialize and fail methods for server-owned due occurrences.
// AutomationSchedulerOperations регистрирует claim, renew, materialize и fail для назначенных сервером наступивших запусков.
func AutomationSchedulerOperations() map[string]string {
	return map[string]string{
		"platform.runtime.schedules.claim":       controlplanev1.RuntimeWorkService_ClaimDueSchedules_FullMethodName,
		"platform.runtime.schedules.renew":       controlplanev1.RuntimeWorkService_RenewScheduleOccurrence_FullMethodName,
		"platform.runtime.schedules.materialize": controlplanev1.RuntimeWorkService_MaterializeScheduleOccurrence_FullMethodName,
		"platform.runtime.schedules.fail":        controlplanev1.RuntimeWorkService_FailScheduleOccurrence_FullMethodName,
	}
}

// SessionArchiveOperations registers the fenced task lifecycle for snapshot, restore, PVC deletion and object cleanup.
// SessionArchiveOperations регистрирует защищённый жизненный цикл задач snapshot, restore, удаления PVC и очистки объектов.
func SessionArchiveOperations() map[string]string {
	return map[string]string{
		"platform.workspace-volumes.tasks.claim":          controlplanev1.WorkspaceVolumeWorkService_ClaimWorkspaceVolumeTasks_FullMethodName,
		"platform.workspace-volumes.tasks.renew":          controlplanev1.WorkspaceVolumeWorkService_RenewWorkspaceVolumeTask_FullMethodName,
		"platform.workspace-volumes.tasks.complete":       controlplanev1.WorkspaceVolumeWorkService_CompleteWorkspaceVolumeTask_FullMethodName,
		"platform.workspace-volumes.tasks.fail":           controlplanev1.WorkspaceVolumeWorkService_FailWorkspaceVolumeTask_FullMethodName,
		"platform.session-archive.tasks.claim":            controlplanev1.SessionArchiveWorkService_ClaimSessionArchiveTasks_FullMethodName,
		"platform.session-archive.tasks.renew":            controlplanev1.SessionArchiveWorkService_RenewSessionArchiveTask_FullMethodName,
		"platform.session-archive.snapshot.complete":      controlplanev1.SessionArchiveWorkService_CompleteSessionSnapshot_FullMethodName,
		"platform.session-archive.restore.complete":       controlplanev1.SessionArchiveWorkService_CompleteSessionRestore_FullMethodName,
		"platform.session-archive.pvc-delete.complete":    controlplanev1.SessionArchiveWorkService_CompleteSessionPVCDeletion_FullMethodName,
		"platform.session-archive.object-delete.complete": controlplanev1.SessionArchiveWorkService_CompleteSessionObjectDeletion_FullMethodName,
		"platform.session-archive.tasks.fail":             controlplanev1.SessionArchiveWorkService_FailSessionArchiveTask_FullMethodName,
	}
}

// IntegrationGatewayOperations registers Git configuration work and runtime integration execution methods for this gateway.
// IntegrationGatewayOperations регистрирует для шлюза задачи Git-конфигурации и методы исполнения runtime-интеграций.
func IntegrationGatewayOperations() map[string]string {
	return map[string]string{
		"platform.runtime.integrations.delivery.check":    controlplanev1.ManagedKubernetesOwnerService_CheckManagedKubernetesOwnerReadiness_FullMethodName,
		"platform.runtime.kubernetes.renew":               controlplanev1.ManagedKubernetesOwnerService_RenewManagedKubernetesInvocation_FullMethodName,
		"platform.runtime.kubernetes.complete":            controlplanev1.ManagedKubernetesOwnerService_CompleteManagedKubernetesInvocation_FullMethodName,
		"platform.runtime.kubernetes.read":                controlplanev1.ManagedKubernetesOwnerService_GetManagedKubernetesInvocation_FullMethodName,
		"platform.runtime.kubernetes.cancel":              controlplanev1.ManagedKubernetesOwnerService_CancelManagedKubernetesInvocation_FullMethodName,
		"platform.runtime.kubernetes.output.accept":       controlplanev1.ManagedKubernetesOwnerService_AcceptManagedKubernetesOutputFrame_FullMethodName,
		"platform.runtime.kubernetes.output.read":         controlplanev1.ManagedKubernetesOwnerService_GetManagedKubernetesOutputFrame_FullMethodName,
		"platform.runtime.kubernetes.input.claim":         controlplanev1.ManagedKubernetesOwnerService_ClaimManagedKubernetesInputFrame_FullMethodName,
		"platform.personal-integration-calls.begin":       controlplanev1.PersonalIntegrationCredentialService_BeginPersonalIntegrationInvocation_FullMethodName,
		"platform.personal-integration-tests.claim":       controlplanev1.PersonalIntegrationCredentialService_ClaimPersonalIntegrationCredentialTests_FullMethodName,
		"platform.personal-integration-tests.begin":       controlplanev1.PersonalIntegrationCredentialService_BeginPersonalIntegrationCredentialProbe_FullMethodName,
		"platform.personal-integration-tests.complete":    controlplanev1.PersonalIntegrationCredentialService_CompletePersonalIntegrationCredentialTest_FullMethodName,
		"platform.application-releases.source.register":   controlplanev1.ApplicationReleaseService_RegisterApplicationSource_FullMethodName,
		"platform.application-releases.receipt.read":      controlplanev1.ApplicationReleaseService_ReadApplicationRelease_FullMethodName,
		"platform.workflow-deliveries.work.claim":         controlplanev1.WorkflowDeliveryService_ClaimWorkflowDeliveries_FullMethodName,
		"platform.workflow-deliveries.work.begin":         controlplanev1.WorkflowDeliveryService_BeginWorkflowDelivery_FullMethodName,
		"platform.workflow-deliveries.work.complete":      controlplanev1.WorkflowDeliveryService_CompleteWorkflowDelivery_FullMethodName,
		"platform.repository-bundles.work.claim":          controlplanev1.RepositoryBundlePublicationService_ClaimRepositoryBundlePublications_FullMethodName,
		"platform.repository-bundles.work.renew":          controlplanev1.RepositoryBundlePublicationService_RenewRepositoryBundlePublication_FullMethodName,
		"platform.repository-bundles.work.begin":          controlplanev1.RepositoryBundlePublicationService_BeginRepositoryBundlePublication_FullMethodName,
		"platform.repository-bundles.work.complete":       controlplanev1.RepositoryBundlePublicationService_CompleteRepositoryBundlePublication_FullMethodName,
		"platform.repository-bundles.work.fail":           controlplanev1.RepositoryBundlePublicationService_FailRepositoryBundlePublication_FullMethodName,
		"platform.repository-bundles.work.content.read":   controlplanev1.RepositoryBundlePublicationService_ReadRepositoryBundlePublication_FullMethodName,
		"platform.configuration-writebacks.work.claim":    controlplanev1.ManagedConfigurationGitWriteBackWorkService_ClaimManagedConfigurationGitWriteBackWork_FullMethodName,
		"platform.configuration-writebacks.work.renew":    controlplanev1.ManagedConfigurationGitWriteBackWorkService_RenewManagedConfigurationGitWriteBackWork_FullMethodName,
		"platform.configuration-writebacks.work.begin":    controlplanev1.ManagedConfigurationGitWriteBackWorkService_BeginManagedConfigurationGitWriteBackEffect_FullMethodName,
		"platform.configuration-writebacks.work.complete": controlplanev1.ManagedConfigurationGitWriteBackWorkService_CompleteManagedConfigurationGitWriteBackEffect_FullMethodName,
		"platform.configuration-writebacks.work.fail":     controlplanev1.ManagedConfigurationGitWriteBackWorkService_FailManagedConfigurationGitWriteBackWork_FullMethodName,
		"platform.configuration-sources.work.claim":       controlplanev1.ManagedConfigurationSourceWorkService_ClaimManagedConfigurationSourceWork_FullMethodName,
		"platform.configuration-sources.work.renew":       controlplanev1.ManagedConfigurationSourceWorkService_RenewManagedConfigurationSourceWork_FullMethodName,
		"platform.configuration-sources.work.complete":    controlplanev1.ManagedConfigurationSourceWorkService_CompleteManagedConfigurationSourceWork_FullMethodName,
		"platform.configuration-sources.work.fail":        controlplanev1.ManagedConfigurationSourceWorkService_FailManagedConfigurationSourceWork_FullMethodName,
		"platform.runtime.integration-definition.get":     controlplanev1.RuntimeWorkService_GetIntegrationConnectionDefinitionConfiguration_FullMethodName,
		"platform.runtime.integration-tests.claim":        controlplanev1.RuntimeWorkService_ClaimIntegrationConnectionTests_FullMethodName,
		"platform.runtime.integration-tests.complete":     controlplanev1.RuntimeWorkService_CompleteIntegrationConnectionTest_FullMethodName,
		"platform.workspace-git.push.read":                controlplanev1.RuntimeWorkService_ReadWorkspaceGitPush_FullMethodName,
		"platform.workspace-git.fetch.stage":              controlplanev1.RuntimeWorkService_StageWorkspaceGitFetch_FullMethodName,
		"platform.runtime.integrations.claim":             controlplanev1.RuntimeWorkService_ClaimIntegrationInvocations_FullMethodName,
		"platform.runtime.ssh-compose.claim":              controlplanev1.RuntimeWorkService_ClaimSSHComposeInvocations_FullMethodName,
		"platform.runtime.ssh-compose.renew":              controlplanev1.RuntimeWorkService_RenewSSHComposeInvocation_FullMethodName,
		"platform.runtime.integrations.complete":          controlplanev1.RuntimeWorkService_CompleteIntegrationInvocation_FullMethodName,
	}
}

// InteractionGatewayOperations registers connection tests, invocations and inbound interaction delivery methods.
// InteractionGatewayOperations регистрирует проверку соединений, вызовы и доставку входящих взаимодействий.
func InteractionGatewayOperations() map[string]string {
	return map[string]string{
		"platform.interactions.connection-tests.claim":    controlplanev1.RuntimeWorkService_ClaimIntegrationConnectionTests_FullMethodName,
		"platform.interactions.connection-tests.complete": controlplanev1.RuntimeWorkService_CompleteIntegrationConnectionTest_FullMethodName,
		"platform.interactions.invocations.claim":         controlplanev1.RuntimeWorkService_ClaimIntegrationInvocations_FullMethodName,
		"platform.interactions.invocations.complete":      controlplanev1.RuntimeWorkService_CompleteIntegrationInvocation_FullMethodName,
		"platform.interactions.sources.list":              controlplanev1.InteractionWorkService_ListInteractionSources_FullMethodName,
		"platform.interactions.deliveries.claim":          controlplanev1.InteractionWorkService_ClaimInteractionDeliveries_FullMethodName,
		"platform.interactions.deliveries.begin":          controlplanev1.InteractionWorkService_BeginInteractionDelivery_FullMethodName,
		"platform.interactions.deliveries.complete":       controlplanev1.InteractionWorkService_CompleteInteractionDelivery_FullMethodName,
		"platform.interactions.automations.receive":       controlplanev1.InteractionWorkService_ReceiveAutomationEvent_FullMethodName,
		"platform.interactions.automations.download":      controlplanev1.InteractionWorkService_DownloadAutomationFile_FullMethodName,
		"platform.interactions.messages.accept":           controlplanev1.InteractionWorkService_AcceptInteractionMessage_FullMethodName,
	}
}

// ControlAPIGatewayProjectRequiredOperations identifies routes whose proof must carry a freshly checked project boundary.
// ControlAPIGatewayProjectRequiredOperations выделяет маршруты, где proof содержит заново проверенную границу проекта.
// Other resource routes resolve the opaque reference in control-plane instead of trusting a browser locator.
// Для остальных ресурсов control-plane разрешает opaque reference, не доверяя locator браузера.
func ControlAPIGatewayProjectRequiredOperations() map[string]struct{} {
	return map[string]struct{}{
		"platform.assistant.project.create":                                 {},
		"platform.assistant.project.get":                                    {},
		"platform.query.project-assistant.integration-grant-candidates.get": {},
		"platform.command.skill-bundle-drafts.create":                       {},
		"platform.command.memory-records.create":                            {},
		"platform.query.projects.get":                                       {},
		"platform.query.mattermost-subscription.get":                        {},
		"platform.query.telegram-subscription.get":                          {},
		ReadPersonalTelegramDestinationOperation:                            {},
		ConfigurePersonalTelegramDestinationOperation:                       {},
		RevokePersonalTelegramDestinationOperation:                          {},
		"platform.query.interaction-deliveries.list":                        {},
		"platform.command.mattermost-subscription.configure":                {},
		"platform.command.telegram-subscription.configure":                  {},
		"platform.query.membership-candidates.list":                         {},
		"platform.query.template-variables.list":                            {},
		"platform.query.role-image-revisions.list":                          {},
		SetProjectIconOperation:                                             {},
		SetWorkflowIconOperation:                                            {},
		"platform.command.projects.update":                                  {},
		"platform.command.projects.trash":                                   {},
		"platform.command.memberships.add":                                  {},
		"platform.command.memberships.change":                               {},
		"platform.command.memberships.remove":                               {},
		"platform.command.agents.create":                                    {},
		"platform.command.agents.avatar.upload":                             {},
		"platform.command.workflows.create":                                 {},
		"platform.command.artifacts.upload":                                 {},
		"platform.command.attachment-sets.create-draft":                     {},
		"platform.query.automations.rules.list":                             {},
		"platform.query.automations.rules.get":                              {},
		"platform.query.automations.revisions.list":                         {},
		"platform.query.automations.events.list":                            {},
		"platform.query.automations.receivers.list":                         {},
		"platform.query.automations.rules.preview":                          {},
		"platform.command.automations.rules.create":                         {},
		"platform.command.automations.rules.save":                           {},
		"platform.command.automations.rules.publish":                        {},
		"platform.command.automations.rules.rotate":                         {},
		"platform.command.automations.rules.pause":                          {},
		"platform.command.automations.rules.resume":                         {},
		"platform.command.automations.rules.archive":                        {},
		"platform.command.automations.rules.restore":                        {},
		"platform.command.automations.receivers.create":                     {},
		"platform.command.automations.receivers.update":                     {},
		"platform.command.automations.receivers.enable":                     {},
		"platform.command.automations.receivers.test":                       {},
		"platform.command.automations.actions.retry":                        {},
		"platform.command.automations.events.cancel":                        {},
		"platform.command.automations.events.reprocess":                     {},
		"platform.command.automations.calendar.save":                        {},
		"platform.command.automations.calendar.publish":                     {},
		"platform.command.automations.calendar.restore":                     {},
		"platform.command.schedules.create":                                 {},
		"platform.command.runtime-environments.create":                      {},
		"platform.command.prompt-templates.create-draft":                    {},
		"platform.command.role-image-revisions.create-draft":                {},
		"platform.command.runtime-secrets.create":                           {},
		"platform.command.role-images.promote":                              {},
		"platform.role-images.recipes.list":                                 {},
		"platform.role-images.recipes.manage":                               {},
	}
}
