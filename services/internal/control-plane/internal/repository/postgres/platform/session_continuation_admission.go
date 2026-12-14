package platform

import (
	"context"
	_ "embed"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/jackc/pgx/v5"
)

// querySessionContinuationLockedState reads archive and turn state in a fresh statement after the session is locked.
// querySessionContinuationLockedState читает архив и состояние ходов новым запросом после блокировки сессии.
//
//go:embed sql/session_continuation__locked_state.sql
var querySessionContinuationLockedState string

// readLockedContinuationState reads the currently blocked workspace and active turns for an already locked session.
// readLockedContinuationState читает текущую блокировку рабочей области и активные ходы уже заблокированной сессии.
func readLockedContinuationState(ctx context.Context, tx pgx.Tx, organizationID, sessionID string) (snapshotFailed, turnActive bool, err error) {
	err = tx.QueryRow(ctx, querySessionContinuationLockedState, pgx.StrictNamedArgs{
		"organization_id": organizationID, "session_id": sessionID,
	}).Scan(&snapshotFailed, &turnActive)
	if err != nil {
		return false, false, errs.ErrUnavailable
	}
	return snapshotFailed, turnActive, nil
}

// checkLockedContinuationSession prevents creation of another physical turn when the locked session is blocked or busy.
// checkLockedContinuationSession запрещает новый физический ход, когда заблокированная сессия недоступна или занята.
func checkLockedContinuationSession(ctx context.Context, tx pgx.Tx, organizationID, sessionID string) error {
	snapshotFailed, turnActive, err := readLockedContinuationState(ctx, tx, organizationID, sessionID)
	switch {
	case err != nil:
		return err
	case snapshotFailed:
		return errs.ErrWorkspaceSnapshotFailed
	case turnActive:
		return errs.ErrConflict
	default:
		return nil
	}
}

// recheckWorkMessageSnapshotAdmission locks approved recipients that reuse an existing turn or pause.
// The sorted recipient order is stable. A new pump already holds its session lock, so the late
// check never acquires a session lock ahead of the pump's project or maintenance locks.
// recheckWorkMessageSnapshotAdmission блокирует допущенных адресатов с существующим ходом или паузой.
// Порядок адресатов устойчив. Новый ход доставки уже удерживает блокировку своей сессии, поэтому
// новая проверка не захватывает сессию перед блокировками проекта или режима обслуживания.
func recheckWorkMessageSnapshotAdmission(ctx context.Context, tx pgx.Tx, current scope, mode string, recipients []workMessageAdmission) error {
	if mode == "STOP" {
		return nil
	}
	for index := range recipients {
		recipient := &recipients[index]
		if recipient.state == "FAILED" || recipient.recoveryRunRef != "" {
			continue
		}
		var locked string
		if err := tx.QueryRow(ctx, queryWorkspaceArchiveLockSession, pgx.StrictNamedArgs{
			"organization_id": current.organizationID, "session_id": recipient.sessionID,
		}).Scan(&locked); err != nil || locked != recipient.sessionID {
			return errs.ErrUnavailable
		}
		snapshotFailed, _, err := readLockedContinuationState(ctx, tx, current.organizationID, recipient.sessionID)
		if err != nil {
			return err
		}
		if snapshotFailed {
			recipient.state, recipient.reason = "FAILED", errs.WorkspaceSnapshotFailedReason
		}
	}
	return nil
}
