package platform

import _ "embed"

var (
	// automationExpireInputs drops only payloads of quiescent events, retaining receipts and deduplication keys.
	// automationExpireInputs очищает только содержимое завершённых событий, сохраняя квитанции и ключи защиты от дублей.
	//go:embed sql/automation_expire_inputs.sql
	automationExpireInputs string
)
