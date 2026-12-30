package platform

import _ "embed"

var (
	// automationDeliveryCandidate finds due work or an expired lease without holding an action lock.
	// automationDeliveryCandidate ищет подходящую доставку или истёкшую аренду без блокировки действия.
	//go:embed sql/automation_delivery_candidate.sql
	automationDeliveryCandidate string

	// automationDeliveryProject selects the owning project before locking its graph.
	// automationDeliveryProject выбирает проект доставки до блокировки графа.
	//go:embed sql/automation_delivery_project.sql
	automationDeliveryProject string

	// automationDeliveryCurrent locks a single branch and its exact active attempt under the project lock.
	// automationDeliveryCurrent блокирует одну ветку и читает её точную попытку под блокировкой проекта.
	//go:embed sql/automation_delivery_current.sql
	automationDeliveryCurrent string

	// automationDeliveryLease atomically records the next fence digest and returns immutable bytes.
	// automationDeliveryLease атомарно записывает хеш защиты попытки и выдаёт неизменяемые байты.
	//go:embed sql/automation_delivery_lease.sql
	automationDeliveryLease string

	// automationDeliveryPermit spends one live claim before the transport may contact the endpoint.
	// automationDeliveryPermit расходует одну действующую аренду до обращения к получателю.
	//go:embed sql/automation_delivery_permit.sql
	automationDeliveryPermit string

	// automationDeliveryReject discards unsent work after a stale binding.
	// automationDeliveryReject останавливает неотправленную ветку с устаревшей привязкой.
	//go:embed sql/automation_delivery_reject.sql
	automationDeliveryReject string

	// automationDeliveryComplete stores one outcome and retires its lease in the same transaction.
	// automationDeliveryComplete сохраняет исход и закрывает аренду в одной транзакции.
	//go:embed sql/automation_delivery_complete.sql
	automationDeliveryComplete string
)
