package platform

import (
	"context"
	"errors"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/jackc/pgx/v5"
)

// roomAttachments validates the sender, exact file versions, current binding permissions and gallery limit.
// The first checked file identifies a single catalog refresh for the entire set.
// roomAttachments проверяет автора, редакции, текущее право передачи и размер галереи.
func (repository *Repository) roomAttachments(ctx context.Context, tx pgx.Tx, current scope, rec roomRecord, ref string) (string, string, error) {
	if ref == "" {
		return "", "", nil
	}
	set, err := repository.resolveFinalizedAttachmentSet(ctx, tx, current, rec.projectID, ref, "RUN_INPUT", false)
	if err != nil {
		return "", "", err
	}
	var images int
	var refs []string
	if err := tx.QueryRow(ctx, chatRoomFiles, set.ID, current.actorID, current.organizationID, rec.projectID).Scan(&refs, &images); err != nil {
		return "", "", errs.ErrUnavailable
	}
	if len(refs) == 0 || int64(len(refs)) != set.ItemCount {
		return "", "", errs.ErrNotFound
	}
	if images > 10 {
		return "", "", errs.ErrInvalid
	}
	if _, _, err := repository.resolveAttachmentArtifacts(ctx, tx, current, rec.projectID, refs); err != nil {
		return "", "", err
	}
	return set.ID, refs[0], nil
}

// roomAddressees uses only structured mentions and a server-resolved reply, never text matching.
// roomAddressees использует только выбранные упоминания и проверенный сервером ответ без разбора текста.
func roomAddressees(ctx context.Context, tx pgx.Tx, current scope, rec roomRecord, mentions []string, replyRef string) ([]string, string, error) {
	ids, err := roomIDs(mentions)
	if err != nil {
		return nil, "", err
	}
	var quoted string
	if replyRef != "" {
		history, err := roomHistory(ctx, tx, current, rec, "", replyRef)
		if err != nil {
			return nil, "", err
		}
		if len(history.Items) != 1 {
			return nil, "", errs.ErrNotFound
		}
		original := history.Items[0]
		quoted = original.Text
		if original.FromAgent {
			if strings.TrimSpace(quoted) == "" {
				return nil, "", errs.ErrInvalid
			}
			if !slices.Contains(ids, original.AuthorRef) {
				ids = append(ids, original.AuthorRef)
			}
		}
	}
	for _, ref := range ids {
		if !slices.ContainsFunc(rec.room.Agents, func(agent entity.ChatRoomMember) bool { return agent.Ref == ref }) {
			return nil, "", errs.ErrNotFound
		}
	}
	return ids, quoted, nil
}

// dispatchRoomMessage creates an ordinary scoped execution and pins its first turn to a single room.
// dispatchRoomMessage создаёт обычное задание с правами автора и связывает первый ход с одной беседой.
func (repository *Repository) dispatchRoomMessage(ctx context.Context, tx pgx.Tx, p value.Principal, current scope, rec roomRecord, messageRef, text, agent, attachments string) error {
	ref, err := newRef("chatmsg")
	if err != nil {
		return errs.ErrUnavailable
	}
	cmd := command.Command{Kind: command.LaunchRun, Principal: p, Mutation: value.Mutation{IdempotencyKey: ref}, Payload: command.LaunchRunInput{
		ProjectRef: rec.room.ProjectRef, Title: boundedRunTitle(rec.room.Title), Task: text, Target: entity.RunTarget{Type: "AGENT", Ref: agent}, AttachmentSetRef: attachments,
	}}
	projects, err := lockWorkflowLaunchProjects(ctx, tx, current, cmd)
	if err != nil {
		return err
	}
	if err := repository.authorizeCommand(ctx, tx, current, cmd); err != nil {
		return err
	}
	outcome, err := repository.launchRun(ctx, tx, current, cmd)
	if err != nil {
		return err
	}
	if outcome.result.Run == nil {
		return errs.ErrUnavailable
	}
	if err := repository.reconcileWorkflowLaunches(ctx, tx, current, projects); err != nil {
		return err
	}
	if outcome.platformEvent != "" {
		if err := repository.emitCommandOutcomePlatformEvent(ctx, tx, current, outcome); err != nil {
			return err
		}
	}
	if err := tx.QueryRow(ctx, chatRoomDispatch, ref, rec.room.Ref, messageRef, current.organizationID, outcome.result.Run.Ref, rec.projectID, current.actorID, agent).Scan(&ref); err != nil {
		return errs.ErrUnavailable
	}
	return nil
}

// SendChatRoomMessage serializes with removal, validates the original audience and atomically saves all addressed runs.
// SendChatRoomMessage сериализует отправку со сменой состава и атомарно сохраняет все адресованные запуски.
func (repository *Repository) SendChatRoomMessage(ctx context.Context, p value.Principal, m value.Mutation, roomRef, text, replyRef string, mentions []string, attachmentSetRef string) (entity.ChatRoomReceipt, error) {
	var empty entity.ChatRoomReceipt
	if m.ExpectedVersion == nil || *m.ExpectedVersion <= 0 || len(replyRef) > 96 || len(mentions) > 500 || utf8.RuneCountInString(text) > 32000 || strings.ContainsRune(text, 0) || (strings.TrimSpace(text) == "" && attachmentSetRef == "") {
		return empty, errs.ErrInvalid
	}
	current, tx, err := repository.beginScopedTransaction(ctx, p, pgx.TxOptions{})
	if err != nil {
		return empty, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	const action = "platform.command.chat-room.message.send"
	if err := roomWriteLock(ctx, tx, current, m.IdempotencyKey, action, roomRef); err != nil {
		return empty, err
	}
	rec, err := readRoom(ctx, tx, current, roomRef)
	if err != nil {
		return empty, err
	}
	digest := roomDigest(roomRef, *m.ExpectedVersion, text, replyRef, mentions, attachmentSetRef)
	var receipt entity.ChatRoomReceipt
	var previous string
	err = tx.QueryRow(ctx, chatRoomSent, current.organizationID, current.actorID, m.IdempotencyKey).Scan(&receipt.Ref, &previous)
	if err == nil {
		if previous != digest {
			return empty, errs.ErrConflict
		}
		return receipt, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return empty, errs.ErrUnavailable
	}
	if int64(rec.room.Version) != *m.ExpectedVersion {
		return empty, errs.ErrVersionMismatch
	}
	agents, quote, err := roomAddressees(ctx, tx, current, rec, mentions, replyRef)
	if err != nil {
		return empty, err
	}
	if len(agents) > 0 && strings.TrimSpace(text) == "" {
		return empty, errs.ErrInvalid
	}
	set, firstFile, err := repository.roomAttachments(ctx, tx, current, rec, attachmentSetRef)
	if err != nil {
		return empty, err
	}
	receipt.Ref, err = newRef("chatmsg")
	if err != nil {
		return empty, errs.ErrUnavailable
	}
	if _, err := tx.Exec(ctx, chatRoomSend, receipt.Ref, current.organizationID, roomRef, current.actorID, text, replyRef, append([]string{}, mentions...), set, m.IdempotencyKey, digest); err != nil {
		return empty, chatPinWriteError(err)
	}
	task := roomTask(text, quote)
	for _, agent := range agents {
		if err := repository.dispatchRoomMessage(ctx, tx, p, current, rec, receipt.Ref, task, agent, attachmentSetRef); err != nil {
			return empty, err
		}
	}
	if firstFile != "" {
		// A projectless wake makes each socket reread its own authorized catalog.
		// The internal aggregate reference never enters a browser cursor.
		// Без ссылки на проект каждая подписка перечитывает свой доступный каталог.
		// Внутренняя ссылка на файл не передаётся в курсор браузера.
		if err := repository.emitPlatformEvent(ctx, tx, current, "ARTIFACT_CHANGED", "", firstFile, "i18n:ARTIFACT_AVAILABLE"); err != nil {
			return empty, err
		}
	}
	if err := commitRoom(ctx, tx, current, rec, action); err != nil {
		return empty, err
	}
	return receipt, nil
}

// roomTask retains the complete user text and fits the quoted excerpt into the runtime input limit.
// roomTask сохраняет весь текст пользователя и ограничивает цитату доступным объёмом задания.
func roomTask(text, quote string) string {
	if quote == "" {
		return text
	}
	excerpt := []rune(strings.ReplaceAll(quote, "\n", "\n> "))
	available := runtimecontract.MaximumAssistantTurnCodepoints - utf8.RuneCountInString(text) - 4
	if available < 1 {
		return text
	}
	if len(excerpt) > available {
		excerpt = append(excerpt[:available-1], '…')
	}
	return "> " + string(excerpt) + "\n\n" + text
}
