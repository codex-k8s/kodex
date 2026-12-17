package platform

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"errors"
	"strings"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	promptservice "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/prompt"
	"github.com/jackc/pgx/v5"
)

// queryTaskMessageSources locks only original bindings with no managed override or session in progress.
// queryTaskMessageSources блокирует только исходные привязки без внешнего шаблона и действующей сессии.
//
//go:embed sql/repository_bootstrap_task_message_sources.sql
var queryTaskMessageSources string

// queryTaskMessageAudit links the installation identity to the new revision without recording content.
// queryTaskMessageAudit связывает системного субъекта с новой версией без сохранения текста в аудите.
//
//go:embed sql/repository_bootstrap_task_message_audit.sql
var queryTaskMessageAudit string

// taskMessageSource identifies an untouched initial assignment and two independently resolved actors.
// taskMessageSource задаёт неизменённое первое назначение и двух независимо проверенных субъектов.
type taskMessageSource struct {
	organizationID, organizationRef, projectRef, projectID, agentID, agentRef string
	version                                                                   int64
	authorRef, installerID, revisionRef, content, digest                      string
}

// reconcileTaskMessages only upgrades automatically assigned initial instructions. Later publications,
// draft edits, managed templates and session pins remain owned by their ordinary approval paths.
// The serializable installation transaction owns the binding, audit, event and commit together.
// reconcileTaskMessages переносит только автоматически назначенные начальные инструкции. Публикации,
// правки черновиков, управляемые шаблоны и привязки сессий остаются на штатном пути согласования.
// Сериализуемая транзакция установки фиксирует привязку, аудит и событие вместе.
func (repository *Repository) reconcileTaskMessages(ctx context.Context, tx pgx.Tx) error {
	rows, err := tx.Query(ctx, queryTaskMessageSources)
	if err != nil {
		return bootstrapFailure("lock initial instruction bindings", err)
	}
	sources, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (taskMessageSource, error) {
		var source taskMessageSource
		err := row.Scan(&source.organizationID, &source.organizationRef, &source.projectRef, &source.projectID, &source.agentID,
			&source.agentRef, &source.version, &source.authorRef, &source.installerID, &source.revisionRef, &source.content, &source.digest)
		return source, err
	})
	if err != nil {
		return bootstrapFailure("read initial instruction bindings", err)
	}
	for _, source := range sources {
		digest := sha256.Sum256([]byte(source.content))
		if hex.EncodeToString(digest[:]) != source.digest {
			continue
		}
		next, ok := promptservice.UpgradeTaskMessage(source.content)
		if !ok || len(strings.TrimSpace(strings.ReplaceAll(next, "{{task_message}}", ""))) < 20 {
			continue
		}
		if err := repository.checkTaskMessageContext(ctx, tx, source, next); err != nil {
			if errors.Is(err, errs.ErrNotFound) || errors.Is(err, errs.ErrForbidden) || errors.Is(err, errs.ErrInvalid) || errors.Is(err, errs.ErrConflict) {
				continue
			}
			return bootstrapFailure("validate initial instruction context", err)
		}
		if err := repository.bindTaskMessage(ctx, tx, source, next); err != nil {
			return bootstrapFailure("bind initial task message", err)
		}
	}
	return nil
}

// checkTaskMessageContext checks the original creator's current management and preview rights.
// This read-only scope grants no command token or authorship of the installation revision.
// checkTaskMessageContext сверяет действующие права создателя на управление и просмотр.
// Этот контекст чтения не выдаёт токен команды и не приписывает человеку системную версию.
func (repository *Repository) checkTaskMessageContext(ctx context.Context, tx pgx.Tx, source taskMessageSource, next string) error {
	var author scope
	err := tx.QueryRow(ctx, queryRepositoryResolvescopeSelectMembershipsOrganizationIdSubjectIdActive, source.authorRef, source.organizationRef).
		Scan(&author.organizationID, &author.organizationRef, &author.actorID, &author.actorRef, &author.actorName, &author.role)
	if errors.Is(err, pgx.ErrNoRows) {
		return errs.ErrNotFound
	}
	if err != nil {
		return err
	}
	permission, target, err := repository.resolveCommandTarget(ctx, tx, author, "agent.manage", "AGENT", source.agentRef, source.projectRef)
	if err != nil {
		return err
	}
	if author.organizationID != source.organizationID || target.projectID != source.projectID {
		return errs.ErrForbidden
	}
	if err := repository.requireAccess(ctx, tx, author, permission, target); err != nil {
		return err
	}
	return repository.validateAgentPromptContextTx(ctx, tx, author, source.agentRef, next, false)
}

// bindTaskMessage appends a child of the locked original version. Advancing the binding prevents
// repeated installation, even when a later rollback explicitly restores the old source.
// bindTaskMessage создаёт дочернюю версию заблокированного оригинала. Переход привязки исключает
// повторный перенос, даже если позже вручную восстановят прежний текст.
func (repository *Repository) bindTaskMessage(ctx context.Context, tx pgx.Tx, source taskMessageSource, next string) error {
	ref, err := newRef("ins")
	if err != nil {
		return err
	}
	digest := sha256.Sum256([]byte(next))
	if _, err := tx.Exec(ctx, queryCommandsChangeinstructionsInsertRollbackVersion, ref, source.organizationID, source.agentID, 2,
		next, hex.EncodeToString(digest[:]), source.revisionRef, source.installerID); err != nil {
		return err
	}
	if _, _, err := assignInstructionBinding(ctx, tx, source.organizationID, source.agentID, ref); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, queryCommandsChangeinstructionsUpdateAgentsVersionUpdatedAt, source.agentID); err != nil {
		return err
	}
	auditRef, err := newRef("aud")
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, queryTaskMessageAudit, pgx.StrictNamedArgs{
		"audit_ref": auditRef, "organization_id": source.organizationID, "project_id": source.projectID,
		"actor_id": source.installerID, "agent_ref": source.agentRef, "revision_ref": ref,
	}); err != nil {
		return err
	}
	current := scope{organizationID: source.organizationID, organizationRef: source.organizationRef, actorID: source.installerID, correlationRef: ref}
	return repository.emitPlatformEventSnapshot(ctx, tx, current, "INSTRUCTIONS_PUBLISHED", source.projectRef, source.agentRef,
		"i18n:AGENT_INSTRUCTIONS_UPDATED", source.version+1, "")
}
