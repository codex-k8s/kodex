package platform

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"errors"
	"io"
	"mime"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	platformrepo "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/jackc/pgx/v5"
)

const (
	// workMessageMaximumAttachments retains a bounded private callback even after JSON encoding.
	// workMessageMaximumAttachments ограничивает размер закрытого callback после кодирования JSON.
	workMessageMaximumAttachments = 8
	// workMessageMaximumAttachmentBytes bounds the total UTF-8 bytes before native serialization.
	// workMessageMaximumAttachmentBytes ограничивает общий UTF-8 размер до native сериализации.
	workMessageMaximumAttachmentBytes = 64 << 10
	// workMessageAttachmentAccessDenied identifies a current sender, capability or VFS denial.
	// workMessageAttachmentAccessDenied означает отсутствие права автора, возможности или VFS-доступа.
	workMessageAttachmentAccessDenied = "ATTACHMENT_ACCESS_DENIED"
	// workMessageAttachmentSessionUnavailable identifies an absent eligible active owner lease.
	// workMessageAttachmentSessionUnavailable означает отсутствие подходящей действующей аренды.
	workMessageAttachmentSessionUnavailable = "ATTACHMENT_SESSION_UNAVAILABLE"
	// workMessageAttachmentFormatUnsupported identifies unsupported MIME, size or UTF-8 encoding.
	// workMessageAttachmentFormatUnsupported означает неподдерживаемый MIME, размер или кодировку.
	workMessageAttachmentFormatUnsupported = "ATTACHMENT_FORMAT_UNSUPPORTED"
)

// workMessageAttachmentAgent verifies file capability against current agent and pinned lease.
// workMessageAttachmentAgent сверяет право на файлы у текущего сотрудника и точной аренды.
//
//go:embed sql/work_message_attachment_agent.sql
var workMessageAttachmentAgent string

// workMessageAttachmentIdleAgent reads the exact current agent before the next runtime is pinned.
// workMessageAttachmentIdleAgent читает точного текущего сотрудника до закрепления новой среды.
//
//go:embed sql/work_message_attachment_idle_agent.sql
var workMessageAttachmentIdleAgent string

// workMessageAttachmentFiles selects only exact authorized revisions and checked object pins.
// workMessageAttachmentFiles выбирает точные доступные ревизии и сверенные ссылки на байты.
//
//go:embed sql/work_message_attachment_files.sql
var workMessageAttachmentFiles string

// workMessageAttachmentSetCount reads the expected item count before recipient filtering.
// workMessageAttachmentSetCount читает ожидаемое количество до отбора по адресату.
//
//go:embed sql/work_message_attachment_set_count.sql
var workMessageAttachmentSetCount string

// workMessageAttachmentAudit writes a safe byte-read receipt scoped to the current lease.
// workMessageAttachmentAudit записывает безопасную квитанцию чтения для точной аренды.
//
//go:embed sql/work_message_attachment_audit.sql
var workMessageAttachmentAudit string

// workMessageAttachmentDeny preserves uncertain previous delivery after a permission change.
// workMessageAttachmentDeny сохраняет неопределённый исход предыдущей выдачи после отзыва прав.
//
//go:embed sql/work_message_attachment_deny.sql
var workMessageAttachmentDeny string

// workMessageAttachmentSet keeps the trusted tenant project, sender and immutable set together.
// workMessageAttachmentSet связывает проверенные проект, автора и неизменяемый набор.
type workMessageAttachmentSet struct {
	id, projectID, actorID string
	count                  int64
}

// workMessageAttachmentFile carries verified metadata and private object identifiers until the
// owner has checked the actor, recipient and aggregate file budget.
// workMessageAttachmentFile хранит метаданные и закрытые идентификаторы до проверки автора,
// адресата и суммарного объёма файлов.
type workMessageAttachmentFile struct {
	runtimecontract.SessionDeliveryAttachment
	key, version, etag string
}

// PreflightWorkMessageAttachments returns per-recipient eligibility without admitting a message
// or modifying a lease. An absent set requests capability checks only.
// PreflightWorkMessageAttachments проверяет доступность получателей без приёма сообщения
// или изменения аренды. Пустая ссылка проверяет только права и возможность сессии.
func (repository *Repository) PreflightWorkMessageAttachments(ctx context.Context, principal value.Principal, mutation value.Mutation, input platformrepo.WorkMessageInput) (entity.WorkMessageAttachmentPreflight, error) {
	var result entity.WorkMessageAttachmentPreflight
	input, err := validateWorkMessageInput(mutation, input, true)
	if err != nil {
		return result, err
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	current, tx, err := repository.beginScopedTransaction(ctx, principal, pgx.TxOptions{IsoLevel: pgx.RepeatableRead})
	if err != nil {
		return result, err
	}
	defer rollbackWorkMessageTx(ctx, tx)
	work, err := readMessageWork(ctx, tx, current, input.RunRef)
	if err != nil {
		return result, err
	}
	set, reason, err := repository.resolveWorkMessageAttachmentSet(ctx, tx, current, work, input.AttachmentSetRef)
	if err != nil {
		return result, err
	}
	result.Reason = reason
	if reason == "" {
		recipients, err := repository.admitWorkMessageTargets(ctx, tx, current, work, input, &set, false)
		if err != nil {
			return result, err
		}
		result.Recipients = make([]entity.WorkMessageRecipient, 0, len(recipients))
		for _, recipient := range recipients {
			result.Recipients = append(result.Recipients, entity.WorkMessageRecipient{
				SessionRef: recipient.sessionRef, Title: recipient.title, State: recipient.state, Reason: recipient.reason,
			})
		}
	}
	if tx.Commit(ctx) != nil {
		return entity.WorkMessageAttachmentPreflight{}, errs.ErrUnavailable
	}
	return result, nil
}

// resolveWorkMessageAttachmentRecipient checks the current execution node or the exact idle
// recipient. A finished coordinator needs current artifact opt-in on both sides; a new lease
// rechecks the owner pins before transferring bytes.
// resolveWorkMessageAttachmentRecipient проверяет текущий узел или точного свободного адресата.
// Для завершившегося координатора нужен допуск автора и агента, а новая аренда сверяет pins.
func (repository *Repository) resolveWorkMessageAttachmentRecipient(ctx context.Context, tx pgx.Tx, current scope, projectID string, recipient workMessageAdmission) (string, string, error) {
	if coordinator := recipient.coordinator; coordinator.agentID != "" {
		if coordinator.projectID != projectID || !coordinator.artifactCapability {
			return "", workMessageAttachmentAccessDenied, nil
		}
		authority, err := repository.capabilityAuthority(ctx, tx, current, coordinator.launch.ProjectRef, coordinator.agentRef)
		if err != nil {
			return "", "", err
		}
		if !authority.platformAllowed(runtimecontract.ArtifactCapability) {
			return "", workMessageAttachmentAccessDenied, nil
		}
		return coordinator.agentID, "", nil
	}
	if !recipient.idleAttachmentAllowed {
		return resolveWorkMessageAttachmentAgent(ctx, tx, current.organizationID, projectID, recipient.sessionID, recipient.runRef, "")
	}
	var agentID string
	var allowed bool
	err := tx.QueryRow(ctx, workMessageAttachmentIdleAgent, pgx.StrictNamedArgs{
		"organization_id": current.organizationID, "project_id": projectID, "session_id": recipient.sessionID,
	}).Scan(&agentID, &allowed)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", workMessageAttachmentSessionUnavailable, nil
	}
	if err != nil {
		return "", "", errs.ErrUnavailable
	}
	if !allowed {
		return "", workMessageAttachmentAccessDenied, nil
	}
	return agentID, "", nil
}

// resolveWorkMessageAttachmentSet seals the exact project and finalized session-turn set
// without consulting any client-provided permission. Unsupported size is a common preflight refusal.
// resolveWorkMessageAttachmentSet разрешает точные проект и набор SESSION_TURN без доверия
// к полномочиям из запроса. Неподдерживаемый размер — общая причина отказа.
func (repository *Repository) resolveWorkMessageAttachmentSet(ctx context.Context, tx pgx.Tx, current scope, work entity.LogicalWork, setRef string) (workMessageAttachmentSet, string, error) {
	var output workMessageAttachmentSet
	project, err := repository.resolveAccessTarget(ctx, tx, current.organizationID, entity.AccessScope{ResourceKind: "PROJECT", ResourceRef: work.ProjectRef})
	if err != nil {
		return output, "", err
	}
	output.projectID, output.actorID = project.projectID, current.actorID
	if setRef == "" {
		return output, "", nil
	}
	set, err := repository.resolveFinalizedAttachmentSet(ctx, tx, current, project.projectID, setRef, "SESSION_TURN", false)
	if errors.Is(err, errs.ErrConflict) {
		return output, workMessageAttachmentAccessDenied, nil
	}
	if err != nil {
		return output, "", err
	}
	var itemCount int64
	err = tx.QueryRow(ctx, workMessageAttachmentSetCount, pgx.StrictNamedArgs{
		"attachment_set_id": set.ID, "organization_id": current.organizationID,
		"project_id": project.projectID, "actor_id": current.actorID,
	}).Scan(&itemCount)
	if errors.Is(err, pgx.ErrNoRows) {
		return output, workMessageAttachmentAccessDenied, nil
	}
	if err != nil || itemCount != set.ItemCount {
		return output, "", errs.ErrUnavailable
	}
	if set.ItemCount > workMessageMaximumAttachments || set.TotalSizeBytes > workMessageMaximumAttachmentBytes {
		return output, workMessageAttachmentFormatUnsupported, nil
	}
	output.id, output.count = set.ID, set.ItemCount
	return output, "", nil
}

// resolveWorkMessageAttachmentAgent applies current and pinned file capability to the actual
// agent node. In claim mode the selected lease ID has already been resolved under its fence.
// resolveWorkMessageAttachmentAgent проверяет текущее и закреплённое право точного узла.
// При claim идентификатор аренды получен по проверенной границе.
func resolveWorkMessageAttachmentAgent(ctx context.Context, tx pgx.Tx, organizationID, projectID, sessionID, runRef, leaseID string) (string, string, error) {
	var id string
	var allowed bool
	err := tx.QueryRow(ctx, workMessageAttachmentAgent, pgx.StrictNamedArgs{
		"organization_id": organizationID, "project_id": projectID, "session_id": sessionID,
		"run_ref": runRef, "lease_id": leaseID,
	}).Scan(&id, &allowed)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", workMessageAttachmentSessionUnavailable, nil
	}
	if err != nil {
		return "", "", errs.ErrUnavailable
	}
	if !allowed {
		return "", workMessageAttachmentAccessDenied, nil
	}
	return id, "", nil
}

// loadWorkMessageAttachmentPins selects only current actor-readable and agent-accessible
// immutable versions. A missing item rejects delivery of the entire message to this session.
// loadWorkMessageAttachmentPins выбирает доступные автору и участнику неизменяемые версии.
// Отсутствие хотя бы одного файла исключает доставку всего сообщения сессии.
func loadWorkMessageAttachmentPins(ctx context.Context, tx pgx.Tx, organizationID, agentID string, set workMessageAttachmentSet) ([]workMessageAttachmentFile, string, error) {
	if set.id == "" {
		return nil, "", nil
	}
	arguments := pgx.StrictNamedArgs{
		"attachment_set_id": set.id, "organization_id": organizationID,
		"project_id": set.projectID, "actor_id": set.actorID,
	}
	if set.count == 0 {
		err := tx.QueryRow(ctx, workMessageAttachmentSetCount, arguments).Scan(&set.count)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, workMessageAttachmentAccessDenied, nil
		}
		if err != nil {
			return nil, "", errs.ErrUnavailable
		}
	}
	if set.count <= 0 || set.count > workMessageMaximumAttachments {
		return nil, workMessageAttachmentFormatUnsupported, nil
	}
	arguments["agent_id"] = agentID
	rows, err := tx.Query(ctx, workMessageAttachmentFiles, arguments)
	if err != nil {
		return nil, "", errs.ErrUnavailable
	}
	defer rows.Close()
	files := make([]workMessageAttachmentFile, 0, set.count)
	var total int64
	for rows.Next() {
		var file workMessageAttachmentFile
		var digest string
		if rows.Scan(&file.Ref, &file.Name, &file.MediaType, &digest, &file.SizeBytes, &file.key, &file.version, &file.etag) != nil {
			return nil, "", errs.ErrUnavailable
		}
		normalized, _, err := mime.ParseMediaType(file.MediaType)
		total += file.SizeBytes
		if err != nil || normalized != "text/plain" && normalized != "text/markdown" ||
			file.SizeBytes <= 0 || total > workMessageMaximumAttachmentBytes || file.key == "" {
			return nil, workMessageAttachmentFormatUnsupported, nil
		}
		file.MediaType = normalized
		file.SHA256 = strings.TrimPrefix(digest, "sha256:")
		files = append(files, file)
	}
	if rows.Err() != nil {
		return nil, "", errs.ErrUnavailable
	}
	if int64(len(files)) != set.count {
		return nil, workMessageAttachmentAccessDenied, nil
	}
	return files, "", nil
}

// materializeWorkMessageAttachments reads and verifies the actual UTF-8 bytes of each
// previously authorized exact revision. It never uses an input URL or a current revision alias.
// materializeWorkMessageAttachments читает и сверяет реальные UTF-8 байты разрешённых
// ревизий. Не использует URL из запроса и ссылку на изменяемую текущую ревизию.
func (repository *Repository) materializeWorkMessageAttachments(ctx context.Context, files []workMessageAttachmentFile) ([]runtimecontract.SessionDeliveryAttachment, string, error) {
	result := make([]runtimecontract.SessionDeliveryAttachment, 0, len(files))
	for _, file := range files {
		object, err := repository.objects.Get(ctx, file.key, file.version)
		if err != nil {
			return nil, "", mapObjectStorageError(err)
		}
		if object.Digest != "sha256:"+file.SHA256 || object.SizeBytes != file.SizeBytes ||
			file.version != "" && file.version != object.VersionID || file.etag != "" && file.etag != object.ETag {
			_ = object.Body.Close()
			return nil, "", errs.ErrUnavailable
		}
		content, err := io.ReadAll(io.LimitReader(object.Body, file.SizeBytes+1))
		closeErr := object.Body.Close()
		digest := sha256.Sum256(content)
		if err != nil || closeErr != nil || int64(len(content)) != file.SizeBytes || hex.EncodeToString(digest[:]) != file.SHA256 {
			return nil, "", errs.ErrUnavailable
		}
		if !utf8.Valid(content) || strings.ContainsRune(string(content), '\x00') {
			return nil, workMessageAttachmentFormatUnsupported, nil
		}
		file.Content = content
		result = append(result, file.SessionDeliveryAttachment)
	}
	return result, "", nil
}
