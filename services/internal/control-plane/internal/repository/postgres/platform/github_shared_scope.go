package platform

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"

	"github.com/codex-k8s/kodex/libs/go/integrationpackage"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/jackc/pgx/v5"
)

// querySharedGitHubDiscoveryRequest records the numeric selector of an already authorized health test.
// querySharedGitHubDiscoveryRequest записывает номер страницы уже разрешённой проверки подключения.
//
//go:embed sql/github_scope__shared_discovery_request.sql
var querySharedGitHubDiscoveryRequest string

// querySharedGitHubDiscoveryFinish stores one validated observation on its exact health test.
// querySharedGitHubDiscoveryFinish сохраняет одно проверенное наблюдение в точной проверке подключения.
//
//go:embed sql/github_scope__shared_discovery_finish.sql
var querySharedGitHubDiscoveryFinish string

// querySharedGitHubDiscoveryRead reads only the current actor's observations with exact connection and credential pins.
// querySharedGitHubDiscoveryRead читает лишь observations текущего пользователя с точными привязками подключения и ключа.
//
//go:embed sql/github_scope__shared_discovery_read.sql
var querySharedGitHubDiscoveryRead string

// querySharedGitHubSelectionCurrent recognizes an unchanged selection and identity for metadata-only edits.
// querySharedGitHubSelectionCurrent распознаёт прежний выбор и идентичность при изменении только метаданных.
//
//go:embed sql/github_scope__shared_selection_current.sql
var querySharedGitHubSelectionCurrent string

// authorizeSharedGitHubDiscovery limits catalog setup to an organization connection manager using the scoped GitHub package and its token.
// authorizeSharedGitHubDiscovery ограничивает настройку каталога администратором подключения организации, scoped-пакетом GitHub и его ключом.
func (repository *Repository) authorizeSharedGitHubDiscovery(ctx context.Context, tx pgx.Tx, current scope, connectionRef string, definition integrationpackage.Package, source sharedHealthCredentialSource) error {
	if current.authorityProjectID != "" || current.role == "SYSTEM" || !githubScopedDefinition(definition) || source.delivery.Kind != integrationpackage.CredentialDeliveryToken {
		return errs.ErrForbidden
	}
	return repository.requireAccess(ctx, tx, current, "integration.manage", entity.AccessScope{Kind: "RESOURCE_INSTANCE", ResourceKind: "INTEGRATION", ResourceRef: connectionRef})
}

// sharedGitHubDiscoveryArgs binds discovery reads to the current tenant, administrator, and connection.
// sharedGitHubDiscoveryArgs привязывает чтение discovery к текущей организации, администратору и подключению.
func sharedGitHubDiscoveryArgs(current scope, ref string, limit int) pgx.StrictNamedArgs {
	return pgx.StrictNamedArgs{"organization_id": current.organizationID, "subject_id": current.actorID, "connection_ref": ref, "limit": limit}
}

// readSharedGitHubDiscovery exposes one validated current page to the same manager who requested it.
// readSharedGitHubDiscovery показывает проверенную актуальную страницу тому администратору, который её запросил.
func (repository *Repository) readSharedGitHubDiscovery(ctx context.Context, tx pgx.Tx, current scope, item *entity.IntegrationConnection) error {
	if item.DefinitionKey != "github" || item.CredentialPolicy != entity.IntegrationCredentialProjectShared || item.State != "CONNECTED" ||
		current.authorityProjectID != "" || current.role == "SYSTEM" {
		return nil
	}
	target := entity.AccessScope{Kind: "RESOURCE_INSTANCE", ResourceKind: "INTEGRATION", ResourceRef: item.Ref}
	if err := repository.requireAccess(ctx, tx, current, "integration.manage", target); err != nil {
		if errors.Is(err, errs.ErrForbidden) || errors.Is(err, errs.ErrNotFound) {
			return nil
		}
		return err
	}
	var observation []byte
	err := tx.QueryRow(ctx, querySharedGitHubDiscoveryRead, sharedGitHubDiscoveryArgs(current, item.Ref, 1)).Scan(&observation)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return errs.ErrUnavailable
	}
	item.GitHubDiscovery, err = integrationpackage.ParseGitHubDiscoveryPage(observation)
	if err != nil {
		return errs.ErrUnavailable
	}
	return nil
}

// validateSharedGitHubScopeSelection allows only current service identity and authenticated coordinates the same manager observed.
// validateSharedGitHubScopeSelection допускает текущую сервисную идентичность и подтверждённые координаты, полученные этим администратором.
func validateSharedGitHubScopeSelection(ctx context.Context, tx pgx.Tx, current scope, locked lockedIntegrationConnection, ref string, configuration map[string]string) error {
	selected, err := integrationpackage.ParseGitHubResourceScope(configuration)
	if err != nil || configuration["service_identity"] == "" {
		return errs.ErrInvalid
	}
	if selected.Kind != "SELECTED" {
		return nil
	}
	if current.authorityProjectID != "" || current.role == "SYSTEM" {
		return errs.ErrForbidden
	}
	var unchanged bool
	if err := tx.QueryRow(ctx, querySharedGitHubSelectionCurrent, pgx.StrictNamedArgs{"organization_id": current.organizationID, "connection_id": locked.id,
		"service_identity": configuration["service_identity"], "repositories": asJSON(selected.Repositories)}).Scan(&unchanged); err != nil {
		return errs.ErrUnavailable
	}
	if unchanged {
		return nil
	}
	remaining := make(map[int64]string, len(selected.Repositories))
	for _, repository := range selected.Repositories {
		remaining[repository.ID] = repository.FullName
	}
	rows, err := tx.Query(ctx, querySharedGitHubDiscoveryRead, sharedGitHubDiscoveryArgs(current, ref, 1000))
	if err != nil {
		return errs.ErrUnavailable
	}
	defer rows.Close()
	for rows.Next() {
		var data []byte
		if err := rows.Scan(&data); err != nil {
			return errs.ErrUnavailable
		}
		page, err := integrationpackage.ParseGitHubDiscoveryPage(data)
		if err != nil || page == nil {
			return errs.ErrUnavailable
		}
		if page.Login != configuration["service_identity"] {
			return errs.ErrForbidden
		}
		for _, repository := range page.Items {
			if repository.CanRead && remaining[repository.ID] == repository.FullName {
				delete(remaining, repository.ID)
			}
		}
		if len(remaining) == 0 {
			return nil
		}
	}
	if rows.Err() != nil {
		return errs.ErrUnavailable
	}
	return errs.ErrForbidden
}

// completeSharedGitHubDiscovery verifies closed observation structure against the original owner snapshot before storing one page.
// completeSharedGitHubDiscovery проверяет закрытую структуру наблюдения по исходному снимку владельца перед записью страницы.
func completeSharedGitHubDiscovery(ctx context.Context, tx pgx.Tx, payload *command.IntegrationConnectionTestInput, testID, definitionKey, purpose, credentialKind string, requestedPage int, rawConfiguration []byte) error {
	hasObservation := payload.GitHubDiscovery != nil || payload.GitHubSelectionDigest != ""
	if definitionKey != "github" || purpose != "OWNER_TEST" || credentialKind != string(integrationpackage.CredentialDeliveryToken) || !payload.Success {
		if hasObservation {
			return errs.ErrInvalid
		}
		return nil
	}
	var configuration map[string]string
	if json.Unmarshal(rawConfiguration, &configuration) != nil {
		return errs.ErrUnavailable
	}
	selectionDigest := ""
	if configuration["scope_kind"] == "SELECTED" {
		selected, err := integrationpackage.ParseGitHubResourceScope(configuration)
		if err != nil {
			return errs.ErrUnavailable
		}
		selectionDigest = selected.SelectionDigest()
	}
	page := payload.GitHubDiscovery
	validPage := requestedPage == 0 && page == nil || requestedPage > 0 && page != nil && page.Valid() &&
		page.Page == requestedPage && page.Login == configuration["service_identity"]
	if !validPage || payload.GitHubSelectionDigest != selectionDigest {
		payload.Success = false
		payload.SafeErrorCode = "INTEGRATION_RESPONSE_INVALID"
		return nil
	}
	if page == nil {
		return nil
	}
	tag, err := tx.Exec(ctx, querySharedGitHubDiscoveryFinish, pgx.StrictNamedArgs{"test_id": testID, "page": requestedPage, "observation": asJSON(page)})
	if err != nil || tag.RowsAffected() != 1 {
		return errs.ErrUnavailable
	}
	return nil
}
