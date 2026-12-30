package platform

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strconv"
	"time"

	"github.com/codex-k8s/kodex/libs/go/objectstorage"
	"github.com/codex-k8s/kodex/libs/go/repositorybundle/gittransfer"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	repo "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/jackc/pgx/v5"
)

// gitPartLocation pins exactly one private version and its content digests across storage I/O.
// gitPartLocation закрепляет одну закрытую версию и дайджесты до и после обращения к хранилищу.
type gitPartLocation struct {
	ref, key, version, digest, checksum string
	offset, total                       int64
	create                              bool
}

// gitTransferError never exposes SQL details, storage keys or cross-project object existence.
// gitTransferError исключает выдачу диагностики SQL, ключей хранилища и существования чужих объектов.
func gitTransferError(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return errs.ErrForbidden
	}
	return errs.ErrUnavailable
}

// TransferWorkspaceGit reserves before PUT. A subsequent call can only recover the exact version
// using HEAD. Read and write both rejoin live authority after storage, without holding database locks.
// TransferWorkspaceGit резервирует часть до записи. Повтор только сверяет точную версию через HEAD.
// Чтение и запись повторно проверяют полномочия после хранилища без удержания блокировок базы.
func (repository *Repository) TransferWorkspaceGit(ctx context.Context, p value.Principal, in repo.WorkspaceGitTransfer) (gittransfer.Response, error) {
	var empty gittransfer.Response
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	current, err := repository.resolveScope(ctx, p)
	if err != nil {
		return empty, err
	}
	loc, err := repository.gitPartTx(ctx, current, in, nil)
	if err != nil {
		return empty, err
	}
	size := min(int64(gittransfer.PartSize), loc.total-loc.offset)
	digest := "sha256:" + loc.checksum
	if in.Request.Part != nil {
		if loc.version == "" {
			var receipt objectstorage.Receipt
			if loc.create {
				receipt, err = repository.objects.Put(ctx, objectstorage.PutInput{Key: loc.key, MediaType: "application/octet-stream", Digest: digest, SizeBytes: size, Body: bytes.NewReader(in.Request.Part.Content)})
			}
			if !loc.create || err != nil {
				receipt, err = repository.objects.Head(ctx, loc.key, "")
			}
			if err != nil || !exactPreparedReceipt(receipt, loc.key, digest, size) {
				return empty, errs.ErrUnavailable
			}
			loc.version = receipt.VersionID
			if _, err := repository.gitPartTx(ctx, current, in, &loc); err != nil {
				return empty, err
			}
		}
		return gittransfer.Response{Ref: loc.ref, Next: loc.offset + size}, nil
	}
	object, err := repository.objects.Get(ctx, loc.key, loc.version)
	if err != nil || object.Body == nil {
		return empty, errs.ErrUnavailable
	}
	defer object.Body.Close()
	if object.VersionID != loc.version || !exactPreparedReceipt(object.Receipt, loc.key, digest, size) {
		return empty, errs.ErrUnavailable
	}
	data, err := io.ReadAll(io.LimitReader(object.Body, size+1))
	if err != nil || int64(len(data)) != size || gittransfer.Digest(data) != loc.checksum {
		clear(data)
		return empty, errs.ErrUnavailable
	}
	if _, err := repository.gitPartTx(ctx, current, in, &loc); err != nil {
		clear(data)
		return empty, err
	}
	return gittransfer.Response{Part: &gittransfer.Part{Offset: loc.offset, Total: loc.total, Content: data, Checksum: loc.checksum, Digest: loc.digest}}, nil
}

// gitPartTx validates authority and exact manifest coordinates before reserving, sealing or reading.
// The first pass is the sole creator. The second may only acknowledge an identical storage version.
// gitPartTx проверяет право и координаты пакета до резервирования, фиксации или чтения.
// Создание возможно только на первом проходе. Второй подтверждает ту же версию хранилища.
func (repository *Repository) gitPartTx(ctx context.Context, current scope, in repo.WorkspaceGitTransfer, confirmed *gitPartLocation) (gitPartLocation, error) {
	var loc gitPartLocation
	tx, err := repository.pool.Begin(ctx)
	if err != nil {
		return loc, errs.ErrUnavailable
	}
	defer func() { _ = tx.Rollback(ctx) }()
	r := in.Request
	var b gitBinding
	if in.Instance == "" {
		b, err = repository.authorizeGitExecution(ctx, tx, current, in)
	} else {
		b, err = repository.authorizeGitInvocation(ctx, tx, current, in)
	}
	if err != nil {
		return loc, err
	}
	loc.ref, loc.offset = r.Ref, r.Offset
	if p := r.Part; p != nil {
		loc.ref = "gitb_" + gittransfer.Digest(asJSON([]string{current.organizationID, b.project, b.direction, b.source, b.grant, b.target, p.Digest, strconv.FormatInt(p.Total, 10)}))
		loc.offset = p.Offset
		if loc.offset == 0 && confirmed == nil {
			_, err = tx.Exec(ctx, queryGitTransferReserve, pgx.StrictNamedArgs{"ref": loc.ref, "org": current.organizationID, "project": b.project, "direction": b.direction, "source": b.source, "grant": b.grant, "target": b.target, "digest": p.Digest, "total": p.Total})
			if err != nil {
				return loc, gitTransferError(err)
			}
		}
	}
	var next int64
	var source, target, invocation string
	err = tx.QueryRow(ctx, queryGitTransferLock, pgx.StrictNamedArgs{"ref": loc.ref, "org": current.organizationID, "project": b.project, "direction": b.direction, "grant": b.grant}).Scan(&loc.digest, &loc.total, &next, &source, &target, &invocation)
	if err != nil {
		return loc, gitTransferError(err)
	}
	if loc.offset >= loc.total || loc.offset > next || b.source != "" && source != b.source || b.target != "" && target != b.target {
		return loc, errs.ErrForbidden
	}
	key := "organizations/" + current.organizationRef + "/workspace-git/" + loc.ref + "/" + strconv.FormatInt(loc.offset, 10)
	if p := r.Part; p != nil {
		if loc.digest != p.Digest || loc.total != p.Total || invocation != "" {
			return loc, errs.ErrForbidden
		}
		if next == loc.offset && confirmed == nil {
			tag, err := tx.Exec(ctx, queryGitTransferInsert, pgx.StrictNamedArgs{"ref": loc.ref, "offset": loc.offset, "checksum": p.Checksum, "key": key})
			if err != nil {
				return loc, gitTransferError(err)
			}
			loc.create = tag.RowsAffected() == 1
		}
	} else if invocation == "" || invocation != r.Invocation || next != loc.total {
		return loc, errs.ErrForbidden
	}
	err = tx.QueryRow(ctx, queryGitTransferPart, pgx.StrictNamedArgs{"ref": loc.ref, "offset": loc.offset}).Scan(&loc.checksum, &loc.key, &loc.version)
	if err != nil {
		return loc, gitTransferError(err)
	}
	if loc.key != key || r.Part != nil && loc.checksum != r.Part.Checksum || r.Part == nil && loc.version == "" {
		return loc, errs.ErrForbidden
	}
	if confirmed != nil {
		if loc.ref != confirmed.ref || loc.key != confirmed.key || loc.total != confirmed.total || loc.checksum != confirmed.checksum || loc.digest != confirmed.digest || loc.version != "" && loc.version != confirmed.version {
			return loc, errs.ErrForbidden
		}
		if loc.version == "" && r.Part != nil {
			tag, err := tx.Exec(ctx, queryGitTransferAdvance, pgx.StrictNamedArgs{"ref": loc.ref, "offset": loc.offset, "checksum": loc.checksum, "version": confirmed.version, "next": loc.offset + int64(len(r.Part.Content))})
			if err != nil || tag.RowsAffected() != 1 {
				return loc, errs.ErrConflict
			}
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return loc, errs.ErrUnavailable
	}
	return loc, nil
}
