package platform

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/jackc/pgx/v5"
)

var (
	// supportActive checks for a session before opening an audited transaction.
	// supportActive проверяет наличие режима до открытия транзакции с аудитом.
	//go:embed sql/support__active.sql
	supportActive string
	// supportLatest locks the current or most recent view for one verified session.
	// supportLatest блокирует текущий либо последний просмотр подтверждённой сессии.
	//go:embed sql/support__latest.sql
	supportLatest string
	// supportTarget excludes inactive users, elevated roles, other tenants and the caller.
	// supportTarget исключает неактивных участников, привилегированные роли, чужие организации и инициатора.
	//go:embed sql/support__target.sql
	supportTarget string
	// supportOpen records an immutable ten-minute interval with a session-local replay key.
	// supportOpen фиксирует неизменный десятиминутный интервал с ключом повтора в пределах сессии.
	//go:embed sql/support__open.sql
	supportOpen string
	// supportClose terminates only the active view named by its original actor and session.
	// supportClose закрывает только указанный активный просмотр исходного пользователя и сессии.
	//go:embed sql/support__close.sql
	supportClose string
	// supportAudit associates a minimal audit event with both subjects without copying any business data.
	// supportAudit связывает минимальную запись журнала с обоими субъектами без копирования данных запроса.
	//go:embed sql/support__audit.sql
	supportAudit string
)

// supportSession keeps the real operator separate from the selected participant while the session lock is held.
// supportSession разделяет фактического оператора и выбранного участника под блокировкой сессии.
type supportSession struct {
	actor                                         scope
	digest, operation, subjectID, request, reason string
	view                                          entity.SupportView
	viewRevision                                  uint64
	endedAt, boundAuth                            *time.Time
	startTarget                                   *string
}

// record writes the operator and subject together with a closed event type, never a request or credential.
// record записывает оператора и субъекта вместе с типом события без тела запроса и данных аутентификации.
func (s *supportSession) record(ctx context.Context, tx pgx.Tx, kind string) error {
	ref, err := newRef("aud")
	if err != nil {
		return errs.ErrUnavailable
	}
	message, ok := map[string]string{
		"START":   "i18n:SUPPORT_VIEW_START",
		"STOP":    "i18n:SUPPORT_VIEW_STOP",
		"EXPIRED": "i18n:SUPPORT_VIEW_EXPIRED",
		"REVOKED": "i18n:SUPPORT_VIEW_REVOKED",
		"READ":    "i18n:SUPPORT_VIEW_READ",
		"DENIED":  "i18n:SUPPORT_VIEW_DENIED",
	}[kind]
	if !ok {
		return errs.ErrUnavailable
	}
	viewRef, subjectID, target := s.view.Ref, s.subjectID, ""
	if kind == "DENIED" && s.startTarget != nil {
		viewRef, subjectID = "", ""
		if candidate := *s.startTarget; len(candidate) <= 96 && utf8.ValidString(candidate) && !strings.ContainsRune(candidate, 0) {
			target = candidate
		}
	}
	_, err = tx.Exec(ctx, supportAudit, ref, s.actor.organizationID, s.actor.actorID, "support.view."+strings.ToLower(kind), viewRef, kind, message, s.actor.correlationRef, subjectID, s.operation, target)
	if err != nil {
		return errs.ErrUnavailable
	}
	return nil
}

// finish commits denied attempts as well as successful actions. Audit failure blocks every response.
// finish фиксирует отказы и успешные действия. При сбое аудита выдача закрывается.
func (s *supportSession) finish(ctx context.Context, tx pgx.Tx, err error) error {
	if errors.Is(err, errs.ErrUnavailable) {
		return err
	}
	if err != nil {
		if auditErr := s.record(ctx, tx, "DENIED"); auditErr != nil {
			return auditErr
		}
	}
	if tx.Commit(ctx) != nil {
		return errs.ErrUnavailable
	}
	return err
}

// close ends the current interval and records the transition in the same transaction.
// close завершает текущий интервал и фиксирует переход в той же транзакции.
func (s *supportSession) close(ctx context.Context, tx pgx.Tx, state string, revision uint64) error {
	var ref string
	if err := tx.QueryRow(ctx, supportClose, s.actor.organizationID, s.actor.actorID, s.digest, s.view.Ref, state, revision).Scan(&ref); err != nil || ref != s.view.Ref {
		return errs.ErrUnavailable
	}
	s.view.State = state
	if state == "STOPPED" {
		return s.record(ctx, tx, "STOP")
	}
	return s.record(ctx, tx, state)
}

// canSupport requires a current system role. Only owners bypass the independent permission check.
// canSupport требует действующую системную роль. Только владелец освобождён от отдельной проверки права.
func (r *Repository) canSupport(ctx context.Context, tx pgx.Tx, s scope) (bool, error) {
	switch s.role {
	case "OWNER":
		return true, nil
	case "ADMINISTRATOR":
		err := r.requireAccess(ctx, tx, s, "support.view", organizationTarget(s.organizationRef))
		if errors.Is(err, errs.ErrNotFound) || errors.Is(err, errs.ErrForbidden) {
			return false, nil
		}
		return err == nil, err
	default:
		return false, nil
	}
}

// lock orders browser requests and OIDC logout on the same verified session, even after the
// operator has lost membership. Data queries still require the exact actor and organization.
// lock упорядочивает запросы браузера и выход из той же проверенной сессии даже после утраты
// членства. Запросы данных по-прежнему требуют точных субъекта и организации.
func (s *supportSession) lock(ctx context.Context, tx pgx.Tx) error {
	if _, err := tx.Exec(ctx, queryCommandsExecuteLockIdempotencyScope, "identity", "session", "support.view", s.digest); err != nil {
		return errs.ErrUnavailable
	}
	return nil
}

// latest locks the last view and durably expires it before any action, including logout.
// latest блокирует последний просмотр и фиксирует истечение до любого действия, включая выход.
func (s *supportSession) latest(ctx context.Context, tx pgx.Tx) error {
	var expiry time.Time
	var expired, admissionChanged bool
	v := &s.view
	err := tx.QueryRow(ctx, supportLatest, s.actor.organizationID, s.actor.actorID, s.digest).Scan(&v.Ref, &s.subjectID, &v.SubjectRef, &v.SubjectName, &v.State, &expiry, &expired, &s.request, &s.reason, &s.endedAt, &s.viewRevision, &admissionChanged)
	if errors.Is(err, pgx.ErrNoRows) {
		v.State = "IDLE"
		return nil
	}
	if err != nil {
		return errs.ErrUnavailable
	}
	if v.State == "ACTIVE" {
		if expired {
			return s.close(ctx, tx, "EXPIRED", s.viewRevision)
		}
		if admissionChanged {
			return s.close(ctx, tx, "REVOKED", s.viewRevision)
		}
		v.ExpiresAt = expiry.UTC().Format(time.RFC3339Nano)
	}
	return nil
}

// loadSupport serializes session transitions, rechecking active roles and expiration with the database clock.
// loadSupport упорядочивает переходы сессии, сверяя действующие роли и срок по часам базы.
func (r *Repository) loadSupport(ctx context.Context, tx pgx.Tx, p value.Principal, startTarget *string) (*supportSession, error) {
	if p.CredentialRevision == 0 || p.CredentialRevision > 1<<53-1 || !lowerHexDigest(p.CredentialSessionDigest) || p.SupportViewRef != "" || p.SupportActorID != "" || p.Permission == "" {
		return nil, errs.ErrForbidden
	}
	s := &supportSession{digest: p.CredentialSessionDigest, operation: p.Permission, startTarget: startTarget}
	a := &s.actor
	a.correlationRef = p.CorrelationRef
	if err := s.lock(ctx, tx); err != nil {
		return nil, err
	}
	err := tx.QueryRow(ctx, queryRepositoryResolvescopeSelectMembershipsOrganizationIdSubjectIdActive, p.ActorID, p.AuthorityTenant).Scan(&a.organizationID, &a.organizationRef, &a.actorID, &a.actorRef, &a.actorName, &a.role)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errs.ErrForbidden
	}
	if err != nil {
		return nil, errs.ErrUnavailable
	}
	s.view.CanStart, err = r.canSupport(ctx, tx, *a)
	if err != nil {
		return nil, err
	}
	if r.standardOIDCPolicy != nil {
		binding, active, readErr := scanStandardOIDCSession(tx.QueryRow(ctx, queryStandardOIDCSessionRevisionRead, pgx.StrictNamedArgs{
			"organization_id": a.organizationID, "subject_id": a.actorID, "revision": p.CredentialRevision,
		}))
		if readErr != nil && !errors.Is(readErr, pgx.ErrNoRows) {
			return nil, errs.ErrUnavailable
		}
		s.boundAuth = &binding.AuthenticatedAt
		if !active || binding.State != "ACTIVE" || binding.Issuer != r.standardOIDCPolicy.Issuer || value.SessionDigest(binding.SessionID) != s.digest || !binding.AbsoluteExpiry.After(time.Now()) {
			return nil, errs.ErrSupportViewChanged
		}
	}
	if err := s.latest(ctx, tx); err != nil {
		return nil, err
	}
	v := &s.view
	if v.State != "ACTIVE" {
		return s, nil
	}
	// Одна сессия поставщика может одновременно содержать несколько входов.
	// Блокировка и время завершения общие, допуск относится только к одному входу.
	if s.viewRevision != p.CredentialRevision {
		s.view.Ref, s.subjectID = "", ""
		return nil, s.finish(ctx, tx, errs.ErrSupportViewChanged)
	}
	var id string
	err = tx.QueryRow(ctx, supportTarget, a.organizationID, v.SubjectRef, a.actorID).Scan(&id, &v.SubjectName, nil)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, errs.ErrUnavailable
	}
	if !v.CanStart || id != s.subjectID {
		return s, s.close(ctx, tx, "REVOKED", p.CredentialRevision)
	}
	return s, nil
}

// publicView hides past participants and suppresses a nested start while a view is active.
// publicView скрывает прежних участников и отключает вложенный запуск при действующем просмотре.
func (s *supportSession) publicView() entity.SupportView {
	v := s.view
	if v.State == "ACTIVE" {
		v.CanStart = false
		return v
	}
	if v.State == "STOPPED" {
		v.State = "IDLE"
	}
	return entity.SupportView{State: v.State, CanStart: v.CanStart}
}

// GetSupportView returns only the caller's session and commits observed expiration or revocation before readback.
// GetSupportView возвращает только собственный режим сессии и фиксирует истечение либо отзыв до ответа.
func (r *Repository) GetSupportView(ctx context.Context, p value.Principal) (entity.SupportView, error) {
	return r.manageSupport(ctx, p, nil, nil)
}

// StartSupportView requires a current interactive login and never renews a replayed start.
// StartSupportView требует свежий интерактивный вход и не продлевает срок при повторе команды.
func (r *Repository) StartSupportView(ctx context.Context, p value.Principal, m value.Mutation, subject, reason string) (entity.SupportView, error) {
	return r.manageSupport(ctx, p, &subject, func(s *supportSession, tx pgx.Tx) error {
		reason = strings.TrimSpace(reason)
		if !s.view.CanStart {
			return errs.ErrForbidden
		}
		if !validSupportKey(m) || reason == "" || strings.ContainsAny(reason, "\x00\r\n") || !utf8.ValidString(reason) || utf8.RuneCountInString(reason) > 500 || subject == "" || len(subject) > 96 {
			return errs.ErrInvalid
		}
		sum := sha256.Sum256([]byte(m.IdempotencyKey))
		key := hex.EncodeToString(sum[:])
		if key == s.request {
			if s.viewRevision != p.CredentialRevision {
				return errs.ErrConflict
			}
			if s.view.SubjectRef != subject || s.reason != reason {
				return errs.ErrIdempotencyReuse
			}
			if s.view.State != "ACTIVE" {
				return errs.ErrConflict
			}
			return nil
		}
		if s.view.State == "ACTIVE" {
			return errs.ErrConflict
		}
		// Только новая команда расходует подтверждение. До следующего входа
		// та же сессия сохраняет право повторить команду и прочитать результат.
		auth := p.CredentialAuthenticatedAt
		if !p.InteractiveAuthenticationIsFresh(time.Now().UTC(), 5*time.Minute) ||
			(s.boundAuth != nil && !auth.Equal(*s.boundAuth)) ||
			(s.view.Ref != "" && (s.endedAt == nil || !auth.After(*s.endedAt))) {
			return errs.ErrFreshAuthenticationRequired
		}
		a := s.actor
		var id, name string
		var checkedAt time.Time
		err := tx.QueryRow(ctx, supportTarget, a.organizationID, subject, a.actorID).Scan(&id, &name, &checkedAt)
		if errors.Is(err, pgx.ErrNoRows) {
			return errs.ErrForbidden
		}
		if err != nil {
			return errs.ErrUnavailable
		}
		// Допуск расхождения часов у обычных запросов здесь мог бы позволить
		// использовать одну будущую метку входа после быстрого выхода.
		if auth.After(checkedAt) || !p.InteractiveAuthenticationIsFresh(checkedAt, 5*time.Minute) {
			return errs.ErrFreshAuthenticationRequired
		}
		ref, err := newRef("sv")
		if err != nil {
			return errs.ErrUnavailable
		}
		var expires time.Time
		err = tx.QueryRow(ctx, supportOpen, ref, a.organizationID, a.actorID, id, s.digest, key, reason, p.CredentialRevision).Scan(&expires)
		if errors.Is(err, pgx.ErrNoRows) {
			return errs.ErrConflict
		}
		if err != nil {
			return errs.ErrUnavailable
		}
		s.view = entity.SupportView{Ref: ref, SubjectRef: subject, SubjectName: name, State: "ACTIVE", ExpiresAt: expires.UTC().Format(time.RFC3339Nano)}
		s.subjectID = id
		return s.record(ctx, tx, "START")
	})
}

// validSupportKey checks the bounded mutation key before computing a per-session receipt.
// validSupportKey проверяет границы ключа изменения перед созданием квитанции сессии.
func validSupportKey(m value.Mutation) bool {
	return len(m.IdempotencyKey) >= 8 && len(m.IdempotencyKey) <= 128 && strings.TrimSpace(m.IdempotencyKey) == m.IdempotencyKey
}

// StopSupportView accepts a repeated stop for the same view without affecting a new interval.
// StopSupportView допускает повтор выхода из того же просмотра без влияния на следующий интервал.
func (r *Repository) StopSupportView(ctx context.Context, p value.Principal, m value.Mutation, ref string) (entity.SupportView, error) {
	return r.manageSupport(ctx, p, nil, func(s *supportSession, tx pgx.Tx) error {
		if !validSupportKey(m) || ref == "" {
			return errs.ErrInvalid
		}
		if s.view.Ref != ref || s.viewRevision != p.CredentialRevision {
			s.view.Ref, s.subjectID = "", ""
			return errs.ErrNotFound
		}
		if s.view.State != "ACTIVE" {
			return nil
		}
		return s.close(ctx, tx, "STOPPED", p.CredentialRevision)
	})
}

// manageSupport runs session commands only for the verified, non-project web identity.
// manageSupport допускает команды сеанса только для подтверждённого веб-пользователя без проектной области.
func (r *Repository) manageSupport(ctx context.Context, p value.Principal, startTarget *string, action func(*supportSession, pgx.Tx) error) (entity.SupportView, error) {
	if p.CallerWorkload != "control-api-gateway" || p.ProjectRef != "" {
		return entity.SupportView{}, errs.ErrForbidden
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return entity.SupportView{}, errs.ErrUnavailable
	}
	defer func() { _ = tx.Rollback(ctx) }()
	s, err := r.loadSupport(ctx, tx, p, startTarget)
	if err != nil {
		return entity.SupportView{}, err
	}
	if action != nil {
		err = action(s, tx)
	}
	if err = s.finish(ctx, tx, err); err != nil {
		return entity.SupportView{}, err
	}
	return s.publicView(), nil
}
