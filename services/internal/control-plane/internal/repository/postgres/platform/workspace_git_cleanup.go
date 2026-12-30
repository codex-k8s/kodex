package platform

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/codex-k8s/kodex/libs/go/objectstorage"
	"github.com/codex-k8s/kodex/libs/go/repositorybundle/gittransfer"
	"github.com/jackc/pgx/v5"
)

// sweepGitTransfers retires abandoned transfers only on an idle ordinary poll. A separate bounded
// transaction claims up to eight already retired versions. Failure retains their receipts for retry.
// sweepGitTransfers закрывает оставленные пакеты только при пустом опросе обычной очереди.
// Отдельная ограниченная транзакция берёт до восьми ранее закрытых версий. При ошибке квитанции сохраняются.
func (repository *Repository) sweepGitTransfers(parent context.Context, current scope) {
	ctx, cancel := context.WithTimeout(parent, time.Second)
	defer cancel()
	tenant := pgx.StrictNamedArgs{"org": current.organizationID}
	if _, err := repository.pool.Exec(ctx, queryGitTransferExpire, tenant); err != nil {
		return
	}
	tx, err := repository.pool.Begin(ctx)
	if err != nil {
		return
	}
	defer func() { _ = tx.Rollback(ctx) }()
	rows, err := tx.Query(ctx, queryGitTransferGarbage, tenant)
	if err != nil {
		return
	}
	// retired keeps only the coordinates needed to verify the exact version before deletion.
	// retired сохраняет лишь координаты сверки точной версии до удаления.
	type retired struct {
		Ref                    string
		Offset                 int64
		Key, Version, Checksum string
		Size                   int64
	}
	parts, err := pgx.CollectRows(rows, pgx.RowToStructByPos[retired])
	if err != nil {
		return
	}
	for _, part := range parts {
		key := "organizations/" + current.organizationRef + "/workspace-git/" + part.Ref + "/" + strconv.FormatInt(part.Offset, 10)
		if !gittransfer.ValidRef(part.Ref) || part.Key != key {
			continue
		}
		receipt, err := repository.objects.Head(ctx, key, part.Version)
		if err == nil {
			if !exactPreparedReceipt(receipt, key, "sha256:"+part.Checksum, part.Size) || part.Version != "" && receipt.VersionID != part.Version {
				continue
			}
			err = repository.objects.Delete(ctx, key, receipt.VersionID)
		}
		if err != nil && !errors.Is(err, objectstorage.ErrNotFound) {
			continue
		}
		if _, err := tx.Exec(ctx, queryGitTransferRemove, pgx.StrictNamedArgs{"org": current.organizationID, "ref": part.Ref, "offset": part.Offset, "version": part.Version, "key": key}); err != nil {
			return
		}
	}
	if _, err := tx.Exec(ctx, queryGitTransferSweep, tenant); err != nil {
		return
	}
	_ = tx.Commit(ctx)
}
