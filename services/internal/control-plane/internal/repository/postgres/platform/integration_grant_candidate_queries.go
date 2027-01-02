package platform

import (
	"context"
	_ "embed"
	"encoding/json"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/query"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/jackc/pgx/v5"
)

// queryIntegrationCandidateScope embeds the exact organization, connection, recipient and capability scope lookup for catalog decoration.
// queryIntegrationCandidateScope встраивает точный organization, connection, recipient и capability scope lookup для дополнения каталога.
//
//go:embed sql/integration_candidate_scope.sql
var queryIntegrationCandidateScope string

// ListIntegrationGrantConnectionCandidates decorates already scoped connection candidates with
// exact package metadata, validated configuration and optional use-scope values without creating a
// grant.
// ListIntegrationGrantConnectionCandidates дополняет уже ограниченные scope connection candidates
// точными package metadata, проверенной configuration и необязательными use-scope values без
// создания grant.
func (repository *Repository) ListIntegrationGrantConnectionCandidates(ctx context.Context, principal value.Principal, input query.IntegrationCandidates) (entity.IntegrationConnectionCandidates, error) {
	result := entity.IntegrationConnectionCandidates{Items: []entity.IntegrationConnectionCandidate{}}
	page, err := repository.integrationCandidates(ctx, principal, "CONNECTION", input, func(ctx context.Context, tx pgx.Tx, current scope, row integrationCandidateRow, pins entity.IntegrationCandidatePins) error {
		definition, err := repository.integrationPackage(ctx, tx, current.organizationID, row.ConnectionRef, row.DefinitionKey, row.DefinitionVersion, row.DefinitionDigest)
		if err != nil {
			return err
		}
		item := entity.IntegrationConnectionCandidate{ConnectionRef: row.ConnectionRef, Name: row.Name, DefinitionKey: row.DefinitionKey,
			ProviderName: definition.Spec.Name, ProjectRef: row.ProjectRef, Reason: row.Reason, Pins: pins,
			ResourceScope: map[string]string{}, Grantable: input.Purpose == "GRANT" && row.Reason == "READY", Usable: input.Purpose == "USE" && row.Reason == "READY"}
		if definition.Spec.Credential != nil {
			item.CredentialKind = definition.Spec.Credential.Kind
		}
		snapshot, err := integrationCandidateScope(ctx, tx, current, row)
		if err != nil {
			return errs.ErrUnavailable
		}
		active, recordErr := repository.recordedConnection(definition, snapshot.configuration)
		if recordErr != nil {
			return errs.ErrUnavailable
		}
		if !active {
			item.Reason, item.Grantable, item.Usable = "CONNECTION_UNAVAILABLE", false, false
		}
		if active && input.Purpose == "USE" {
			capability, ok := definition.Capability(input.Context.CapabilityKey)
			if !ok || !capability.CallableByAgent() {
				return errs.ErrUnavailable
			}
			if !repository.allowsApplicationOperation(capability.Operation, snapshot.configuration) {
				item.Reason, item.Usable = "CONNECTION_UNAVAILABLE", false
			}
			item.ResourceScope, err = capability.ResourceScopeValues(snapshot.configuration)
			if err != nil {
				return errs.ErrUnavailable
			}
		}
		result.Items = append(result.Items, item)
		return nil
	})
	result.IntegrationCandidatePage = page
	return result, err
}

// ListIntegrationGrantProjectCandidates projects owner-filtered project rows with current
// eligibility reason and pins while the common candidate path retains authorization and
// pagination.
// ListIntegrationGrantProjectCandidates проецирует отфильтрованные владельцем project rows с
// текущими eligibility reason и pins при сохранении authorization и pagination в общем candidate
// path.
func (repository *Repository) ListIntegrationGrantProjectCandidates(ctx context.Context, principal value.Principal, input query.IntegrationCandidates) (entity.IntegrationProjectCandidates, error) {
	result := entity.IntegrationProjectCandidates{Items: []entity.IntegrationProjectCandidate{}}
	page, err := repository.integrationCandidates(ctx, principal, "PROJECT", input, func(_ context.Context, _ pgx.Tx, _ scope, row integrationCandidateRow, pins entity.IntegrationCandidatePins) error {
		result.Items = append(result.Items, entity.IntegrationProjectCandidate{ProjectRef: row.ProjectRef, Name: row.Name, Reason: row.Reason, Grantable: row.Reason == "READY", Pins: pins})
		return nil
	})
	result.IntegrationCandidatePage = page
	return result, err
}

// ListIntegrationGrantRecipientCandidates projects scoped recipient rows with kind/project pins
// and current readiness without treating a displayed candidate as execution authority.
// ListIntegrationGrantRecipientCandidates проецирует ограниченные scope recipient rows с kind,
// project pins и текущей readiness без признания показанного кандидата полномочием исполнения.
func (repository *Repository) ListIntegrationGrantRecipientCandidates(ctx context.Context, principal value.Principal, input query.IntegrationCandidates) (entity.IntegrationRecipientCandidates, error) {
	result := entity.IntegrationRecipientCandidates{Items: []entity.IntegrationRecipientCandidate{}}
	page, err := repository.integrationCandidates(ctx, principal, "RECIPIENT", input, func(_ context.Context, _ pgx.Tx, _ scope, row integrationCandidateRow, pins entity.IntegrationCandidatePins) error {
		result.Items = append(result.Items, entity.IntegrationRecipientCandidate{RecipientRef: row.RecipientRef, RecipientKind: row.RecipientKind,
			ProjectRef: row.ProjectRef, Name: row.Name, Reason: row.Reason, Grantable: row.Reason == "READY", Pins: pins})
		return nil
	})
	result.IntegrationCandidatePage = page
	return result, err
}

// ListIntegrationGrantCapabilityCandidates resolves the exact package capability, materializes its
// schema and validates connection/resource scope before exposing candidate metadata and existing
// grant pins.
// ListIntegrationGrantCapabilityCandidates разрешает точную package capability, материализует её
// схему и проверяет connection и resource scope до выдачи candidate metadata и существующих grant
// pins.
func (repository *Repository) ListIntegrationGrantCapabilityCandidates(ctx context.Context, principal value.Principal, input query.IntegrationCandidates) (entity.IntegrationCapabilityCandidates, error) {
	result := entity.IntegrationCapabilityCandidates{Items: []entity.IntegrationCapabilityCandidate{}}
	page, err := repository.integrationCandidates(ctx, principal, "CAPABILITY", input, func(ctx context.Context, tx pgx.Tx, current scope, row integrationCandidateRow, pins entity.IntegrationCandidatePins) error {
		definition, err := repository.integrationPackage(ctx, tx, current.organizationID, row.ConnectionRef, row.DefinitionKey, row.DefinitionVersion, row.DefinitionDigest)
		if err != nil {
			return err
		}
		capability, ok := definition.Capability(row.CapabilityKey)
		if !ok {
			return errs.ErrUnavailable
		}
		snapshot, err := integrationCandidateScope(ctx, tx, current, row)
		if err != nil {
			return errs.ErrUnavailable
		}
		active, recordErr := repository.recordedConnection(definition, snapshot.configuration)
		if recordErr != nil {
			return errs.ErrUnavailable
		}
		projection, err := integrationGrantCapabilityProjection(capability, definition.Metadata.Key,
			snapshot.configuration["scope_kind"], snapshot.approvalMinimumPolicies[capability.Key])
		if err != nil {
			return err
		}
		resourceScope, err := capability.ResourceScopeValues(snapshot.configuration)
		if err != nil {
			return errs.ErrUnavailable
		}
		if !active || !repository.allowsApplicationOperation(capability.Operation, snapshot.configuration) {
			row.Reason = "CONNECTION_UNAVAILABLE"
		}
		if capability.Operation == repositoryBundleOperation {
			eligible, err := repositoryBundleRecipientEligible(ctx, tx, current, row.RecipientKind, row.RecipientRef)
			if err != nil {
				return err
			}
			if !eligible {
				row.Reason = "RECIPIENT_UNAVAILABLE"
			}
		}
		if row.Reason != "READY" {
			resourceScope = nil
		}
		result.Items = append(result.Items, entity.IntegrationCapabilityCandidate{
			Capability: projection, Grantable: row.Reason == "READY", Reason: row.Reason,
			CurrentGrantRef: snapshot.grantRef, CurrentGrantVersion: snapshot.grantVersion, Pins: pins, ResourceScope: resourceScope,
		})
		return nil
	})
	result.IntegrationCandidatePage = page
	return result, err
}

// integrationCandidateScopeSnapshot keeps configuration, approval minima and grant pins in a single owner read.
// integrationCandidateScopeSnapshot хранит конфигурацию, минимальные режимы и привязки разрешения в одном чтении владельца.
type integrationCandidateScopeSnapshot struct {
	configuration, approvalMinimumPolicies map[string]string
	grantRef                               string
	grantVersion                           int64
}

// integrationCandidateScope reads the exact tenant/recipient/capability scope and returns a closed error on a failed read or decode.
// integrationCandidateScope читает точную область организации, получателя и возможности и закрывает отказ чтения или декодирования.
func integrationCandidateScope(ctx context.Context, tx pgx.Tx, current scope, row integrationCandidateRow) (integrationCandidateScopeSnapshot, error) {
	var raw, minimumPolicies []byte
	var result integrationCandidateScopeSnapshot
	err := tx.QueryRow(ctx, queryIntegrationCandidateScope, pgx.StrictNamedArgs{"organization_id": current.organizationID,
		"connection_ref": row.ConnectionRef, "recipient_kind": row.RecipientKind, "recipient_ref": row.RecipientRef,
		"capability_key": row.CapabilityKey}).Scan(&raw, &result.grantRef, &result.grantVersion, &minimumPolicies)
	if err != nil || json.Unmarshal(raw, &result.configuration) != nil ||
		json.Unmarshal(minimumPolicies, &result.approvalMinimumPolicies) != nil {
		return integrationCandidateScopeSnapshot{}, errs.ErrUnavailable
	}
	return result, nil
}
