package platform

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	platformrepo "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/jackc/pgx/v5"
)

// fileLimitsOperation isolates installation limits from scanner changes even when the caller reuses its key.
// fileLimitsOperation отделяет лимиты установки от настроек сканера даже при совпадении ключа запроса.
const fileLimitsOperation = "SET_FILE_LIMITS"

// queryFileLimitsRead reads the administrator's version without blocking file admission.
// queryFileLimitsRead читает видимую администратору версию без блокировки допуска файлов.
//
//go:embed sql/file_limits_read.sql
var queryFileLimitsRead string

// queryFileLimitsAdmission holds the active limits through the caller's admission transaction.
// queryFileLimitsAdmission удерживает действующие пределы до конца транзакции допуска.
//
//go:embed sql/file_limits_admission.sql
var queryFileLimitsAdmission string

// queryFileLimitsChangeLock serializes updates with other changes and ongoing file admissions.
// queryFileLimitsChangeLock упорядочивает изменения относительно друг друга и текущего допуска файлов.
//
//go:embed sql/file_limits_change_lock.sql
var queryFileLimitsChangeLock string

// queryFileLimitsUpdate advances the administrator's expected version for an actual change.
// queryFileLimitsUpdate продвигает ожидаемую администратором версию при действительном изменении.
//
//go:embed sql/file_limits_update.sql
var queryFileLimitsUpdate string

// validFileLimits enforces both transport ceilings without permitting inheritance at installation level.
// validFileLimits проверяет оба транспортных предела и запрещает наследование на уровне установки.
func validFileLimits(limits entity.FileLimits) bool {
	return limits.FileSizeLimitMib >= 1 && limits.FileSizeLimitMib <= int32(platformrepo.MaximumArtifactBytes>>20) &&
		limits.DeliverySizeLimitMib >= 1 && limits.DeliverySizeLimitMib <= int32(runtimecontract.MaximumSessionDeliveryAttachmentBytes>>20)
}

// scanFileLimits treats missing or invalid installation state as unavailable on every path.
// scanFileLimits считает отсутствие или повреждение настроек установки отказом на всех путях чтения.
func scanFileLimits(row pgx.Row) (entity.FileLimits, error) {
	var limits entity.FileLimits
	if row.Scan(&limits.FileSizeLimitMib, &limits.DeliverySizeLimitMib, &limits.Version) != nil ||
		!validFileLimits(limits) || limits.Version < 1 {
		return entity.FileLimits{}, errs.ErrUnavailable
	}
	return limits, nil
}

// readFileLimits returns an authorized administration snapshot independently of optional scanning.
// readFileLimits возвращает снимок для допущенного администратора независимо от наличия сканера.
func readFileLimits(ctx context.Context, runner queryRunner) (entity.FileLimits, error) {
	return scanFileLimits(runner.QueryRow(ctx, queryFileLimitsRead))
}

// lockFileLimits prevents a reduction from racing a new admission under the old version.
// lockFileLimits не позволяет снизить пределы одновременно с допуском файла по прежней версии.
func lockFileLimits(ctx context.Context, tx pgx.Tx) (entity.FileLimits, error) {
	return scanFileLimits(tx.QueryRow(ctx, queryFileLimitsAdmission))
}

// enforceUploadSize checks new uploads before storage and again at commit without blocking authorized receipt replay.
// enforceUploadSize проверяет новые загрузки до записи и при фиксации, сохраняя разрешённый повтор квитанции.
func enforceUploadSize(ctx context.Context, tx pgx.Tx, size int64) error {
	limits, err := lockFileLimits(ctx, tx)
	if err != nil {
		return err
	}
	if exceedsFileLimit(size, limits.FileSizeLimitMib, 0) {
		return errs.ErrFileSizeLimitExceeded
	}
	return nil
}

// SetFileLimits rechecks installation administrator access after locking and before commit. Admission
// reads PostgreSQL directly, so the receipt and audit row are committed without a notification event.
// SetFileLimits проверяет полномочия администратора после ожидания блокировки и перед фиксацией.
// Допуск читает PostgreSQL напрямую, поэтому квитанция и аудит сохраняются без события оповещения.
func (repository *Repository) SetFileLimits(ctx context.Context, principal value.Principal, mutation value.Mutation, limits entity.FileLimits) (entity.FileLimits, error) {
	if principal.CallerWorkload != "control-api-gateway" || principal.Permission != "platform.command.artifact-scanning.set" {
		return entity.FileLimits{}, errs.ErrForbidden
	}
	current, err := repository.resolveScope(ctx, principal)
	if err != nil {
		return entity.FileLimits{}, err
	}
	tx, err := repository.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return entity.FileLimits{}, errs.ErrUnavailable
	}
	defer func() { _ = tx.Rollback(ctx) }()
	first, err := repository.maintenanceAuthority(ctx, tx, current)
	if err != nil {
		return entity.FileLimits{}, err
	}
	if mutation.ExpectedVersion == nil || !validFileLimits(limits) {
		return entity.FileLimits{}, errs.ErrInvalid
	}
	limits.Version = *mutation.ExpectedVersion
	mutation.Operation = fileLimitsOperation
	mutation.IntentDigest = jsonValueDigest(limits)
	if mutation.Validate() != nil {
		return entity.FileLimits{}, errs.ErrInvalid
	}
	locked, err := scanFileLimits(tx.QueryRow(ctx, queryFileLimitsChangeLock))
	if err != nil {
		return entity.FileLimits{}, err
	}
	deadline, err := repository.maintenanceAuthority(ctx, tx, current)
	if err != nil {
		return entity.FileLimits{}, err
	}
	result, err := applyFileLimits(ctx, tx, current, mutation, locked, limits)
	if err != nil {
		return entity.FileLimits{}, err
	}
	if accessDeadlineExpired(earlierAccessDeadline(first, deadline)) {
		return entity.FileLimits{}, errs.ErrForbidden
	}
	if err := tx.Commit(ctx); err != nil {
		return entity.FileLimits{}, errs.ErrUnavailable
	}
	return result, nil
}

// applyFileLimits uses the singleton lock to serialize receipt lookup, conditional update and audit.
// A matching prior request returns its recorded response even after a later version was committed.
// applyFileLimits под блокировкой единственной строки проверяет квитанцию, меняет настройки и пишет аудит.
// Повтор возвращает исходный ответ даже после сохранения более поздней версии.
func applyFileLimits(ctx context.Context, tx pgx.Tx, current scope, mutation value.Mutation, locked, limits entity.FileLimits) (entity.FileLimits, error) {
	var digest string
	var raw []byte
	err := tx.QueryRow(ctx, queryCommandsExecuteSelectIdempotencyReceiptsOrganizationIdActorIdOperation,
		current.organizationID, current.actorID, fileLimitsOperation, mutation.IdempotencyKey).Scan(&digest, &raw)
	if err == nil {
		if digest != mutation.IntentDigest {
			return entity.FileLimits{}, errs.ErrIdempotencyReuse
		}
		var result entity.FileLimits
		if json.Unmarshal(raw, &result) != nil || result.FileSizeLimitMib != limits.FileSizeLimitMib ||
			result.DeliverySizeLimitMib != limits.DeliverySizeLimitMib || result.Version > locked.Version ||
			(result.Version != limits.Version && result.Version != limits.Version+1) {
			return entity.FileLimits{}, errs.ErrConflict
		}
		return result, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return entity.FileLimits{}, errs.ErrUnavailable
	}
	if locked.Version != limits.Version {
		return entity.FileLimits{}, errs.ErrVersionMismatch
	}
	result := locked
	if limits != locked {
		result, err = scanFileLimits(tx.QueryRow(ctx, queryFileLimitsUpdate,
			limits.Version, limits.FileSizeLimitMib, limits.DeliverySizeLimitMib))
		if err != nil {
			return entity.FileLimits{}, err
		}
	}
	audit, err := newRef("aud")
	if err != nil {
		return entity.FileLimits{}, errs.ErrUnavailable
	}
	if _, err := tx.Exec(ctx, queryCommandsExecuteInsertAuditEventsRefProjectIdAction, audit, current.organizationID, nil,
		current.actorID, fileLimitsOperation, "ORGANIZATION", current.organizationRef, "i18n:"+fileLimitsOperation, current.correlationRef); err != nil {
		return entity.FileLimits{}, errs.ErrUnavailable
	}
	payload, err := json.Marshal(result)
	if err != nil {
		return entity.FileLimits{}, errs.ErrConflict
	}
	if _, err := tx.Exec(ctx, queryCommandsExecuteInsertIdempotencyReceiptsOrganizationIdOperationIntentDigest,
		current.organizationID, current.actorID, fileLimitsOperation, mutation.IdempotencyKey, mutation.IntentDigest, fileLimitsOperation, payload); err != nil {
		return entity.FileLimits{}, errs.ErrUnavailable
	}
	return result, nil
}
