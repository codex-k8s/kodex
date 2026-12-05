package platform

import (
	"context"
	_ "embed"
	"errors"
	"maps"

	"github.com/codex-k8s/kodex/libs/go/integrationpackage"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/jackc/pgx/v5"
)

// integrationOperationApprovalsPermission identifies the dedicated authenticated gateway operation.
// integrationOperationApprovalsPermission обозначает выделенную аутентифицированную операцию шлюза.
const integrationOperationApprovalsPermission = "platform.integrations.operation-approvals.set"

// maxIntegrationApprovalOverrides is the maximum operation count in a validated integration package.
// maxIntegrationApprovalOverrides соответствует пределу числа операций проверенного пакета интеграции.
const maxIntegrationApprovalOverrides = 64

// queryIntegrationOperationApprovalIncompatibleGrants detects enabled grants below the proposed minima before any write.
// queryIntegrationOperationApprovalIncompatibleGrants ищет действующие разрешения ниже предлагаемых минимумов до записи.
//
//go:embed sql/integration_operation_approval__incompatible_grants.sql
var queryIntegrationOperationApprovalIncompatibleGrants string

// queryIntegrationOperationApprovalUpdate replaces explicit minima and advances the same connection version.
// queryIntegrationOperationApprovalUpdate заменяет явные минимумы и увеличивает версию того же подключения.
//
//go:embed sql/integration_operation_approval__update.sql
var queryIntegrationOperationApprovalUpdate string

// authorizeIntegrationOperationApprovals validates the closed command and rechecks current exact connection authority before replay.
// authorizeIntegrationOperationApprovals проверяет закрытую команду и текущие полномочия на точное подключение до повтора.
func (repository *Repository) authorizeIntegrationOperationApprovals(ctx context.Context, tx pgx.Tx, current scope, input command.Command) error {
	payload, ok := input.Payload.(command.IntegrationOperationApprovalsInput)
	if !ok || payload.ConnectionRef == "" || len(payload.ConnectionRef) > 96 ||
		input.Mutation.ExpectedVersion == nil || *input.Mutation.ExpectedVersion < 1 ||
		payload.MinimumPolicies == nil || len(payload.MinimumPolicies) > maxIntegrationApprovalOverrides {
		return errs.ErrInvalid
	}
	for capabilityKey, policy := range payload.MinimumPolicies {
		if !validCapabilityKey(capabilityKey) || !validIntegrationApprovalPolicy(policy) {
			return errs.ErrInvalid
		}
	}
	if input.Principal.CallerWorkload != "control-api-gateway" ||
		input.Principal.Permission != integrationOperationApprovalsPermission || current.authorityProjectID != "" {
		return errs.ErrForbidden
	}
	target := entity.AccessScope{Kind: "RESOURCE_INSTANCE", ResourceKind: "INTEGRATION", ResourceRef: payload.ConnectionRef}
	if err := repository.requireAccess(ctx, tx, current, "integration.manage", target); err != nil {
		if accessInfrastructureFailure(err) {
			return err
		}
		return errs.ErrNotFound
	}
	return nil
}

// setIntegrationOperationApprovals locks the exact connection, validates package choices and preserves compatible existing grants.
// setIntegrationOperationApprovals блокирует точное подключение, проверяет варианты пакета и сохраняет совместимые разрешения.
func (repository *Repository) setIntegrationOperationApprovals(ctx context.Context, tx pgx.Tx, current scope, input command.Command) (commandOutcome, error) {
	payload, ok := input.Payload.(command.IntegrationOperationApprovalsInput)
	if !ok || input.Mutation.ExpectedVersion == nil {
		return commandOutcome{}, errs.ErrInvalid
	}
	locked, err := repository.lockIntegrationConnection(ctx, tx, current.organizationID, payload.ConnectionRef)
	if err != nil {
		return commandOutcome{}, err
	}
	if err := repository.authorizeIntegrationOperationApprovals(ctx, tx, current, input); err != nil {
		return commandOutcome{}, err
	}
	if locked.version != *input.Mutation.ExpectedVersion {
		return commandOutcome{}, errs.ErrVersionMismatch
	}
	item, err := repository.readConnection(ctx, tx, current, payload.ConnectionRef)
	if err != nil {
		return commandOutcome{}, err
	}
	if maps.Equal(item.ApprovalMinimumPolicies, payload.MinimumPolicies) {
		return commandOutcome{
			result: command.Result{Connection: &item}, resourceKind: "INTEGRATION_CONNECTION", resourceRef: item.Ref,
			summary: "i18n:INTEGRATION_OPERATION_APPROVALS_UNCHANGED",
		}, nil
	}
	definition, err := repository.integrationPackage(ctx, tx, current.organizationID, payload.ConnectionRef, locked.definitionKey, locked.definitionVersion, locked.definitionDigest)
	if err != nil {
		return commandOutcome{}, err
	}
	scopeKind, _ := item.PublicConfiguration["scope_kind"].(string)
	if err := validateIntegrationApprovalMinimums(definition, scopeKind, payload.MinimumPolicies); err != nil {
		return commandOutcome{}, err
	}
	activeEffects, _, err := repository.integrationConnectionDependencies(ctx, tx, locked.id, false)
	if err != nil {
		return commandOutcome{}, err
	}
	if activeEffects != 0 || locked.state == "TESTING" {
		return commandOutcome{}, errs.ErrConflict
	}
	var currentCredentialPolicy entity.IntegrationCredentialPolicy
	var activeRoots int64
	if err := tx.QueryRow(ctx, queryIntegrationCredentialPolicyDependencies, pgx.StrictNamedArgs{
		"organization_id": current.organizationID, "connection_id": locked.id,
	}).Scan(&currentCredentialPolicy, &activeRoots); err != nil || currentCredentialPolicy != locked.credentialPolicy {
		return commandOutcome{}, errs.ErrUnavailable
	}
	if activeRoots != 0 {
		return commandOutcome{}, errs.ErrConflict
	}
	encoded := asJSON(payload.MinimumPolicies)
	var incompatible bool
	if err := tx.QueryRow(ctx, queryIntegrationOperationApprovalIncompatibleGrants, pgx.StrictNamedArgs{
		"organization_id": current.organizationID, "connection_id": locked.id, "minimum_policies": encoded,
	}).Scan(&incompatible); err != nil {
		return commandOutcome{}, errs.ErrUnavailable
	}
	if incompatible {
		return commandOutcome{}, errs.ErrConflict
	}
	var newVersion int64
	if err := tx.QueryRow(ctx, queryIntegrationOperationApprovalUpdate, pgx.StrictNamedArgs{
		"organization_id": current.organizationID, "connection_id": locked.id,
		"connection_version": locked.version, "minimum_policies": encoded,
	}).Scan(&newVersion); errors.Is(err, pgx.ErrNoRows) {
		return commandOutcome{}, errs.ErrVersionMismatch
	} else if err != nil {
		return commandOutcome{}, mapWriteError(err)
	}
	if err := advanceMailboxObservation(ctx, tx, current.organizationID, locked.id, locked.version, newVersion); err != nil {
		return commandOutcome{}, err
	}
	item, err = repository.readConnection(ctx, tx, current, payload.ConnectionRef)
	if err != nil {
		return commandOutcome{}, err
	}
	return commandOutcome{
		result: command.Result{Connection: &item}, resourceKind: "INTEGRATION_CONNECTION", resourceRef: item.Ref,
		summary: "i18n:INTEGRATION_OPERATION_APPROVALS_UPDATED", platformEvent: "INTEGRATION_CONNECTION_CHANGED",
		platformAggregateVersion: item.Version, platformState: item.State,
	}, nil
}

// validateIntegrationApprovalMinimums applies the same pinned package and instance limits on create and settings update.
// validateIntegrationApprovalMinimums применяет одинаковые ограничения точного пакета и экземпляра при создании и изменении.
func validateIntegrationApprovalMinimums(definition integrationpackage.Package, scopeKind string, minimumPolicies map[string]string) error {
	if len(minimumPolicies) > maxIntegrationApprovalOverrides {
		return errs.ErrInvalid
	}
	if len(minimumPolicies) != 0 && !definition.ExecutableBy(integrationpackage.OwnerIntegrationGateway, integrationpackage.RouteManagedMCP) {
		return errs.ErrInvalid
	}
	for key, minimum := range minimumPolicies {
		capability, found := definition.Capability(key)
		if !found || !validCapabilityKey(key) || !capability.CallableByAgent() || !capability.AllowsApprovalPolicy(minimum) ||
			!integrationGrantPolicyMatchesScope(definition.Metadata.Key, scopeKind, capability.Risk, minimum) {
			return errs.ErrInvalid
		}
	}
	return nil
}
