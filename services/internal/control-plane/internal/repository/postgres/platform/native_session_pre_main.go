package platform

import (
	"context"
	_ "embed"
	"encoding/json"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/jackc/pgx/v5"
)

// queryNativeSessionPreMainLineage selects matching immutable file receipts from the original
// native export to the restored source. The caller rejects any missing or duplicate generation.
// queryNativeSessionPreMainLineage выбирает неизменяемые квитанции файлов от исходного экспорта
// истории до восстановленного источника. Пропущенные и повторные поколения запрещены.
//
//go:embed sql/native_session__pre_main_lineage.sql
var queryNativeSessionPreMainLineage string

// nativeCheckpointForWorkspace projects only the workspace generation of an unchanged native
// export across proven stops before main. Both claim and completion use the locked owner row.
// Missing evidence rejects the projection without replacing the stored checkpoint or its digest.
// nativeCheckpointForWorkspace меняет в копии экспорта истории только поколение дерева, если
// доказаны остановки до запуска основных контейнеров. Захват и завершение блокируют запись
// владельца. Без доказательств проекция запрещена. Запись истории и дайджест остаются прежними.
func nativeCheckpointForWorkspace(ctx context.Context, tx pgx.Tx, current scope, checkpoint runtimecontract.NativeSessionCheckpoint, workspace *runtimecontract.WorkspaceStorageBinding) (runtimecontract.NativeSessionCheckpoint, error) {
	if checkpoint.ValidateWorkspace(workspace) == nil {
		return checkpoint, nil
	}
	if workspace == nil || workspace.Source == nil || workspace.VolumeReady == nil ||
		checkpoint.Validate() != nil || checkpoint.WorkspaceRef != workspace.WorkspaceRef ||
		workspace.Source.Validate() != nil || workspace.Source.Scope != workspace.Scope ||
		workspace.Source.WorkspaceRef != workspace.WorkspaceRef || workspace.Source.Generation != workspace.Generation-1 ||
		checkpoint.WorkspaceGeneration >= workspace.Source.Generation {
		return checkpoint, errs.ErrConflict
	}
	source := workspace.Source
	raw, err := json.Marshal(checkpoint)
	if err != nil {
		return checkpoint, errs.ErrConflict
	}
	rows, err := tx.Query(ctx, queryNativeSessionPreMainLineage, pgx.StrictNamedArgs{
		"organization_id": current.organizationID, "session_ref": workspace.Scope.SessionRef,
		"workspace_ref": workspace.WorkspaceRef, "generation": workspace.Generation,
		"native_generation": checkpoint.WorkspaceGeneration, "native_checkpoint": raw,
		"checkpoint_ref": source.CheckpointRef, "tree_sha256": source.TreeSHA256, "tree_bytes": source.Bytes, "tree_entries": source.Entries,
	})
	if err != nil {
		return checkpoint, errs.ErrUnavailable
	}
	defer rows.Close()
	generation := checkpoint.WorkspaceGeneration
	for rows.Next() {
		var next, leaseGeneration int64
		var record, revisionRef, digest, leaseRef, inputDigest, writerPVCUID string
		if err := rows.Scan(&next, &record, &revisionRef, &digest, &leaseRef, &leaseGeneration, &inputDigest, &writerPVCUID); err != nil {
			return checkpoint, errs.ErrUnavailable
		}
		proof, err := runtimecontract.DecodeWorkspaceQuiescence([]byte(record))
		if err != nil || !proof.StoppedBeforeMain || proof.Scope != workspace.Scope || proof.WorkspaceRef != workspace.WorkspaceRef ||
			next != generation+1 || proof.Generation != next || proof.Writer.PVCUID != writerPVCUID ||
			proof.Writer.RuntimeRevisionRef != revisionRef || proof.Writer.RuntimeRevisionDigest != digest ||
			proof.Writer.LeaseRef != leaseRef || proof.Writer.LeaseGeneration != leaseGeneration || proof.Writer.InputDigest != inputDigest {
			return checkpoint, errs.ErrConflict
		}
		generation = next
	}
	if rows.Err() != nil {
		return checkpoint, errs.ErrUnavailable
	}
	projected := checkpoint
	projected.WorkspaceGeneration = generation
	if projected.ValidateWorkspace(workspace) != nil {
		return checkpoint, errs.ErrConflict
	}
	return projected, nil
}
