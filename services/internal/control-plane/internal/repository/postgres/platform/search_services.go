package platform

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/searchservices"
	"github.com/jackc/pgx/v5"
)

// ConfigureSearchServices installs the namespaced client before serving RPCs.
// ConfigureSearchServices подключает клиент выделенного пространства до приёма RPC.
func (r *Repository) ConfigureSearchServices(store *searchservices.Store) { r.searchServices = store }

// searchAccess applies the installation-wide human administrator boundary and its grant deadline.
// searchAccess применяет ограничения администратора установки и срок действия его полномочий.
func (r *Repository) searchAccess(ctx context.Context, p value.Principal, permission string) (scope, time.Time, error) {
	if p.CallerWorkload != "control-api-gateway" || p.Permission != permission {
		return scope{}, time.Time{}, errs.ErrForbidden
	}
	current, err := r.resolveScope(ctx, p)
	if err != nil {
		return scope{}, time.Time{}, err
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return scope{}, time.Time{}, errs.ErrUnavailable
	}
	defer func() { _ = tx.Rollback(ctx) }()
	deadline, err := r.maintenanceAuthority(ctx, tx, current)
	if err != nil {
		return scope{}, time.Time{}, err
	}
	if accessDeadlineExpired(deadline) {
		return scope{}, time.Time{}, errs.ErrForbidden
	}
	return current, deadline, nil
}

// ListSearchServices verifies the current authorization both before and after the remote observations.
// ListSearchServices проверяет актуальные полномочия до и после удалённых наблюдений.
func (r *Repository) ListSearchServices(ctx context.Context, p value.Principal) ([]entity.SearchServiceStatus, error) {
	const permission = "platform.query.search-services.list"
	_, deadline, err := r.searchAccess(ctx, p, permission)
	if err != nil {
		return nil, err
	}
	if !deadline.IsZero() {
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadline(ctx, deadline)
		defer cancel()
	}
	items := r.searchServices.List(ctx)
	if _, _, err = r.searchAccess(ctx, p, permission); err != nil {
		return nil, err
	}
	return items, nil
}

// SetSearchService limits an observed deployment change to one audited attempt under live authority.
// SetSearchService ограничивает изменение проверенного объекта одной разрешённой попыткой с аудитом.
func (r *Repository) SetSearchService(ctx context.Context, p value.Principal, m value.Mutation, c entity.SearchServiceChange) (entity.SearchServiceStatus, error) {
	const permission = "platform.command.search-services.set"
	current, deadline, err := r.searchAccess(ctx, p, permission)
	if err != nil {
		return entity.SearchServiceStatus{}, err
	}
	if m.ExpectedVersion == nil || m.Validate() != nil {
		return entity.SearchServiceStatus{}, errs.ErrInvalid
	}
	if !deadline.IsZero() {
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadline(ctx, deadline)
		defer cancel()
	}
	item, err := r.searchServices.Set(ctx, c, *m.ExpectedVersion, func(eligible bool) (bool, error) {
		return r.admitSearchScale(ctx, current, p, m, c, eligible, deadline)
	})
	if err != nil {
		return entity.SearchServiceStatus{}, err
	}
	if _, _, err = r.searchAccess(ctx, p, permission); err != nil {
		return entity.SearchServiceStatus{}, err
	}
	return item, nil
}

// admitSearchScale commits a receipt and audit for admission only. A lost commit acknowledgement
// prevents dispatch. A replay may only inspect the expected successor, never resume an old write.
// admitSearchScale фиксирует квитанцию и аудит только допуска. При потере подтверждения фиксации
// запись не отправляется. Повтор может лишь сверить ожидаемое следующее поколение.
func (r *Repository) admitSearchScale(ctx context.Context, current scope, p value.Principal, m value.Mutation, c entity.SearchServiceChange, eligible bool, deadline time.Time) (bool, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return false, errs.ErrUnavailable
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err = tx.Exec(ctx, queryCommandsExecuteLockIdempotencyScope, current.organizationID, current.actorID, m.Operation, m.IdempotencyKey); err != nil {
		return false, errs.ErrUnavailable
	}
	expires, err := r.maintenanceAuthority(ctx, tx, current)
	if err != nil {
		return false, err
	}
	if accessDeadlineExpired(expires) || (!expires.IsZero() && (deadline.IsZero() || expires.Before(deadline))) {
		return false, errs.ErrForbidden
	}
	var digest string
	var payload []byte
	err = tx.QueryRow(ctx, queryCommandsExecuteSelectIdempotencyReceiptsOrganizationIdActorIdOperation, current.organizationID, current.actorID, m.Operation, m.IdempotencyKey).Scan(&digest, &payload)
	if err == nil {
		if digest != m.IntentDigest {
			return false, errs.ErrIdempotencyReuse
		}
		return true, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return false, errs.ErrUnavailable
	}
	if !eligible {
		return false, errs.ErrVersionMismatch
	}
	ref, err := newRef("aud")
	if err != nil {
		return false, errs.ErrUnavailable
	}
	summary := fmt.Sprintf("Search service scale admitted: service=%s enabled=%t generation=%d", c.Service, c.Enabled, *m.ExpectedVersion)
	if _, err = tx.Exec(ctx, queryCommandsExecuteInsertAuditEventsRefProjectIdAction, ref, current.organizationID, nil, current.actorID, m.Operation, "ORGANIZATION", current.organizationRef, summary, p.CorrelationRef); err != nil {
		return false, errs.ErrUnavailable
	}
	if _, err = tx.Exec(ctx, queryCommandsExecuteInsertIdempotencyReceiptsOrganizationIdOperationIntentDigest, current.organizationID, current.actorID, m.Operation, m.IdempotencyKey, m.IntentDigest, "SEARCH_SCALE_ADMISSION", []byte(`{"admitted":true}`)); err != nil {
		return false, errs.ErrConflict
	}
	if err = tx.Commit(ctx); err != nil {
		return false, errs.ErrUnavailable
	}
	if ctx.Err() != nil || accessDeadlineExpired(expires) {
		return false, errs.ErrForbidden
	}
	return false, nil
}
