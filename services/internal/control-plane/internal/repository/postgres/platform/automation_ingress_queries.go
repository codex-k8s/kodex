package platform

import _ "embed"

var (
	// automationEndpoint selects the active endpoint bound to this workload tenant.
	// automationEndpoint выбирает активный адрес организации вызывающей службы.
	//go:embed sql/automation_endpoint.sql
	automationEndpoint string
)
