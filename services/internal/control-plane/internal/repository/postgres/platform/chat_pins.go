package platform

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/query"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// maxChatPins bounds the stored personal collection and the work of resolving live access.
// maxChatPins ограничивает персональную коллекцию и объём проверки актуального доступа.
const maxChatPins = 50

var (
	// queryChatPinsRead reads one actor's ordered collection and last mutation receipt.
	// queryChatPinsRead читает упорядоченные закрепления и квитанцию последнего изменения субъекта.
	//
	//go:embed sql/chat_pins_read.sql
	queryChatPinsRead string

	// queryChatPinsReplace compares versions when replacing an actor's ordered collection.
	// queryChatPinsReplace сверяет версию перед заменой упорядоченной коллекции субъекта.
	//
	//go:embed sql/chat_pins_replace.sql
	queryChatPinsReplace string

	// queryChatPinResourceName resolves server-assigned presentation through exact catalog access.
	// queryChatPinResourceName читает назначенное сервером название через точный допуск каталога.
	//
	//go:embed sql/chat_pin_resource_name.sql
	queryChatPinResourceName string
)

// chatPinRecord holds the latest immutable replacement input and its conditional-write receipt.
// chatPinRecord хранит вход последней замены и её квитанцию условной записи.
type chatPinRecord struct {
	version                int64
	items                  []entity.ChatPinIdentity
	idempotencyKey, digest string
}

// ListChatPins resolves the authenticated subject and projects only currently accessible entries.
// ListChatPins разрешает проверенного субъекта и возвращает закрепления с текущим доступом.
func (repository *Repository) ListChatPins(ctx context.Context, principal value.Principal) (entity.ChatPinPage, error) {
	ctx, cancel := context.WithTimeout(ctx, catalogQueryTimeout)
	defer cancel()
	current, tx, err := repository.beginScopedSnapshotRead(ctx, principal)
	if err != nil {
		return entity.ChatPinPage{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if current.authorityProjectID != "" {
		return entity.ChatPinPage{}, errs.ErrForbidden
	}
	record, err := readChatPinRecord(ctx, tx, current)
	if err != nil {
		return entity.ChatPinPage{}, err
	}
	page, err := projectChatPins(ctx, tx, current, record.items, record.version, false)
	if err != nil {
		return entity.ChatPinPage{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return entity.ChatPinPage{}, errs.ErrUnavailable
	}
	return page, nil
}

// ReplaceChatPins serializes one actor's complete replacement through version and idempotency
// checks in the same snapshot used to authorize the new locators. Lost replies can replay the
// most recent mutation, while earlier versions cannot overwrite a later accepted edit.
// ReplaceChatPins согласует замену списка субъекта по версии и ключу идемпотентности в снимке,
// где проверяется доступ к локаторам. Последнее изменение можно повторить после потери ответа,
// а прежняя версия не может перезаписать последующее изменение.
func (repository *Repository) ReplaceChatPins(ctx context.Context, principal value.Principal, mutation value.Mutation, identities []entity.ChatPinIdentity) (entity.ChatPinPage, error) {
	ctx, cancel := context.WithTimeout(ctx, catalogQueryTimeout)
	defer cancel()
	if len(mutation.IdempotencyKey) < 8 || len(mutation.IdempotencyKey) > 128 ||
		mutation.ExpectedVersion == nil || *mutation.ExpectedVersion < 1 || *mutation.ExpectedVersion >= 1<<53-1 {
		return entity.ChatPinPage{}, errs.ErrInvalid
	}
	identities, err := canonicalChatPinIdentities(identities)
	if err != nil {
		return entity.ChatPinPage{}, err
	}
	current, tx, err := repository.beginScopedTransaction(ctx, principal, pgx.TxOptions{IsoLevel: pgx.RepeatableRead})
	if err != nil {
		return entity.ChatPinPage{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if current.authorityProjectID != "" {
		return entity.ChatPinPage{}, errs.ErrForbidden
	}
	record, err := readChatPinRecord(ctx, tx, current)
	if err != nil {
		return entity.ChatPinPage{}, err
	}
	raw := asJSON(identities)
	sum := sha256.Sum256(raw)
	digest := hex.EncodeToString(sum[:])
	expected := *mutation.ExpectedVersion
	replay := record.idempotencyKey == mutation.IdempotencyKey
	if replay && (digest != record.digest || expected != record.version-1) {
		return entity.ChatPinPage{}, errs.ErrConflict
	}
	if !replay && expected != record.version {
		return entity.ChatPinPage{}, errs.ErrVersionMismatch
	}
	page, err := projectChatPins(ctx, tx, current, identities, record.version, !replay)
	if err != nil {
		return entity.ChatPinPage{}, err
	}
	if !replay {
		err = tx.QueryRow(ctx, queryChatPinsReplace, pgx.StrictNamedArgs{
			"organization_id": current.organizationID, "subject_id": current.actorID, "expected_version": expected,
			"items": raw, "idempotency_key": mutation.IdempotencyKey, "request_sha256": digest,
		}).Scan(&page.Version)
		if err != nil {
			return entity.ChatPinPage{}, chatPinWriteError(err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return entity.ChatPinPage{}, chatPinWriteError(err)
	}
	return page, nil
}

// chatPinWriteError preserves optimistic-concurrency conflicts for a caller with a stale snapshot.
// chatPinWriteError сохраняет конфликт версий для вызывающего с устаревшим снимком.
func chatPinWriteError(err error) error {
	var failed *pgconn.PgError
	if errors.Is(err, pgx.ErrNoRows) || errors.As(err, &failed) && failed.Code == "40001" {
		return errs.ErrVersionMismatch
	}
	return errs.ErrUnavailable
}

// readChatPinRecord reads the current actor's version and locators, treating first use as version one.
// readChatPinRecord читает версию и локаторы субъекта. Первое обращение имеет версию один.
func readChatPinRecord(ctx context.Context, tx pgx.Tx, current scope) (chatPinRecord, error) {
	var record chatPinRecord
	var raw []byte
	err := tx.QueryRow(ctx, queryChatPinsRead, pgx.StrictNamedArgs{
		"organization_id": current.organizationID, "subject_id": current.actorID,
	}).Scan(&record.version, &raw, &record.idempotencyKey, &record.digest)
	if errors.Is(err, pgx.ErrNoRows) {
		return chatPinRecord{version: 1}, nil
	}
	if err != nil || json.Unmarshal(raw, &record.items) != nil {
		return chatPinRecord{}, errs.ErrUnavailable
	}
	identities, err := canonicalChatPinIdentities(record.items)
	if err != nil {
		return chatPinRecord{}, errs.ErrUnavailable
	}
	record.items = identities
	return record, nil
}

// canonicalChatPinIdentities validates kind-specific locators and their uniqueness before I/O.
// canonicalChatPinIdentities проверяет локаторы каждого вида и их уникальность до I/O.
func canonicalChatPinIdentities(identities []entity.ChatPinIdentity) ([]entity.ChatPinIdentity, error) {
	if len(identities) > maxChatPins {
		return nil, errs.ErrInvalid
	}
	result := make([]entity.ChatPinIdentity, 0, len(identities))
	seen := make(map[entity.ChatPinIdentity]bool, len(identities))
	for _, pin := range identities {
		if !validChatPinRef(pin.Ref) || pin.ProjectRef != "" && !validChatPinRef(pin.ProjectRef) {
			return nil, errs.ErrInvalid
		}
		switch pin.Kind {
		case "PROJECT", "PROJECT_AGENTS", "PROJECT_WORKFLOWS", "PROJECT_WORKS":
			if pin.ProjectRef != "" && pin.ProjectRef != pin.Ref {
				return nil, errs.ErrInvalid
			}
			pin.ProjectRef = pin.Ref
		case "AGENT", "WORKFLOW":
			if pin.ProjectRef == "" {
				return nil, errs.ErrInvalid
			}
		case "WORK", "WORK_SESSIONS", "SESSION":
		default:
			return nil, errs.ErrInvalid
		}
		if (pin.Kind == "SESSION" && !validChatPinRef(pin.WorkRef)) || (pin.Kind != "SESSION" && pin.WorkRef != "") || seen[pin] {
			return nil, errs.ErrInvalid
		}
		seen[pin] = true
		result = append(result, pin)
	}
	return result, nil
}

// validChatPinRef validates opaque locator syntax without assigning ownership.
// validChatPinRef проверяет синтаксис локатора без назначения владения.
func validChatPinRef(ref string) bool {
	return len(ref) >= 8 && validOverlayHistoryRef(ref)
}

// projectChatPins resolves each locator against the current owner snapshot and preserves ordering.
// Reads omit hidden resources. Writes fail if any proposed resource is unavailable.
// projectChatPins разрешает локаторы по текущему снимку владельца, сохраняя порядок.
// Чтение пропускает скрытые ресурсы, а запись требует доступности каждого предложения.
func projectChatPins(ctx context.Context, tx pgx.Tx, current scope, pins []entity.ChatPinIdentity, version int64, strict bool) (entity.ChatPinPage, error) {
	result := entity.ChatPinPage{Version: version, Items: make([]entity.ChatPin, 0, len(pins))}
	works := make(map[string]*entity.LogicalWork)
	projects := make(map[string]string)
	for _, pin := range pins {
		title, err := resolveChatPinTitle(ctx, tx, current, works, pin)
		if errors.Is(err, errs.ErrNotFound) && !strict {
			continue
		}
		if err != nil {
			return entity.ChatPinPage{}, err
		}
		projectName, known := projects[pin.ProjectRef]
		if pin.ProjectRef != "" && !known {
			projectName, _, err = readChatPinResourceName(ctx, tx, current, "PROJECT", "project.view", pin.ProjectRef)
			if err != nil && !errors.Is(err, errs.ErrNotFound) {
				return entity.ChatPinPage{}, err
			}
			projects[pin.ProjectRef] = projectName
		}
		result.Items = append(result.Items, entity.ChatPin{ChatPinIdentity: pin, Title: title, ProjectName: projectName})
	}
	return result, nil
}

// resolveChatPinTitle applies project, resource and work-family eligibility to a single locator.
// resolveChatPinTitle применяет проверку проекта, ресурса и семейства работ к одному локатору.
func resolveChatPinTitle(ctx context.Context, tx pgx.Tx, current scope, works map[string]*entity.LogicalWork, pin entity.ChatPinIdentity) (string, error) {
	switch pin.Kind {
	case "WORK", "WORK_SESSIONS", "SESSION":
		ref := pin.Ref
		if pin.Kind == "SESSION" {
			ref = pin.WorkRef
		}
		work, known := works[ref]
		if !known {
			items, _, err := readLogicalWorkRows(ctx, tx, current, query.Filter{ProjectRef: pin.ProjectRef, ResourceRef: ref}, nil, "", 1)
			if err != nil {
				return "", err
			}
			if len(items) == 1 && items[0].RootRunRef == ref {
				work = &items[0]
			}
			works[ref] = work
		}
		if work == nil || work.ProjectRef != pin.ProjectRef {
			return "", errs.ErrNotFound
		}
		if pin.Kind != "SESSION" {
			return work.Title, nil
		}
		for _, session := range work.Sessions {
			if session.SessionRef == pin.Ref {
				return session.Title, nil
			}
		}
		return "", errs.ErrNotFound
	}
	kind, permission := "PROJECT", "project.view"
	switch pin.Kind {
	case "AGENT":
		kind, permission = "AGENT", "agent.view"
	case "WORKFLOW":
		kind, permission = "WORKFLOW", "workflow.view"
	}
	title, projectRef, err := readChatPinResourceName(ctx, tx, current, kind, permission, pin.Ref)
	if err == nil && projectRef != pin.ProjectRef {
		return "", errs.ErrNotFound
	}
	return title, err
}

// readChatPinResourceName reads a live title and verifies exact resource view permission in SQL.
// readChatPinResourceName читает актуальное название с точной проверкой доступа к ресурсу в SQL.
func readChatPinResourceName(ctx context.Context, tx pgx.Tx, current scope, kind, permission, ref string) (string, string, error) {
	var title, projectRef string
	err := tx.QueryRow(ctx, queryChatPinResourceName, pgx.StrictNamedArgs{
		"organization_id": current.organizationID, "authority_project_id": current.authorityProjectID,
		"actor_id": current.actorID, "kind": kind, "permission": permission, "ref": ref,
	}).Scan(&title, &projectRef)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", errs.ErrNotFound
	}
	if err != nil || title == "" {
		return "", "", errs.ErrUnavailable
	}
	return title, projectRef, nil
}
