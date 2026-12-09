package platform

import (
	"context"
	_ "embed"
	"encoding/json"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/query"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/jackc/pgx/v5"
)

// logicalWorkCatalogKind binds work cursors to this catalog and its actor and filter.
// logicalWorkCatalogKind связывает курсоры работ с каталогом, субъектом и фильтрами.
const logicalWorkCatalogKind = "LOGICAL_WORK"

// queryLogicalWorkCatalog reads the stable origin, eligible execution roots, and session
// summaries in the same PostgreSQL statement as the filtered work count.
// queryLogicalWorkCatalog читает исходный запуск, доступные корни исполнения и сессии
// одним запросом PostgreSQL со счётчиком работ, соответствующих фильтрам.
//
//go:embed sql/logical_work_catalog.sql
var queryLogicalWorkCatalog string

// ListLogicalWorks resolves the current actor, validates filters and pages authorized logical
// roots. A missing exact work reference keeps the same outcome as a missing or hidden run.
// ListLogicalWorks разрешает текущего субъекта, проверяет фильтры и возвращает страницу
// доступных работ. Неизвестная точная ссылка имеет тот же исход, что и скрытый запуск.
func (repository *Repository) ListLogicalWorks(ctx context.Context, principal value.Principal, filter query.Filter) ([]entity.LogicalWork, int64, string, error) {
	ctx, cancel := context.WithTimeout(ctx, catalogQueryTimeout)
	defer cancel()
	filter.Query = strings.TrimSpace(filter.Query)
	filter.ProjectRef = strings.TrimSpace(filter.ProjectRef)
	if !utf8.ValidString(filter.Query) || utf8.RuneCountInString(filter.Query) > 200 || strings.ContainsRune(filter.Query, '\x00') {
		return nil, 0, "", errs.ErrInvalid
	}
	if filter.ResourceRef != "" && (len(filter.ResourceRef) < 8 || !validOverlayHistoryRef(filter.ResourceRef) ||
		filter.Query != "" || filter.MineOnly || len(filter.States) != 0 || filter.Page.Token != "") {
		return nil, 0, "", errs.ErrInvalid
	}
	states, err := canonicalRunCatalogStates(filter.States)
	if err != nil {
		return nil, 0, "", err
	}
	filter.States = states
	current, tx, err := repository.beginScopedSnapshotRead(ctx, principal)
	if err != nil {
		return nil, 0, "", err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	cursor, err := decodeCatalogCursor(current, logicalWorkCatalogKind, filter)
	if err != nil {
		return nil, 0, "", err
	}
	cursorAt, cursorRef, err := parseRunCatalogPosition(cursor)
	if err != nil {
		return nil, 0, "", err
	}
	limit := boundedPage(filter.Page)
	items, total, err := readLogicalWorkRows(ctx, tx, current, filter, cursorAt, cursorRef, limit+1)
	if err != nil {
		return nil, 0, "", err
	}
	if filter.ResourceRef != "" && len(items) == 0 {
		return nil, 0, "", errs.ErrNotFound
	}
	items, next := catalogPageWithCursor(current, logicalWorkCatalogKind, filter, items, limit, logicalWorkPosition)
	if err := tx.Commit(ctx); err != nil {
		return nil, 0, "", errs.ErrUnavailable
	}
	return items, total, next, nil
}

// readLogicalWorkRows evaluates the work projection within the caller's current owner snapshot.
// readLogicalWorkRows вычисляет проекцию работы в текущем снимке владельца.
func readLogicalWorkRows(ctx context.Context, tx pgx.Tx, current scope, filter query.Filter, cursorAt *time.Time, cursorRef string, limit int32) ([]entity.LogicalWork, int64, error) {
	states := filter.States
	if states == nil {
		states = []string{}
	}
	var total int64
	var raw []byte
	err := tx.QueryRow(ctx, queryLogicalWorkCatalog, pgx.StrictNamedArgs{
		"organization_id":      current.organizationID,
		"project_ref":          filter.ProjectRef,
		"authority_project_id": current.authorityProjectID,
		"actor_id":             current.actorID,
		"mine_only":            filter.MineOnly,
		"work_ref":             filter.ResourceRef,
		"states":               states,
		"query":                filter.Query,
		"cursor_at":            cursorAt,
		"cursor_ref":           cursorRef,
		"limit":                limit,
	}).Scan(&total, &raw)
	var items []entity.LogicalWork
	if err != nil || json.Unmarshal(raw, &items) != nil || total < int64(len(items)) || total > 1<<53-1 {
		return nil, 0, errs.ErrUnavailable
	}
	return items, total, nil
}

// logicalWorkPosition forms the stable tie-broken keyset position used by logical work SQL.
// logicalWorkPosition формирует позицию курсора работ с устойчивым порядком при совпадении времени.
func logicalWorkPosition(item entity.LogicalWork) string {
	return item.LastUsedAt.UTC().Format(time.RFC3339Nano) + "|" + item.RootRunRef
}

// canonicalRunCatalogStates copies and validates the closed run-state selection used for SQL
// visibility and cursor binding.
// canonicalRunCatalogStates копирует и проверяет закрытый список состояний для SQL и курсора.
func canonicalRunCatalogStates(states []string) ([]string, error) {
	result := append([]string{}, states...)
	slices.Sort(result)
	for index, state := range result {
		switch state {
		case "QUEUED", "RUNNING", "WAITING_HUMAN", "CANCELLING", "SUCCEEDED", "FAILED", "CANCELLED":
			if index > 0 && state == result[index-1] {
				return nil, errs.ErrInvalid
			}
		default:
			return nil, errs.ErrInvalid
		}
	}
	return result, nil
}
