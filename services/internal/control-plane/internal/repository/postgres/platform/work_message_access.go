package platform

import (
	"context"
	_ "embed"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/jackc/pgx/v5"
)

// workMessageAuthorizeNative filters an exact native batch on the current session writer and
// each original author's current access without returning any content.
// workMessageAuthorizeNative проверяет владельца аренды и текущие права авторов по native ID.
// Запрос не возвращает содержимое.
//
//go:embed sql/work_message_authorize_native.sql
var workMessageAuthorizeNative string

// AuthorizeSessionDeliveries rechecks every native ID before the runner can send a model request
// or wake a checkpointed inbox. It validates file pins without reopening object bytes or mutating
// the delivery ledger. Any missing or revoked member rejects the batch.
// AuthorizeSessionDeliveries проверяет все native ID перед модельным запросом или возобновлением
// inbox. Сверяет версии файлов без чтения байтов и изменения журнала. Отказ по одному ID закрывает пакет.
func (repository *Repository) AuthorizeSessionDeliveries(ctx context.Context, principal value.Principal, input command.LeaseInput, purpose string, nativeIDs []string) error {
	if principal.CallerWorkload != "runtime-controller" || principal.Permission != "platform.runtime.session-deliveries.authorize" {
		return errs.ErrForbidden
	}
	if (purpose != "MODEL" && purpose != "RESUME") || !validWorkMessageNativeIDs(nativeIDs) {
		return errs.ErrInvalid
	}
	return repository.checkDeliveryLease(ctx, principal, input, func(ctx context.Context, tx pgx.Tx, current scope, lease deliveryLease) error {
		return repository.checkDeliveryBatch(ctx, tx, current, lease, purpose, nativeIDs)
	})
}

// checkDeliveryLease retries only a failed lease lock after an acknowledged rollback. The five-second
// budget covers all snapshots. The callback and commit execute at most once, including stream audit.
// checkDeliveryLease повторяет только неудачную блокировку аренды после подтверждённого отката.
// Пять секунд выделено на все снимки. Проверка и фиксация, включая аудит потока, выполняются однократно.
func (repository *Repository) checkDeliveryLease(ctx context.Context, principal value.Principal, input command.LeaseInput, check func(context.Context, pgx.Tx, scope, deliveryLease) error) error {
	_, err := retryAssistantLockedRead(ctx, func(ctx context.Context) (struct{}, error) {
		current, tx, err := repository.beginScopedTransaction(ctx, principal, pgx.TxOptions{IsoLevel: pgx.RepeatableRead})
		if err != nil {
			return struct{}{}, err
		}
		lease, err := repository.resolveDeliveryLease(ctx, tx, current, input)
		if err != nil {
			cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
			defer cancel()
			if tx.Rollback(cleanup) != nil {
				return struct{}{}, errs.ErrUnavailable
			}
			return struct{}{}, err
		}
		defer rollbackWorkMessageTx(ctx, tx)
		if err := check(ctx, tx, current, lease); err != nil {
			if errors.Is(err, errSerializableTransactionRetry) {
				return struct{}{}, errs.ErrUnavailable
			}
			return struct{}{}, err
		}
		if tx.Commit(ctx) != nil {
			return struct{}{}, errs.ErrUnavailable
		}
		return struct{}{}, nil
	})
	return err
}

// checkDeliveryBatch revalidates the native IDs and every pinned attachment in one owner snapshot.
// checkDeliveryBatch заново сверяет идентификаторы сообщений и все закреплённые вложения на одном снимке владельца.
func (repository *Repository) checkDeliveryBatch(ctx context.Context, tx pgx.Tx, current scope, lease deliveryLease, purpose string, nativeIDs []string) error {
	rows, err := tx.Query(ctx, workMessageAuthorizeNative, pgx.StrictNamedArgs{
		"organization_id": current.organizationID, "session_id": lease.sessionID, "lease_id": lease.leaseID,
		"purpose": purpose, "native_ids": nativeIDs,
	})
	if err != nil {
		return errs.ErrUnavailable
	}
	var attachments []workMessageAttachmentSet
	count := 0
	for rows.Next() {
		var nativeID string
		var set workMessageAttachmentSet
		if err := rows.Scan(&nativeID, &set.id, &set.actorID, &set.projectID); err != nil {
			rows.Close()
			return errs.ErrUnavailable
		}
		count++
		if set.id != "" {
			attachments = append(attachments, set)
		}
	}
	rows.Close()
	if rows.Err() != nil {
		return errs.ErrUnavailable
	}
	if count != len(nativeIDs) {
		return errs.ErrForbidden
	}
	for _, set := range attachments {
		agentID, reason, err := resolveWorkMessageAttachmentAgent(ctx, tx, current.organizationID, set.projectID, lease.sessionID, "", lease.leaseID)
		if err != nil {
			return err
		}
		if reason != "" {
			return errs.ErrForbidden
		}
		if _, reason, err := repository.loadWorkMessageAttachmentPins(ctx, tx, current.organizationID, agentID, set); err != nil {
			return err
		} else if reason != "" {
			return errs.ErrForbidden
		}
	}
	return nil
}

// validWorkMessageNativeIDs admits only distinct stable IDs from the work delivery namespace.
// validWorkMessageNativeIDs допускает только уникальные устойчивые ID из журнала сообщений.
func validWorkMessageNativeIDs(ids []string) bool {
	if len(ids) == 0 || len(ids) > 64 {
		return false
	}
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		digest, ok := strings.CutPrefix(id, "msg_")
		if !ok || len(digest) != 64 || strings.ToLower(digest) != digest || seen[id] {
			return false
		}
		if _, err := hex.DecodeString(digest); err != nil {
			return false
		}
		seen[id] = true
	}
	return true
}
