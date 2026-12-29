package platform

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/jackc/pgx/v5"
)

// roomDigest binds idempotency to the complete caller intent, including audience version.
// roomDigest связывает повтор с полным запросом пользователя, включая версию состава.
func roomDigest(parts ...any) string {
	h := sha256.Sum256(asJSON(parts))
	return hex.EncodeToString(h[:])
}

// roomIDs normalizes empty lists to persisted arrays and rejects duplicate or malformed references.
// roomIDs сохраняет пустые списки массивами и отклоняет повторные или некорректные ссылки.
func roomIDs(refs []string) ([]string, error) {
	if len(refs) > 500 {
		return nil, errs.ErrInvalid
	}
	out := append([]string{}, refs...)
	slices.Sort(out)
	for i, ref := range out {
		if ref == "" || len(ref) > 96 || i > 0 && ref == out[i-1] {
			return nil, errs.ErrInvalid
		}
	}
	return out, nil
}

// roomWriteLock acquires the maintenance and per-actor retry guards before the room lock.
// roomWriteLock проверяет режим обслуживания и блокирует повтор автора до захвата беседы.
func roomWriteLock(ctx context.Context, tx pgx.Tx, current scope, key, operation, ref string) error {
	if current.authorityProjectID != "" || len(key) < 8 || len(key) > 128 {
		return errs.ErrInvalid
	}
	blocked, err := lockMaintenanceCommand(ctx, tx, command.LaunchRun)
	if err != nil {
		return err
	}
	if blocked {
		return errs.ErrInstallationMaintenance
	}
	if _, err := tx.Exec(ctx, queryCommandsExecuteLockIdempotencyScope, current.organizationID, current.actorID, operation, key); err != nil {
		return errs.ErrUnavailable
	}
	if ref != "" {
		var version int32
		err := tx.QueryRow(ctx, chatRoomLock, current.organizationID, ref, current.actorRef).Scan(&version)
		if errors.Is(err, pgx.ErrNoRows) {
			return errs.ErrNotFound
		}
		if err != nil {
			return chatPinWriteError(err)
		}
	}
	return nil
}

// roomAudience validates every invited identity within the creator's current project scope.
// roomAudience проверяет каждого адресата в текущей области проекта создателя.
func roomAudience(ctx context.Context, tx pgx.Tx, current scope, project string, users, agents []string, retained []entity.ChatRoomMember) ([]string, []string, error) {
	people, err := roomIDs(users)
	if err != nil {
		return nil, nil, err
	}
	staff, err := roomIDs(agents)
	if err != nil {
		return nil, nil, err
	}
	members, err := roomInvitees(ctx, tx, current, project)
	if err != nil {
		return nil, nil, err
	}
	for _, ref := range people {
		if !slices.ContainsFunc(members, func(member entity.ChatRoomMember) bool { return member.Ref == ref }) {
			return nil, nil, errs.ErrInvalid
		}
	}
	if len(staff) > 0 {
		var count int
		previous := make([]string, len(retained))
		for i, agent := range retained {
			previous[i] = agent.Ref
		}
		if err := tx.QueryRow(ctx, chatRoomAgents, current.organizationID, project, staff, current.actorID, previous).Scan(&count); err != nil {
			return nil, nil, errs.ErrUnavailable
		}
		if count != len(staff) {
			return nil, nil, errs.ErrInvalid
		}
	}
	return append([]string{current.actorRef}, people...), staff, nil
}

// commitRoom writes a metadata-only audit entry atomically with the room operation.
// commitRoom атомарно фиксирует операцию вместе с аудитом без текста беседы.
func commitRoom(ctx context.Context, tx pgx.Tx, current scope, rec roomRecord, action string) error {
	ref, err := newRef("aud")
	if err != nil {
		return errs.ErrUnavailable
	}
	if _, err := tx.Exec(ctx, queryCommandsExecuteInsertAuditEventsRefProjectIdAction, ref, current.organizationID, rec.projectID, current.actorID, action, "PROJECT", rec.room.ProjectRef, "i18n:CHAT_ROOM_ACTIVITY", current.correlationRef); err != nil {
		return errs.ErrUnavailable
	}
	if err := tx.Commit(ctx); err != nil {
		return chatPinWriteError(err)
	}
	return nil
}

// CreateChatRoom makes the actor a permanent participant and returns the current room on retry.
// CreateChatRoom оставляет автора участником и возвращает актуальную беседу при повторе.
func (repository *Repository) CreateChatRoom(ctx context.Context, p value.Principal, m value.Mutation, projectRef, title string, users, agents []string) (entity.ChatRoom, error) {
	var empty entity.ChatRoom
	title = strings.TrimSpace(title)
	if title == "" || utf8.RuneCountInString(title) > 120 || strings.ContainsRune(title, 0) || m.ExpectedVersion != nil {
		return empty, errs.ErrInvalid
	}
	ctx, cancel := context.WithTimeout(ctx, catalogQueryTimeout)
	defer cancel()
	current, tx, err := repository.beginScopedTransaction(ctx, p, pgx.TxOptions{})
	if err != nil {
		return empty, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	const action = "platform.command.chat-rooms.create"
	if err := roomWriteLock(ctx, tx, current, m.IdempotencyKey, action, ""); err != nil {
		return empty, err
	}
	project, err := roomProject(ctx, tx, current, projectRef)
	if err != nil {
		return empty, err
	}
	digest := roomDigest(projectRef, title, users, agents)
	var ref, previous string
	err = tx.QueryRow(ctx, chatRoomCreated, current.organizationID, current.actorID, m.IdempotencyKey).Scan(&ref, &previous)
	if err == nil {
		if previous != digest {
			return empty, errs.ErrConflict
		}
		rec, err := readRoom(ctx, tx, current, ref)
		return rec.room, err
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return empty, errs.ErrUnavailable
	}
	people, staff, err := roomAudience(ctx, tx, current, project, users, agents, nil)
	if err != nil {
		return empty, err
	}
	ref, err = newRef("room")
	if err != nil {
		return empty, errs.ErrUnavailable
	}
	err = tx.QueryRow(ctx, chatRoomCreate, ref, current.organizationID, project, current.actorID, title, people, staff, m.IdempotencyKey, digest).Scan(&ref)
	if err != nil {
		return empty, chatPinWriteError(err)
	}
	rec, err := readRoom(ctx, tx, current, ref)
	if err != nil {
		return empty, err
	}
	if err := commitRoom(ctx, tx, current, rec, action); err != nil {
		return empty, err
	}
	return rec.room, nil
}

// ReplaceChatRoomMembers guards invitation and removal with the creator identity and observed version.
// ReplaceChatRoomMembers сверяет автора и просмотренную версию при приглашении или удалении.
func (repository *Repository) ReplaceChatRoomMembers(ctx context.Context, p value.Principal, m value.Mutation, roomRef string, users, agents []string) (entity.ChatRoom, error) {
	var empty entity.ChatRoom
	if m.ExpectedVersion == nil || *m.ExpectedVersion <= 0 || *m.ExpectedVersion >= 1<<31-1 {
		return empty, errs.ErrInvalid
	}
	ctx, cancel := context.WithTimeout(ctx, catalogQueryTimeout)
	defer cancel()
	current, tx, err := repository.beginScopedTransaction(ctx, p, pgx.TxOptions{})
	if err != nil {
		return empty, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	const action = "platform.command.chat-room.members.replace"
	if err := roomWriteLock(ctx, tx, current, m.IdempotencyKey, action, roomRef); err != nil {
		return empty, err
	}
	rec, err := readRoom(ctx, tx, current, roomRef)
	if err != nil {
		return empty, err
	}
	if !rec.room.CanManage {
		return empty, errs.ErrForbidden
	}
	digest := roomDigest(roomRef, *m.ExpectedVersion, users, agents)
	if rec.editKey == m.IdempotencyKey {
		if rec.editDigest != digest {
			return empty, errs.ErrConflict
		}
		return rec.room, nil
	}
	if int64(rec.room.Version) != *m.ExpectedVersion {
		return empty, errs.ErrVersionMismatch
	}
	people, staff, err := roomAudience(ctx, tx, current, rec.projectID, users, agents, rec.room.Agents)
	if err != nil {
		return empty, err
	}
	// Compare stored references even when a project permission currently hides a reader.
	// Сверяем сохранённые ссылки даже при временной потере читателем доступа к проекту.
	audienceChanged := !slices.Equal(rec.userRefs, people)
	err = tx.QueryRow(ctx, chatRoomReplace, current.organizationID, current.actorID, roomRef, people, staff, m.IdempotencyKey, digest, rec.room.Version).Scan(&rec.room.Version)
	if err != nil {
		return empty, chatPinWriteError(err)
	}
	rec, err = readRoom(ctx, tx, current, roomRef)
	if err != nil {
		return empty, err
	}
	if audienceChanged {
		// Changing room readers can revoke past uploads and run results at once.
		// Force fresh project catalogs without sending room or file references.
		// Смена читателей беседы может одновременно закрыть вложения и результаты.
		// Перечитываем каталоги проекта без передачи ссылок на беседу или файлы.
		if err := repository.emitPlatformEvent(ctx, tx, current, "PROJECT_CHANGED", rec.room.ProjectRef, rec.room.ProjectRef, "i18n:PROJECT_ACCESS_UPDATED"); err != nil {
			return empty, err
		}
	}
	if err := commitRoom(ctx, tx, current, rec, action); err != nil {
		return empty, err
	}
	return rec.room, nil
}
