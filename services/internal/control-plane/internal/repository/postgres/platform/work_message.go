package platform

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	platformrepo "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/query"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/jackc/pgx/v5"
)

// ListWorkMessages reads the submitted user inputs across physical roots of an authorized logical work.
// ListWorkMessages читает пользовательские сообщения одной доступной логической работы.
func (repository *Repository) ListWorkMessages(ctx context.Context, principal value.Principal, filter query.Filter) ([]entity.WorkMessage, error) {
	if !validChatPinRef(filter.ResourceRef) || filter.AfterSequence < 0 || filter.Limit < 1 || filter.Limit > 200 {
		return nil, errs.ErrInvalid
	}
	current, tx, err := repository.beginScopedSnapshotRead(ctx, principal)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	work, err := readMessageWork(ctx, tx, current, filter.ResourceRef)
	if err != nil {
		return nil, err
	}
	items, err := readWorkMessages(ctx, tx, current, work, "", filter.AfterSequence, filter.Limit)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, errs.ErrUnavailable
	}
	return items, nil
}

// SendWorkMessage admits a bounded immutable user message and its fixed recipients in one
// transaction. Identical retries read the owner record without re-enumerating recipients.
// SendWorkMessage принимает неизменяемое сообщение с фиксированными адресатами одной
// транзакцией. Повтор читает сохранённое сообщение без нового выбора адресатов.
func (repository *Repository) SendWorkMessage(ctx context.Context, principal value.Principal, mutation value.Mutation, input platformrepo.WorkMessageInput) (entity.WorkMessage, error) {
	var empty entity.WorkMessage
	input, err := validateWorkMessageInput(mutation, input, false)
	if err != nil {
		return empty, err
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	// A worker can briefly hold the session row while preparing the workspace.
	// Retry only after explicit rollback, within the original request budget.
	// При подготовке рабочей папки исполнитель ненадолго занимает сессию.
	// Повтор возможен только после явного отката в пределах общего срока запроса.
	delays := [...]time.Duration{80 * time.Millisecond, 200 * time.Millisecond, 400 * time.Millisecond, 800 * time.Millisecond}
	for attempt := 0; ; attempt++ {
		message, err := repository.sendWorkMessageAttempt(ctx, principal, mutation, input)
		if !errors.Is(err, errWorkMessageSessionBusy) {
			return message, err
		}
		if attempt >= len(delays) {
			return empty, errs.ErrUnavailable
		}
		select {
		case <-ctx.Done():
			return empty, errs.ErrUnavailable
		case <-time.After(delays[attempt]):
		}
	}
}

// sendWorkMessageAttempt resolves permissions, session state and the original idempotency key in a fresh transaction.
// sendWorkMessageAttempt заново проверяет права, состояние сессии и исходный ключ идемпотентности в отдельной транзакции.
func (repository *Repository) sendWorkMessageAttempt(ctx context.Context, principal value.Principal, mutation value.Mutation, input platformrepo.WorkMessageInput) (entity.WorkMessage, error) {
	var empty entity.WorkMessage
	current, tx, err := repository.beginScopedTransaction(ctx, principal, pgx.TxOptions{})
	if err != nil {
		return empty, err
	}
	defer rollbackWorkMessageTx(ctx, tx)
	if _, err := tx.Exec(ctx, queryCommandsExecuteLockIdempotencyScope, current.organizationID, current.actorID,
		"platform.command.work-messages.send", mutation.IdempotencyKey); err != nil {
		return empty, errs.ErrUnavailable
	}
	work, err := readMessageWork(ctx, tx, current, input.RunRef)
	if err != nil {
		return empty, err
	}
	input.RunRef = work.RootRunRef
	digest := digestBytes(asJSON(input))
	var ref, priorDigest string
	err = tx.QueryRow(ctx, workMessageReplay, pgx.StrictNamedArgs{
		"organization_id": current.organizationID, "root_run_ref": work.RootRunRef,
		"actor_id": current.actorID, "request_key": mutation.IdempotencyKey,
	}).Scan(&ref, &priorDigest)
	if err == nil {
		if priorDigest != digest {
			return empty, errs.ErrIdempotencyReuse
		}
		return finishWorkMessageRead(ctx, tx, current, work, ref)
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return empty, errs.ErrUnavailable
	}
	var attachments *workMessageAttachmentSet
	if input.AttachmentSetRef != "" {
		set, reason, err := repository.resolveWorkMessageAttachmentSet(ctx, tx, current, work, input.AttachmentSetRef)
		if err != nil {
			return empty, err
		}
		if reason != "" {
			return empty, errs.ErrConflict
		}
		attachments = &set
	}
	recipients, err := repository.admitWorkMessageTargets(ctx, tx, current, work, input, attachments, true)
	if err != nil {
		return empty, err
	}
	if err := repository.startWorkMessageContinuations(ctx, tx, current, recipients); err != nil {
		return empty, err
	}
	if err := recheckWorkMessageSnapshotAdmission(ctx, tx, current, input.Mode, recipients); err != nil {
		if errors.Is(err, errWorkMessageSessionBusy) && tx.Rollback(ctx) != nil {
			return empty, errs.ErrUnavailable
		}
		return empty, err
	}
	if !slices.ContainsFunc(recipients, func(recipient workMessageAdmission) bool { return recipient.state != "FAILED" }) {
		if len(recipients) > 0 && !slices.ContainsFunc(recipients, func(recipient workMessageAdmission) bool {
			return recipient.reason != errs.WorkspaceSnapshotFailedReason
		}) {
			return empty, errs.ErrWorkspaceSnapshotFailed
		}
		return empty, errs.ErrConflict
	}
	ref, err = newRef("msg")
	if err != nil {
		return empty, errs.ErrUnavailable
	}
	var messageID, attachmentSetID string
	if attachments != nil {
		attachmentSetID = attachments.id
	}
	if err := tx.QueryRow(ctx, workMessageInsert, pgx.StrictNamedArgs{
		"message_ref": ref, "organization_id": current.organizationID, "root_run_ref": work.RootRunRef,
		"actor_id": current.actorID, "mode": input.Mode, "content": input.Text,
		"request_key": mutation.IdempotencyKey, "request_digest": digest,
		"attachment_set_id": attachmentSetID,
	}).Scan(&messageID); err != nil {
		return empty, errs.ErrUnavailable
	}
	for position, recipient := range recipients {
		if err := writeWorkMessageRecipient(ctx, tx, input.Mode, messageID, ref, int16(position), recipient); err != nil {
			return empty, err
		}
	}
	return finishWorkMessageRead(ctx, tx, current, work, ref)
}

// CancelWorkMessage authorizes the message author and requires the exact version before changing
// any pending recipient. A claimed native delivery needs a separate confirmed cancel.
// CancelWorkMessage проверяет автора и точную версию. Выданная доставка требует подтверждения
// отмены со стороны нативной сессии.
func (repository *Repository) CancelWorkMessage(ctx context.Context, principal value.Principal, mutation value.Mutation, runRef, messageRef string) (entity.WorkMessage, error) {
	var empty entity.WorkMessage
	if !validChatPinRef(runRef) || !validChatPinRef(messageRef) || !validWorkMessageKey(mutation.IdempotencyKey) ||
		mutation.ExpectedVersion == nil || *mutation.ExpectedVersion < 1 {
		return empty, errs.ErrInvalid
	}
	current, tx, err := repository.beginScopedTransaction(ctx, principal, pgx.TxOptions{})
	if err != nil {
		return empty, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	work, err := readMessageWork(ctx, tx, current, runRef)
	if err != nil {
		return empty, err
	}
	var messageID, cancelKey, mode string
	var version, cancelVersion int64
	err = tx.QueryRow(ctx, workMessageLock, pgx.StrictNamedArgs{
		"organization_id": current.organizationID, "root_run_ref": work.RootRunRef,
		"actor_id": current.actorID, "message_ref": messageRef,
	}).Scan(&messageID, &version, &cancelKey, &cancelVersion, &mode)
	if errors.Is(err, pgx.ErrNoRows) {
		return empty, errs.ErrNotFound
	}
	if err != nil {
		return empty, errs.ErrUnavailable
	}
	if cancelKey == mutation.IdempotencyKey {
		if cancelVersion != *mutation.ExpectedVersion {
			return empty, errs.ErrIdempotencyReuse
		}
		return finishWorkMessageRead(ctx, tx, current, work, messageRef)
	}
	if version != *mutation.ExpectedVersion {
		return empty, errs.ErrVersionMismatch
	}
	if mode == "STOP" || mode == "RESUME" {
		return empty, errs.ErrConflict
	}
	tag, err := tx.Exec(ctx, workMessageCancelRecipients, pgx.StrictNamedArgs{"message_id": messageID})
	if err != nil {
		return empty, errs.ErrUnavailable
	}
	if tag.RowsAffected() == 0 {
		return empty, errs.ErrConflict
	}
	if _, err := tx.Exec(ctx, workMessageCancelCommit, pgx.StrictNamedArgs{"message_id": messageID, "cancel_key": mutation.IdempotencyKey}); err != nil {
		return empty, errs.ErrUnavailable
	}
	return finishWorkMessageRead(ctx, tx, current, work, messageRef)
}

// workMessageAdmission contains one server-resolved recipient and its initial acceptance state.
// workMessageAdmission содержит разрешённого адресата и начальное состояние доставки.
type workMessageAdmission struct {
	sessionID, sessionRef, title, state, reason, runRef, targetType, recoveryRunRef string
	needsPump, canReopen, idleAttachmentAllowed                                     bool
	coordinator                                                                     workMessageCoordinator
}

// workMessageCandidate pairs owner admission with the exact visible session and its employee.
// workMessageCandidate связывает допуск владельца с точной видимой сессией и её сотрудником.
type workMessageCandidate struct {
	session   entity.LogicalWorkSession
	admission workMessageAdmission
}

// workMessageSessions bounds the candidate scan, matches explicit selectors and rejects two
// sessions of the same employee before acquiring session locks.
// workMessageSessions ограничивает выборку, проверяет явный список и отклоняет две сессии
// одного сотрудника до захвата блокировок сессий.
func workMessageSessions(work entity.LogicalWork, refs []string) ([]entity.LogicalWorkSession, error) {
	if len(refs) == 0 && len(work.Sessions) > 50 {
		return nil, errs.ErrInvalid
	}
	sessions := make([]entity.LogicalWorkSession, 0, len(work.Sessions))
	for _, session := range work.Sessions {
		if len(refs) == 0 || slices.Contains(refs, session.SessionRef) {
			sessions = append(sessions, session)
		}
	}
	if len(refs) > 0 {
		if len(refs) != len(sessions) {
			return nil, errs.ErrNotFound
		}
		employees := make(map[string]bool, len(sessions))
		for _, session := range sessions {
			if session.AgentRef == "" {
				continue
			}
			if employees[session.AgentRef] {
				return nil, errs.ErrInvalid
			}
			employees[session.AgentRef] = true
		}
	}
	slices.SortFunc(sessions, func(left, right entity.LogicalWorkSession) int {
		return strings.Compare(left.SessionRef, right.SessionRef)
	})
	return sessions, nil
}

// latestWorkMessageCandidates keeps the newest admitted session per employee. An employee with
// no admitted session retains the newest refusal. Historical rows with no employee stay isolated
// so that absence of a linked executor cannot act as a shared identity.
// latestWorkMessageCandidates выбирает последнюю допущенную сессию сотрудника. Когда допущенных
// сессий нет, сохраняет самый свежий отказ. Строки истории без исполнителя остаются отдельными,
// поскольку отсутствие связи с исполнителем не доказывает общую принадлежность.
func latestWorkMessageCandidates(candidates []workMessageCandidate) []workMessageCandidate {
	selected := make(map[string]workMessageCandidate, len(candidates))
	for _, candidate := range candidates {
		key := "agent:" + candidate.session.AgentRef
		if candidate.session.AgentRef == "" {
			key = "session:" + candidate.session.SessionRef
		}
		previous, found := selected[key]
		eligible := candidate.admission.state != "FAILED"
		previousEligible := previous.admission.state != "FAILED"
		if !found || eligible && !previousEligible ||
			(eligible == previousEligible &&
				(candidate.session.LastUsedAt.After(previous.session.LastUsedAt) ||
					candidate.session.LastUsedAt.Equal(previous.session.LastUsedAt) && candidate.session.SessionRef > previous.session.SessionRef)) {
			selected[key] = candidate
		}
	}
	result := make([]workMessageCandidate, 0, len(selected))
	for _, candidate := range selected {
		result = append(result, candidate)
	}
	slices.SortFunc(result, func(left, right workMessageCandidate) int {
		return strings.Compare(left.session.SessionRef, right.session.SessionRef)
	})
	return result
}

// admitWorkMessageTargets resolves exact recipients in stable lock order, selecting one
// eligible session per employee for a broadcast before checking files. Permission to read a
// particular file cannot redirect a message to another session.
// admitWorkMessageTargets разрешает точных адресатов в постоянном порядке блокировок, выбирая
// по сессии сотрудника до проверки файлов. Доступ к файлу не меняет сессию назначения.
func (repository *Repository) admitWorkMessageTargets(ctx context.Context, tx pgx.Tx, current scope, work entity.LogicalWork, input platformrepo.WorkMessageInput, attachments *workMessageAttachmentSet, lock bool) ([]workMessageAdmission, error) {
	sessions, err := workMessageSessions(work, input.SessionRefs)
	if err != nil {
		return nil, err
	}
	candidates := make([]workMessageCandidate, 0, len(sessions))
	for _, session := range sessions {
		recipient, err := repository.admitWorkMessageTarget(ctx, tx, current, work, session, input.Mode, lock)
		if err != nil {
			return nil, err
		}
		// В legacy-проекции остаются записи истории без узла исполнителя. Из такой
		// записи нельзя вывести адресата, в том числе координатора обычного графа.
		if session.AgentRef == "" && recipient.state != "FAILED" {
			recipient.state, recipient.reason = "FAILED", "SESSION_NOT_RESUMABLE"
		}
		candidates = append(candidates, workMessageCandidate{session: session, admission: recipient})
	}
	if len(input.SessionRefs) == 0 {
		candidates = latestWorkMessageCandidates(candidates)
	}
	recipients := make([]workMessageAdmission, 0, len(candidates))
	for _, candidate := range candidates {
		recipient := candidate.admission
		if attachments != nil && recipient.state == "ACCEPTED" {
			agentID, reason, err := repository.resolveWorkMessageAttachmentRecipient(ctx, tx, current, attachments.projectID, recipient)
			if err != nil {
				return nil, err
			}
			if reason == "" && attachments.id != "" {
				_, reason, err = repository.loadWorkMessageAttachmentPins(ctx, tx, current.organizationID, agentID, *attachments)
				if err != nil {
					return nil, err
				}
			}
			if reason != "" {
				recipient.state, recipient.reason = "FAILED", reason
			}
		}
		recipients = append(recipients, recipient)
	}
	return recipients, nil
}

// admitWorkMessageTarget verifies the latest accessible session target and the actor's ability
// to launch it. An explicit stop additionally requires cancellation authority for that run.
// admitWorkMessageTarget проверяет цель и право её запуска. Остановка дополнительно требует
// право отмены точного выполнения.
func (repository *Repository) admitWorkMessageTarget(ctx context.Context, tx pgx.Tx, current scope, work entity.LogicalWork, session entity.LogicalWorkSession, mode string, lock bool) (workMessageAdmission, error) {
	recipient := workMessageAdmission{sessionRef: session.SessionRef, title: session.Title, state: "ACCEPTED", runRef: session.RunRef}
	var target entity.RunTarget
	var state string
	err := tx.QueryRow(ctx, workMessageSessionTarget, pgx.StrictNamedArgs{
		"organization_id": current.organizationID, "run_ref": session.RunRef, "session_ref": session.SessionRef,
	}).Scan(&recipient.sessionID, &target.Type, &target.Ref, &state)
	if err != nil {
		return workMessageAdmission{}, errs.ErrUnavailable
	}
	recipient.targetType = target.Type
	if mode != "STOP" {
		permission, targetScope, resolveErr := repository.commandAccessTarget(ctx, tx, current, command.Command{
			Kind: command.LaunchRun, Payload: command.LaunchRunInput{ProjectRef: work.ProjectRef, Target: target},
		})
		if resolveErr == nil {
			resolveErr = repository.requireAccess(ctx, tx, current, permission, targetScope)
		}
		err = resolveErr
	}
	if err == nil && (mode == "INTERRUPT" || mode == "STOP") {
		run, resolveErr := repository.resolveAccessTarget(ctx, tx, current.organizationID, entity.AccessScope{ResourceKind: "RUN", ResourceRef: session.RunRef})
		if resolveErr == nil {
			resolveErr = repository.requireAccess(ctx, tx, current, "run.cancel", run)
			if errors.Is(resolveErr, errs.ErrForbidden) {
				resolveErr = repository.requireAccess(ctx, tx, current, "run.cancel.own", run)
			}
		}
		err = resolveErr
	}
	if errors.Is(err, errs.ErrForbidden) || errors.Is(err, errs.ErrNotFound) || errors.Is(err, errs.ErrInvalid) {
		recipient.state, recipient.reason = "FAILED", "ACCESS_REVOKED"
		return recipient, nil
	}
	if err != nil {
		return recipient, err
	}
	if lock {
		if _, err := tx.Exec(ctx, workMessageLockSession, recipient.sessionID); err != nil {
			return workMessageAdmission{}, errs.ErrUnavailable
		}
	}
	control, err := readWorkMessageControlState(ctx, tx, current, recipient.sessionID)
	if errors.Is(err, errs.ErrNotFound) {
		recipient.state, recipient.reason = "FAILED", "SESSION_NOT_RESUMABLE"
		return recipient, nil
	}
	if err != nil {
		return workMessageAdmission{}, err
	}
	if control.workspaceSnapshotFailed && mode != "STOP" {
		if mode == "RESUME" {
			selectWorkMessageControl(&recipient, control, mode)
		} else {
			recipient.state, recipient.reason = "FAILED", errs.WorkspaceSnapshotFailedReason
		}
		return recipient, nil
	}
	recipient.canReopen = recipient.targetType == "AGENT"
	if mode != "STOP" && recipient.targetType == "WORKFLOW" {
		if !control.hasWorkflowExecution {
			recipient.state, recipient.reason = "FAILED", "SESSION_REQUIRES_CONTINUATION"
			return recipient, nil
		}
		if !control.hasWriter && !control.hasTurn && control.hasCheckpoint && state != "WAITING_HUMAN" {
			coordinator, resolveErr := repository.resolveWorkMessageCoordinator(ctx, tx, current, recipient)
			switch {
			case resolveErr == nil:
				recipient.canReopen = true
				recipient.coordinator = coordinator
			case errors.Is(resolveErr, errs.ErrForbidden):
				recipient.state, recipient.reason = "FAILED", "ACCESS_REVOKED"
				return recipient, nil
			case !errors.Is(resolveErr, errs.ErrNotFound):
				return workMessageAdmission{}, resolveErr
			}
		}
	}
	if mode == "STOP" || mode == "RESUME" {
		selectWorkMessageControl(&recipient, control, mode)
		return recipient, nil
	}
	if control.unconfirmedStop && !control.hasTurn && contains([]string{"SUCCEEDED", "FAILED", "CANCELLED"}, state) {
		recipient.state, recipient.reason = "FAILED", "SESSION_STOP_PENDING"
		return recipient, nil
	}
	recipient.idleAttachmentAllowed = !control.hasWriter && recipient.targetType == "AGENT"
	if control.hasWriter || control.hasTurn || state == "WAITING_HUMAN" {
		return recipient, nil
	}
	if !recipient.canReopen {
		recipient.state, recipient.reason = "FAILED", "SESSION_REQUIRES_CONTINUATION"
		return recipient, nil
	}
	if !control.hasCheckpoint {
		recipient.state, recipient.reason = "FAILED", "SESSION_NOT_RESUMABLE"
		return recipient, nil
	}
	recipient.needsPump = !control.paused
	return recipient, nil
}

// writeWorkMessageRecipient persists a session-scoped native input ID and applies a confirmed
// control change. A paused queue becomes eligible after the explicit resume action.
// writeWorkMessageRecipient сохраняет ID ввода и фиксирует действие управления.
// Очередь на паузе становится доступной после явного возобновления.
func writeWorkMessageRecipient(ctx context.Context, tx pgx.Tx, mode, messageID, messageRef string, position int16, recipient workMessageAdmission) error {
	ref, err := newRef("dlv")
	if err != nil {
		return errs.ErrUnavailable
	}
	if _, err := tx.Exec(ctx, workMessageAddRecipient, pgx.StrictNamedArgs{
		"delivery_ref": ref, "message_id": messageID, "session_id": recipient.sessionID, "position": position,
		"native_id": "msg_" + digestBytes(asJSON([]string{messageRef, recipient.sessionRef})),
		"state":     recipient.state, "reason": recipient.reason,
		"recovery_run_ref": recipient.recoveryRunRef,
	}); err != nil {
		return errs.ErrUnavailable
	}
	var statement string
	switch {
	case mode == "STOP" && (recipient.state == "ACCEPTED" || recipient.state == "STOPPED"):
		statement = workMessagePauseSession
	case mode == "RESUME" && recipient.state == "RESUMED":
		if _, err := tx.Exec(ctx, workMessageResolveStops, pgx.StrictNamedArgs{"session_id": recipient.sessionID}); err != nil {
			return errs.ErrUnavailable
		}
		statement = workMessageUnpauseSession
	default:
		return nil
	}
	if _, err := tx.Exec(ctx, statement, pgx.StrictNamedArgs{"session_id": recipient.sessionID}); err != nil {
		return errs.ErrUnavailable
	}
	return nil
}

// readMessageWork resolves a run locator through the same authoritative catalog as navigation.
// readMessageWork разрешает ссылку запуска тем же каталогом, что используется навигацией.
func readMessageWork(ctx context.Context, tx pgx.Tx, current scope, ref string) (entity.LogicalWork, error) {
	items, total, err := readLogicalWorkRows(ctx, tx, current, query.Filter{ResourceRef: ref}, nil, "", 1)
	if err != nil {
		return entity.LogicalWork{}, err
	}
	if len(items) != 1 || total != 1 {
		return entity.LogicalWork{}, errs.ErrNotFound
	}
	return items[0], nil
}

// readWorkMessages projects text once per message and only recipient metadata visible now.
// readWorkMessages возвращает текст один раз и только доступные сейчас сведения об адресатах.
func readWorkMessages(ctx context.Context, tx pgx.Tx, current scope, work entity.LogicalWork, messageRef string, after int64, limit int32) ([]entity.WorkMessage, error) {
	sessions := make(map[string]string, len(work.Sessions))
	visibleRefs := make([]string, 0, len(work.Sessions))
	for _, session := range work.Sessions {
		sessions[session.SessionRef] = session.Title
		visibleRefs = append(visibleRefs, session.SessionRef)
	}
	rows, err := tx.Query(ctx, workMessageRows, pgx.StrictNamedArgs{
		"organization_id": current.organizationID, "root_run_ref": work.RootRunRef, "actor_id": current.actorID,
		"message_ref": messageRef, "after_sequence": after, "limit": limit, "visible_session_refs": visibleRefs,
	})
	if err != nil {
		return nil, errs.ErrUnavailable
	}
	defer rows.Close()
	var messages []entity.WorkMessage
	for rows.Next() {
		var item entity.WorkMessage
		var raw []byte
		if err := rows.Scan(&item.Ref, &item.RootRunRef, &item.Sequence, &item.Version, &item.AuthorName,
			&item.Text, &item.Mode, &item.CreatedAt, &item.Mine, &item.AttachmentSetRef, &raw); err != nil || json.Unmarshal(raw, &item.Recipients) != nil {
			return nil, errs.ErrUnavailable
		}
		item.Recipients = slices.DeleteFunc(item.Recipients, func(recipient entity.WorkMessageRecipient) bool {
			return sessions[recipient.SessionRef] == ""
		})
		for i := range item.Recipients {
			item.Recipients[i].Title = sessions[item.Recipients[i].SessionRef]
		}
		if len(item.Recipients) > 0 || item.Mine {
			messages = append(messages, item)
		}
	}
	if rows.Err() != nil {
		return nil, errs.ErrUnavailable
	}
	return messages, nil
}

// finishWorkMessageRead returns the committed snapshot for a new mutation or exact replay.
// finishWorkMessageRead возвращает подтверждённый снимок новой записи либо точного повтора.
func finishWorkMessageRead(ctx context.Context, tx pgx.Tx, current scope, work entity.LogicalWork, ref string) (entity.WorkMessage, error) {
	items, err := readWorkMessages(ctx, tx, current, work, ref, 0, 1)
	if err != nil {
		return entity.WorkMessage{}, err
	}
	if len(items) != 1 || tx.Commit(ctx) != nil {
		return entity.WorkMessage{}, errs.ErrUnavailable
	}
	return items[0], nil
}

// validateWorkMessageInput checks mode, text and selectors before collecting recipient authority.
// validateWorkMessageInput проверяет режим, текст и селекторы до разрешения адресатов.
func validateWorkMessageInput(mutation value.Mutation, input platformrepo.WorkMessageInput, attachmentPreflight bool) (platformrepo.WorkMessageInput, error) {
	if !validChatPinRef(input.RunRef) || !validWorkMessageKey(mutation.IdempotencyKey) ||
		mutation.ExpectedVersion != nil || len(input.SessionRefs) > 50 ||
		input.AttachmentSetRef != "" && !validChatPinRef(input.AttachmentSetRef) {
		return platformrepo.WorkMessageInput{}, errs.ErrInvalid
	}
	input.Text = strings.TrimSpace(input.Text)
	hasContent := input.Text != "" || input.AttachmentSetRef != ""
	control := input.Mode == "STOP" || input.Mode == "RESUME"
	if len(input.Text) > 32768 || !utf8.ValidString(input.Text) || strings.ContainsRune(input.Text, '\x00') ||
		control && (hasContent || attachmentPreflight) ||
		!control && !attachmentPreflight && !hasContent {
		return platformrepo.WorkMessageInput{}, errs.ErrInvalid
	}
	switch input.Mode {
	case "STOP", "RESUME", "STEER", "QUEUE", "INTERRUPT":
	default:
		return platformrepo.WorkMessageInput{}, errs.ErrInvalid
	}
	input.SessionRefs = append([]string{}, input.SessionRefs...)
	slices.Sort(input.SessionRefs)
	for i, ref := range input.SessionRefs {
		if !validChatPinRef(ref) || i > 0 && input.SessionRefs[i-1] == ref {
			return platformrepo.WorkMessageInput{}, errs.ErrInvalid
		}
	}
	return input, nil
}

// validWorkMessageKey matches the established mutation key size without assigning authority.
// validWorkMessageKey проверяет размер ключа мутации без выдачи полномочий.
func validWorkMessageKey(key string) bool {
	return len(key) >= 8 && len(key) <= 128 && !strings.ContainsRune(key, '\x00')
}

// rollbackWorkMessageTx releases owner locks even when an object read has consumed the request
// deadline. It does not extend the budget of the original operation.
// rollbackWorkMessageTx освобождает блокировки, даже если чтение объекта исчерпало срок запроса.
// Не увеличивает бюджет исходной операции.
func rollbackWorkMessageTx(ctx context.Context, tx pgx.Tx) {
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
	defer cancel()
	_ = tx.Rollback(cleanup)
}
