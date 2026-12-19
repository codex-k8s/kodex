package model

import (
	"strings"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
)

// FirstMessage preserves the position of the task in the rendered employee template on initial
// submission. Stage instructions and platform slots stay in the system channel. Continuations
// submit only the new task, without replaying the initial request or interpreting it as code.
// FirstMessage сохраняет место задания в отрендеренном шаблоне сотрудника при первом обращении.
// Инструкции этапа и системные блоки остаются в системной роли. Продолжения передают только
// новое задание без повторной отправки исходного сообщения и интерпретации текста как кода.
func FirstMessage(input Input, envelope runtimecontract.PromptServiceEnvelope) (string, bool) {
	if input.WorkMessagePump || input.PromptTargetKind == "SESSION_CONTINUATION" || len(input.SessionContext) > 0 || input.NativeSession != nil || input.Task == "" {
		return input.Task, false
	}
	var message strings.Builder
	inserted := false
	for _, section := range envelope.Sections {
		switch {
		case section.Source == "USER_TEMPLATE" && section.UserKind == "":
			message.WriteString(section.Content)
		case section.Source == "PLATFORM" && section.Slot == "PURPOSE":
			if section.Content == "" || section.Content != input.Task && input.PromptTargetKind != "WORKFLOW_STAGE" {
				return input.Task, false
			}
			message.WriteString(input.Task)
			inserted = true
		}
	}
	if !inserted {
		return input.Task, false
	}
	return message.String(), true
}
