package platform

import (
	"context"
	_ "embed"
	"errors"
	"time"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/jackc/pgx/v5"
)

// queryRuntimeRevisionPublicPair embeds the requested/latest run revision and at most one previous
// revision in the same tenant/project/session, returning only public immutable identity/dependency
// metadata. Cross-run predecessor access is checked separately before issuance.
// queryRuntimeRevisionPublicPair встраивает запрошенную либо последнюю ревизию запуска и максимум
// одну прежнюю ревизию той же организации, проекта и сессии, возвращая только публичные
// неизменяемые метаданные идентичности и зависимостей. Доступ к предшественнику другого запуска
// проверяется отдельно до выдачи.
//
//go:embed sql/runtime_revision_public_pair.sql
var queryRuntimeRevisionPublicPair string

// GetRuntimeRevisionPublicPair reads the public current/previous pair in a five-second read-only
// repeatable-read snapshot after run.view and authority-project checks. A predecessor run is
// independently authorized before commit; empty results are NotFound and failures return an empty
// projection. It exposes no safe_snapshot/private contents or execution authority.
// GetRuntimeRevisionPublicPair читает публичную пару текущей и прежней ревизии в read-only
// RepeatableRead снимке с бюджетом пять секунд после run.view и проверки проекта полномочий.
// Запуск предшественника независимо авторизуется до Commit; пустой результат даёт NotFound, ошибки
// возвращают пустую проекцию. Не раскрывает safe_snapshot и закрытое содержимое и не выдаёт права
// исполнения.
func (repository *Repository) GetRuntimeRevisionPublicPair(ctx context.Context, principal value.Principal, runRef, revisionRef string) (entity.RuntimeRevisionPublicProjection, *entity.RuntimeRevisionPublicProjection, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var empty entity.RuntimeRevisionPublicProjection
	scope, tx, err := repository.beginScopedSnapshotRead(ctx, principal)
	if err != nil {
		return empty, nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := requireRunDiagnostics(ctx, tx, scope); err != nil {
		return empty, nil, err
	}
	var deadline time.Time
	authorize := func(ref string) error {
		target, err := repository.resolveAccessTarget(ctx, tx, scope.organizationID, entity.AccessScope{ResourceKind: "RUN", ResourceRef: ref})
		if err != nil || scope.authorityProjectID != "" && scope.authorityProjectID != target.projectID {
			return errs.ErrNotFound
		}
		until, err := repository.requireAccessUntil(ctx, tx, scope, "run.view", target)
		if err != nil {
			return concealAccessDenial(err, errs.ErrNotFound)
		}
		deadline = earlierAccessDeadline(deadline, until)
		return nil
	}
	if err := authorize(runRef); err != nil {
		return empty, nil, err
	}
	rows, err := tx.Query(ctx, queryRuntimeRevisionPublicPair, pgx.StrictNamedArgs{"organization_id": scope.organizationID, "run_ref": runRef, "revision_ref": revisionRef})
	if err != nil {
		return empty, nil, errs.ErrUnavailable
	}
	items := make([]entity.RuntimeRevisionPublicProjection, 0, 2)
	for rows.Next() {
		var item entity.RuntimeRevisionPublicProjection
		var selection entity.RuntimeModelSelection
		err = rows.Scan(&item.Identity.Ref, &item.Identity.Version, &item.Identity.RunRef, &item.Identity.SessionRef,
			&item.Identity.TurnRef, &item.Identity.Attempt, &item.Identity.RevisionDigest, &item.Identity.CreatedAt,
			&item.Provider.Ref, &item.Model.Ref, &item.RuntimeProfile.Ref, &item.RuntimeProfile.Revision,
			&item.RuntimeConfiguration.Ref, &item.RuntimeConfiguration.Version, &item.RuntimeConfiguration.Digest,
			&item.ProviderPolicy.Ref, &item.ProviderPolicy.Version, &item.ProviderPolicy.Digest,
			&item.ConfigOverlay.Ref, &item.ConfigOverlay.Version, &item.ConfigOverlay.Digest,
			&item.Environment.Ref, &item.Environment.Version, &item.Environment.Digest,
			&item.EnvironmentBinding.Ref, &item.EnvironmentBinding.Version, &item.EnvironmentBinding.Digest,
			&item.Instruction.Ref, &item.Instruction.Digest, &item.IntegrationGrants.Digest, &item.Image.Digest,
			&selection.AccountRef, &selection.ProviderDefinitionKey, &selection.Reason)
		if err != nil {
			rows.Close()
			return empty, nil, errs.ErrUnavailable
		}
		if selection.Reason != "" {
			selection.Model = item.Model.Ref
			item.Identity.Selection = &selection
		}
		items = append(items, item)
	}
	rows.Close()
	if rows.Err() != nil {
		return empty, nil, errs.ErrUnavailable
	}
	if len(items) == 0 {
		return empty, nil, errs.ErrNotFound
	}
	var previous *entity.RuntimeRevisionPublicProjection
	if len(items) == 2 {
		if err := authorize(items[1].Identity.RunRef); err != nil {
			return empty, nil, err
		}
		previous = &items[1]
	}
	for index := range items {
		selection := items[index].Identity.Selection
		if selection == nil {
			continue
		}
		until, err := repository.authorizeModelSelection(ctx, tx, scope, principal.CallerWorkload, *selection)
		if errors.Is(err, errs.ErrNotFound) {
			items[index].Identity.Selection = nil
			continue
		}
		if err != nil {
			return empty, nil, err
		}
		deadline = earlierAccessDeadline(deadline, until)
	}
	if tx.Commit(ctx) != nil {
		return empty, nil, errs.ErrUnavailable
	}
	if accessDeadlineExpired(deadline) {
		return empty, nil, errs.ErrNotFound
	}
	return items[0], previous, nil
}

// authorizeModelSelection uses the current account owner or exact shared-account read grant.
// A missing or hidden account never grants the right to see its historical route.
// authorizeModelSelection проверяет владельца личной записи либо актуальное право чтения общей.
// Отсутствующая или скрытая запись не даёт права просмотра её исторического маршрута.
func (repository *Repository) authorizeModelSelection(ctx context.Context, tx pgx.Tx, current scope, workload string, selection entity.RuntimeModelSelection) (time.Time, error) {
	personal, err := personalModelAccount(ctx, tx, current, selection.AccountRef)
	if err != nil {
		return time.Time{}, err
	}
	if personal != (selection.Reason == "PERSONAL") || personal && workload != "control-api-gateway" {
		return time.Time{}, errs.ErrNotFound
	}
	if personal {
		return time.Time{}, nil
	}
	target := entity.AccessScope{Kind: "RESOURCE_INSTANCE", ResourceKind: "PROVIDER_ACCOUNT", ResourceRef: selection.AccountRef}
	return repository.requireAccessUntil(ctx, tx, current, "provider.account.view", target)
}
