package platform

import (
	"context"
	_ "embed"
	"errors"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/jackc/pgx/v5"
)

// querySessionAdmission reads both storage owners and active turns from one current snapshot.
// querySessionAdmission читает оба хранилища и активные ходы из одного текущего снимка.
//
//go:embed sql/session_continuation__admission.sql
var querySessionAdmission string

// sessionAdmission distinguishes queueable waiting from lost writer custody and unresolved effects.
// sessionAdmission различает допустимое ожидание, потерю подтверждения записи и незавершённые действия.
type sessionAdmission struct {
	sessionRef, targetType, projectID                                         string
	active, pump, snapshotFailed, busy, storageFailed, writerBlocked, pending bool
}

// readSessionAdmissions reads one visible run or a bounded set of sessions without a query per
// catalog row. Missing or duplicate identities invalidate the entire result.
// readSessionAdmissions читает доступный запуск или ограниченный набор сессий без отдельных
// запросов для каждой строки каталога. Пропущенная или повторная запись отклоняет весь результат.
func readSessionAdmissions(ctx context.Context, tx pgx.Tx, organizationID string, sessionIDs []string, runRef string) (map[string]sessionAdmission, error) {
	want := len(sessionIDs)
	if runRef != "" {
		want = 1
	}
	states := make(map[string]sessionAdmission, want)
	if want == 0 {
		return states, nil
	}
	rows, err := tx.Query(ctx, querySessionAdmission, pgx.StrictNamedArgs{
		"organization_id": organizationID, "session_ids": sessionIDs, "run_ref": runRef,
		"native_version": runtimecontract.OpenCodeVersion,
	})
	if err != nil {
		return nil, errs.ErrUnavailable
	}
	defer rows.Close()
	refs := make([]string, 0, want)
	for rows.Next() {
		var state sessionAdmission
		if err := rows.Scan(&state.sessionRef, &state.targetType, &state.projectID, &state.active, &state.pump, &state.snapshotFailed, &state.busy, &state.storageFailed, &state.writerBlocked); err != nil {
			return nil, errs.ErrUnavailable
		}
		states[state.sessionRef] = state
		refs = append(refs, state.sessionRef)
	}
	if rows.Err() != nil || len(states) != want || len(refs) != want {
		return nil, errs.ErrUnavailable
	}
	effects, err := tx.Query(ctx, queryNativeSessionUnresolvedEffects, pgx.StrictNamedArgs{
		"organization_id": organizationID, "session_refs": refs,
	})
	if err != nil {
		return nil, errs.ErrUnavailable
	}
	defer effects.Close()
	result := make(map[string]sessionAdmission, want)
	for effects.Next() {
		var ref string
		var pending bool
		if effects.Scan(&ref, &pending) != nil {
			return nil, errs.ErrUnavailable
		}
		state, ok := states[ref]
		if !ok {
			return nil, errs.ErrUnavailable
		}
		state.pending = pending
		result[ref] = state
		delete(states, ref)
	}
	if effects.Err() != nil || len(states) != 0 {
		return nil, errs.ErrUnavailable
	}
	return result, nil
}

// readSessionAdmission resolves exactly one locked session or one authorized run in the current transaction.
// readSessionAdmission разрешает одну заблокированную сессию либо доступный запуск в текущей транзакции.
func readSessionAdmission(ctx context.Context, tx pgx.Tx, organizationID, sessionID, runRef string) (sessionAdmission, error) {
	var ids []string
	if sessionID != "" {
		ids = []string{sessionID}
	}
	states, err := readSessionAdmissions(ctx, tx, organizationID, ids, runRef)
	if err != nil || len(states) != 1 {
		return sessionAdmission{}, errs.ErrUnavailable
	}
	for _, state := range states {
		return state, nil
	}
	return sessionAdmission{}, errs.ErrUnavailable
}

// check rejects a new physical turn without touching an existing assistant queue or stale writer.
// check отклоняет создание хода, сохраняя очередь помощника и неподтверждённого писателя.
func (state sessionAdmission) check() error {
	switch {
	case state.snapshotFailed:
		return errs.ErrWorkspaceSnapshotFailed
	case !state.active || state.storageFailed || state.writerBlocked || state.pending || state.busy && state.targetType != "SYSTEM_ASSISTANT":
		return errs.ErrConflict
	default:
		return nil
	}
}

// projectSessionAdmission recomputes retry from current launch authority rather than cancellation
// rights. Native storage errors retain priority over blockers on a live session.
// projectSessionAdmission выводит повтор из текущих прав на запуск цели. Ошибки хранения истории
// имеют приоритет перед препятствиями для продолжения доступной сессии.
func (repository *Repository) projectSessionAdmission(ctx context.Context, tx pgx.Tx, current scope, run *entity.Run) (bool, error) {
	admission, err := readSessionAdmission(ctx, tx, current.organizationID, "", run.Ref)
	if err != nil {
		return false, err
	}
	if read := run.SessionReadiness; read != nil && read.SessionRef == admission.sessionRef && read.Reason == "NO_SESSION_BLOCKER" {
		switch {
		case admission.writerBlocked:
			read.Reason = "WORKSPACE_WRITER_UNCONFIRMED"
		case admission.pending:
			read.Reason = "SESSION_EFFECT_PENDING"
		}
	}
	if admission.check() != nil {
		return false, nil
	}
	if run.State != "SUCCEEDED" && !admission.pump {
		err := repository.authorizeCommand(ctx, tx, current, command.Command{
			Kind: command.RetryRun, Payload: command.RunCommandInput{RunRef: run.Ref},
		})
		if err == nil && (run.Target.Type == "AGENT" || run.Target.Type == "WORKFLOW") {
			candidate := resumableSessionCandidate{ProjectID: admission.projectID, ProjectRef: run.ProjectRef, TargetType: run.Target.Type, TargetRef: run.Target.Ref}
			read := run.SessionReadiness
			canReport := read != nil && read.SessionRef == admission.sessionRef && read.Reason == "NO_SESSION_BLOCKER"
			err = repository.readContinuationTargetSnapshot(ctx, tx, current, candidate, canReport).err
			if canReport && errors.Is(err, continuationDefaultRoleImageStale) {
				read.Reason = runtimeDefaultImageStale
			}
		}
		if err == nil {
			run.NextActions = append(run.NextActions, "RETRY")
		} else if !continuationIneligible(err) {
			return false, err
		}
	}
	return true, nil
}
