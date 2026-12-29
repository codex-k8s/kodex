package platform

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"strings"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/jackc/pgx/v5"
)

// queryTextReviewAllowed rechecks the exact private chat, current actor, agent and lease.
// queryTextReviewAllowed сверяет личный чат, текущего пользователя, сотрудника и аренду.
//
//go:embed sql/chat_text_review__allowed.sql
var queryTextReviewAllowed string

// queryTextReviewRequest selects only a successful tool observation in this lease.
// queryTextReviewRequest читает только успешный вызов инструмента текущей аренды.
//
//go:embed sql/chat_text_review__request.sql
var queryTextReviewRequest string

// queryTextReviewAnswer resolves a single final reply inside the authorized session.
// queryTextReviewAnswer разрешает единственный итоговый ответ в разрешённой сессии.
//
//go:embed sql/chat_text_review__answer.sql
var queryTextReviewAnswer string

// queryTextReviewOpen creates a review without an external invocation or automatic expiry.
// queryTextReviewOpen создаёт согласование без внешней операции и автоматического истечения.
//
//go:embed sql/chat_text_review__open.sql
var queryTextReviewOpen string

// textReviewAllowed requires both current permissions and the immutable employee capability.
// textReviewAllowed требует и действующие права, и закреплённую возможность сотрудника.
func textReviewAllowed(ctx context.Context, tx pgx.Tx, current scope, lease map[string]any) error {
	var allowed bool
	if err := tx.QueryRow(ctx, queryTextReviewAllowed, pgx.StrictNamedArgs{"organization_id": current.organizationID, "revision_id": lease["runtimeRevisionID"], "lease_id": lease["leaseID"]}).Scan(&allowed); err != nil {
		return serializableTransactionError(err, errs.ErrUnavailable)
	}
	if !allowed {
		return errs.ErrForbidden
	}
	return nil
}

// readTextReviewRequest returns no selection for ordinary chat turns or an earlier lease.
// readTextReviewRequest не возвращает выбор для обычных ходов и предыдущих аренд.
func readTextReviewRequest(ctx context.Context, tx pgx.Tx, current scope, lease map[string]any) (*runtimecontract.TextReviewSelection, error) {
	var params map[string]any
	err := tx.QueryRow(ctx, queryTextReviewRequest, pgx.StrictNamedArgs{"organization_id": current.organizationID, "root_id": lease["rootRunID"], "lease_id": lease["leaseID"], "node_ref": lease["nodeRef"], "turn_ref": lease["turnRef"]}).Scan(&params)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, serializableTransactionError(err, errs.ErrUnavailable)
	}
	selection, ok := runtimecontract.ParseTextReviewSelection(commonToolParameters(params))
	if !ok {
		return nil, errs.ErrUnavailable
	}
	return &selection, nil
}

// validateTextReviewCall admits one stable selector per execution and rejects forged completion without a matching start.
// validateTextReviewCall разрешает один неизменный выбор на исполнение и отклоняет завершение без соответствующего начала.
func validateTextReviewCall(ctx context.Context, tx pgx.Tx, current scope, lease map[string]any, call command.RunToolCallInput, previous *entity.RunEvent) error {
	params := commonToolParameters(call.SafeParameters)
	if _, ok := runtimecontract.ParseTextReviewSelection(params); !ok {
		return errs.ErrInvalid
	}
	if call.Revision == 2 && (previous == nil || previous.ToolCall == nil || !maps.Equal(params, commonToolParameters(previous.ToolCall.SafeParameters))) {
		return errs.ErrConflict
	}
	if call.State == "SUCCEEDED" && call.SafeResult != "PENDING_FINAL" {
		return errs.ErrInvalid
	}
	if err := textReviewAllowed(ctx, tx, current, lease); err != nil {
		return err
	}
	prior, err := readTextReviewRequest(ctx, tx, current, lease)
	if err != nil {
		return err
	}
	if prior != nil {
		return errs.ErrConflict
	}
	return nil
}

// textReviewLines slices the stored Markdown without trimming, reformatting or changing CRLF.
// An explicit range includes each selected line ending, if present.
// textReviewLines выбирает сохранённый Markdown без обрезки, переформатирования и замены CRLF.
// Явный диапазон включает имеющиеся переводы строк выбранного фрагмента.
func textReviewLines(text string, first, last int) (string, int, int) {
	lines := strings.SplitAfter(text, "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	if first == 0 && last == 0 {
		first, last = 1, len(lines)
	}
	if first < 1 || last < first || last > len(lines) {
		return "", 0, 0
	}
	return strings.Join(lines[first-1:last], ""), first, last
}

// textReviewDigest binds the proposal to the exact UTF-8 bytes presented to the human.
// textReviewDigest связывает предложение с точными байтами UTF-8, показанными человеку.
func textReviewDigest(text string) string {
	digest := sha256.Sum256([]byte(text))
	return hex.EncodeToString(digest[:])
}

// chatTextReviewFeedback identifies the human decision without authorizing any follow-up write.
// chatTextReviewFeedback указывает решение человека без полномочий на последующую запись.
func chatTextReviewFeedback(gateRef, decision string, review *entity.ChatTextReview, comment string) string {
	return fmt.Sprintf("Решение по тексту %s: %s. Ответ %s, редакция %d, строки %d–%d, SHA-256 %s. Решение касается только этого текста. Для внешних действий нужно отдельное разрешение.\n%s",
		gateRef, decision, review.SourceMessageRef, review.Revision, review.FirstLine, review.LastLine, review.SHA256, comment)
}

// captureChatTextReview joins the authenticated selector to one final message before closing the current lease.
// Ambiguity, lost authority or a mismatched reply never publishes a substitute proposal.
// captureChatTextReview связывает проверенный выбор с одним итоговым сообщением до закрытия аренды.
// При неоднозначности, утрате прав или несовпадении ответа подменённое предложение не публикуется.
func captureChatTextReview(ctx context.Context, tx pgx.Tx, current scope, lease map[string]any, final string) (*entity.ChatTextReview, string, error) {
	selection, err := readTextReviewRequest(ctx, tx, current, lease)
	if err != nil || selection == nil {
		return nil, "", err
	}
	if err := textReviewAllowed(ctx, tx, current, lease); err != nil {
		return nil, "", err
	}
	offset := 0
	if selection.Source == "PREVIOUS_FINAL" {
		offset = 1
	}
	rows, err := tx.Query(ctx, queryTextReviewAnswer, pgx.StrictNamedArgs{"organization_id": current.organizationID, "revision_id": lease["runtimeRevisionID"], "lease_id": lease["leaseID"], "node_ref": lease["nodeRef"], "offset_turns": offset})
	if err != nil {
		return nil, "", serializableTransactionError(err, errs.ErrUnavailable)
	}
	review := &entity.ChatTextReview{RequestTurnRef: stringMap(lease, "turnRef")}
	message, err := pgx.CollectExactlyOneRow(rows, func(row pgx.CollectableRow) (entity.RunMessage, error) {
		var m entity.RunMessage
		err := row.Scan(&review.SourceTurnRef, &m)
		return m, err
	})
	if errors.Is(err, pgx.ErrNoRows) || errors.Is(err, pgx.ErrTooManyRows) {
		return nil, "", errs.ErrInvalid
	}
	if err != nil {
		return nil, "", serializableTransactionError(err, errs.ErrUnavailable)
	}
	if !validPublishedMessage(&message) || message.Phase != "FINAL" || (offset == 0 && message.Text != final) {
		return nil, "", errs.ErrInvalid
	}
	text, first, last := textReviewLines(message.Text, selection.First, selection.Last)
	if strings.TrimSpace(text) == "" || len(text) > 64<<10 {
		return nil, "", errs.ErrInvalid
	}
	review.SourceMessageRef, review.Revision = message.Ref, message.Revision
	review.Markdown, review.FirstLine, review.LastLine, review.SHA256 = text, int32(first), int32(last), textReviewDigest(text)
	return review, selection.Purpose, nil
}

// decodeChatTextReview verifies the stored version before disclosure or continuation.
// decodeChatTextReview сверяет сохранённую редакцию перед показом или продолжением.
func decodeChatTextReview(raw []byte) (*entity.ChatTextReview, error) {
	var r entity.ChatTextReview
	if json.Unmarshal(raw, &r) != nil || r.RequestTurnRef == "" || r.SourceTurnRef == "" || r.SourceMessageRef == "" || r.Revision < 1 || r.FirstLine < 1 || r.LastLine < r.FirstLine ||
		strings.TrimSpace(r.Markdown) == "" || len(r.Markdown) > 64<<10 || r.SHA256 != textReviewDigest(r.Markdown) {
		return nil, errs.ErrUnavailable
	}
	return &r, nil
}
