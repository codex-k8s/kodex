package platform

import (
	"context"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

// workflowFileProvenanceFixtureVersion selects the installed schema with an exact release catalog proof.
// workflowFileProvenanceFixtureVersion выбирает установленную схему с точным доказательством каталога поставки.
const workflowFileProvenanceFixtureVersion int64 = 20261121000200

// runtimeImagePurgeFixtureVersion selects the migration history after closing the image-preparation purge graph.
// runtimeImagePurgeFixtureVersion выбирает историю миграций после замыкания графа удаления подготовки образа.
const runtimeImagePurgeFixtureVersion int64 = 20261206000100

// workflowConfluenceFixtureVersion pins the published workflow effect schema without chat tables.
// workflowConfluenceFixtureVersion закрепляет опубликованную схему эффектов процесса до добавления чатов.
const workflowConfluenceFixtureVersion int64 = 20261209000100

// chatDeliveryFixtureVersion selects the full migration history including the chat delivery graph.
// chatDeliveryFixtureVersion выбирает полную историю миграций с графом доставки сообщений.
const chatDeliveryFixtureVersion int64 = 20261209000400

// chatResumeFixtureVersion selects the schema that supports explicit and automatic session resume.
// chatResumeFixtureVersion выбирает схему явного и автоматического возобновления сессий.
const chatResumeFixtureVersion int64 = 20261209000500

// chatPinsFixtureVersion selects the merged schema with the published Confluence effects and chat pins.
// chatPinsFixtureVersion выбирает объединённую схему с опубликованными эффектами Confluence и закреплениями.
const chatPinsFixtureVersion int64 = 20261209000600

// workMessageCancelFixtureVersion selects the schema that preserves uncertain cancellation outcomes.
// workMessageCancelFixtureVersion выбирает схему с отдельной причиной неопределённой отмены.
const workMessageCancelFixtureVersion int64 = 20261209000700

// runtimeInspectionFixtureVersion pins the complete runtime diagnostics, provider offers and Mattermost schema.
// runtimeInspectionFixtureVersion закрепляет полную схему диагностики, предложений моделей и Mattermost.
const runtimeInspectionFixtureVersion int64 = 20261209001000

// providerModelProbeFixtureVersion selects the schema that admits account-scoped execution evidence.
// providerModelProbeFixtureVersion выбирает схему с подтверждением исполнения модели для конкретного аккаунта.
const providerModelProbeFixtureVersion int64 = 20261209001100

// queuedWorkflowInitialStepFixtureVersion pins the schema for first-step materialization while the root is queued.
// queuedWorkflowInitialStepFixtureVersion закрепляет схему первого назначения шага при корне в очереди.
const queuedWorkflowInitialStepFixtureVersion int64 = 20261210000100

// resultPurgeFixtureVersion limits purge checks to the catalog with the exact result folder cascade.
// resultPurgeFixtureVersion ограничивает проверку удаления каталогом с точным каскадом папок результатов.
const resultPurgeFixtureVersion int64 = 20261217000400

// privateChatFixtureVersion identifies the first schema that protects personal agent runs.
// privateChatFixtureVersion указывает первую схему с защитой личных чатов.
const privateChatFixtureVersion int64 = 20261222000100

// privateChatCatalogPinJSON pins the migration history and both database privilege profiles.
// privateChatCatalogPinJSON закрепляет историю миграций и оба профиля прав базы данных.
//
//go:embed testdata/private_chat_catalog.json
var privateChatCatalogPinJSON []byte

// providerRouteDecisionFixtureVersion pins the first version that supports an installation review.
// providerRouteDecisionFixtureVersion закрепляет первую версию с проверкой плана установки.
const providerRouteDecisionFixtureVersion int64 = 20261222000200

// providerRouteDecisionCatalogJSON records the empty installation and backup role catalogs.
// providerRouteDecisionCatalogJSON хранит каталоги чистой установки и профиля резервного копирования.
//
//go:embed testdata/provider_route_decisions_catalog.json
var providerRouteDecisionCatalogJSON []byte

// localProvidersFixtureVersion admits model profiles backed by authenticated LAN observations.
// localProvidersFixtureVersion допускает профили моделей по проверенным наблюдениям локальной сети.
const localProvidersFixtureVersion int64 = 20261229000100

// localProvidersCatalogJSON pins the measured schema with and without backup privileges.
// localProvidersCatalogJSON закрепляет измеренные схемы с правами резервного копирования и без них.
//
//go:embed testdata/local_model_providers_catalog.json
var localProvidersCatalogJSON []byte

// gatePauseFixtureVersion identifies the first schema that excludes owner waits from workflow budgets.
// gatePauseFixtureVersion задаёт первую схему, исключающую ожидание человека из бюджета процесса.
const gatePauseFixtureVersion int64 = 20261229000200

// gatePauseCatalogJSON pins both catalog variants and the applied migration order.
// gatePauseCatalogJSON закрепляет оба варианта каталога и порядок миграций.
//
//go:embed testdata/workflow_gate_pause_catalog.json
var gatePauseCatalogJSON []byte

// textReviewFixtureVersion marks the schema that pins the reviewed chat message.
// textReviewFixtureVersion обозначает схему с привязкой к согласуемому сообщению чата.
const textReviewFixtureVersion int64 = 20261230000100

// textReviewCatalogJSON binds test migrations to the measured catalogs with and without backup access.
// textReviewCatalogJSON связывает миграции с проверенными каталогами с доступом и без доступа для резервного копирования.
//
//go:embed testdata/chat_text_review_catalog.json
var textReviewCatalogJSON []byte

// jiraDescriptionFixtureVersion identifies the Jira description approval migration.
// jiraDescriptionFixtureVersion обозначает миграцию согласования описаний Jira.
const jiraDescriptionFixtureVersion int64 = 20261230000200

// jiraDescriptionCatalogJSON pins the measured catalogs with and without backup access.
// jiraDescriptionCatalogJSON закрепляет проверенные каталоги с доступом и без доступа для резервного копирования.
//
//go:embed testdata/jira_description_catalog.json
var jiraDescriptionCatalogJSON []byte

// continuationRevisionFixtureVersion allows multiple admitted generations per attempt.
// continuationRevisionFixtureVersion допускает несколько поколений исполнения в одной попытке.
const continuationRevisionFixtureVersion int64 = 20261230000300

// continuationRevisionCatalogJSON pins the measured catalogs before and after backup grants.
// continuationRevisionCatalogJSON закрепляет измеренные каталоги до и после выдачи прав резервирования.
//
//go:embed testdata/continuation_revision_catalog.json
var continuationRevisionCatalogJSON []byte

// modelChoiceFixtureVersion qualifies immutable model choices from the next session turn.
// modelChoiceFixtureVersion закрепляет схему с неизменяемой историей выбора модели по ходам.
const modelChoiceFixtureVersion int64 = 20261230000500

// modelChoiceCatalogJSON pins the measured catalogs before and after backup grants.
// modelChoiceCatalogJSON закрепляет измеренные каталоги до и после выдачи прав резервирования.
//
//go:embed testdata/model_choice_catalog.json
var modelChoiceCatalogJSON []byte

// githubReviewURLFixtureVersion identifies the immutable GitHub review policy migration.
// githubReviewURLFixtureVersion указывает миграцию политики ссылок на рецензии GitHub.
const githubReviewURLFixtureVersion int64 = 20261230000600

// githubReviewURLCatalogJSON pins independent plain and backup catalog measurements.
// githubReviewURLCatalogJSON закрепляет измерения обычного каталога и каталога с правами резервирования.
//
//go:embed testdata/github_review_url_catalog.json
var githubReviewURLCatalogJSON []byte

// gitWorkspaceFixtureVersion identifies the forward migration for the Git transport packages.
// gitWorkspaceFixtureVersion указывает миграцию пакетов для обмена Git.
const gitWorkspaceFixtureVersion int64 = 20261230000700

// gitWorkspaceCatalogJSON binds the history and both measured backup ACL profiles.
// gitWorkspaceCatalogJSON закрепляет историю и оба измеренных профиля прав резервирования.
//
//go:embed testdata/git_workspace_catalog.json
var gitWorkspaceCatalogJSON []byte

// applicationReleaseFixtureVersion identifies the first schema with isolated application releases.
// applicationReleaseFixtureVersion определяет первую схему с отдельными выпусками приложений.
const applicationReleaseFixtureVersion int64 = 20261230000800

// applicationReleaseCatalogJSON pins independently measured plain and backup catalogues.
// applicationReleaseCatalogJSON закрепляет независимо измеренные обычный и резервный каталоги.
//
//go:embed testdata/application_release_catalog.json
var applicationReleaseCatalogJSON []byte

// gitWorkflowFixtureVersion selects the workflow proof rules for GitHub and GitLab proposals.
// gitWorkflowFixtureVersion выбирает правила подтверждения предложений GitHub и GitLab в процессе.
const gitWorkflowFixtureVersion int64 = 20261230000900

// gitWorkflowCatalogJSON pins measured catalogues and the exact installed history.
// gitWorkflowCatalogJSON закрепляет измеренные каталоги и точную историю установки.
//
//go:embed testdata/git_workflow_catalog.json
var gitWorkflowCatalogJSON []byte

// automationsFixtureVersion selects the event automation tables and terminal triggers.
// automationsFixtureVersion выбирает таблицы автоматизаций и обработчики завершения запуска.
const automationsFixtureVersion int64 = 20261230001000

// automationsCatalogJSON pins measured catalogues and the exact installed history.
// automationsCatalogJSON закрепляет измеренные каталоги и точную историю установки.
//
//go:embed testdata/automations_catalog.json
var automationsCatalogJSON []byte

// gitTransferFixtureVersion selects private Git transfer receipts and pinned integration policy.
// gitTransferFixtureVersion выбирает квитанции передачи Git и политики интеграций.
const gitTransferFixtureVersion int64 = 20261230001100

// gitTransferCatalogJSON pins measured catalogues and the exact installed history.
// gitTransferCatalogJSON закрепляет измеренные каталоги и точную историю установки.
//
//go:embed testdata/git_transfer_catalog.json
var gitTransferCatalogJSON []byte

// coordinatorRetryFixtureVersion selects immutable coordinator failure evidence and retry authority.
// coordinatorRetryFixtureVersion выбирает неизменяемые подтверждения неудачных ходов и право их повтора.
const coordinatorRetryFixtureVersion int64 = 20261230001200

// coordinatorRetryCatalogJSON pins measured catalogues and the exact installed history.
// coordinatorRetryCatalogJSON закрепляет измеренные каталоги и точную историю установки.
//
//go:embed testdata/coordinator_retry_catalog.json
var coordinatorRetryCatalogJSON []byte

// workflowJournalEffectFixtureVersion qualifies the trigger for explicitly declared journal writes.
// workflowJournalEffectFixtureVersion закрепляет схему с проверкой явно разрешённой записи журнала.
const workflowJournalEffectFixtureVersion int64 = 20261230000400

// workflowJournalEffectCatalogJSON pins the measured catalogs before and after backup grants.
// workflowJournalEffectCatalogJSON закрепляет измеренные каталоги до и после выдачи прав резервирования.
//
//go:embed testdata/workflow_journal_effect_catalog.json
var workflowJournalEffectCatalogJSON []byte

// roomOutputsFixtureVersion identifies the schema that checks access to files in completed room replies.
// roomOutputsFixtureVersion определяет схему, проверяющую доступ к файлам ответов общей беседы.
const roomOutputsFixtureVersion int64 = 20261228000400

// roomOutputsCatalogJSON binds the ordered history to both supported privilege profiles.
// roomOutputsCatalogJSON связывает историю миграций с обоими профилями прав каталога.
//
//go:embed testdata/chat_room_outputs_catalog.json
var roomOutputsCatalogJSON []byte

// supportViewsFixtureVersion identifies the schema that records audited support sessions.
// supportViewsFixtureVersion определяет схему, хранящую сеансы просмотра с аудитом.
const supportViewsFixtureVersion int64 = 20261228000300

// supportViewsCatalogJSON binds the ordered history to both supported privilege profiles.
// supportViewsCatalogJSON связывает историю миграций с обоими профилями прав каталога.
//
//go:embed testdata/support_views_catalog.json
var supportViewsCatalogJSON []byte

// chatRoomsFixtureVersion identifies the schema that stores project conversations.
// chatRoomsFixtureVersion определяет схему, хранящую общие беседы проекта.
const chatRoomsFixtureVersion int64 = 20261228000250

// chatRoomsCatalogJSON binds the ordered history to both supported privilege profiles.
// chatRoomsCatalogJSON связывает историю миграций с обоими профилями прав каталога.
//
//go:embed testdata/chat_rooms_catalog.json
var chatRoomsCatalogJSON []byte

// privateFilesFixtureVersion identifies the schema that keeps unassigned uploads private.
// privateFilesFixtureVersion определяет схему, скрывающую чужие загрузки без общего назначения.
const privateFilesFixtureVersion int64 = 20261228000200

// privateFilesCatalogJSON binds the ordered history to both supported privilege profiles.
// privateFilesCatalogJSON связывает историю миграций с обоими профилями прав каталога.
//
//go:embed testdata/private_files_catalog.json
var privateFilesCatalogJSON []byte

// chatOverviewFixtureVersion identifies the organization-level chat oversight grant.
// chatOverviewFixtureVersion определяет схему с правом обзора чатов в организации.
const chatOverviewFixtureVersion int64 = 20261228000100

// chatOverviewCatalogJSON pins both catalog profiles and the updated Goose history.
// chatOverviewCatalogJSON закрепляет оба профиля каталога и новую историю Goose.
//
//go:embed testdata/chat_overview_catalog.json
var chatOverviewCatalogJSON []byte

// chatSharesFixtureVersion records the chat audience schema.
// chatSharesFixtureVersion фиксирует схему с доступом к личным чатам.
const chatSharesFixtureVersion int64 = 20261224000200

// chatSharesCatalogJSON binds both privilege profiles and the ordered schema history.
// chatSharesCatalogJSON закрепляет оба профиля прав и упорядоченную историю схемы.
//
//go:embed testdata/chat_shares_catalog.json
var chatSharesCatalogJSON []byte

// probeDiagnosticsFixtureVersion records the schema accepting bounded model failure reasons.
// probeDiagnosticsFixtureVersion фиксирует схему с закрытым набором причин отказа модели.
const probeDiagnosticsFixtureVersion int64 = 20261224000100

// probeDiagnosticsCatalogJSON binds both privilege profiles and the ordered schema history.
// probeDiagnosticsCatalogJSON закрепляет оба профиля прав и упорядоченную историю схемы.
//
//go:embed testdata/probe_diagnostics_catalog.json
var probeDiagnosticsCatalogJSON []byte

// projectFileFoldersFixtureVersion pins the first migration with named project folders.
// projectFileFoldersFixtureVersion закрепляет первую миграцию с именованными папками проектов.
const projectFileFoldersFixtureVersion int64 = 20261223000100

// projectFileFoldersCatalogJSON identifies both approved database role profiles.
// projectFileFoldersCatalogJSON определяет оба утверждённых профиля ролей базы данных.
//
//go:embed testdata/project_file_folders_catalog.json
var projectFileFoldersCatalogJSON []byte

// runtimeFileRunTargetFixtureVersion pins the exact run visibility migration.
// runtimeFileRunTargetFixtureVersion закрепляет миграцию проверки доступа к точному запуску.
const runtimeFileRunTargetFixtureVersion int64 = 20261222000700

// runtimeFileRunTargetCatalogJSON binds both schema profiles to the ordered migration history.
// runtimeFileRunTargetCatalogJSON связывает оба профиля схемы с упорядоченной историей миграций.
//
//go:embed testdata/runtime_file_run_target_catalog.json
var runtimeFileRunTargetCatalogJSON []byte

// availabilityFixtureVersion pins the migration for confirming service readiness changes.
// availabilityFixtureVersion закрепляет миграцию подтверждения плана готовности служб.
const availabilityFixtureVersion int64 = 20261222000600

// availabilityCatalogJSON records both qualified catalogs and the ordered migration history.
// availabilityCatalogJSON хранит проверенные каталоги обоих профилей и историю миграций.
//
//go:embed testdata/installation_availability_catalog.json
var availabilityCatalogJSON []byte

// backupRehearsalFixtureVersion pins the migration for testing the last confirmed archive.
// backupRehearsalFixtureVersion закрепляет миграцию проверки последней подтверждённой копии.
const backupRehearsalFixtureVersion int64 = 20261222000500

// backupRehearsalCatalogJSON records both qualified catalogs and the ordered migration history.
// backupRehearsalCatalogJSON хранит проверенные каталоги обоих профилей и историю миграций.
//
//go:embed testdata/backup_rehearsal_catalog.json
var backupRehearsalCatalogJSON []byte

// skillFileVisibilityFixtureVersion pins the migration that bounds access checks to the referenced skill files.
// skillFileVisibilityFixtureVersion закрепляет миграцию отбора адресованных файлов навыка перед проверкой прав.
const skillFileVisibilityFixtureVersion int64 = 20261222000400

// skillFileVisibilityCatalogJSON records both qualified catalogs and the ordered migration history.
// skillFileVisibilityCatalogJSON хранит проверенные каталоги обоих профилей и историю миграций.
//
//go:embed testdata/skill_file_visibility_catalog.json
var skillFileVisibilityCatalogJSON []byte

// installationBackupFixtureVersion pins the first owner backup offer schema.
// installationBackupFixtureVersion закрепляет первую схему предложений резервного копирования.
const installationBackupFixtureVersion int64 = 20261222000300

// installationBackupCatalogJSON includes the installer-only worker relations.
// installationBackupCatalogJSON включает закрытые таблицы исполнителя установки.
//
//go:embed testdata/installation_backup_catalog.json
var installationBackupCatalogJSON []byte

// sessionDeliveryLimitsFixtureVersion requires one file limit for launches and streamed follow-ups.
// sessionDeliveryLimitsFixtureVersion требует единый предел размера файла для запуска и потоковой досылки.
const sessionDeliveryLimitsFixtureVersion int64 = 20261218000200

// sessionDeliveryLimitsCatalogPinJSON pins both privilege profiles and the exact migration history.
// sessionDeliveryLimitsCatalogPinJSON закрепляет оба профиля прав и точную историю миграций.
//
//go:embed testdata/session_delivery_limits_catalog.json
var sessionDeliveryLimitsCatalogPinJSON []byte

// agentFileLimitsFixtureVersion selects the schema that enforces agent file and delivery limits.
// agentFileLimitsFixtureVersion указывает версию схемы с пределами файлов и досылок сотрудника.
const agentFileLimitsFixtureVersion int64 = 20261218000100

// agentFileLimitsCatalogPinJSON pins the ordered history and both privilege profiles for the limits migration.
// agentFileLimitsCatalogPinJSON закрепляет историю и оба профиля прав для миграции лимитов.
//
//go:embed testdata/agent_file_limits_catalog.json
var agentFileLimitsCatalogPinJSON []byte

// resultPurgeCatalogPinJSON identifies the ordered history and both backup profiles after the graph update.
// resultPurgeCatalogPinJSON закрепляет историю и оба профиля прав резервного копирования после обновления графа.
//
//go:embed testdata/vfs_result_purge_catalog.json
var resultPurgeCatalogPinJSON []byte

// imagePurgeCatalogPinJSON stores the exact catalog and history of the image-preparation predecessor.
// imagePurgeCatalogPinJSON хранит точные каталог и историю предшествующей схемы подготовки образа.
//
//go:embed testdata/image_purge_workspace_catalog.json
var imagePurgeCatalogPinJSON []byte

// confluenceCatalogPinJSON stores the exact published Confluence schema and Goose history.
// confluenceCatalogPinJSON хранит точные опубликованные схему Confluence и историю Goose.
//
//go:embed testdata/current_workspace_catalog.json
var confluenceCatalogPinJSON []byte

// chatWorkspaceCatalogPinJSON stores the exact current catalog and history used by the PostgreSQL harness.
// chatWorkspaceCatalogPinJSON хранит точные актуальные каталог и историю для оснастки PostgreSQL.
//
//go:embed testdata/chat_workspace_catalog.json
var chatWorkspaceCatalogPinJSON []byte

// chatResumeCatalogPinJSON stores the exact resume schema and history shared with the harness.
// chatResumeCatalogPinJSON хранит точные схему и историю возобновления для общей оснастки.
//
//go:embed testdata/chat_resume_workspace_catalog.json
var chatResumeCatalogPinJSON []byte

// chatPinsCatalogPinJSON stores the exact merged head under both backup privilege profiles.
// chatPinsCatalogPinJSON хранит точную итоговую схему для двух профилей резервного копирования.
//
//go:embed testdata/chat_pins_workspace_catalog.json
var chatPinsCatalogPinJSON []byte

// workMessageCancelCatalogPinJSON stores the cancellation schema under the two backup privilege profiles.
// workMessageCancelCatalogPinJSON хранит схему отмены для двух профилей резервного копирования.
//
//go:embed testdata/work_message_cancel_workspace_catalog.json
var workMessageCancelCatalogPinJSON []byte

// runtimeInspectionCatalogPinJSON validates the exact installation under both backup privilege profiles.
// runtimeInspectionCatalogPinJSON проверяет точную установку для двух профилей резервного копирования.
//
//go:embed testdata/runtime_inspection_catalog.json
var runtimeInspectionCatalogPinJSON []byte

// providerModelProbeCatalogPinJSON binds the new probe schema to both backup privilege profiles.
// providerModelProbeCatalogPinJSON связывает схему проверки моделей с обоими профилями резервного копирования.
//
//go:embed testdata/provider_model_probe_catalog.json
var providerModelProbeCatalogPinJSON []byte

// queuedWorkflowInitialStepCatalogPinJSON binds the new function body to the exact schemas with and without backup access.
// queuedWorkflowInitialStepCatalogPinJSON закрепляет новое тело функции в точных схемах с правами и без прав резервного копирования.
//
//go:embed testdata/workflow_queued_initial_step_catalog.json
var queuedWorkflowInitialStepCatalogPinJSON []byte

// queryCurrentWorkspaceHistoryDigest reads the ordered Goose history identity without changing catalogue or owner state.
// queryCurrentWorkspaceHistoryDigest читает отпечаток упорядоченной истории Goose без изменения каталога или состояния владельца.
//
//go:embed testdata/sql/current_workspace_history_digest.sql
var queryCurrentWorkspaceHistoryDigest string

// workspaceCatalogPin binds a supported fixture to its canonical and backup catalogues and the complete ordered migration history.
// workspaceCatalogPin связывает поддерживаемую фикстуру с каноническим и резервным каталогами и полной упорядоченной историей миграций.
type workspaceCatalogPin struct {
	Version             int64  `json:"version"`
	CatalogDigest       string `json:"catalogDigest"`
	BackupCatalogDigest string `json:"backupCatalogDigest"`
	HistoryDigest       string `json:"historyDigest"`
}

// readWorkspaceCatalogPin validates the fixture for one exact migration before using its digests.
// readWorkspaceCatalogPin проверяет фикстуру точной миграции до использования её отпечатков.
func readWorkspaceCatalogPin(t *testing.T, version int64) workspaceCatalogPin {
	t.Helper()
	var raw []byte
	switch version {
	case runtimeImagePurgeFixtureVersion:
		raw = imagePurgeCatalogPinJSON
	case workflowConfluenceFixtureVersion:
		raw = confluenceCatalogPinJSON
	case chatDeliveryFixtureVersion:
		raw = chatWorkspaceCatalogPinJSON
	case chatResumeFixtureVersion:
		raw = chatResumeCatalogPinJSON
	case chatPinsFixtureVersion:
		raw = chatPinsCatalogPinJSON
	case workMessageCancelFixtureVersion:
		raw = workMessageCancelCatalogPinJSON
	case runtimeInspectionFixtureVersion:
		raw = runtimeInspectionCatalogPinJSON
	case providerModelProbeFixtureVersion:
		raw = providerModelProbeCatalogPinJSON
	case queuedWorkflowInitialStepFixtureVersion:
		raw = queuedWorkflowInitialStepCatalogPinJSON
	case resultPurgeFixtureVersion:
		raw = resultPurgeCatalogPinJSON
	case privateChatFixtureVersion:
		raw = privateChatCatalogPinJSON
	case gatePauseFixtureVersion:
		raw = gatePauseCatalogJSON
	case textReviewFixtureVersion:
		raw = textReviewCatalogJSON
	case jiraDescriptionFixtureVersion:
		raw = jiraDescriptionCatalogJSON
	case continuationRevisionFixtureVersion:
		raw = continuationRevisionCatalogJSON
	case githubReviewURLFixtureVersion:
		raw = githubReviewURLCatalogJSON
	case coordinatorRetryFixtureVersion:
		raw = coordinatorRetryCatalogJSON
	case gitTransferFixtureVersion:
		raw = gitTransferCatalogJSON
	case automationsFixtureVersion:
		raw = automationsCatalogJSON
	case gitWorkflowFixtureVersion:
		raw = gitWorkflowCatalogJSON
	case applicationReleaseFixtureVersion:
		raw = applicationReleaseCatalogJSON
	case gitWorkspaceFixtureVersion:
		raw = gitWorkspaceCatalogJSON
	case modelChoiceFixtureVersion:
		raw = modelChoiceCatalogJSON
	case workflowJournalEffectFixtureVersion:
		raw = workflowJournalEffectCatalogJSON
	case localProvidersFixtureVersion:
		raw = localProvidersCatalogJSON
	case roomOutputsFixtureVersion:
		raw = roomOutputsCatalogJSON
	case supportViewsFixtureVersion:
		raw = supportViewsCatalogJSON
	case chatRoomsFixtureVersion:
		raw = chatRoomsCatalogJSON
	case privateFilesFixtureVersion:
		raw = privateFilesCatalogJSON
	case chatOverviewFixtureVersion:
		raw = chatOverviewCatalogJSON
	case chatSharesFixtureVersion:
		raw = chatSharesCatalogJSON
	case probeDiagnosticsFixtureVersion:
		raw = probeDiagnosticsCatalogJSON
	case projectFileFoldersFixtureVersion:
		raw = projectFileFoldersCatalogJSON
	case runtimeFileRunTargetFixtureVersion:
		raw = runtimeFileRunTargetCatalogJSON
	case availabilityFixtureVersion:
		raw = availabilityCatalogJSON
	case backupRehearsalFixtureVersion:
		raw = backupRehearsalCatalogJSON
	case skillFileVisibilityFixtureVersion:
		raw = skillFileVisibilityCatalogJSON
	case installationBackupFixtureVersion:
		raw = installationBackupCatalogJSON
	case providerRouteDecisionFixtureVersion:
		raw = providerRouteDecisionCatalogJSON
	case sessionDeliveryLimitsFixtureVersion:
		raw = sessionDeliveryLimitsCatalogPinJSON
	case agentFileLimitsFixtureVersion:
		raw = agentFileLimitsCatalogPinJSON
	default:
		t.Fatal("workspace catalog fixture version is unknown")
	}
	var pin workspaceCatalogPin
	if err := json.Unmarshal(raw, &pin); err != nil || pin.Version != version {
		t.Fatal("current workspace catalog fixture is invalid", err)
	}
	for _, digest := range []string{pin.CatalogDigest, pin.BackupCatalogDigest, pin.HistoryDigest} {
		if len(digest) != 64 {
			t.Fatal("current workspace catalog digest length is invalid")
		}
		if _, err := hex.DecodeString(digest); err != nil {
			t.Fatal("current workspace catalog digest is invalid", err)
		}
	}
	return pin
}

// usesWorkspaceReleaseCatalog identifies registered fixtures whose whole catalogue can be verified.
// usesWorkspaceReleaseCatalog выбирает зарегистрированные фикстуры с проверкой полного каталога.
func usesWorkspaceReleaseCatalog(version int64) bool {
	return version == workflowFileProvenanceFixtureVersion || version == runtimeImagePurgeFixtureVersion ||
		version == workflowConfluenceFixtureVersion || version == chatDeliveryFixtureVersion ||
		version == chatResumeFixtureVersion || version == chatPinsFixtureVersion || version == workMessageCancelFixtureVersion ||
		version == runtimeInspectionFixtureVersion || version == providerModelProbeFixtureVersion ||
		version == queuedWorkflowInitialStepFixtureVersion || version == resultPurgeFixtureVersion || version == agentFileLimitsFixtureVersion ||
		version == sessionDeliveryLimitsFixtureVersion || version == privateChatFixtureVersion || version == providerRouteDecisionFixtureVersion || version == installationBackupFixtureVersion || version == skillFileVisibilityFixtureVersion || version == backupRehearsalFixtureVersion || version == availabilityFixtureVersion ||
		version == runtimeFileRunTargetFixtureVersion || version == projectFileFoldersFixtureVersion || version == probeDiagnosticsFixtureVersion || version == chatSharesFixtureVersion || version == chatOverviewFixtureVersion || version == privateFilesFixtureVersion || version == chatRoomsFixtureVersion || version == supportViewsFixtureVersion || version == roomOutputsFixtureVersion || version == localProvidersFixtureVersion || version == gatePauseFixtureVersion || version == textReviewFixtureVersion || version == jiraDescriptionFixtureVersion || version == continuationRevisionFixtureVersion || version == workflowJournalEffectFixtureVersion || version == modelChoiceFixtureVersion || version == githubReviewURLFixtureVersion || version == gitWorkspaceFixtureVersion || version == applicationReleaseFixtureVersion || version == gitWorkflowFixtureVersion || version == automationsFixtureVersion || version == gitTransferFixtureVersion || version == coordinatorRetryFixtureVersion
}

// matchesWorkspaceReleaseCatalog compares the actual catalogue with its exact historical or current fixture.
// matchesWorkspaceReleaseCatalog сравнивает фактический каталог с его точной исторической или актуальной фикстурой.
func matchesWorkspaceReleaseCatalog(t *testing.T, proof map[string]any, version int64, backup bool) bool {
	t.Helper()
	if version == workflowFileProvenanceFixtureVersion {
		return proof["schemaMatches"] == true
	}
	pin := readWorkspaceCatalogPin(t, version)
	want := pin.CatalogDigest
	if backup {
		want = pin.BackupCatalogDigest
	}
	catalog, ok := proof["schemaCatalog"].(map[string]any)
	digest, digestOK := catalog["catalogDigest"].(string)
	if !ok || !digestOK || len(digest) != 64 {
		t.Fatal("workspace catalog proof omitted its actual digest")
	}
	if _, err := hex.DecodeString(digest); err != nil {
		t.Fatal("workspace catalog proof digest is invalid", err)
	}
	return digest == want
}

// matchesWorkspaceReleaseHistory checks the full ordered Goose history for the selected disposable release.
// matchesWorkspaceReleaseHistory проверяет полную упорядоченную историю Goose для заданной одноразовой схемы.
func matchesWorkspaceReleaseHistory(t *testing.T, ctx context.Context, conn *pgx.Conn, proof map[string]any, version int64) bool {
	t.Helper()
	if version == workflowFileProvenanceFixtureVersion {
		return proof["historyMatches"] == true
	}
	pin := readWorkspaceCatalogPin(t, version)
	var actual string
	if err := conn.QueryRow(ctx, queryCurrentWorkspaceHistoryDigest).Scan(&actual); err != nil {
		t.Fatal("read current disposable workspace history", err)
	}
	return actual == pin.HistoryDigest
}

// readComponentSchemaProof reads one bounded JSON row from trusted schema-proof SQL on a disposable database.
// readComponentSchemaProof читает одну ограниченную строку JSON доверенной SQL-проверки схемы в одноразовой БД.
func readComponentSchemaProof(ctx context.Context, conn *pgx.Conn, source string) (map[string]any, error) {
	results, err := conn.PgConn().Exec(ctx, source).ReadAll()
	if err != nil {
		return nil, err
	}
	var proof map[string]any
	for _, result := range results {
		if result.Err != nil {
			return nil, result.Err
		}
		if len(result.Rows) == 0 {
			continue
		}
		if proof != nil || len(result.Rows) != 1 || len(result.Rows[0]) != 1 || len(result.Rows[0][0]) > 1<<20 ||
			json.Unmarshal(result.Rows[0][0], &proof) != nil || proof == nil {
			return nil, errors.New("component schema proof has an invalid shape")
		}
	}
	if proof == nil {
		return nil, errors.New("component schema proof omitted its result")
	}
	return proof, nil
}

// assertWorkspaceReleaseCatalog distinguishes the exact historical or current catalogue from an intentional schema mutation.
// assertWorkspaceReleaseCatalog отличает точный исторический или текущий каталог от намеренного изменения схемы.
func assertWorkspaceReleaseCatalog(t *testing.T, ctx context.Context, conn *pgx.Conn, version int64, matches bool) {
	t.Helper()
	source, err := os.ReadFile("../../../../../../../tools/release/workflow-file-provenance-migration-postcondition.sql")
	if err != nil {
		t.Fatal("read exact workspace catalog proof", err)
	}
	proof, err := readComponentSchemaProof(ctx, conn, string(source))
	if err != nil || proof["profile"] != "WORKFLOW_FILE_PROVENANCE_051" ||
		proof["gooseVersion"] != float64(version) ||
		proof["database"] != conn.Config().Database || proof["readOnly"] != "on" ||
		proof["serverVersionNum"] != float64(180003) || proof["backupQualification"] != "NONE" ||
		proof["publicSequenceSafe"] != true || !matchesWorkspaceReleaseHistory(t, ctx, conn, proof, version) {
		t.Fatal("exact workspace catalog proof identity mismatch", err)
	}
	if actual := matchesWorkspaceReleaseCatalog(t, proof, version, false); actual != matches {
		t.Fatalf("workspace catalog match: got %t; want %t", actual, matches)
	}
	if !matches {
		return
	}
	// The catalog fingerprint does not cover reachable role attributes or any purge context rows.
	// Отпечаток каталога не охватывает атрибуты достижимых ролей и строки контекста удаления проекта.
	authoritySQL, err := os.ReadFile("../../../../../../../tools/release/project-purge-authority-migration-postcondition.sql")
	if err != nil {
		t.Fatal("read project purge authority proof", err)
	}
	authority, err := readComponentSchemaProof(ctx, conn, string(authoritySQL))
	if err != nil || authority["database"] != conn.Config().Database || authority["readOnly"] != "on" ||
		authority["gooseVersion"] != float64(version) {
		t.Fatal("project purge authority proof identity mismatch", err)
	}
	for _, field := range []string{"tableOwners", "runtimeRolesUnprivileged", "runtimeRead", "runtimeMutationDenied",
		"runtimeColumnMutationDenied", "runtimeGrantOptionDenied", "publicPrivilegesRevoked", "ownerWrite",
		"authorizationFunction", "contextsEmpty"} {
		if authority[field] != true {
			t.Errorf("workspace project purge authority rejected: %s", field)
		}
	}
}

// readWorkspaceVolumeSchemaProof separates the exact actual volume or restore envelope from its versioned inverse014 projection.
// It executes only shipped read-only metadata SQL against an exact disposable loopback clone, never business fixtures or live credentials.
// readWorkspaceVolumeSchemaProof отделяет exact actual volume либо restore envelope от versioned inverse014 projection.
// Исполняет только поставляемый read-only metadata SQL на exact disposable loopback clone, без business fixtures и live credentials.
func readWorkspaceVolumeSchemaProof(t *testing.T, ctx context.Context, conn *pgx.Conn) (map[string]any, map[string]any) {
	t.Helper()
	config := conn.Config()
	if config.Host != "127.0.0.1" && config.Host != "localhost" || config.Port < 1024 ||
		config.User != "postgres" || !strings.HasPrefix(config.Database, "kodex_assistant_test_") {
		t.Fatal("schema proof requires an isolated loopback clone")
	}
	version := workspaceComponentSchemaVersion(t, ctx, conn)
	profile, filename := "WORKSPACE_VOLUME_SSH_V1", "workspace-volume-ssh-migration-postcondition.sql"
	if version == 20261028000100 {
		profile, filename = "WORKSPACE_RESTORE_V2", "workspace-restore-migration-postcondition.sql"
	}
	if version == 20261029000100 {
		profile, filename = "GITHUB_AUTONOMOUS_PDLC_V1", "github-autonomous-migration-postcondition.sql"
	}
	if version == 20261029000200 {
		profile, filename = "GITHUB_PR_COLLABORATION_V1", "github-pr-migration-postcondition.sql"
	}
	if version == 20261029000300 {
		profile, filename = "GITHUB_PDLC_V1", "workflow-pdlc-migration-postcondition.sql"
	}
	if version == 20261030000100 {
		profile, filename = "WORKFLOW_CONTENT_PAGE_V1", "workflow-content-page-migration-postcondition.sql"
	}
	switch version {
	case 20261105000100:
		profile, filename = "PLATFORM_OIDC_IDENTITY_V1", "platform-oidc-identity-migration-postcondition.sql"
	case 20261106000100:
		profile, filename = "PERSONAL_INTEGRATION_CREDENTIALS_V1", "personal-credentials-migration-postcondition.sql"
	case 20261107000100:
		profile, filename = "JIRA_CREATE_FIELDS_V1", "jira-create-fields-migration-postcondition.sql"
	case 20261108000100:
		profile, filename = "AUTHORITY_PROOF_COUNTER_V1", "authority-proof-counter-migration-postcondition.sql"
	case 20261109000100, 20261110000100, 20261110000200, 20261111000100, 20261111000200, 20261112000100, 20261113000100:
		profile, filename = "WORKSPACE_SCHEMA_REGRESSION_V1", "workspace_schema_regression.sql"
	}
	path := "../../../../../../../tools/release/" + filename
	if version >= 20261109000100 {
		path = "testdata/sql/" + filename
	}
	source, err := os.ReadFile(path)
	if err != nil {
		t.Fatal("read shipped current workspace schema proof")
	}
	actual, err := readComponentSchemaProof(ctx, conn, string(source))
	if err != nil {
		t.Fatal("execute read-only current workspace schema proof", err)
	}
	projection, ok := actual["predecessorProjection"].(map[string]any)
	if !ok || actual["profile"] != profile || actual["readOnly"] != "on" ||
		actual["gooseVersion"] != float64(version) || projection["database"] != config.Database ||
		projection["gooseVersion"] != float64(20261026001400) || projection["reviewQAEvidenceProfile"] != "GITHUB_REVIEW_QA_V1" {
		t.Fatal("actual workspace schema or inverse predecessor identity mismatch")
	}
	return actual, projection
}

// workspaceComponentSchemaVersion selects only a registered actual schema in an already isolated administrator fixture.
// Unknown successors never inherit acceptance from a historical proof or caller-provided version.
// workspaceComponentSchemaVersion выбирает только зарегистрированную actual schema в уже изолированной admin fixture.
// Неизвестный successor не наследует допуск historical proof либо caller-provided version.
func workspaceComponentSchemaVersion(t *testing.T, ctx context.Context, conn *pgx.Conn) int64 {
	t.Helper()
	configuration := conn.Config()
	if (configuration.Host != "127.0.0.1" && configuration.Host != "localhost") || configuration.Port < 1024 ||
		configuration.User != "postgres" || !strings.HasPrefix(configuration.Database, "kodex_assistant_test_") {
		t.Fatal("schema version requires an isolated administrator fixture")
	}
	var version int64
	if err := conn.QueryRow(ctx, "SELECT max(version_id) FROM public.goose_db_version WHERE is_applied").Scan(&version); err != nil {
		t.Fatal("read disposable workspace schema")
	}
	if usesWorkspaceReleaseCatalog(version) {
		return version
	}
	switch version {
	case 20261027000100, 20261028000100, 20261029000100, 20261029000200, 20261029000300, 20261030000100,
		20261105000100, 20261106000100, 20261107000100, 20261108000100, 20261109000100, 20261110000100, 20261110000200, 20261111000100, 20261111000200, 20261112000100, 20261113000100:
	default:
		t.Fatal("unregistered disposable workspace schema")
	}
	return version
}

// assertWorkspaceVolumeSchemaCanonical checks the complete actual envelope without substituting inverse graph counts or versions.
// Counterfactual callers inspect their specific false predicate before invoking this canonical-only assertion.
// assertWorkspaceVolumeSchemaCanonical проверяет полный actual envelope без подмены inverse graph counts и versions.
// Counterfactual callers проверяют свой false predicate до этой проверки исключительно canonical schema.
func assertWorkspaceVolumeSchemaCanonical(t *testing.T, actual map[string]any) {
	t.Helper()
	if actual["profile"] == "WORKSPACE_SCHEMA_REGRESSION_V1" {
		nodes, nodeDigest := float64(111), "3eb558fae167872ba6bd17bc68f7a303"
		edges, edgeDigest := float64(306), "19782286a860f9e05cdaad7b6e5f8ef3"
		if actual["gooseVersion"] == float64(20261111000200) || actual["gooseVersion"] == float64(20261112000100) {
			edges, edgeDigest = 308, "d6aa5b9aa21c5e065c3106f2a6119e0f"
		}
		if actual["gooseVersion"] == float64(20261113000100) {
			nodes, nodeDigest, edges, edgeDigest = 112, "97039cc15f63901977000dabe1167d5d", 310, "2f32d3b42715f0a7c905ddc9f6957e71"
		}
		for key, expected := range map[string]any{
			"purgeNodes": nodes, "purgeEdges": edges, "workspacePurgeGuard": true,
			"purgeNodeFingerprint": nodeDigest, "purgeEdgeFingerprint": edgeDigest,
			"sshComposeProfile": "SSH_COMPOSE_V1", "sshColumns": true, "sshConstraints": true,
			"sshFunctions": true, "sshTriggers": true, "sshRuntimeColumns": true,
		} {
			if actual[key] != expected {
				t.Errorf("workspace regression mismatch: field=%s actual=%v expected=%v", key, actual[key], expected)
			}
		}
		return
	}
	nodes, edges := float64(109), float64(303)
	switch actual["profile"] {
	case "AUTHORITY_PROOF_COUNTER_V1", "JIRA_CREATE_FIELDS_V1", "PERSONAL_INTEGRATION_CREDENTIALS_V1", "PLATFORM_OIDC_IDENTITY_V1":
		for _, field := range []string{"restoreCatalog", "githubPRCatalog", "githubAutonomousWrites", "workflowPDLCCatalog", "workflowContentPageCatalog", "platformOIDCCatalog"} {
			if actual[field] != true {
				t.Errorf("actual successor workspace catalog is unconfirmed: field=%s", field)
			}
		}
		if actual["profile"] != "PLATFORM_OIDC_IDENTITY_V1" {
			nodes, edges = 111, 306
			if actual["personalCredentialsCatalog"] != true || actual["purgeNodeFingerprint"] != "3eb558fae167872ba6bd17bc68f7a303" || actual["purgeEdgeFingerprint"] != "19782286a860f9e05cdaad7b6e5f8ef3" {
				t.Error("actual personal credentials catalog or graph is unconfirmed")
			}
		}
		if actual["profile"] == "AUTHORITY_PROOF_COUNTER_V1" && actual["authorityProofCounterCatalog"] != true {
			t.Error("actual authority proof counter catalog is unconfirmed")
		}
	}
	if (actual["profile"] == "WORKSPACE_RESTORE_V2" || actual["profile"] == "GITHUB_AUTONOMOUS_PDLC_V1" || actual["profile"] == "GITHUB_PR_COLLABORATION_V1" || actual["profile"] == "GITHUB_PDLC_V1" || actual["profile"] == "WORKFLOW_CONTENT_PAGE_V1") && actual["restoreCatalog"] != true {
		t.Error("actual workspace restore catalog is unconfirmed")
	}
	if actual["profile"] == "GITHUB_AUTONOMOUS_PDLC_V1" && actual["githubHistoricalCatalog"] != true {
		t.Error("actual GitHub admission catalog is unconfirmed")
	}
	if (actual["profile"] == "GITHUB_PR_COLLABORATION_V1" || actual["profile"] == "GITHUB_PDLC_V1" || actual["profile"] == "WORKFLOW_CONTENT_PAGE_V1") && (actual["githubPRCatalog"] != true || actual["githubAutonomousWrites"] != true) {
		t.Error("actual GitHub PR catalog is unconfirmed")
	}
	if (actual["profile"] == "GITHUB_PDLC_V1" || actual["profile"] == "WORKFLOW_CONTENT_PAGE_V1") && (actual["workflowPDLCCatalog"] != true || actual["workflowPDLCFunctions"] != float64(14)) {
		t.Error("actual PDLC owner catalog is unconfirmed")
	}
	if actual["profile"] == "WORKFLOW_CONTENT_PAGE_V1" && actual["workflowContentPageCatalog"] != true {
		t.Error("actual content page catalog is unconfirmed")
	}
	for key, expected := range map[string]any{
		"purgeNodes": nodes, "purgeEdges": edges, "workspacePurgeGuard": true,
		"workspaceCatalog": true, "checkpointCatalog": true, "volumeCatalog": true,
		"sshComposeProfile": "SSH_COMPOSE_V1", "sshColumns": true, "sshConstraints": true,
		"sshFunctions": true, "sshTriggers": true, "sshRuntimeColumns": true,
	} {
		if actual[key] != expected {
			t.Errorf("actual workspace schema proof mismatch: field=%s", key)
		}
	}
	for _, key := range []string{"purgeNodeFingerprint", "purgeEdgeFingerprint"} {
		value, ok := actual[key].(string)
		decoded, err := hex.DecodeString(value)
		if !ok || err != nil || len(decoded) != 16 {
			t.Errorf("actual workspace graph fingerprint is invalid: field=%s", key)
		}
	}
}
