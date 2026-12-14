package platform

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	platformrepo "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	"github.com/jackc/pgx/v5"
)

const (
	// runtimeWriterAdmissionPending reserves execution eligibility before either storage writer is granted.
	// runtimeWriterAdmissionPending резервирует право продолжить допуск до выдачи разрешения на запись в хранилища.
	runtimeWriterAdmissionPending = "PENDING"
	// runtimeWriterAdmissionAdmitted records that the broker may have received the credential bindings.
	// runtimeWriterAdmissionAdmitted фиксирует, что брокер мог получить привязки учётных данных.
	runtimeWriterAdmissionAdmitted = "ADMITTED"
)

// runtimeWriterAdmissionLockSQL locks the exact prepared lease and session before reading current custody.
// runtimeWriterAdmissionLockSQL блокирует точную подготовленную аренду и сессию перед чтением состояния хранилищ.
//
//go:embed sql/runtime_writer_admission__lock.sql
var runtimeWriterAdmissionLockSQL string

// runtimeWriterAdmissionCommitSQL seals the live, locked owner admission before returning credential bindings.
// runtimeWriterAdmissionCommitSQL фиксирует допуск под действующей блокировкой до возврата привязок учётных данных.
//
//go:embed sql/runtime_writer_admission__commit.sql
var runtimeWriterAdmissionCommitSQL string

// admitPreparedRuntimeWriter acquires both exact writers before any broker credential binding can
// leave the transaction. Existing admission is idempotent and expiry alone never revokes a writer.
// admitPreparedRuntimeWriter назначает обоих точных писателей до выдачи брокеру привязок реквизитов
// из транзакции. Повтор допуска идемпотентен, а одно истечение аренды не отзывает писателя.
func admitPreparedRuntimeWriter(ctx context.Context, tx pgx.Tx, current scope, input platformrepo.RuntimeCredentialProjectionInput) error {
	var state, revisionID, runID, sessionID, agentID, projectID string
	var rawSnapshot []byte
	arguments := pgx.StrictNamedArgs{"organization_id": current.organizationID, "lease_ref": input.LeaseRef,
		"generation": input.Generation, "revision_digest": input.RuntimeRevisionDigest}
	err := tx.QueryRow(ctx, runtimeWriterAdmissionLockSQL, arguments).Scan(&state, &revisionID, &runID, &sessionID, &agentID, &projectID, &rawSnapshot)
	if errors.Is(err, pgx.ErrNoRows) {
		return errs.ErrNotFound
	}
	if err != nil {
		return serializableTransactionError(err, errs.ErrUnavailable)
	}
	if state == runtimeWriterAdmissionAdmitted {
		return nil
	}
	if state != runtimeWriterAdmissionPending {
		return errs.ErrConflict
	}
	var snapshot map[string]any
	if json.Unmarshal(rawSnapshot, &snapshot) != nil {
		return errs.ErrConflict
	}
	workspace, err := runtimeWorkspaceSnapshotBinding(snapshot)
	if err != nil {
		return err
	}
	if err := checkPreparedRuntimeWorkspace(ctx, tx, current, workspace, sessionID, projectID, agentID, runID); err != nil {
		return err
	}
	checkpoint, err := nativeSessionSource(ctx, tx, current, snapshot)
	if err != nil {
		return err
	}
	if !matchesPreparedNativeSource(checkpoint, snapshot) {
		return errs.ErrConflict
	}
	if err := claimSessionWorkspaceTx(ctx, tx, current, workspace, input.LeaseRef); err != nil {
		return err
	}
	if err := claimNativeSessionWriter(ctx, tx, current, sessionID, revisionID, input.LeaseRef); err != nil {
		return err
	}
	if err := persistAdmittedRuntimeContinuationNotice(ctx, tx, current, revisionID, input, rawSnapshot); err != nil {
		return err
	}
	delete(arguments, "revision_digest")
	arguments["revision_id"] = revisionID
	tag, err := tx.Exec(ctx, runtimeWriterAdmissionCommitSQL, arguments)
	if err != nil {
		return serializableTransactionError(err, errs.ErrUnavailable)
	}
	if tag.RowsAffected() != 1 {
		return errs.ErrConflict
	}
	return nil
}

// checkPreparedRuntimeWorkspace rechecks the owner-selected empty or restored tree under the
// session lock. A previously absent binding cannot fall back if managed storage appeared later.
// checkPreparedRuntimeWorkspace повторно проверяет закреплённое пустое либо восстановленное
// дерево под блокировкой сессии. Появление управляемого хранилища исключает прежний путь без него.
func checkPreparedRuntimeWorkspace(ctx context.Context, tx pgx.Tx, current scope, binding *runtimecontract.WorkspaceStorageBinding,
	sessionID, projectID, agentID, runID string,
) error {
	args := pgx.StrictNamedArgs{"organization_id": current.organizationID, "session_id": sessionID, "project_id": projectID}
	if binding == nil {
		var available bool
		if err := tx.QueryRow(ctx, queryWorkspaceStorageLegacyEligible, args).Scan(&available); err != nil {
			return workspaceOwnerRowError(err)
		}
		if !available {
			return errs.ErrConflict
		}
		return nil
	}
	args["agent_id"], args["run_id"] = agentID, runID
	var workspaceRef, state string
	var generation int64
	var versionMatches bool
	if err := tx.QueryRow(ctx, queryWorkspaceStorageLock, args).Scan(&workspaceRef, &generation, &state, &versionMatches); err != nil {
		return workspaceOwnerRowError(err)
	}
	if !versionMatches || workspaceRef != binding.WorkspaceRef || generation != binding.Generation {
		return errs.ErrConflict
	}
	if binding.Source == nil && state == "EMPTY" {
		return nil
	}
	if binding.Source == nil || state != "RESTORED" {
		return errs.ErrConflict
	}
	source, _, err := readWorkspaceRestoreSource(ctx, tx, workspaceArchiveState{
		organizationID: current.organizationID, ref: workspaceRef, generation: generation, scope: binding.Scope,
	})
	if err != nil {
		return err
	}
	if source != *binding.Source {
		return errs.ErrConflict
	}
	return nil
}

// matchesPreparedNativeSource distinguishes a new native session from the exact previous
// checkpoint frozen in the execution revision, including its workspace generation.
// matchesPreparedNativeSource отличает новую нативную сессию от точного прежнего снимка,
// закреплённого в ревизии выполнения вместе с поколением рабочего каталога.
func matchesPreparedNativeSource(source *runtimecontract.NativeSessionCheckpoint, snapshot map[string]any) bool {
	value, frozen := snapshot["nativeSession"]
	if source == nil || !frozen {
		return source == nil && !frozen
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return false
	}
	checkpoint, err := runtimecontract.DecodeNativeSessionCheckpoint(raw)
	return err == nil && checkpoint == *source
}
