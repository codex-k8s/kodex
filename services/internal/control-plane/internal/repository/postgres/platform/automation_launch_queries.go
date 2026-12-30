package platform

import _ "embed"

var (
	// automationLaunchProject finds the next eligible project before acquiring its graph lock.
	// automationLaunchProject находит проект с ожидающей веткой до блокировки графа.
	//go:embed sql/automation_launch_project.sql
	automationLaunchProject string

	// automationLaunchClaim locks one due branch and pins its immutable publisher and source.
	// automationLaunchClaim блокирует одну готовую ветку и фиксирует её издателя и источник.
	//go:embed sql/automation_launch_claim.sql
	automationLaunchClaim string

	// automationLaunchLimits checks only the true ancestry for cycles and counts all admitted children and active siblings.
	// automationLaunchLimits ищет цикл только среди предков и считает всех запущенных потомков и действующие ветви.
	//go:embed sql/automation_launch_limits.sql
	automationLaunchLimits string

	// automationLaunchDefer defers a throttled branch without consuming an attempt or delaying other projects.
	// automationLaunchDefer откладывает ветку без расходования попытки и удержания очереди других проектов.
	//go:embed sql/automation_launch_defer.sql
	automationLaunchDefer string

	// automationLaunchRecord binds the exact run or closes one attempt and writes a payload-free audit row atomically.
	// automationLaunchRecord связывает точный запуск либо завершает попытку и атомарно пишет аудит без содержимого события.
	//go:embed sql/automation_launch_record.sql
	automationLaunchRecord string
)
