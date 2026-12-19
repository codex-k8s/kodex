package platform

import (
	"context"
	_ "embed"
	"errors"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	platformrepo "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/jackc/pgx/v5"
)

// workMessageTransferClaim locks the exact nonterminal recipient and identifies checkpoint recovery.
// workMessageTransferClaim блокирует точного незавершённого адресата и определяет восстановление из снимка.
//
//go:embed sql/work_message_transfer_claim.sql
var workMessageTransferClaim string

// OpenSessionDeliveryArtifact admits only the stream operation, never an ordinary execution artifact
// grant. The storage reader outlives the short owner transaction. Completion resolves the same
// claim and object pin again, including loss of sender or recipient access during the stream.
// OpenSessionDeliveryArtifact принимает только потоковую операцию без обычного допуска к файлам
// исполнения. Поток живёт дольше короткой транзакции. Перед завершением заново проверяются права
// автора и получателя, точная квитанция и закреплённая версия объекта.
func (repository *Repository) OpenSessionDeliveryArtifact(ctx context.Context, principal value.Principal, input command.LeaseInput, binding runtimecontract.SessionDeliveryArtifactBinding) (platformrepo.DeliveryArtifactTransfer, error) {
	var transfer platformrepo.DeliveryArtifactTransfer
	if principal.CallerWorkload != "runtime-controller" || principal.Permission != "platform.runtime.execution.artifact.stream" {
		return transfer, errs.ErrForbidden
	}
	if !binding.Valid() || input.LeaseRef == "" || input.Fence == "" || input.Generation < 1 {
		return transfer, errs.ErrInvalid
	}
	file, err := repository.authorizeDeliveryTransfer(ctx, principal, input, binding, nil)
	if err != nil {
		return transfer, err
	}
	download, err := repository.openDeliveryFile(ctx, file)
	if err != nil {
		return transfer, err
	}
	transfer.ArtifactDownload = download
	transfer.Confirm = func(ctx context.Context) error {
		_, err := repository.authorizeDeliveryTransfer(ctx, principal, input, binding, &file)
		return err
	}
	return transfer, nil
}

// authorizeDeliveryTransfer holds the writer and delivery locks only through the pin check.
// A recovery needs both model and resume permission. Only completion with the original pin records a successful read.
// authorizeDeliveryTransfer удерживает блокировки исполнителя и доставки только на время проверки.
// Для восстановления нужны допуски модели и возобновления. Чтение фиксируется только после сверки исходной ревизии в конце потока.
func (repository *Repository) authorizeDeliveryTransfer(ctx context.Context, principal value.Principal, input command.LeaseInput, binding runtimecontract.SessionDeliveryArtifactBinding, completed *workMessageAttachmentFile) (workMessageAttachmentFile, error) {
	var file workMessageAttachmentFile
	err := repository.checkDeliveryLease(ctx, principal, input, func(ctx context.Context, tx pgx.Tx, current scope, lease deliveryLease) error {
		var err error
		file, err = repository.checkDeliveryTransfer(ctx, tx, current, lease, input.Generation, binding, completed)
		return err
	})
	if err != nil {
		return workMessageAttachmentFile{}, err
	}
	return file, nil
}

// checkDeliveryTransfer resolves a single exact claim and audits completion in the same locked snapshot.
// checkDeliveryTransfer разрешает точную квитанцию и фиксирует завершение в том же заблокированном снимке.
func (repository *Repository) checkDeliveryTransfer(ctx context.Context, tx pgx.Tx, current scope, lease deliveryLease, generation int64, binding runtimecontract.SessionDeliveryArtifactBinding, completed *workMessageAttachmentFile) (workMessageAttachmentFile, error) {
	var zero workMessageAttachmentFile
	var recoverInbox bool
	err := tx.QueryRow(ctx, workMessageTransferClaim, pgx.StrictNamedArgs{
		"organization_id": current.organizationID, "session_id": lease.sessionID, "lease_id": lease.leaseID, "generation": generation,
		"delivery_ref": binding.DeliveryRef, "claim_token": binding.ClaimToken, "native_id": binding.NativeID,
	}).Scan(&recoverInbox)
	if errors.Is(err, pgx.ErrNoRows) {
		return zero, errs.ErrForbidden
	}
	if err != nil {
		return zero, errs.ErrUnavailable
	}
	purposes := []string{"MODEL"}
	if recoverInbox {
		purposes = append(purposes, "RESUME")
	}
	var set workMessageAttachmentSet
	for _, purpose := range purposes {
		var id string
		err = tx.QueryRow(ctx, workMessageAuthorizeNative, pgx.StrictNamedArgs{
			"organization_id": current.organizationID, "session_id": lease.sessionID, "lease_id": lease.leaseID, "purpose": purpose, "native_ids": []string{binding.NativeID},
		}).Scan(&id, &set.id, &set.actorID, &set.projectID)
		if errors.Is(err, pgx.ErrNoRows) {
			return zero, errs.ErrForbidden
		}
		if err != nil {
			return zero, errs.ErrUnavailable
		}
		if id != binding.NativeID || set.id == "" {
			return zero, errs.ErrForbidden
		}
	}
	agentID, reason, err := resolveWorkMessageAttachmentAgent(ctx, tx, current.organizationID, set.projectID, lease.sessionID, "", lease.leaseID)
	if err != nil {
		return zero, err
	}
	if reason != "" {
		return zero, errs.ErrForbidden
	}
	files, reason, err := repository.loadWorkMessageAttachmentPins(ctx, tx, current.organizationID, agentID, set)
	if err != nil {
		return zero, err
	}
	if reason != "" {
		return zero, errs.ErrForbidden
	}
	for _, file := range files {
		if file.SessionDeliveryAttachment != binding.Attachment {
			continue
		}
		if completed != nil {
			if file != *completed {
				return zero, errs.ErrConflict
			}
			auditRef, err := newRef("aud")
			if err != nil {
				return zero, errs.ErrUnavailable
			}
			tag, err := tx.Exec(ctx, workMessageAttachmentAudit, pgx.StrictNamedArgs{
				"audit_ref": auditRef, "actor_id": set.actorID, "artifact_ref": file.Ref, "organization_id": current.organizationID,
				"lease_id": lease.leaseID, "correlation": current.correlationRef,
			})
			if err != nil || tag.RowsAffected() != 1 {
				return zero, errs.ErrUnavailable
			}
		}
		return file, nil
	}
	return zero, errs.ErrForbidden
}

// openDeliveryFile validates object storage metadata against the selected immutable version
// and leaves bounded body verification and EOF to the shared stream sender.
// openDeliveryFile сверяет метаданные объекта с закреплённой ревизией. Ограничение потока,
// проверку тела и конца файла выполняет общий отправитель.
func (repository *Repository) openDeliveryFile(ctx context.Context, file workMessageAttachmentFile) (platformrepo.ArtifactDownload, error) {
	var download platformrepo.ArtifactDownload
	object, err := repository.objects.Get(ctx, file.key, file.version)
	if err != nil {
		return download, mapObjectStorageError(err)
	}
	if object.Digest != "sha256:"+file.SHA256 || object.SizeBytes != file.SizeBytes ||
		file.version != "" && object.VersionID != file.version || file.etag != "" && object.ETag != file.etag {
		_ = object.Body.Close()
		return download, errs.ErrUnavailable
	}
	download.Reader = object.Body
	download.Artifact = entity.Artifact{
		Ref: file.Ref, ProjectRef: file.projectRef, FileName: file.Name, MediaType: file.MediaType, Digest: object.Digest,
		SizeBytes: file.SizeBytes, Revision: file.Revision, Version: file.artifactVersion, Source: file.source,
		CreatedAt: file.createdAt, ScanState: file.scanState, PreviewState: file.previewState,
	}
	return download, nil
}
