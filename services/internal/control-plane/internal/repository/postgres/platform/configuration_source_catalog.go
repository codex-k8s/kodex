package platform

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/codex-k8s/kodex/libs/go/integrationpackage"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	platformrepo "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/jackc/pgx/v5"
)

// queryIntegrationGitCatalog reads the most recent completed index for a tenant-bound source.
// queryIntegrationGitCatalog читает последний завершённый индекс источника в пределах организации.
//
//go:embed sql/configuration_source_preview__catalog.sql
var queryIntegrationGitCatalog string

// readIntegrationGitCatalog verifies the stored work, file and safe projection, including the repository
// and connection that produced them. An earlier successful generation remains readable during refresh.
// readIntegrationGitCatalog сверяет работу, файл и безопасную проекцию, включая исходный репозиторий
// и подключение. При обновлении предыдущее успешное поколение остаётся доступным для чтения.
func readIntegrationGitCatalog(ctx context.Context, q connectionQuerier, organizationID string, source configurationSource) (*entity.IntegrationGitCatalog, error) {
	var catalog entity.IntegrationGitCatalog
	var raw, projection, snapshot []byte
	var digest, workDigest string
	var generation int64
	err := q.QueryRow(ctx, queryIntegrationGitCatalog, organizationID, source.id, source.Generation).
		Scan(&catalog.Ref, &catalog.CommitSHA, &raw, &catalog.RawContentSHA256, &digest, &projection, &snapshot, &workDigest, &generation)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, errs.ErrUnavailable
	}
	var stored entity.IntegrationGitCatalog
	var work entity.ManagedConfigurationSourceWork
	hash := sha256.Sum256(raw)
	catalog.Entries, err = integrationpackage.ParseCatalog(raw)
	if err != nil || hex.EncodeToString(hash[:]) != catalog.RawContentSHA256 || jsonValueDigest(catalog.Entries) != digest ||
		json.Unmarshal(projection, &stored) != nil || stored.Ref != catalog.Ref || stored.CommitSHA != catalog.CommitSHA ||
		stored.RawContentSHA256 != catalog.RawContentSHA256 || !slices.Equal(stored.Entries, catalog.Entries) ||
		json.Unmarshal(snapshot, &work) != nil || jsonValueDigest(work) != workDigest || work.Lease.WorkRef != catalog.Ref ||
		work.Lease.SourceGeneration != generation || !work.PreviewOnly || work.Kind != "INTEGRATION_DEFINITION" ||
		work.SourceRef != source.Ref || work.RefName != catalog.CommitSHA || work.Path != integrationpackage.CatalogPath ||
		work.RepositoryRef != source.RepositoryRef || work.ConnectionRef != source.ConnectionRef || work.DefinitionKey != source.ProviderKey ||
		work.ContentFormat != "JSON" || work.CatalogEntry != nil {
		return nil, errs.ErrUnavailable
	}
	return &catalog, nil
}

// storeIntegrationGitCatalog replaces the previous index only after fully validating the new immutable input.
// The transaction also fences source work and writes the source state, audit and outbox.
// storeIntegrationGitCatalog заменяет прежний индекс только после полной проверки нового неизменяемого входа.
// Та же транзакция закрывает работу, записывает состояние источника, аудит и событие.
func storeIntegrationGitCatalog(ctx context.Context, tx pgx.Tx, actor scope, source configurationSource, row sourceWorkRow, input platformrepo.ConfigurationSourceCompletion) (string, string, error) {
	entries, err := integrationpackage.ParseCatalog(input.Content)
	if err != nil || row.work.Kind != "INTEGRATION_DEFINITION" || row.work.Path != integrationpackage.CatalogPath ||
		row.work.ContentFormat != "JSON" || !row.work.PreviewOnly || row.work.CatalogEntry != nil {
		return entity.ConfigurationSourceBlocked, entity.ConfigurationSourceContent, nil
	}
	if err := discardIntegrationGitSourcePreview(ctx, tx, actor, source, false); err != nil {
		return "", "", err
	}
	catalog := entity.IntegrationGitCatalog{Ref: row.lease.WorkRef, CommitSHA: input.CommitSHA, RawContentSHA256: input.ContentSHA256, Entries: entries}
	if _, err := tx.Exec(ctx, queryIntegrationGitSourcePreviewStore, catalog.Ref, source.id, actor.organizationID, source.Generation, catalog.CommitSHA,
		string(input.Content), catalog.RawContentSHA256, jsonValueDigest(entries), asJSON(catalog)); err != nil {
		return "", "", mapWriteError(err)
	}
	return entity.ConfigurationSourcePreviewReady, "", nil
}

// selectedCatalogEntry resolves a client locator against the completed source instead of accepting caller-supplied metadata.
// selectedCatalogEntry разрешает указатель клиента по завершённому источнику, исключая подстановку полей записи клиентом.
func selectedCatalogEntry(catalog *entity.IntegrationGitCatalog, ref, commit, path string) *integrationpackage.CatalogEntry {
	if catalog != nil && catalog.Ref == ref && catalog.CommitSHA == commit {
		for _, entry := range catalog.Entries {
			if entry.Path == path {
				return &entry
			}
		}
	}
	return nil
}

// matchesCatalogManifest rechecks the owner-pinned entry at both staging and publication; direct Git files retain their own checks.
// matchesCatalogManifest сверяет запись владельца при подготовке и публикации. Для прямого файла действуют штатные проверки Git.
func matchesCatalogManifest(work entity.ManagedConfigurationSourceWork, definition integrationpackage.Package, digest string) bool {
	entry := work.CatalogEntry
	return entry == nil || work.PreviewOnly && entry.Path == work.Path && entry.Key == definition.Metadata.Key && entry.Version == definition.Metadata.Version && entry.SHA256 == digest
}

// projectPublishedCatalog reads a historical index only for authorized configuration history. An accepted file must
// still match its original source, commit, path and raw digest. No external request or new installation is authorized.
// projectPublishedCatalog открывает исторический индекс только при разрешённом чтении истории конфигурации.
// Принятый файл должен совпасть по источнику, коммиту, пути и дайджесту. Чтение не разрешает обращение к Git или установку.
func (repository *Repository) projectPublishedCatalog(ctx context.Context, tx pgx.Tx, current scope, set *managedSet) (time.Time, error) {
	git := set.GitSource
	if set.Kind != "INTEGRATION_DEFINITION" || git == nil || set.Archived || git.State == entity.ConfigurationSourceDetached ||
		set.ManagedBy != "GIT" && git.Catalog == nil {
		return time.Time{}, nil
	}
	if set.ManagedBy == "GIT" {
		if git.AcceptedRevisionRef == "" {
			return time.Time{}, nil
		}
		source, err := readConfigurationSource(ctx, tx, current.organizationID, set.Ref)
		if err != nil || source.Ref != git.Ref || source.Generation != git.Generation || source.Ref != set.Source {
			return time.Time{}, errs.ErrUnavailable
		}
		catalog, err := readIntegrationGitCatalog(ctx, tx, current.organizationID, source)
		if err != nil || catalog == nil {
			return time.Time{}, err
		}
		entry := selectedCatalogEntry(catalog, catalog.Ref, git.AcceptedCommitSHA, git.Path)
		if entry == nil || entry.SHA256 != git.AcceptedContentSHA256 || git.RefName != git.AcceptedCommitSHA || set.SourceRevision != git.AcceptedCommitSHA {
			return time.Time{}, errs.ErrUnavailable
		}
		git.Catalog = catalog
	}
	var target any = organizationTarget(current.organizationRef)
	permission := "organization.manage"
	if set.ProjectRef != "" {
		permission = "project.manage"
		target = entity.AccessScope{Kind: "RESOURCE_INSTANCE", ProjectRef: set.ProjectRef, ResourceKind: "PROJECT", ResourceRef: set.ProjectRef}
	}
	until, err := repository.requireAccessUntil(ctx, tx, current, permission, target)
	if err == nil {
		var connectionUntil time.Time
		connectionUntil, err = repository.requireAccessUntil(ctx, tx, current, "integration.manage", entity.AccessScope{
			Kind: "RESOURCE_INSTANCE", ResourceKind: "INTEGRATION", ResourceRef: git.ConnectionRef})
		until = earlierAccessDeadline(until, connectionUntil)
	}
	if errors.Is(err, errs.ErrNotFound) || errors.Is(err, errs.ErrForbidden) {
		set.GitSource = nil
		return time.Time{}, nil
	}
	return until, err
}
