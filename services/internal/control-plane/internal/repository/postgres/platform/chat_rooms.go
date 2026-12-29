package platform

import (
	"context"
	_ "embed"
	"errors"
	"time"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/jackc/pgx/v5"
)

// chatRoomsList filters rooms before applying the cursor.
// chatRoomsList отбирает доступные беседы до применения курсора.
//
//go:embed sql/chat_rooms_list.sql
var chatRoomsList string

// chatRoomProject requires a live project and current project visibility.
// chatRoomProject проверяет проект и право его просмотра.
//
//go:embed sql/chat_room_project.sql
var chatRoomProject string

// chatRoomAgents counts the requested visible project employees.
// chatRoomAgents считает выбранных видимых сотрудников проекта.
//
//go:embed sql/chat_room_agents.sql
var chatRoomAgents string

// chatRoomLock serializes sends with membership changes.
// chatRoomLock согласует отправку со сменой состава.
//
//go:embed sql/chat_room_lock.sql
var chatRoomLock string

// chatRoomCreate inserts the room once per author and request key.
// chatRoomCreate однократно создаёт беседу по ключу автора.
//
//go:embed sql/chat_room_create.sql
var chatRoomCreate string

// chatRoomCreated resolves a prior creation receipt for its author.
// chatRoomCreated возвращает автору квитанцию создания.
//
//go:embed sql/chat_room_created.sql
var chatRoomCreated string

// chatRoomReplace advances membership under an author and version guard.
// chatRoomReplace обновляет состав с проверкой автора и версии.
//
//go:embed sql/chat_room_replace.sql
var chatRoomReplace string

// chatRoomHistory limits model responses to the linked first turn.
// chatRoomHistory выбирает ответы модели только из связанного первого хода.
//
//go:embed sql/chat_room_history.sql
var chatRoomHistory string

// chatRoomRevisions reads immutable references only for already authorized room files.
// chatRoomRevisions получает неизменяемые ссылки только для уже разрешённых файлов беседы.
//
//go:embed sql/chat_room_revisions.sql
var chatRoomRevisions string

// chatRoomSent finds a sender-scoped message receipt.
// chatRoomSent находит квитанцию отправителя.
//
//go:embed sql/chat_room_sent.sql
var chatRoomSent string

// chatRoomSend stores the human message in the launch transaction.
// chatRoomSend записывает сообщение в транзакции запуска.
//
//go:embed sql/chat_room_send.sql
var chatRoomSend string

// chatRoomFiles requires exact original revisions owned by the sender.
// chatRoomFiles проверяет точные редакции файлов отправителя.
//
//go:embed sql/chat_room_files.sql
var chatRoomFiles string

// chatRoomDispatch links one new root run to its room message.
// chatRoomDispatch связывает новый корневой запуск с сообщением беседы.
//
//go:embed sql/chat_room_dispatch.sql
var chatRoomDispatch string

// roomRecord keeps internal scope and retry evidence out of the public chat representation.
// roomRecord отделяет внутренние границы проекта и данные повтора от публичной беседы.
type roomRecord struct {
	room                           entity.ChatRoom
	userRefs                       []string
	projectID, editKey, editDigest string
}

// roomMembers pairs stable references with names without exposing hidden identities.
// roomMembers связывает ссылки с именами без раскрытия скрытых участников.
func roomMembers(refs []string, names []*string) []entity.ChatRoomMember {
	var members []entity.ChatRoomMember
	for i, name := range names {
		if name != nil {
			members = append(members, entity.ChatRoomMember{Ref: refs[i], Name: *name})
		}
	}
	return members
}

// selectRooms reads only projects visible to this exact actor at the query snapshot.
// selectRooms читает только доступные участнику проекты на момент чтения.
func selectRooms(ctx context.Context, tx pgx.Tx, current scope, project, room, cursor string) ([]roomRecord, error) {
	if len(cursor) > 96 || current.authorityProjectID != "" {
		return nil, errs.ErrInvalid
	}
	rows, err := tx.Query(ctx, chatRoomsList, pgx.StrictNamedArgs{"actor_id": current.actorID, "actor_ref": current.actorRef, "organization_id": current.organizationID, "project_ref": project, "room_ref": room, "cursor": cursor})
	if err != nil {
		return nil, errs.ErrUnavailable
	}
	defer rows.Close()
	var items []roomRecord
	for rows.Next() {
		var rec roomRecord
		c := &rec.room
		var agents []string
		var userNames, agentNames []*string
		if err := rows.Scan(&c.Ref, &c.ProjectRef, &rec.projectID, &c.Title, &c.Version, &c.CanManage, &rec.userRefs, &agents, &rec.editKey, &rec.editDigest, &userNames, &agentNames, &c.LaunchableAgentRefs); err != nil {
			return nil, errs.ErrUnavailable
		}
		c.Users = roomMembers(rec.userRefs, userNames)
		c.Agents = roomMembers(agents, agentNames)
		items = append(items, rec)
	}
	if rows.Err() != nil {
		return nil, errs.ErrUnavailable
	}
	return items, nil
}

// readRoom uses the same visibility predicate for a direct reference and list discovery.
// readRoom одинаково проверяет видимость по прямой ссылке и в списке.
func readRoom(ctx context.Context, tx pgx.Tx, current scope, ref string) (roomRecord, error) {
	if ref == "" {
		return roomRecord{}, errs.ErrInvalid
	}
	rows, err := selectRooms(ctx, tx, current, "", ref, "")
	if err != nil {
		return roomRecord{}, err
	}
	if len(rows) != 1 {
		return roomRecord{}, errs.ErrNotFound
	}
	return rows[0], nil
}

// roomProject resolves a project before returning candidates or accepting an invitation.
// roomProject проверяет доступ до выдачи кандидатов или приглашения.
func roomProject(ctx context.Context, tx pgx.Tx, current scope, ref string) (string, error) {
	var project string
	err := tx.QueryRow(ctx, chatRoomProject, current.organizationID, ref, current.actorID).Scan(&project)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", errs.ErrNotFound
	}
	if err != nil {
		return "", errs.ErrUnavailable
	}
	return project, nil
}

// roomInvitees uses the same current membership filter as personal chat sharing.
// roomInvitees использует тот же фильтр действующих участников, что и доступ к личному чату.
func roomInvitees(ctx context.Context, tx pgx.Tx, current scope, project string) ([]entity.ChatRoomMember, error) {
	rows, err := tx.Query(ctx, chatShareMembers, pgx.StrictNamedArgs{"actor_id": current.actorID, "organization_id": current.organizationID, "project_id": project})
	if err != nil {
		return nil, errs.ErrUnavailable
	}
	members, err := pgx.CollectRows(rows, pgx.RowToStructByPos[entity.ChatRoomMember])
	if err != nil {
		return nil, errs.ErrUnavailable
	}
	return members, nil
}

// ListChatRooms returns membership-filtered pages and candidates only for an explicitly chosen project.
// ListChatRooms возвращает беседы пользователя и кандидатов только для явно выбранного проекта.
func (repository *Repository) ListChatRooms(ctx context.Context, p value.Principal, projectRef, cursor string) (entity.ChatRoomPage, error) {
	var page entity.ChatRoomPage
	ctx, cancel := context.WithTimeout(ctx, catalogQueryTimeout)
	defer cancel()
	current, tx, err := repository.beginScopedSnapshotRead(ctx, p)
	if err != nil {
		return page, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	items, err := selectRooms(ctx, tx, current, projectRef, "", cursor)
	if err != nil {
		return page, err
	}
	if projectRef != "" && cursor == "" {
		project, err := roomProject(ctx, tx, current, projectRef)
		if err != nil {
			return page, err
		}
		page.Users, err = roomInvitees(ctx, tx, current, project)
		if err != nil {
			return page, err
		}
	}
	for i, rec := range items {
		if i == 30 {
			page.NextCursor = items[i-1].room.Ref
			break
		}
		page.Items = append(page.Items, rec.room)
	}
	return page, nil
}

// roomHistory returns newest messages first, or one exact quoted message from this room.
// roomHistory возвращает записи от новых к старым либо одну реплику этой беседы для ответа.
func roomHistory(ctx context.Context, tx pgx.Tx, current scope, rec roomRecord, cursor, single string) (entity.ChatRoomHistory, error) {
	var history entity.ChatRoomHistory
	visibleAgents := make([]string, len(rec.room.Agents))
	for i, agent := range rec.room.Agents {
		visibleAgents[i] = agent.Ref
	}
	rows, err := tx.Query(ctx, chatRoomHistory, pgx.StrictNamedArgs{
		"tenant": current.organizationID, "project": rec.projectID, "room": rec.room.Ref,
		"cursor": cursor, "single": single, "visible_agents": visibleAgents,
	})
	if err != nil {
		return history, errs.ErrUnavailable
	}
	defer rows.Close()
	history.Room = rec.room
	for rows.Next() {
		if len(history.Items) == 30 {
			history.NextCursor = history.Items[29].Ref
			break
		}
		var at time.Time
		var msg entity.ChatRoomMessage
		if err := rows.Scan(&msg.Ref, &msg.AuthorRef, &msg.AuthorName, &msg.FromAgent, &msg.Text, &at, &msg.ReplyRef, &msg.Mentions, &msg.Artifacts, &msg.State); err != nil {
			return entity.ChatRoomHistory{}, errs.ErrUnavailable
		}
		msg.OccurredAt = at.UTC().Format(time.RFC3339Nano)
		history.Items = append(history.Items, msg)
	}
	rows.Close()
	if rows.Err() != nil {
		return entity.ChatRoomHistory{}, errs.ErrUnavailable
	}
	var references []*[]string
	for i := range history.Items {
		if len(history.Items[i].Artifacts) > 0 {
			references = append(references, &history.Items[i].Artifacts)
		}
	}
	if len(references) > 0 {
		if err := filterArtifactReferences(ctx, tx, current, references, nil, nil, true); err != nil {
			return entity.ChatRoomHistory{}, err
		}
		if err := pinRoomRevisions(ctx, tx, current.organizationID, rec.projectID, history.Items); err != nil {
			return entity.ChatRoomHistory{}, err
		}
	}
	return history, nil
}

// pinRoomRevisions binds the filtered message attachments to their exact revisions in the same snapshot.
// pinRoomRevisions связывает прошедшие проверку вложения с точными редакциями в том же снимке.
func pinRoomRevisions(ctx context.Context, tx pgx.Tx, tenant, project string, messages []entity.ChatRoomMessage) error {
	var refs []string
	for _, msg := range messages {
		refs = append(refs, msg.Artifacts...)
	}
	if len(refs) == 0 {
		return nil
	}
	rows, err := tx.Query(ctx, chatRoomRevisions, tenant, project, refs)
	if err != nil {
		return errs.ErrUnavailable
	}
	defer rows.Close()
	revisions := make(map[string]string, len(refs))
	for rows.Next() {
		var ref, revision string
		if err := rows.Scan(&ref, &revision); err != nil {
			return errs.ErrUnavailable
		}
		revisions[ref] = revision
	}
	if rows.Err() != nil {
		return errs.ErrUnavailable
	}
	for i, msg := range messages {
		pins := make(map[string]string, len(msg.Artifacts))
		for _, ref := range msg.Artifacts {
			if revisions[ref] == "" {
				return errs.ErrUnavailable
			}
			pins[ref] = revisions[ref]
		}
		messages[i].ArtifactRevisionRefs = pins
	}
	return nil
}

// ReadChatRoom rechecks room and project membership for every page and every refresh.
// ReadChatRoom заново проверяет участие в проекте и беседе на каждой странице и при обновлении.
func (repository *Repository) ReadChatRoom(ctx context.Context, p value.Principal, roomRef, cursor string) (entity.ChatRoomHistory, error) {
	if len(cursor) > 96 {
		return entity.ChatRoomHistory{}, errs.ErrInvalid
	}
	ctx, cancel := context.WithTimeout(ctx, catalogQueryTimeout)
	defer cancel()
	current, tx, err := repository.beginScopedSnapshotRead(ctx, p)
	if err != nil {
		return entity.ChatRoomHistory{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	rec, err := readRoom(ctx, tx, current, roomRef)
	if err != nil {
		return entity.ChatRoomHistory{}, err
	}
	return roomHistory(ctx, tx, current, rec, cursor, "")
}
