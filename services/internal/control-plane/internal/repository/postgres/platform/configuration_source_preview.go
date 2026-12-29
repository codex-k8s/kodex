package platform

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"

	"github.com/codex-k8s/kodex/libs/go/integrationpackage"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	platformrepo "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/jackc/pgx/v5"
)

// queryIntegrationGitSourcePreviewStore stores one candidate for an exact immutable source work.
// queryIntegrationGitSourcePreviewStore сохраняет одного кандидата точной неизменяемой работы.
//
//go:embed sql/configuration_source_preview__store.sql
var queryIntegrationGitSourcePreviewStore string

// queryIntegrationGitSourcePreviewRead reads a candidate bound to completed work of the requested generation.
// queryIntegrationGitSourcePreviewRead читает кандидата завершённой работы запрошенного поколения.
//
//go:embed sql/configuration_source_preview__read.sql
var queryIntegrationGitSourcePreviewRead string

// queryIntegrationGitSourcePreviewDiscard removes private bytes for the exact tenant and source generation.
// queryIntegrationGitSourcePreviewDiscard удаляет закрытые байты точного арендатора и поколения источника.
//
//go:embed sql/configuration_source_preview__discard.sql
var queryIntegrationGitSourcePreviewDiscard string

// queryIntegrationGitSourcePreviewDetach fences an abandoned preview without changing the UI owner.
// queryIntegrationGitSourcePreviewDetach ограждает отменённый предпросмотр, сохраняя владельца UI.
//
//go:embed sql/configuration_source_preview__detach.sql
var queryIntegrationGitSourcePreviewDetach string

// queryIntegrationGitSourcePreviewAccept marks a published candidate as the accepted Git source outside review mode.
// queryIntegrationGitSourcePreviewAccept закрепляет опубликованного кандидата за Git-источником и снимает режим предпросмотра.
//
//go:embed sql/configuration_source_preview__accept.sql
var queryIntegrationGitSourcePreviewAccept string

// integrationGitSourcePreview stores private manifest bytes separately from the safe read model.
// integrationGitSourcePreview хранит закрытые байты манифеста отдельно от безопасной проекции.
type integrationGitSourcePreview struct {
	ref, commit, raw, rawDigest, canonicalDigest string
	projection                                   entity.IntegrationGitSourcePreview
}

// readIntegrationGitSourcePreview joins exact owner and completed work pins and verifies the content and projection linkage.
// readIntegrationGitSourcePreview связывает точные признаки владельца и завершённой работы и сверяет связь байтов с проекцией.
func readIntegrationGitSourcePreview(ctx context.Context, querier connectionQuerier, organizationID string, source configurationSource) (integrationGitSourcePreview, error) {
	var preview integrationGitSourcePreview
	var rawProjection []byte
	err := querier.QueryRow(ctx, queryIntegrationGitSourcePreviewRead, organizationID, source.id, source.Generation).
		Scan(&preview.ref, &preview.commit, &preview.raw, &preview.rawDigest, &preview.canonicalDigest, &rawProjection)
	if err != nil {
		return integrationGitSourcePreview{}, err
	}
	digest := sha256.Sum256([]byte(preview.raw))
	if json.Unmarshal(rawProjection, &preview.projection) != nil ||
		preview.ref != preview.projection.Ref || preview.commit != source.RefName || preview.commit != preview.projection.CommitSHA ||
		preview.rawDigest != hex.EncodeToString(digest[:]) || preview.rawDigest != preview.projection.RawContentSHA256 ||
		preview.canonicalDigest != preview.projection.CanonicalContentSHA256 {
		return integrationGitSourcePreview{}, errs.ErrUnavailable
	}
	return preview, nil
}

// projectIntegrationGitSourcePreview exposes package and capability identifiers, declared risk, scope,
// approval and required field names. Credentials, operational data and the manifest are excluded.
// projectIntegrationGitSourcePreview выдаёт идентификаторы пакета и операций, риск, область,
// согласование и имена обязательных полей. Реквизиты, рабочие данные и манифест исключены.
func projectIntegrationGitSourcePreview(preview integrationGitSourcePreview, definition integrationpackage.Package) entity.IntegrationGitSourcePreview {
	result := entity.IntegrationGitSourcePreview{
		Ref: preview.ref, CommitSHA: preview.commit, RawContentSHA256: preview.rawDigest, CanonicalContentSHA256: preview.canonicalDigest,
		PackageKey: definition.Metadata.Key, PackageVersion: definition.Metadata.Version,
		RequiredConfigurationFields: []string{},
		Operations:                  make([]entity.IntegrationGitSourcePreviewOperation, 0, len(definition.Spec.Capabilities)),
	}
	if credential := definition.Spec.Credential; credential != nil {
		result.CredentialKey, result.CredentialKind = credential.SecretKey, credential.Kind
	}
	for _, field := range definition.Spec.ConfigurationFields {
		if field.Required {
			result.RequiredConfigurationFields = append(result.RequiredConfigurationFields, field.Key)
		}
	}
	for _, operation := range definition.Spec.Capabilities {
		result.Operations = append(result.Operations, entity.IntegrationGitSourcePreviewOperation{
			Key: operation.Key, Risk: operation.Risk, ResourceScope: operation.ResourceScope.Kind, ApprovalPolicy: operation.ApprovalPolicy,
		})
	}
	return result
}

// storeIntegrationGitSourcePreview normalizes the exact pinned file and stages only a valid candidate.
// The existing worker completion owns the corresponding terminal receipt and source state transaction.
// storeIntegrationGitSourcePreview нормализует точно закреплённый файл и сохраняет только допустимого кандидата.
// Существующее завершение работы записывает квитанцию и состояние источника в той же транзакции.
func (repository *Repository) storeIntegrationGitSourcePreview(ctx context.Context, tx pgx.Tx, actor scope, source configurationSource, row sourceWorkRow, input platformrepo.ConfigurationSourceCompletion) (string, string, error) {
	if source.Path == integrationpackage.CatalogPath {
		return storeIntegrationGitCatalog(ctx, tx, actor, source, row, input)
	}
	definition, canonical, err := integrationpackage.NormalizeManagedRevision(input.Content, integrationpackage.OriginGit, repository.integrationDefinitions)
	if err != nil || !matchesCatalogManifest(row.work, definition, input.ContentSHA256) {
		return entity.ConfigurationSourceBlocked, entity.ConfigurationSourceContent, nil
	}
	digest := sha256.Sum256(canonical)
	preview := integrationGitSourcePreview{
		ref: row.lease.WorkRef, commit: input.CommitSHA, raw: string(input.Content), rawDigest: input.ContentSHA256,
		canonicalDigest: hex.EncodeToString(digest[:]),
	}
	projection := projectIntegrationGitSourcePreview(preview, definition)
	if _, err := tx.Exec(ctx, queryIntegrationGitSourcePreviewStore,
		preview.ref, source.id, actor.organizationID, source.Generation, preview.commit, preview.raw,
		preview.rawDigest, preview.canonicalDigest, asJSON(projection)); err != nil {
		return "", "", mapWriteError(err)
	}
	return entity.ConfigurationSourcePreviewReady, "", nil
}

// discardIntegrationGitSourcePreview removes the current generation's staged bytes inside its owner transaction.
// discardIntegrationGitSourcePreview удаляет байты текущего поколения в транзакции владельца источника.
func discardIntegrationGitSourcePreview(ctx context.Context, tx pgx.Tx, current scope, source configurationSource, keepCatalog bool) error {
	if _, err := tx.Exec(ctx, queryIntegrationGitSourcePreviewDiscard, current.organizationID, source.id, source.Generation, keepCatalog); err != nil {
		return errs.ErrUnavailable
	}
	return nil
}

// detachIntegrationGitSourcePreview cancels open work, fences its generation and discards any candidate before archive.
// detachIntegrationGitSourcePreview отменяет открытую работу, меняет её поколение и удаляет кандидата перед архивацией.
func (repository *Repository) detachIntegrationGitSourcePreview(ctx context.Context, tx pgx.Tx, current scope, set managedSet) (entity.ManagedConfigurationGitSource, error) {
	source, err := readConfigurationSource(ctx, tx, current.organizationID, set.Ref)
	if err != nil || source.PreviewConfigurationVersion == 0 {
		return entity.ManagedConfigurationGitSource{}, errs.ErrUnavailable
	}
	if _, err := tx.Exec(ctx, queryConfigurationSourceCancelWork, set.id); err != nil {
		return entity.ManagedConfigurationGitSource{}, errs.ErrUnavailable
	}
	if err := discardIntegrationGitSourcePreview(ctx, tx, current, source, false); err != nil {
		return entity.ManagedConfigurationGitSource{}, err
	}
	tag, err := tx.Exec(ctx, queryIntegrationGitSourcePreviewDetach, current.organizationID, source.id, source.Generation)
	if err != nil || tag.RowsAffected() != 1 {
		return entity.ManagedConfigurationGitSource{}, errs.ErrConflict
	}
	source.Generation++
	source.PreviewConfigurationVersion = 0
	return repository.sourceState(ctx, tx, current, source, entity.ConfigurationSourceDetached, "")
}

// applyIntegrationGitSourcePreview reauthorizes the operator and immutable source work, then
// publishes the reviewed canonical revision under a version lock. The transaction also fences the
// candidate and records source state, while the enclosing command records the configuration event.
// applyIntegrationGitSourcePreview повторно проверяет оператора и неизменяемую работу, затем
// под блокировкой версии публикует просмотренную ревизию. Транзакция закрывает кандидата и
// записывает состояние источника. Внешняя команда записывает событие конфигурации.
func (repository *Repository) applyIntegrationGitSourcePreview(ctx context.Context, tx pgx.Tx, current scope, input command.Command) (commandOutcome, error) {
	payload := input.Payload.(command.ManagedConfigurationGitSourceInput)
	if !strings.HasPrefix(payload.PreviewRef, "mcswork_") || !validOverlayHistoryRef(payload.PreviewRef) {
		return commandOutcome{}, errs.ErrInvalid
	}
	set, err := repository.configurationSourceAuthority(ctx, tx, current, input)
	if err != nil {
		return commandOutcome{}, err
	}
	if input.Mutation.ExpectedVersion == nil || set.Version != *input.Mutation.ExpectedVersion {
		return commandOutcome{}, errs.ErrVersionMismatch
	}
	source, err := readConfigurationSource(ctx, tx, current.organizationID, set.Ref)
	if err != nil {
		return commandOutcome{}, errs.ErrUnavailable
	}
	if source.Path == integrationpackage.CatalogPath || set.ManagedBy != "UI" || source.State != entity.ConfigurationSourcePreviewReady ||
		source.PreviewConfigurationVersion != set.Version {
		return commandOutcome{}, errs.ErrConflict
	}
	preview, err := readIntegrationGitSourcePreview(ctx, tx, current.organizationID, source)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && preview.ref != payload.PreviewRef {
		return commandOutcome{}, errs.ErrConflict
	}
	if err != nil {
		return commandOutcome{}, errs.ErrUnavailable
	}
	work, err := lockSourceWork(ctx, tx, current, preview.ref)
	if err != nil || work.state != "COMPLETED" || work.work.RefName != preview.commit || work.configurationRef != set.Ref {
		return commandOutcome{}, errs.ErrConflict
	}
	if _, _, err := repository.sourceWorkEligibility(ctx, tx, work, current); err != nil {
		return commandOutcome{}, err
	}
	definition, canonical, err := integrationpackage.NormalizeManagedRevision([]byte(preview.raw), integrationpackage.OriginGit, repository.integrationDefinitions)
	digest := sha256.Sum256(canonical)
	if err != nil || !matchesCatalogManifest(work.work, definition, preview.rawDigest) || hex.EncodeToString(digest[:]) != preview.canonicalDigest ||
		jsonValueDigest(projectIntegrationGitSourcePreview(preview, definition)) != jsonValueDigest(preview.projection) {
		return commandOutcome{}, errs.ErrConflict
	}
	return repository.publishIntegrationGitSourcePreview(ctx, tx, current, set, source, preview, canonical)
}

// publishIntegrationGitSourcePreview consumes the revalidated preview, preserving the previous
// immutable revision and leaving all connection and grant bindings unchanged.
// publishIntegrationGitSourcePreview применяет повторно проверенный предпросмотр, сохраняет
// историю неизменяемых ревизий и текущие привязки подключений и разрешений.
func (repository *Repository) publishIntegrationGitSourcePreview(ctx context.Context, tx pgx.Tx, current scope, set managedSet, source configurationSource, preview integrationGitSourcePreview, canonical []byte) (commandOutcome, error) {
	if _, err := tx.Exec(ctx, queryConfigurationSourceRetireDraft, set.id); err != nil {
		return commandOutcome{}, errs.ErrUnavailable
	}
	ref, err := newRef("mrev")
	if err != nil {
		return commandOutcome{}, errs.ErrUnavailable
	}
	revision, err := scanManagedRevision(tx.QueryRow(ctx, queryManagedConfigurationInsertRevision, pgx.StrictNamedArgs{
		"revision_ref": ref, "organization_id": current.organizationID, "configuration_set_id": set.id, "content_format": "JSON", "content": string(canonical),
		"digest": preview.canonicalDigest, "parent_revision_id": set.currentRevisionID, "actor_id": current.actorID,
	}))
	if err != nil {
		return commandOutcome{}, mapWriteError(err)
	}
	if _, err := scanManagedRevision(tx.QueryRow(ctx, queryManagedConfigurationValidateRevision, pgx.StrictNamedArgs{
		"revision_id": revision.internalID, "state": "VALID", "diagnostics": asJSON([]string{}),
	})); err != nil {
		return commandOutcome{}, errs.ErrUnavailable
	}
	published, version, updatedAt, err := scanPublishedManagedRevision(tx.QueryRow(ctx, queryManagedConfigurationPublishRevision, pgx.StrictNamedArgs{
		"configuration_set_id": set.id, "revision_id": revision.internalID, "expected_version": set.Version,
	}))
	if err != nil {
		return commandOutcome{}, errs.ErrConflict
	}
	set.Version, set.UpdatedAt = version, updatedAt
	if err := tx.QueryRow(ctx, queryConfigurationSourceManageSet, set.id, source.Ref, preview.commit, set.Version).
		Scan(&set.Version, &set.UpdatedAt); err != nil {
		return commandOutcome{}, errs.ErrVersionMismatch
	}
	tag, err := tx.Exec(ctx, queryIntegrationGitSourcePreviewAccept, current.organizationID,
		source.id, source.Generation, preview.commit, preview.raw, preview.rawDigest, revision.internalID)
	if err != nil || tag.RowsAffected() != 1 {
		return commandOutcome{}, errs.ErrConflict
	}
	if err := discardIntegrationGitSourcePreview(ctx, tx, current, source, false); err != nil {
		return commandOutcome{}, err
	}
	source, err = readConfigurationSource(ctx, tx, current.organizationID, set.Ref)
	if err != nil {
		return commandOutcome{}, errs.ErrUnavailable
	}
	result, err := repository.sourceState(ctx, tx, current, source, entity.ConfigurationSourceReady, "")
	if err != nil {
		return commandOutcome{}, err
	}
	set.ManagedBy, set.Source, set.SourceRevision = "GIT", result.Ref, result.AcceptedCommitSHA
	set.GitSource = &result
	return managedOutcome(set, &published.ManagedConfigurationRevision), nil
}
