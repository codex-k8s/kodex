package platform

import _ "embed"

var (
	// automationAddEvent persists the selected input with immutable rule and original actor.
	// automationAddEvent фиксирует согласованный ввод с точной ревизией и исходным субъектом.
	//go:embed sql/automation_add_event.sql
	automationAddEvent string

	// automationExistingEvent identifies a prior delivery across rule revisions.
	// automationExistingEvent находит ранее принятую доставку независимо от смены ревизии.
	//go:embed sql/automation_existing_event.sql
	automationExistingEvent string

	// automationRouteEvent records the routing decision exactly once.
	// automationRouteEvent фиксирует однократное решение по веткам.
	//go:embed sql/automation_route_event.sql
	automationRouteEvent string

	// automationAddBranch stores one immutable branch snapshot with its exact selected receiver.
	// automationAddBranch сохраняет неизменяемые данные одной ветки с точным получателем.
	//go:embed sql/automation_add_branch.sql
	automationAddBranch string

	// automationLockEvent loads the event under the signed project and locks its control version.
	// automationLockEvent читает событие подписанного проекта с блокировкой версии.
	//go:embed sql/automation_lock_event.sql
	automationLockEvent string

	// automationCancelEvent retires waiting work and unspent leases while preserving committed effects.
	// automationCancelEvent снимает ожидающую работу и неиспользованные аренды с сохранением совершённых действий.
	//go:embed sql/automation_cancel_event.sql
	automationCancelEvent string

	// automationRetryBranch requeues only the pinned branch with retained input and no live attempt.
	// automationRetryBranch возвращает только закреплённую ветку с сохранённым вводом и без живой попытки.
	//go:embed sql/automation_retry_branch.sql
	automationRetryBranch string

	// automationCanReplay excludes outstanding attempts and unknown effects from intentional replay.
	// automationCanReplay исключает незавершённые попытки и неясные результаты при новой обработке.
	//go:embed sql/automation_can_replay.sql
	automationCanReplay string
)
