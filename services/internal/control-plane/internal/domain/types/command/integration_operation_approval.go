package command

// SetIntegrationOperationApprovals replaces explicit approval minima on one connection.
// SetIntegrationOperationApprovals заменяет явно заданные минимальные режимы согласования одного подключения.
const SetIntegrationOperationApprovals Kind = "SET_INTEGRATION_OPERATION_APPROVALS"

// IntegrationOperationApprovalsInput carries all explicit overrides; an empty map restores the package rules.
// IntegrationOperationApprovalsInput содержит все явные настройки; пустая карта восстанавливает правила пакета.
type IntegrationOperationApprovalsInput struct {
	ConnectionRef   string
	MinimumPolicies map[string]string
}
