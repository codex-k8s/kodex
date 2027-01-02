package platform

import _ "embed"

var (
	// automationRules filters by tenant and project before selecting any draft or revision.
	// automationRules ограничивает организацию и проект до выборки черновика и ревизии.
	//go:embed sql/automation_rules.sql
	automationRules string

	// automationRevisions paginates immutable definitions from newest to oldest.
	// automationRevisions возвращает неизменяемые определения от новых к старым.
	//go:embed sql/automation_revisions.sql
	automationRevisions string

	// automationReceivers excludes protected material from the operator catalog.
	// automationReceivers исключает защищённые данные из каталога оператора.
	//go:embed sql/automation_receivers.sql
	automationReceivers string

	// automationEvents returns only safe status fields and applies the exact child or source filter before pagination.
	// automationEvents возвращает только безопасные поля состояния и фильтрует по исходному или дочернему запуску до пагинации.
	//go:embed sql/automation_events.sql
	automationEvents string

	// automationEventDetails loads ordered attempt receipts for exactly the selected page without file or body bytes.
	// automationEventDetails загружает упорядоченные квитанции только выбранной страницы без содержимого файлов или запроса.
	//go:embed sql/automation_event_details.sql
	automationEventDetails string

	// automationCredentialTarget checks current version or a prior signed intent before reconciling one materialization slot.
	// automationCredentialTarget проверяет текущую версию или прошлое намерение до сверки записи ключа.
	//go:embed sql/automation_credential_target.sql
	automationCredentialTarget string
)
