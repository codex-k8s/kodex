package command

import (
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value/automation"
)

const (
	// CreateAutomationRule creates a draft without assigning a public address.
	// CreateAutomationRule создаёт черновик без назначения публичного адреса.
	CreateAutomationRule Kind = "CREATE_AUTOMATION_RULE"
	// SaveAutomationDraft saves edits separately from the active rule.
	// SaveAutomationDraft сохраняет правки отдельно от активного правила.
	SaveAutomationDraft Kind = "SAVE_AUTOMATION_DRAFT"
	// PublishAutomationRule pins the reviewed definition after validating its dependencies.
	// PublishAutomationRule закрепляет проверенное определение после проверки зависимостей.
	PublishAutomationRule Kind = "PUBLISH_AUTOMATION_RULE"
	// RotateAutomationKey replaces the ingress signing credential without returning it.
	// RotateAutomationKey меняет ключ подписи источника без возврата ключа.
	RotateAutomationKey Kind = "ROTATE_AUTOMATION_KEY"
	// PauseAutomationRule stops new admissions and dispatches for a published rule.
	// PauseAutomationRule останавливает приём и выдачу работы по опубликованному правилу.
	PauseAutomationRule Kind = "PAUSE_AUTOMATION_RULE"
	// ResumeAutomationRule revalidates the live revision before enabling it.
	// ResumeAutomationRule проверяет действующую ревизию перед включением.
	ResumeAutomationRule Kind = "RESUME_AUTOMATION_RULE"
	// ArchiveAutomationRule retires a rule without losing its receipts.
	// ArchiveAutomationRule выводит правило из обращения с сохранением квитанций.
	ArchiveAutomationRule Kind = "ARCHIVE_AUTOMATION_RULE"
	// RestoreAutomationRule copies archived settings into an inactive draft.
	// RestoreAutomationRule копирует архивные параметры в неактивный черновик.
	RestoreAutomationRule Kind = "RESTORE_AUTOMATION_RULE"
	// CreateAutomationReceiver registers a fixed HTTPS recipient.
	// CreateAutomationReceiver регистрирует фиксированного получателя по HTTPS.
	CreateAutomationReceiver Kind = "CREATE_AUTOMATION_RECEIVER"
	// UpdateAutomationReceiver changes one receiver and invalidates older pins.
	// UpdateAutomationReceiver обновляет получателя и отменяет прежние привязки.
	UpdateAutomationReceiver Kind = "UPDATE_AUTOMATION_RECEIVER"
	// SetAutomationReceiverEnabled changes admission to a receiver under its current version.
	// SetAutomationReceiverEnabled меняет допуск к получателю с проверкой его версии.
	SetAutomationReceiverEnabled Kind = "SET_AUTOMATION_RECEIVER_ENABLED"
	// TestAutomationReceiver queues a separate test with operator input only.
	// TestAutomationReceiver ставит в очередь отдельную проверку только с данными оператора.
	TestAutomationReceiver Kind = "TEST_AUTOMATION_RECEIVER"
	// RetryAutomationAction retries one eligible branch without replaying successful siblings.
	// RetryAutomationAction повторяет одну допустимую ветку без повтора успешных соседей.
	RetryAutomationAction Kind = "RETRY_AUTOMATION_ACTION"
	// CancelAutomationEvent cancels pending work while retaining completed effects.
	// CancelAutomationEvent останавливает ожидающую работу с сохранением завершённых действий.
	CancelAutomationEvent Kind = "CANCEL_AUTOMATION_EVENT"
	// ReprocessAutomationEvent creates a distinct intentional replay with its own correlation.
	// ReprocessAutomationEvent создаёт отдельную намеренную обработку с собственной связью.
	ReprocessAutomationEvent Kind = "REPROCESS_AUTOMATION_EVENT"
)

// AutomationPermission binds a closed command kind to exactly one verified public operation.
// AutomationPermission связывает вид команды с одной проверенной операцией интерфейса.
func AutomationPermission(kind Kind) string {
	switch kind {
	case CreateAutomationRule:
		return "platform.command.automations.rules.create"
	case SaveAutomationDraft:
		return "platform.command.automations.rules.save"
	case PublishAutomationRule:
		return "platform.command.automations.rules.publish"
	case RotateAutomationKey:
		return "platform.command.automations.rules.rotate"
	case PauseAutomationRule:
		return "platform.command.automations.rules.pause"
	case ResumeAutomationRule:
		return "platform.command.automations.rules.resume"
	case ArchiveAutomationRule:
		return "platform.command.automations.rules.archive"
	case RestoreAutomationRule:
		return "platform.command.automations.rules.restore"
	case CreateAutomationReceiver:
		return "platform.command.automations.receivers.create"
	case UpdateAutomationReceiver:
		return "platform.command.automations.receivers.update"
	case SetAutomationReceiverEnabled:
		return "platform.command.automations.receivers.enable"
	case TestAutomationReceiver:
		return "platform.command.automations.receivers.test"
	case RetryAutomationAction:
		return "platform.command.automations.actions.retry"
	case CancelAutomationEvent:
		return "platform.command.automations.events.cancel"
	case ReprocessAutomationEvent:
		return "platform.command.automations.events.reprocess"
	case SaveScheduleDraft:
		return "platform.command.automations.calendar.save"
	case PublishScheduleDraft:
		return "platform.command.automations.calendar.publish"
	case RestoreSchedule:
		return "platform.command.automations.calendar.restore"
	}
	return ""
}

// AutomationInput contains only explicit selectors and settings. Keys are replaced by protected descriptors before execution.
// AutomationInput содержит явные селекторы и параметры. До исполнения ключи заменяются защищёнными дескрипторами.
type AutomationInput struct {
	ProjectRef, RuleRef, ReceiverRef, EventRef, ActionRef, BranchKey, Name string
	Definition                                                             *automation.Definition
	Receiver                                                               *entity.AutomationReceiver
	Enabled                                                                bool
	SampleJSON                                                             string
	Signing, Bearer                                                        *entity.IntegrationCredentialRevision
}
