package runtimecontract

import "time"

// MaximumRuntimeStageSeconds bounds pre-authorization image preparation, a standalone turn and a single model request.
// MaximumRuntimeStageSeconds ограничивает подготовку образа до допуска, отдельный ход и один запрос модели семью сутками.
const MaximumRuntimeStageSeconds = 7 * 24 * 60 * 60

// stageTimeout holds an optional runtime ceiling with its stable digest key and admission range.
// stageTimeout хранит необязательную границу этапа с постоянным ключом хеша и диапазоном допуска.
type stageTimeout struct {
	key              string
	seconds          *int64
	minimum, maximum int64
}

// stageTimeouts keeps the same ordering for admission and resource hashing.
// stageTimeouts задаёт единый порядок для допуска и хеширования ресурсов.
func (policy RuntimeResourcePolicy) stageTimeouts() []stageTimeout {
	return []stageTimeout{
		{"image-pull-seconds-v1", policy.ImagePullSeconds, 5, 300},
		{"workspace-init-seconds-v1", policy.WorkspaceInitSeconds, 5, 300},
		{"model-request-seconds-v1", policy.ModelRequestSeconds, 5, MaximumRuntimeStageSeconds},
		{"model-first-delta-seconds-v1", policy.ModelFirstDeltaSeconds, 1, MaximumRuntimeStageSeconds},
		{"model-idle-seconds-v1", policy.ModelIdleSeconds, 1, MaximumRuntimeStageSeconds},
		{"tool-seconds-v1", policy.ToolSeconds, 2, 60},
		{"command-seconds-v1", policy.CommandSeconds, 1, 45},
		{"stop-seconds-v1", policy.StopSeconds, 1, 10},
		{"checkpoint-seconds-v1", policy.CheckpointSeconds, 3, 20},
		{"result-transfer-seconds-v1", policy.ResultTransferSeconds, 5, 120},
		{"terminal-report-seconds-v1", policy.TerminalReportSeconds, 10, 120},
	}
}

// ValidTimeouts rejects explicit zeroes and out-of-range values before issuing any execution policy.
// ValidTimeouts отклоняет явные нули и выход за пределы до выпуска политики исполнения.
func (policy RuntimeResourcePolicy) ValidTimeouts() bool {
	if !ValidResourceTimeouts(policy.ImagePreparationSeconds, policy.PodStartupSeconds, policy.TurnSeconds) {
		return false
	}
	for _, bound := range policy.stageTimeouts() {
		if bound.seconds != nil && (*bound.seconds < bound.minimum || *bound.seconds > bound.maximum) {
			return false
		}
	}
	return true
}

// ShorterTimeout narrows a bounded parent budget without extending any lease or credential.
// ShorterTimeout сокращает родительский срок без продления аренды или полномочий.
func ShorterTimeout(limit time.Duration, seconds *int64) time.Duration {
	if seconds == nil || *seconds > int64(limit/time.Second) {
		return limit
	}
	if *seconds <= 0 {
		return 0
	}
	return time.Duration(*seconds) * time.Second
}

// CommandTimeoutSeconds leaves the tool at least one second to collect output and report termination.
// CommandTimeoutSeconds оставляет инструменту минимум секунду на сбор вывода и сообщение о завершении.
func (policy RuntimeResourcePolicy) CommandTimeoutSeconds() int {
	tool := ShorterTimeout(MaximumSynchronousMCPToolTimeoutSeconds*time.Second, policy.ToolSeconds)
	bound := ShorterTimeout((MaximumSynchronousMCPToolTimeoutSeconds-15)*time.Second, policy.CommandSeconds)
	return max(0, int(min(bound, tool-time.Second)/time.Second))
}
