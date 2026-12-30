package platform

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/query"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// ListAutomationEvents validates a selected run before filtering so its hidden existence cannot be inferred.
// ListAutomationEvents проверяет выбранный запуск до фильтрации, чтобы не раскрыть его существование.
func (r *Repository) ListAutomationEvents(ctx context.Context, p value.Principal, f query.Filter) ([]entity.AutomationEvent, string, error) {
	s, tx, err := r.automationRead(ctx, p, f.ProjectRef, false)
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	items, next, err := r.automationHistory(ctx, tx, s, f, "")
	if err != nil {
		return nil, "", err
	}
	return items, next, tx.Commit(ctx)
}

// automationHistory reads the event and all decisions from one snapshot. Payloads never enter this projection.
// automationHistory читает события и решения из одного снимка. Содержимое сообщений не входит в эту проекцию.
func (r *Repository) automationHistory(ctx context.Context, tx pgx.Tx, s scope, f query.Filter, eventRef string) ([]entity.AutomationEvent, string, error) {
	visible := map[string]bool{"": false}
	canRead := func(ref string) bool {
		if ok, checked := visible[ref]; checked {
			return ok
		}
		allowed := r.requireAccess(ctx, tx, s, "run.view", entity.AccessScope{Kind: "RESOURCE_INSTANCE", ResourceKind: "RUN", ResourceRef: ref, ProjectRef: f.ProjectRef}) == nil
		visible[ref] = allowed
		return allowed
	}
	if f.TargetRef != "" && !canRead(f.TargetRef) {
		return nil, "", errs.ErrNotFound
	}
	if f.ResourceRef != "" {
		if _, err := r.automationRuleTx(ctx, tx, s, f.ResourceRef); err != nil {
			return nil, "", err
		}
	}
	n := boundedPage(f.Page)
	rows, err := tx.Query(ctx, automationEvents, s.organizationID, s.authorityProjectID, f.ResourceRef, eventRef, f.TargetRef, f.Page.Token, n+1, s.actorID)
	if err != nil {
		return nil, "", errs.ErrUnavailable
	}
	replay := map[string]bool{}
	items, err := collectRowsInto(rows, []entity.AutomationEvent(nil), func(row rowScanner) (entity.AutomationEvent, error) {
		var item entity.AutomationEvent
		var eligible bool
		if err := row.Scan(&item.Ref, &item.Version, &item.RuleRef, &item.Revision, &item.EventType, &item.State, &item.Reason, &item.ParentRunRef, &item.CreatedAt, &item.ChainRef, &item.Depth, &eligible); err != nil {
			return item, errs.ErrUnavailable
		}
		replay[item.Ref] = eligible
		return item, nil
	})
	if err != nil || len(items) == 0 {
		return nil, "", err
	}
	items, next := rawAccessPage(items, n, func(v entity.AutomationEvent) string { return v.Ref })
	index := make(map[string]*entity.AutomationEvent, len(items))
	refs := make([]string, 0, len(items))
	for i := range items {
		e := &items[i]
		index[e.Ref] = e
		refs = append(refs, e.Ref)
		if !canRead(e.ParentRunRef) {
			e.ParentRunRef = ""
		}
	}
	if err = loadAutomationActions(ctx, tx, s, refs, index); err != nil {
		return nil, "", err
	}
	for i := range items {
		e := &items[i]
		pending := e.State == "PENDING"
		for j := range e.Actions {
			a := &e.Actions[j]
			if !canRead(a.RunRef) {
				a.RunRef = ""
			}
			switch a.State {
			case "PENDING", "QUEUED", "RETRY_WAIT", "CLAIMED":
				pending = true
			}
		}
		if e.State != "CANCELLED" && pending {
			e.NextActions = append(e.NextActions, "CANCEL")
		}
		if e.State != "PENDING" && !pending && replay[e.Ref] {
			e.NextActions = append(e.NextActions, "REPROCESS")
		}
	}
	return items, next, nil
}

// loadAutomationActions combines one ordered join into a bounded page of branches and attempt summaries.
// loadAutomationActions собирает одно упорядоченное соединение в ограниченную страницу веток и квитанций.
func loadAutomationActions(ctx context.Context, tx pgx.Tx, s scope, refs []string, index map[string]*entity.AutomationEvent) error {
	rows, err := tx.Query(ctx, automationEventDetails, s.organizationID, s.authorityProjectID, refs)
	if err != nil {
		return errs.ErrUnavailable
	}
	defer rows.Close()
	for rows.Next() {
		var ref string
		var a entity.AutomationAction
		var t entity.AutomationAttempt
		var created *time.Time
		var retryable bool
		if err = rows.Scan(&ref, &a.Ref, &a.Version, &a.BranchKey, &a.State, &a.Reason, &a.RunRef, &a.Attempt, &a.DeliveryRef, &a.NextAttemptAt,
			&t.Attempt, &t.Outcome, &t.Code, &t.HTTPStatus, &created, &t.CompletedAt, &retryable); err != nil {
			return errs.ErrUnavailable
		}
		e := index[ref]
		if e == nil {
			return errs.ErrUnavailable
		}
		if len(e.Actions) == 0 || e.Actions[len(e.Actions)-1].Ref != a.Ref {
			if retryable {
				a.NextActions = []string{"RETRY"}
			}
			e.Actions = append(e.Actions, a)
		}
		if created != nil {
			t.CreatedAt = *created
			current := &e.Actions[len(e.Actions)-1]
			current.Attempts = append(current.Attempts, t)
		}
	}
	if rows.Err() != nil {
		return errs.ErrUnavailable
	}
	return nil
}
