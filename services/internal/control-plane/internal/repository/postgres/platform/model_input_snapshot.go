package platform

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"regexp"
	"strings"
	"time"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/query"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/jackc/pgx/v5"
)

// modelInputSnapshotInsert appends one part after comparing its immutable manifest and exact replay.
// modelInputSnapshotInsert добавляет часть после проверки неизменяемого манифеста и точного повтора.
//
//go:embed sql/model_input_snapshot_insert.sql
var modelInputSnapshotInsert string

// modelInputSnapshotExpire deletes a bounded batch of expired parts for the current installation.
// modelInputSnapshotExpire удаляет ограниченную порцию истёкших частей текущей установки.
//
//go:embed sql/model_input_snapshot_expire.sql
var modelInputSnapshotExpire string

// CleanupExpiredModelInputSnapshots advances retention in bounded transactions without reading content.
// CleanupExpiredModelInputSnapshots выполняет ограниченную очистку, не читая содержимое снимков.
func (repository *Repository) CleanupExpiredModelInputSnapshots(ctx context.Context) error {
	bounded, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	_, err := repository.pool.Exec(bounded, modelInputSnapshotExpire)
	return err
}

// modelInputSnapshotRead pages unexpired manifests and projects content only for the chosen request.
// modelInputSnapshotRead разбивает действующие манифесты на страницы и выдаёт содержимое выбранного обращения.
//
//go:embed sql/model_input_snapshot_read.sql
var modelInputSnapshotRead string

// modelInputSnapshotAccess applies the history lifecycle rule to the exact run in the current read snapshot.
// modelInputSnapshotAccess применяет правило истории к точному запуску в текущем снимке чтения.
//
//go:embed sql/model_input_snapshot_access.sql
var modelInputSnapshotAccess string

// modelInputPageSize caps the visible manifests, excluding the lookahead row.
// modelInputPageSize ограничивает видимые манифесты без учёта строки для проверки следующей страницы.
const modelInputPageSize = 30

// formedPromptSecrets matches inline authentication and common standalone credentials.
// formedPromptSecrets распознаёт реквизиты в строках аутентификации и распространённые отдельные токены.
var formedPromptSecrets = regexp.MustCompile(`(?i)\b(?:(?:Bearer|Basic)\s+[A-Za-z0-9._~+\/=:-]+|sk-[A-Za-z0-9_-]{16,}|gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,}|xox[baprs]-[A-Za-z0-9-]{12,})\b`)

// formedPromptPrivateKey consumes complete and truncated PEM blocks before assignments can strip their opening markers.
// formedPromptPrivateKey удаляет полные и оборванные блоки PEM до того, как обработка присваиваний уберёт начало блока.
var formedPromptPrivateKey = regexp.MustCompile(`(?i)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----[\s\S]*?(?:-----END [A-Z0-9 ]*PRIVATE KEY-----|$)`)

// formedCredentialName includes environment variable prefixes without treating every identifier as a secret.
// formedCredentialName учитывает префиксы переменных окружения только для известных типов реквизитов.
const formedCredentialName = `(?:[a-z][a-z0-9_]{0,62}_)?(?:authorization|proxy[ ._-]?authorization|cookie|set[ ._-]?cookie|(?:x[ ._-]?)?api[ ._-]?key|(?:(?:access|refresh|bot|session|id)[ ._-]?)?token|password|passwd|(?:client[ ._-]?)?secret|secret[ ._-]?access[ ._-]?key|private[ ._-]?key|credentials?|signature|kodex[ ._-]?diagnostic[ ._-]?secret)`

// formedCredentialField recognizes a complete field name in the historical structured projection.
// formedCredentialField распознаёт полное имя поля в исторической структурированной проекции.
var formedCredentialField = regexp.MustCompile(`(?i)^` + formedCredentialName + `$`)

// formedQuotedCredential honors escaped quotes and masks truncated strings through the end of the field.
// formedQuotedCredential учитывает экранированные кавычки и скрывает оборванные строки до конца поля.
const formedQuotedCredential = `(?:"(?:[^"\\]|\\[\s\S])*(?:"|\\?$)|'(?:[^'\\]|\\[\s\S])*(?:'|\\?$))`

// formedPromptAssignment matches plain assignments outside URLs so adjacent public query parameters survive.
// formedPromptAssignment распознаёт присваивания вне ссылок, сохраняя соседние открытые параметры URL.
var formedPromptAssignment = regexp.MustCompile(`(?i)(^|[^?&\w])` + formedCredentialName + `\s*[:=]\s*(?:(?:Bearer|Basic)\s+)?(?:` + formedQuotedCredential + `|(?:\[REDACTED\]|[^\s,;}\]]+))`)

// formedPromptJWT matches compact signed tokens copied without an authorization label.
// formedPromptJWT распознаёт компактные подписанные токены, скопированные без пометки авторизации.
var formedPromptJWT = regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\b`)

// formedPromptQuotedSecrets masks credentials rendered in JSON or fenced JSON text.
// formedPromptQuotedSecrets маскирует реквизиты в отрендеренном JSON и текстовых блоках JSON.
var formedPromptQuotedSecrets = regexp.MustCompile(`(?i)(["']` + formedCredentialName + `["']\s*:\s*)` + formedQuotedCredential)

// formedPromptCookieLine removes the complete credential list from a copied cookie header.
// formedPromptCookieLine удаляет весь список реквизитов из скопированного заголовка cookie.
var formedPromptCookieLine = regexp.MustCompile(`(?i)\b(?:cookie|set[-_ ]cookie)\s*:[ \t]*(?:` + formedQuotedCredential + `)?[^\r\n]*`)

// formedPromptURLSecrets removes signed URL values and inline data from projected template text.
// formedPromptURLSecrets удаляет значения из подписанных ссылок и встроенное содержимое в тексте шаблонов.
var formedPromptURLSecrets = regexp.MustCompile(`(?i)([?&][^\s&=#]*(?:signature|credential|token|private[._-]?key|api[._-]?key|passw(?:or)?d|secret|authorization|cookie)[^\s&=#]*=)[^\s&#"'<>]+|\bdata:[^;,\s]+(?:;[^,\s]+)?,[^\s"'<>]+`)

// redactFormedPromptText preserves surrounding prose while removing recognizable credential and binary values.
// redactFormedPromptText сохраняет текст вокруг распознаваемых реквизитов и двоичных значений.
func redactFormedPromptText(text string) string {
	text = formedPromptPrivateKey.ReplaceAllString(text, "[REDACTED]")
	text = formedPromptQuotedSecrets.ReplaceAllString(text, `${1}"[REDACTED]"`)
	text = formedPromptCookieLine.ReplaceAllString(text, "[REDACTED]")
	text = formedPromptAssignment.ReplaceAllString(text, "${1}[REDACTED]")
	text = formedPromptSecrets.ReplaceAllString(text, "[REDACTED]")
	text = formedPromptJWT.ReplaceAllString(text, "[REDACTED]")
	return formedPromptURLSecrets.ReplaceAllString(text, "${1}[REDACTED]")
}

// recordModelInputSnapshot resolves current execution authority and appends content outside the runtime event and audit payloads.
// recordModelInputSnapshot разрешает текущие полномочия исполнения и сохраняет содержимое вне событий и полезной нагрузки аудита.
func (repository *Repository) recordModelInputSnapshot(ctx context.Context, tx pgx.Tx, current scope, payload command.LeaseInput) error {
	part := payload.ModelInput
	if part == nil || part.Validate() != nil || payload.ModelMeasurement != nil || payload.Message != nil || payload.Financial != nil || payload.Progress != "" {
		return errs.ErrInvalid
	}
	observed := time.UnixMilli(part.OccurredAtMS).UTC()
	if difference := time.Since(observed); difference < -time.Minute || difference > 5*time.Minute {
		return errs.ErrInvalid
	}
	lease, err := repository.lease(ctx, tx, current, payload, true)
	if err != nil {
		return err
	}
	var rootID, rootState string
	if err = tx.QueryRow(ctx, queryRuntimeCompleteexecutionLockRootRun, lease["rootRunID"]).Scan(&rootID, &rootState); err != nil {
		return errs.ErrUnavailable
	}
	if rootID != stringMap(lease, "rootRunID") || contains([]string{"SUCCEEDED", "FAILED", "CANCELLED"}, rootState) {
		return errs.ErrForbidden
	}
	if _, expired, err := readRuntimeExecutionDeadline(ctx, tx, current.organizationID, stringMap(lease, "runID")); err != nil {
		return err
	} else if expired {
		return errs.ErrForbidden
	}
	content := part.Content
	if content == nil {
		content = []byte{}
	}
	var accepted bool
	if err = tx.QueryRow(ctx, modelInputSnapshotInsert, pgx.StrictNamedArgs{
		"organization_id": current.organizationID, "run_id": stringMap(lease, "runID"), "revision_id": stringMap(lease, "runtimeRevisionID"),
		"request_ref": part.RequestRef, "part_index": part.Index, "part_count": part.Count, "phase": part.Phase, "request_kind": part.Kind,
		"capture_status": part.Status, "occurred_at": observed, "content_sha256": part.SHA256, "total_bytes": part.TotalBytes, "content": content,
	}).Scan(&accepted); err != nil {
		return errs.ErrUnavailable
	}
	if !accepted {
		return errs.ErrIdempotencyReuse
	}
	return nil
}

// GetRunModelInputs checks fresh identity and current run and prompt rights in the same read snapshot.
// GetRunModelInputs проверяет свежесть входа и текущие права запуска и промпта в одном снимке чтения.
func (repository *Repository) GetRunModelInputs(ctx context.Context, principal value.Principal, filter query.ModelInputFilter) (entity.ModelInputRead, error) {
	if !validChatPinRef(filter.RunRef) || filter.Offset < 0 || filter.Offset > 10000 || filter.PartIndex < 0 || filter.PartIndex > 63 ||
		(filter.RequestRef != "" && (!runtimecontract.ValidModelInputRequestRef(filter.RequestRef) || filter.Offset != 0)) ||
		(filter.RequestRef == "" && (filter.Formed || filter.PartIndex != 0)) {
		return entity.ModelInputRead{}, errs.ErrInvalid
	}
	current, tx, err := repository.beginScopedSnapshotRead(ctx, principal)
	if err != nil {
		return entity.ModelInputRead{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if current.role != "OWNER" && current.role != "ADMINISTRATOR" {
		return entity.ModelInputRead{}, errs.ErrForbidden
	}
	_, target, err := repository.resolveCommandTarget(ctx, tx, current, "run.view", "RUN", filter.RunRef, "")
	if err != nil {
		return entity.ModelInputRead{}, concealAccessDenial(err, errs.ErrNotFound)
	}
	runUntil, err := repository.requireAccessUntil(ctx, tx, current, "run.view", target)
	if err != nil {
		return entity.ModelInputRead{}, concealAccessDenial(err, errs.ErrNotFound)
	}
	var active bool
	if err := tx.QueryRow(ctx, modelInputSnapshotAccess, pgx.StrictNamedArgs{
		"organization_id": current.organizationID, "run_id": target.resourceID,
	}).Scan(&active); err != nil {
		return entity.ModelInputRead{}, errs.ErrUnavailable
	}
	if !active {
		return entity.ModelInputRead{}, errs.ErrNotFound
	}
	promptUntil, err := repository.requireAccessUntil(ctx, tx, current, "prompt.full.view", target)
	if err != nil {
		return entity.ModelInputRead{}, err
	}
	deadline := earlierAccessDeadline(runUntil, promptUntil)
	if err := checkModelInputDisclosure(principal, deadline, time.Now()); err != nil {
		return entity.ModelInputRead{}, err
	}
	limit := modelInputPageSize + 1
	if filter.RequestRef != "" {
		limit = 2
	}
	rows, err := tx.Query(ctx, modelInputSnapshotRead, pgx.StrictNamedArgs{
		"organization_id": current.organizationID, "run_ref": filter.RunRef, "request_ref": filter.RequestRef,
		"part_index": filter.PartIndex, "formed": filter.Formed, "page_offset": filter.Offset, "limit_rows": limit,
	})
	if err != nil {
		return entity.ModelInputRead{}, errs.ErrUnavailable
	}
	defer rows.Close()
	result := entity.ModelInputRead{Items: []entity.ModelInputSnapshot{}}
	for rows.Next() {
		var item entity.ModelInputSnapshot
		var body, formed []byte
		var expiresAt time.Time
		if rows.Scan(&item.RequestRef, &item.Phase, &item.Kind, &item.Status, &item.OccurredAt,
			&item.RuntimeRevisionRef, &item.SessionRef, &item.TurnRef, &item.Provider, &item.Model,
			&item.PartCount, &item.TotalBytes, &item.SHA256, &expiresAt, &body, &formed) != nil {
			return entity.ModelInputRead{}, errs.ErrUnavailable
		}
		if expiresAt.IsZero() {
			return entity.ModelInputRead{}, errs.ErrUnavailable
		}
		now := time.Now()
		deadline = earlierAccessDeadline(deadline, now.Add(expiresAt.Sub(now)))
		if filter.RequestRef == "" {
			result.Items = append(result.Items, item)
			continue
		}
		if result.Selected != nil {
			return entity.ModelInputRead{}, errs.ErrConflict
		}
		result.Selected = &item
		result.PartIndex = filter.PartIndex
		if filter.Formed {
			body, err = formedModelInputPart(&item, formed, filter.PartIndex)
			if err != nil {
				return entity.ModelInputRead{}, err
			}
		} else if item.Status != "CAPTURED" || filter.PartIndex >= item.PartCount {
			body = nil
		}
		result.Part = body
	}
	if rows.Err() != nil {
		return entity.ModelInputRead{}, errs.ErrUnavailable
	}
	if filter.RequestRef != "" && result.Selected == nil {
		return entity.ModelInputRead{}, errs.ErrNotFound
	}
	if len(result.Items) > modelInputPageSize {
		result.Items = result.Items[:modelInputPageSize]
		result.HasMore = true
	}
	if err := tx.Commit(ctx); err != nil {
		return entity.ModelInputRead{}, errs.ErrUnavailable
	}
	if err := checkModelInputDisclosure(principal, deadline, time.Now()); err != nil {
		return entity.ModelInputRead{}, err
	}
	return result, nil
}

// checkModelInputDisclosure guards both the query and its release after commit against expiry of access, retention or interactive authentication.
// checkModelInputDisclosure проверяет сроки доступа, хранения и интерактивного входа перед запросом и перед выдачей после фиксации транзакции.
func checkModelInputDisclosure(principal value.Principal, deadline, now time.Time) error {
	if !deadline.IsZero() && !now.Before(deadline) {
		return errs.ErrNotFound
	}
	if !principal.InteractiveAuthenticationIsFresh(now, 5*time.Minute) {
		return errs.ErrFreshAuthenticationRequired
	}
	return nil
}

// formedModelInputPart reads existing historical assembly bytes and applies a stable redaction before pagination.
// formedModelInputPart читает существующую историческую сборку и маскирует чувствительные данные перед разбивкой.
func formedModelInputPart(item *entity.ModelInputSnapshot, formed []byte, index int32) ([]byte, error) {
	var values map[string]any
	if len(formed) == 0 {
		item.Status, item.PartCount, item.TotalBytes, item.SHA256 = "NOT_CAPTURED", 0, 0, ""
		return nil, nil
	}
	if err := json.Unmarshal(formed, &values); err != nil {
		return nil, errs.ErrUnavailable
	}
	clean, err := json.Marshal(redactFormedPrompt(values))
	if err != nil {
		return nil, errs.ErrUnavailable
	}
	size := len(clean)
	if size > runtimecontract.MaximumModelInputSnapshotBytes {
		item.Status, item.PartCount, item.TotalBytes, item.SHA256 = "SIZE_LIMIT", 0, int64(size), ""
		return nil, nil
	}
	contentDigest := sha256.Sum256(clean)
	item.Status, item.TotalBytes, item.SHA256 = "CAPTURED", int64(size), hex.EncodeToString(contentDigest[:])
	item.PartCount = int32((size + runtimecontract.ModelInputSnapshotChunkBytes - 1) / runtimecontract.ModelInputSnapshotChunkBytes)
	start := int(index) * runtimecontract.ModelInputSnapshotChunkBytes
	if start >= size {
		return nil, errs.ErrNotFound
	}
	return clean[start:min(start+runtimecontract.ModelInputSnapshotChunkBytes, size)], nil
}

// redactFormedPrompt masks sensitive keys and recognizable credential text inside a historical projection.
// redactFormedPrompt маскирует чувствительные ключи и распознаваемые реквизиты в исторической проекции.
func redactFormedPrompt(value any) any {
	switch decoded := value.(type) {
	case map[string]any:
		result := make(map[string]any, len(decoded))
		for key, child := range decoded {
			redactedKey := redactFormedPromptText(key)
			name := strings.NewReplacer("-", "", "_", "", " ", "").Replace(strings.ToLower(key))
			if formedCredentialField.MatchString(key) || contains([]string{"authorization", "proxyauthorization", "cookie", "setcookie", "apikey", "xapikey", "token", "bottoken", "accesstoken", "refreshtoken", "sessiontoken", "idtoken", "password", "passwd", "clientsecret", "secret", "privatekey", "credential", "credentials", "signature", "kodexdiagnosticsecret"}, name) {
				result[redactedKey] = "[REDACTED]"
				continue
			}
			result[redactedKey] = redactFormedPrompt(child)
		}
		return result
	case []any:
		result := make([]any, len(decoded))
		for index, child := range decoded {
			result[index] = redactFormedPrompt(child)
		}
		return result
	case string:
		return redactFormedPromptText(decoded)
	default:
		return decoded
	}
}
