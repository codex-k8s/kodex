package platform

import (
	"context"
	"time"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// SupportPrincipal applies a verified session before dispatch. Ordinary reads only test the partial
// session index. A view replaces the entire actor identity and clears interactive credential evidence.
// SupportPrincipal проверяет подтверждённую сессию до вызова обработчика. Обычным запросам достаточно
// частичного индекса. В режиме просмотра заменяется субъект и очищаются признаки интерактивного входа.
func (r *Repository) SupportPrincipal(ctx context.Context, p value.Principal, read bool, expected string) (value.Principal, error) {
	if !lowerHexDigest(p.CredentialSessionDigest) || p.SupportViewRef != "" || p.SupportActorID != "" {
		return value.Principal{}, errs.ErrForbidden
	}
	if expected == "" {
		active, err := r.activeSupport(ctx, p)
		if err != nil {
			return value.Principal{}, err
		}
		if !active {
			return p, nil
		}
	}
	return r.supportAccess(ctx, p, read, expected)
}

// activeSupport looks up only the verified operator, tenant and session using the active partial index.
// activeSupport проверяет только подтверждённых оператора, организацию и сессию по частичному индексу.
func (r *Repository) activeSupport(ctx context.Context, p value.Principal) (bool, error) {
	var active bool
	if err := r.pool.QueryRow(ctx, supportActive, p.AuthorityTenant, p.ActorID, p.CredentialSessionDigest).Scan(&active); err != nil {
		return false, errs.ErrUnavailable
	}
	return active, nil
}

// CheckSupportResponse rechecks the same view at the disclosure boundary. Ending or switching the
// session while a handler is reading cannot transfer the result to the original operator.
// CheckSupportResponse сверяет тот же просмотр перед выдачей. Выход или смена просмотра во время
// чтения не передаёт результат исходному оператору.
func (r *Repository) CheckSupportResponse(ctx context.Context, p value.Principal, success bool) error {
	if p.SupportViewRef == "" && p.SupportActorID == "" && lowerHexDigest(p.CredentialSessionDigest) {
		active, err := r.activeSupport(ctx, p)
		if err != nil || !active {
			return err
		}
		return errs.ErrSupportViewChanged
	}
	if p.SupportViewRef == "" || p.SupportActorID == "" {
		return errs.ErrForbidden
	}
	_, err := r.supportAccess(ctx, p, success, p.SupportViewRef)
	return err
}

// supportAccess checks both parties under the same lock as stop and replays no prior admission.
// supportAccess проверяет обе стороны под той же блокировкой, что и выход, без переноса прежнего допуска.
func (r *Repository) supportAccess(ctx context.Context, p value.Principal, allowed bool, expected string) (value.Principal, error) {
	operator := p
	if p.SupportViewRef != "" {
		operator.ActorID = p.SupportActorID
		operator.SupportActorID, operator.SupportViewRef = "", ""
	}
	original, err := r.ResolvePrincipal(ctx, operator)
	if err != nil {
		return value.Principal{}, err
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return value.Principal{}, errs.ErrUnavailable
	}
	defer func() { _ = tx.Rollback(ctx) }()
	s, err := r.loadSupport(ctx, tx, original, nil)
	if err != nil {
		return value.Principal{}, err
	}
	bootstrap := allowed && expected == "" && p.SupportViewRef == "" && p.Permission == "platform.query.bootstrap.get"
	if bootstrap && s.view.State != "ACTIVE" && s.actor.actorID == operator.ActorID {
		return p, s.finish(ctx, tx, nil)
	}
	if s.view.State != "ACTIVE" || (!bootstrap && expected != s.view.Ref) {
		if expected != s.view.Ref {
			s.view.Ref, s.subjectID = "", ""
		}
		return value.Principal{}, s.finish(ctx, tx, errs.ErrSupportViewChanged)
	}
	if !allowed || s.actor.actorID != operator.ActorID ||
		(p.SupportViewRef != "" && (p.SupportViewRef != s.view.Ref || s.subjectID != p.ActorID)) {
		return value.Principal{}, s.finish(ctx, tx, errs.ErrForbidden)
	}
	if p.SupportViewRef == "" {
		if err := s.record(ctx, tx, "READ"); err != nil {
			return value.Principal{}, err
		}
		p.SupportActorID, p.SupportViewRef, p.ActorID = p.ActorID, s.view.Ref, s.subjectID
		p.CredentialAuthenticatedAt, p.CredentialACR, p.CredentialAMR = time.Time{}, "", nil
	}
	if err := s.finish(ctx, tx, nil); err != nil {
		return value.Principal{}, err
	}
	return p, nil
}
