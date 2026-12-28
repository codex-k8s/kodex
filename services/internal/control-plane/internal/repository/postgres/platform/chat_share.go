package platform

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"slices"
	"strings"
	"time"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/jackc/pgx/v5"
)

var (
	// chatShareScope gates list, direct reads and author access on the same live policy.
	// chatShareScope применяет общую проверку прав к списку, чтению и управлению.
	//
	//go:embed sql/chat_share_scope.sql
	chatShareScope string
	// chatShareMembers enumerates active eligible recipients in one project.
	// chatShareMembers перечисляет доступных получателей одного проекта.
	//
	//go:embed sql/chat_share_members.sql
	chatShareMembers string
	// chatShareHistory projects only user and assistant messages of the shared session.
	// chatShareHistory выдаёт только сообщения пользователя и сотрудника общей сессии.
	//
	//go:embed sql/chat_share_history.sql
	chatShareHistory string
	// chatShareReplace applies one conditional replacement and records its receipt.
	// chatShareReplace сохраняет аудиторию при совпадении версии вместе с квитанцией.
	//
	//go:embed sql/chat_share_replace.sql
	chatShareReplace string
)

// chatShareRecord keeps server-only identity and replay evidence out of the reader view.
// chatShareRecord отделяет внутренние идентификаторы и квитанцию от представления читателя.
type chatShareRecord struct {
	sessionID, projectID, authorID, key, digest string
	chat                                        entity.SharedChat
	share                                       entity.ChatShare
}

// selectChatShares checks the current reader and author within a consistent snapshot.
// selectChatShares проверяет читателя и автора в согласованном снимке.
func selectChatShares(ctx context.Context, tx pgx.Tx, current scope, owner, overview bool, ref, project, search, cursor string) ([]chatShareRecord, error) {
	if current.authorityProjectID != "" {
		return nil, errs.ErrForbidden
	}
	if len(cursor) > 96 || len(ref) > 96 || len(project) > 96 || len([]rune(search)) > 160 {
		return nil, errs.ErrInvalid
	}
	rows, err := tx.Query(ctx, chatShareScope, pgx.StrictNamedArgs{"actor_id": current.actorID, "organization_id": current.organizationID, "session_ref": ref, "owner": owner, "overview": overview, "project_ref": project, "search": strings.TrimSpace(search), "cursor": cursor})
	if err != nil {
		return nil, errs.ErrUnavailable
	}
	records, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (chatShareRecord, error) {
		var item chatShareRecord
		c, s := &item.chat, &item.share
		err := row.Scan(&item.sessionID, &item.projectID, &item.authorID, &c.SessionRef, &c.ProjectRef, &c.ProjectName, &c.Title, &c.Author, &c.Agent, &s.Version, &s.Audience, &s.Recipients, &item.key, &item.digest)
		return item, err
	})
	if err != nil {
		return nil, errs.ErrUnavailable
	}
	if (owner || ref != "") && (ref == "" || len(records) != 1) {
		return nil, errs.ErrNotFound
	}
	return records, nil
}

// ListSharedChats pages by immutable session reference after checking live eligibility.
// ListSharedChats разбивает список по ссылкам сессий после проверки актуальных прав.
func (repository *Repository) ListSharedChats(ctx context.Context, p value.Principal, search, cursor, projectRef string, overview bool) (entity.SharedChatPage, error) {
	var page entity.SharedChatPage
	ctx, cancel := context.WithTimeout(ctx, catalogQueryTimeout)
	defer cancel()
	current, tx, err := repository.beginChatRead(ctx, p, overview)
	if err != nil {
		return page, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	page.CanOverview, err = repository.chatOverviewAllowed(ctx, tx, current)
	if err != nil {
		return entity.SharedChatPage{}, err
	}
	if overview && !page.CanOverview {
		return entity.SharedChatPage{}, errs.ErrForbidden
	}
	items, err := selectChatShares(ctx, tx, current, false, overview, "", projectRef, search, cursor)
	if err != nil {
		return page, err
	}
	for i, item := range items {
		if i == 30 {
			page.NextCursor = items[i-1].chat.SessionRef
			break
		}
		page.Items = append(page.Items, item.chat)
	}
	if overview {
		if err := commitChatOverview(ctx, tx, current, nil, "ORGANIZATION", current.organizationRef); err != nil {
			return entity.SharedChatPage{}, err
		}
	}
	return page, nil
}

// ReadSharedChat reauthorizes each page and never subscribes the reader to execution events.
// ReadSharedChat проверяет каждую страницу без подписки на события исполнения.
func (repository *Repository) ReadSharedChat(ctx context.Context, p value.Principal, ref, cursor string, overview bool) (entity.SharedChatHistory, error) {
	var result entity.SharedChatHistory
	if ref == "" || len(cursor) > 96 {
		return result, errs.ErrInvalid
	}
	ctx, cancel := context.WithTimeout(ctx, catalogQueryTimeout)
	defer cancel()
	current, tx, err := repository.beginChatRead(ctx, p, overview)
	if err != nil {
		return result, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if overview {
		allowed, err := repository.chatOverviewAllowed(ctx, tx, current)
		if err != nil {
			return result, err
		}
		if !allowed {
			return result, errs.ErrForbidden
		}
	}
	items, err := selectChatShares(ctx, tx, current, false, overview, ref, "", "", "")
	if err != nil {
		return result, err
	}
	item := items[0]
	rows, err := tx.Query(ctx, chatShareHistory, pgx.StrictNamedArgs{
		"organization_id": current.organizationID, "session_id": item.sessionID, "session_ref": ref,
		"project_id": item.projectID, "author_id": item.authorID, "cursor": cursor,
		"agent_visible": item.chat.Agent != "",
	})
	if err != nil {
		return result, errs.ErrUnavailable
	}
	messages, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (entity.SharedChatMessage, error) {
		var m entity.SharedChatMessage
		var at time.Time
		err := row.Scan(&m.Ref, &m.Actor, &m.FromUser, &m.Text, &at)
		m.OccurredAt = at.UTC().Format(time.RFC3339Nano)
		return m, err
	})
	if err != nil {
		return result, errs.ErrUnavailable
	}
	result.Chat = item.chat
	if len(messages) > 30 {
		messages = messages[:30]
		result.NextCursor = messages[29].Ref
	}
	result.Items = messages
	if overview {
		if err := commitChatOverview(ctx, tx, current, &item.projectID, "SESSION", ref); err != nil {
			return entity.SharedChatHistory{}, err
		}
	}
	return result, nil
}

// authorShare resolves members only for the initiating user and hides departed subjects.
// authorShare возвращает участников только инициатору и исключает ушедших пользователей.
func authorShare(ctx context.Context, tx pgx.Tx, current scope, ref string) (chatShareRecord, error) {
	items, err := selectChatShares(ctx, tx, current, true, false, ref, "", "", "")
	if err != nil {
		return chatShareRecord{}, err
	}
	item := items[0]
	rows, err := tx.Query(ctx, chatShareMembers, pgx.StrictNamedArgs{"actor_id": current.actorID, "organization_id": current.organizationID, "project_id": item.projectID})
	if err != nil {
		return chatShareRecord{}, errs.ErrUnavailable
	}
	item.share.Members, err = pgx.CollectRows(rows, pgx.RowToStructByPos[entity.ChatAudienceMember])
	if err != nil {
		return chatShareRecord{}, errs.ErrUnavailable
	}
	item.share.Recipients = slices.DeleteFunc(item.share.Recipients, func(ref string) bool { return !item.hasMember(ref) })
	return item, nil
}

// hasMember matches a public reference against current project access.
// hasMember сверяет ссылку с действующим доступом к проекту.
func (item chatShareRecord) hasMember(ref string) bool {
	return slices.ContainsFunc(item.share.Members, func(member entity.ChatAudienceMember) bool { return member.Ref == ref })
}

// GetChatShare limits audience discovery to the active chat author.
// GetChatShare открывает состав аудитории только действующему автору чата.
func (repository *Repository) GetChatShare(ctx context.Context, p value.Principal, ref string) (entity.ChatShare, error) {
	ctx, cancel := context.WithTimeout(ctx, catalogQueryTimeout)
	defer cancel()
	current, tx, err := repository.beginScopedSnapshotRead(ctx, p)
	if err != nil {
		return entity.ChatShare{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	item, err := authorShare(ctx, tx, current, ref)
	return item.share, err
}

// ReplaceChatShare validates the complete audience before a versioned write with one audit entry.
// ReplaceChatShare проверяет всех получателей и вместе с новой версией записывает одно событие аудита.
func (repository *Repository) ReplaceChatShare(ctx context.Context, p value.Principal, ref string, m value.Mutation, audience string, recipients []string) (entity.ChatShare, error) {
	var empty entity.ChatShare
	if len(m.IdempotencyKey) < 8 || len(m.IdempotencyKey) > 128 || m.ExpectedVersion == nil || *m.ExpectedVersion < 1 || *m.ExpectedVersion >= 1<<53-1 ||
		(audience != "PRIVATE" && audience != "PROJECT" && audience != "MEMBERS") || len(recipients) > 500 || (audience == "MEMBERS") != (len(recipients) > 0) {
		return empty, errs.ErrInvalid
	}
	ctx, cancel := context.WithTimeout(ctx, catalogQueryTimeout)
	defer cancel()
	current, tx, err := repository.beginScopedTransaction(ctx, p, pgx.TxOptions{IsoLevel: pgx.RepeatableRead})
	if err != nil {
		return empty, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	item, err := authorShare(ctx, tx, current, ref)
	if err != nil {
		return empty, err
	}
	recipients = append([]string{}, recipients...)
	slices.Sort(recipients)
	sum := sha256.Sum256(asJSON(append([]string{audience}, recipients...)))
	digest := hex.EncodeToString(sum[:])
	if item.key == m.IdempotencyKey {
		if item.digest != digest || *m.ExpectedVersion != item.share.Version-1 {
			return empty, errs.ErrConflict
		}
		return item.share, nil
	}
	if *m.ExpectedVersion != item.share.Version {
		return empty, errs.ErrVersionMismatch
	}
	for i, recipient := range recipients {
		if (i > 0 && recipient == recipients[i-1]) || !item.hasMember(recipient) {
			return empty, errs.ErrInvalid
		}
	}
	err = tx.QueryRow(ctx, chatShareReplace, pgx.StrictNamedArgs{"organization_id": current.organizationID, "actor_id": current.actorID, "session_id": item.sessionID, "version": item.share.Version, "audience": audience, "recipients": recipients, "digest": digest, "key": m.IdempotencyKey}).Scan(&item.share.Version)
	if err != nil {
		return empty, chatPinWriteError(err)
	}
	auditSummary := map[string]string{
		"PRIVATE": "i18n:CHAT_SHARE_PRIVATE",
		"PROJECT": "i18n:CHAT_SHARE_PROJECT",
		"MEMBERS": "i18n:CHAT_SHARE_MEMBERS",
	}[audience]
	audit, err := newRef("aud")
	if err != nil {
		return empty, err
	}
	if _, err = tx.Exec(ctx, queryCommandsExecuteInsertAuditEventsRefProjectIdAction, audit, current.organizationID, item.projectID, current.actorID, "platform.command.chat-share.replace", "SESSION", ref, auditSummary, p.CorrelationRef); err != nil {
		return empty, errs.ErrUnavailable
	}
	if err = tx.Commit(ctx); err != nil {
		return empty, chatPinWriteError(err)
	}
	item.share.Audience = audience
	item.share.Recipients = recipients
	return item.share, nil
}
