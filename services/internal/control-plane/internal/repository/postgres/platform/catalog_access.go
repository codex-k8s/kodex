package platform

import (
	"context"
	_ "embed"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	accessservice "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/access"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/query"
	"github.com/jackc/pgx/v5"
)

// catalogQueryTimeout bounds one authorized catalog read to five seconds, including scope
// metadata, pagination, decoration and commit; it does not impose a global request or worker
// deadline.
// catalogQueryTimeout ограничивает одно чтение авторизованного каталога пятью секундами, включая
// данные доступа, пагинацию, дополнение карточек и Commit; не задаёт общий deadline запроса либо
// worker.
const catalogQueryTimeout = 5 * time.Second

// beginCatalogSnapshot validates privileged shortcuts against the same snapshot used
// for rows, related data and totals. Reject a changed role before running any callback.
// beginCatalogSnapshot сверяет привилегированную роль в снимке строк, связанных данных
// и счётчиков. При изменении роли запрос завершается до вызова обработчиков.
func (repository *Repository) beginCatalogSnapshot(ctx context.Context, current scope) (pgx.Tx, error) {
	tx, err := repository.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, errs.ErrUnavailable
	}
	switch current.role {
	case "OWNER", "ADMINISTRATOR", "AUDITOR":
		role, err := snapshotOrganizationRole(ctx, tx, current)
		if err != nil || role != current.role {
			_ = tx.Rollback(ctx)
			if err != nil {
				return nil, err
			}
			return nil, errs.ErrForbidden
		}
	}
	return tx, nil
}

// authorizedCatalog delegates paging to the same-snapshot authorization engine without a
// total-count callback and discards its zero total. It preserves returned items, cursor and error;
// fetch, target and decoration remain caller-specific.
// authorizedCatalog передаёт пагинацию механизму авторизации на одном снимке без callback общего
// числа и отбрасывает нулевой total. Сохраняет items, cursor и ошибку; fetch, target и дополнение
// определяет caller.
func authorizedCatalog[T any](ctx context.Context, repository *Repository, current scope, kind string, filter query.Filter,
	fetch func(context.Context, pgx.Tx, string, int32) ([]T, error),
	target func(T) entity.AccessScope,
	decorate func(pgx.Tx, *T, func(string) bool) error,
) ([]T, string, error) {
	items, _, next, err := authorizedCatalogWithTotal(ctx, repository, current, kind, filter, fetch, target, decorate, nil)
	return items, next, err
}

// queryCatalogSnapshotTime embeds the transaction timestamp used to align count and access
// evaluation when a catalog total is requested. The query does not resolve an actor or permission.
// queryCatalogSnapshotTime встраивает время транзакции для согласования count и проверки доступа
// при запросе общего числа каталога. Запрос не разрешает субъекта и не выдаёт право.
//
//go:embed sql/catalog_snapshot_time.sql
var queryCatalogSnapshotTime string

// queryCatalogRunsCount embeds tenant/project, search, state and authority-project filtering plus
// run visibility for the full count and the ordered, bounded IDs used by the same transaction.
// queryCatalogRunsCount встраивает фильтры организации, проекта, поиска, состояния,
// authority-project и видимости для полного счётчика и ключей страницы той же транзакции.
//
//go:embed sql/catalog_runs_count.sql
var queryCatalogRunsCount string

// queryCatalogArtifactsCount embeds artifact total filtering by tenant, owner project, run,
// lifecycle, scan/source/media and search criteria with authoritative artifact visibility. It
// neither reads bytes nor changes retention.
// queryCatalogArtifactsCount встраивает total артефактов по организации, owner project, запуску,
// lifecycle, scan/source/media и поиску с авторитетной видимостью. Не читает байты и не меняет
// retention.
//
//go:embed sql/catalog_artifacts_count.sql
var queryCatalogArtifactsCount string

// authorizedCatalogWithTotal validates search/cursor and uses a read-only RepeatableRead
// transaction with one subject/binding snapshot. It scans bounded batches until a visible page
// plus one is found, skips missing or disallowed targets, decorates allowed items and commits.
// Runtime environments separate project visibility from action authority; optional counts use
// transaction time and JSON-safe totals. Failure discards the accumulated result.
// authorizedCatalogWithTotal проверяет поиск и cursor и использует read-only RepeatableRead с
// единым снимком субъекта и bindings. Читает ограниченные порции до видимой страницы с одним
// запасным элементом, пропускает отсутствующие либо недоступные targets, дополняет допустимые
// карточки и завершает транзакцию. Runtime environments разделяют видимость проекта и права
// действий; optional count использует время транзакции и JSON-safe total. Ошибка отбрасывает
// накопленный результат.
func authorizedCatalogWithTotal[T any](ctx context.Context, repository *Repository, current scope, kind string, filter query.Filter,
	fetch func(context.Context, pgx.Tx, string, int32) ([]T, error),
	target func(T) entity.AccessScope,
	decorate func(pgx.Tx, *T, func(string) bool) error,
	count func(context.Context, pgx.Tx) (int64, error),
	position ...func(T) string,
) ([]T, int64, string, error) {
	ctx, cancel := context.WithTimeout(ctx, catalogQueryTimeout)
	defer cancel()
	if len([]rune(filter.Query)) > 200 || !utf8.ValidString(filter.Query) || strings.ContainsRune(filter.Query, '\x00') {
		return nil, 0, "", errs.ErrInvalid
	}
	cursor, err := decodeCatalogCursor(current, kind, filter)
	if err != nil {
		return nil, 0, "", err
	}
	tx, err := repository.beginCatalogSnapshot(ctx, current)
	if err != nil {
		return nil, 0, "", err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	subject, err := repository.resolveAccessSubject(ctx, tx, current.organizationID, current.actorRef)
	if err != nil {
		return nil, 0, "", err
	}
	bindings, err := repository.loadAccessBindings(ctx, tx, current.organizationID, subject)
	if err != nil {
		return nil, 0, "", err
	}
	limit := boundedPage(filter.Page)
	items := make([]T, 0, limit+1)
	at := time.Now().UTC()
	var total int64
	if count != nil {
		if err := tx.QueryRow(ctx, queryCatalogSnapshotTime).Scan(&at); err != nil {
			return nil, 0, "", errs.ErrUnavailable
		}
	}
	for len(items) <= int(limit) {
		batch, err := fetch(ctx, tx, cursor, limit+1)
		if err != nil {
			return nil, 0, "", err
		}
		scopes := make([]entity.AccessScope, len(batch))
		for i, item := range batch {
			scopes[i] = target(item)
		}
		resolvedTargets, err := resolveCatalogTargets(ctx, tx, current.organizationID, kind, scopes)
		if err != nil {
			return nil, 0, "", err
		}
		for i, item := range batch {
			actionScope := scopes[i]
			cursor = actionScope.ResourceRef
			if len(position) != 0 {
				cursor = position[0](item)
			}
			resolved := resolvedTargets[i]
			if resolved.scope.Kind == "" {
				continue
			}
			if current.authorityProjectID != "" && current.authorityProjectID != resolved.projectID {
				continue
			}
			allowed := func(permission string) bool {
				return accessservice.Evaluate(subject.AccessSubject, permission, resolved.scope, resolved.ownerSubjectRef, bindings, at).Allowed
			}
			if !allowed(visibilityPermission(kind)) {
				continue
			}
			if kind == "RUNTIME_ENVIRONMENT" {
				actionTarget, err := repository.resolveAccessTarget(ctx, tx, current.organizationID, actionScope)
				if errors.Is(err, errs.ErrNotFound) {
					continue
				}
				if err != nil {
					return nil, 0, "", err
				}
				allowed = func(permission string) bool {
					target := resolved
					if strings.HasPrefix(permission, "runtime.environment.") {
						target = actionTarget
					}
					return accessservice.Evaluate(subject.AccessSubject, permission, target.scope, target.ownerSubjectRef, bindings, at).Allowed
				}
			}
			if err := decorate(tx, &item, allowed); err != nil {
				return nil, 0, "", err
			}
			items = append(items, item)
			if len(items) > int(limit) {
				break
			}
		}
		if len(batch) < int(limit+1) {
			break
		}
	}
	if count != nil {
		total, err = count(ctx, tx)
		if err != nil {
			return nil, 0, "", err
		}
		if total < 0 || total > 1<<53-1 {
			return nil, 0, "", errs.ErrUnavailable
		}
	}
	next := ""
	if len(items) > int(limit) {
		items = items[:limit]
		last := target(items[len(items)-1]).ResourceRef
		if len(position) != 0 {
			last = position[0](items[len(items)-1])
		}
		next = encodeCatalogCursor(current, kind, filter, last)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, 0, "", errs.ErrUnavailable
	}
	return items, total, next, nil
}

// queryAccessResolveRuns applies one tenant and lifecycle predicate to individual and paged reads.
// queryAccessResolveRuns одинаково проверяет организацию и жизненный цикл при чтении запуска и страницы.
//
//go:embed sql/access__resolve_runs.sql
var queryAccessResolveRuns string

// resolveRunTargets reads the requested set once in the existing authorization snapshot. Duplicate
// selectors retain their own project checks. Unknown or repeated response keys reject the page.
// resolveRunTargets читает набор одним запросом в текущем снимке полномочий. Для повторяющихся
// ссылок отдельно сверяет проект. Неожиданный или повторный ключ ответа отклоняет всю страницу.
func resolveRunTargets(ctx context.Context, tx pgx.Tx, organizationID string, scopes []entity.AccessScope) ([]resolvedAccessTarget, error) {
	indexes := make(map[string][]int, len(scopes))
	refs := make([]string, 0, len(scopes))
	for i, request := range scopes {
		if request.ResourceKind != "RUN" || strings.TrimSpace(request.ResourceRef) == "" {
			return nil, errs.ErrInvalid
		}
		if _, ok := indexes[request.ResourceRef]; !ok {
			refs = append(refs, request.ResourceRef)
		}
		indexes[request.ResourceRef] = append(indexes[request.ResourceRef], i)
	}
	rows, err := tx.Query(ctx, queryAccessResolveRuns, pgx.StrictNamedArgs{"organization_id": organizationID, "resource_refs": refs})
	if err != nil {
		return nil, errs.ErrUnavailable
	}
	defer rows.Close()
	resolved := make([]resolvedAccessTarget, len(scopes))
	for rows.Next() {
		var ref string
		var result resolvedAccessTarget
		var related []byte
		if err := rows.Scan(&ref, &result.resourceID, &result.projectID, &result.scope.ProjectRef, &result.ownerSubjectRef, &related); err != nil {
			return nil, errs.ErrUnavailable
		}
		positions, ok := indexes[ref]
		if !ok {
			return nil, errs.ErrUnavailable
		}
		delete(indexes, ref)
		for _, i := range positions {
			target, err := bindAccessTarget(result, related, scopes[i])
			if errors.Is(err, errs.ErrNotFound) {
				continue
			}
			if err != nil {
				return nil, err
			}
			resolved[i] = target
		}
	}
	if rows.Err() != nil {
		return nil, errs.ErrUnavailable
	}
	return resolved, nil
}

// resolveCatalogTargets pipelines a single candidate page in its read-only transaction.
// Missing targets keep their positions with an empty kind. Drain the batch before any
// decoration query, discarding the entire page on a malformed row or a close error.
// resolveCatalogTargets отправляет запросы страницы одним пакетом в её транзакции чтения.
// Пропуски сохраняют позиции с пустым видом. До дополнения карточек пакет закрывается,
// при ошибке данных или закрытия вся страница отклоняется.
func resolveCatalogTargets(ctx context.Context, tx pgx.Tx, organizationID, kind string, scopes []entity.AccessScope) ([]resolvedAccessTarget, error) {
	if len(scopes) == 0 {
		return nil, nil
	}
	if kind == "RUN" {
		return resolveRunTargets(ctx, tx, organizationID, scopes)
	}
	visibility := scopes
	if kind == "RUNTIME_ENVIRONMENT" || kind == "MEMBERSHIP" {
		visibility = make([]entity.AccessScope, len(scopes))
		for i, item := range scopes {
			visibility[i] = entity.AccessScope{Kind: "RESOURCE_INSTANCE", ResourceKind: "PROJECT", ResourceRef: item.ProjectRef, ProjectRef: item.ProjectRef}
		}
	}
	var batch pgx.Batch
	for _, requested := range visibility {
		args, err := accessTargetArgs(organizationID, requested)
		if err != nil {
			return nil, err
		}
		batch.Queue(queryAccessResolveTarget, args)
	}
	results := tx.SendBatch(ctx, &batch)
	resolved := make([]resolvedAccessTarget, len(visibility))
	for i, requested := range visibility {
		target, err := scanAccessTarget(results.QueryRow(), requested)
		if errors.Is(err, errs.ErrNotFound) {
			continue
		}
		if err != nil {
			_ = results.Close()
			return nil, err
		}
		resolved[i] = target
	}
	if err := results.Close(); err != nil {
		return nil, errs.ErrUnavailable
	}
	return resolved, nil
}
