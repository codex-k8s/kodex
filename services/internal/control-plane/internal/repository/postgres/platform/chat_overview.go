package platform

import (
	"context"
	"errors"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/jackc/pgx/v5"
)

// beginChatRead keeps ordinary reads read-only. An explicit overview also writes
// an audit record before releasing any text from the same database snapshot.
// beginChatRead оставляет обычное чтение без записи. Явный обзор также пишет
// запись аудита до выдачи текста из того же снимка базы.
func (repository *Repository) beginChatRead(ctx context.Context, p value.Principal, overview bool) (scope, pgx.Tx, error) {
	if !overview {
		return repository.beginScopedSnapshotRead(ctx, p)
	}
	return repository.beginScopedTransaction(ctx, p, pgx.TxOptions{IsoLevel: pgx.RepeatableRead})
}

// chatOverviewAllowed rechecks the active system role in the reader's snapshot.
// An administrator also needs an organization grant. A custom role alone never suffices.
// chatOverviewAllowed сверяет системную роль в снимке читателя. Администратору
// дополнительно нужно право организации. Одной пользовательской роли недостаточно.
func (repository *Repository) chatOverviewAllowed(ctx context.Context, tx pgx.Tx, current scope) (bool, error) {
	if current.authorityProjectID != "" || (current.role != "OWNER" && current.role != "ADMINISTRATOR") {
		return false, nil
	}
	var live scope
	err := tx.QueryRow(ctx, queryRepositoryResolvescopeSelectMembershipsOrganizationIdSubjectIdActive, current.actorRef, current.organizationRef).Scan(
		&live.organizationID, &live.organizationRef, &live.actorID, &live.actorRef, &live.actorName, &live.role)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, errs.ErrUnavailable
	}
	if live.actorID != current.actorID || live.organizationID != current.organizationID || live.role != current.role {
		return false, nil
	}
	if live.role == "OWNER" {
		return true, nil
	}
	err = repository.requireAccess(ctx, tx, current, "chat.overview", organizationTarget(current.organizationRef))
	if errors.Is(err, errs.ErrNotFound) || errors.Is(err, errs.ErrForbidden) {
		return false, nil
	}
	return err == nil, err
}

// commitChatOverview records the current reader and the requested resource.
// Search terms, messages, credentials and files never enter the audit payload.
// commitChatOverview фиксирует читателя и ресурс. Поисковый запрос, сообщения,
// учётные данные и файлы не попадают в аудит.
func commitChatOverview(ctx context.Context, tx pgx.Tx, current scope, projectID *string, kind, ref string) error {
	audit, err := newRef("aud")
	if err != nil {
		return errs.ErrUnavailable
	}
	if _, err = tx.Exec(ctx, queryCommandsExecuteInsertAuditEventsRefProjectIdAction, audit, current.organizationID, projectID, current.actorID, "platform.query.chat.overview", kind, ref, "i18n:CHAT_OVERVIEW_READ", current.correlationRef); err != nil {
		return errs.ErrUnavailable
	}
	if err = tx.Commit(ctx); err != nil {
		return errs.ErrUnavailable
	}
	return nil
}

// requiresOwnerGrant excludes sensitive permissions from the default administrator
// role and prevents role editors from assigning them to themselves or their groups.
// requiresOwnerGrant исключает особые права из базовой роли администратора
// и не позволяет редакторам ролей присваивать их себе или своим группам.
func requiresOwnerGrant(permission string) bool {
	return permission == routeApprovalPermission || permission == "chat.overview" || permission == "support.view" || permission == "run.retry"
}
