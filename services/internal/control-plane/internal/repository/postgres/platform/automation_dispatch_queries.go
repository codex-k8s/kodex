package platform

import _ "embed"

var (
	// automationPendingProject selects one runnable project before locking its graph.
	// automationPendingProject выбирает проект для обработки до блокировки графа.
	//go:embed sql/automation_pending_project.sql
	automationPendingProject string

	// automationPendingResult locks a captured terminal transition before reading any output.
	// automationPendingResult блокирует событие завершения до чтения результатов.
	//go:embed sql/automation_pending_result.sql
	automationPendingResult string

	// automationSourceIdentity requires the captured result and root identity.
	// automationSourceIdentity сверяет закреплённый результат и корневой запуск.
	//go:embed sql/automation_source_identity.sql
	automationSourceIdentity string

	// automationSourceResult reads the exact final result only after permission checks.
	// automationSourceResult читает точный итог только после проверки полномочий.
	//go:embed sql/automation_source_result.sql
	automationSourceResult string
)
