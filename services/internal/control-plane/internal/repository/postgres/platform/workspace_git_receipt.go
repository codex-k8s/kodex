package platform

import (
	"context"
	"encoding/json"

	"github.com/codex-k8s/kodex/libs/go/repositorybundle/gittransfer"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/jackc/pgx/v5"
)

// bindGitPushTx seals the exact local delta to its approved intent. A reference alone cannot
// attach bytes from another lease or change the repository, expected heads or branch names.
// bindGitPushTx закрепляет изменения за точным намерением. По одному указателю нельзя
// прикрепить пакет другой аренды, сменить репозиторий, ожидаемые вершины или имена веток.
func bindGitPushTx(ctx context.Context, tx pgx.Tx, current scope, invocation, run, node, project, grant string, raw []byte) error {
	var fields map[string]any
	if json.Unmarshal(raw, &fields) != nil {
		return errs.ErrInvalid
	}
	ref, staged := fields["bundle_ref"].(string)
	inline, hasInline := fields["bundle_base64"].(string)
	if staged == hasInline {
		return errs.ErrInvalid
	}
	if hasInline {
		data, err := gittransfer.Import(ctx, inline, gittransfer.Request{}, nil)
		clear(data)
		if err != nil {
			return errs.ErrInvalid
		}
		return nil
	}
	if !gittransfer.ValidRef(ref) {
		return errs.ErrInvalid
	}
	tag, err := tx.Exec(ctx, queryGitTransferPush, pgx.StrictNamedArgs{"ref": ref, "org": current.organizationID, "project": project, "grant": grant, "target": gittransfer.TargetDigest(fields), "invocation": invocation, "run": run, "node": node})
	if err != nil {
		return serializableTransactionError(err, errs.ErrUnavailable)
	}
	if tag.RowsAffected() != 1 {
		return errs.ErrForbidden
	}
	return nil
}

// bindGitFetchTx links a sealed transfer and its effect receipt in the same commit.
// Failure rolls back both records. A successful response for another provider cannot adopt a Git locator.
// bindGitFetchTx связывает завершённую передачу и квитанцию одной транзакцией.
// При ошибке откатываются обе записи. Ответ другого провайдера не может присвоить пакет Git.
func bindGitFetchTx(ctx context.Context, tx pgx.Tx, current scope, project string, payload command.IntegrationInvocationInput) error {
	var fields map[string]any
	if json.Unmarshal([]byte(payload.ResultSummary), &fields) != nil {
		return nil
	}
	ref, ok := fields["bundle_ref"].(string)
	if !ok || !gittransfer.ValidRef(ref) {
		return nil
	}
	head, ok := fields["head_sha"].(string)
	if !ok || len(fields) != 2 {
		return errs.ErrInvalid
	}
	tag, err := tx.Exec(ctx, queryGitTransferFetch, pgx.StrictNamedArgs{"ref": ref, "org": current.organizationID, "project": project, "invocation": payload.InvocationRef, "lease": payload.LeaseRef, "target": gittransfer.Digest([]byte(payload.LeaseRef)), "head": head})
	if err != nil {
		return serializableTransactionError(err, errs.ErrUnavailable)
	}
	if tag.RowsAffected() != 1 {
		return errs.ErrForbidden
	}
	return nil
}
