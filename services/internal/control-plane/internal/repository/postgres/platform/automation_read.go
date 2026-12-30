package platform

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/query"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// automationAccess requires a signed project and collection-wide schedule permission.
// Managing an outbound connection additionally requires integration authority.
// automationAccess требует подписанный проект и право управления расписаниями проекта.
// Для управления получателем дополнительно необходимо право управления интеграциями.
func (r *Repository) automationAccess(ctx context.Context, tx pgx.Tx, s scope, project string, receiver bool) error {
	if project == "" || s.authorityProjectID == "" {
		return errs.ErrNotFound
	}
	target, err := r.resolveAccessQueryTarget(ctx, tx, s, entity.AccessScope{Kind: "RESOURCE_KIND", ResourceKind: "SCHEDULE", ProjectRef: project})
	if err != nil || target.projectID != s.authorityProjectID {
		return errs.ErrNotFound
	}
	if err = r.requireAccess(ctx, tx, s, "schedule.manage", target); err != nil {
		return err
	}
	if receiver {
		target.scope.ResourceKind = "INTEGRATION"
		return r.requireAccess(ctx, tx, s, "integration.manage", target)
	}
	return nil
}

// automationRead opens one consistent snapshot for the permission, filter and projections.
// automationRead открывает общий снимок для права, фильтра и проекций.
func (r *Repository) automationRead(ctx context.Context, p value.Principal, project string, receiver bool) (scope, pgx.Tx, error) {
	s, tx, err := r.beginScopedSnapshotRead(ctx, p)
	if err != nil {
		return scope{}, nil, err
	}
	if err = r.automationAccess(ctx, tx, s, project, receiver); err != nil {
		_ = tx.Rollback(ctx)
		return scope{}, nil, err
	}
	return s, tx, nil
}

// CheckAutomationAccess checks the selected project without scheduling a preview.
// CheckAutomationAccess проверяет выбранный проект без постановки предпросмотра в очередь.
func (r *Repository) CheckAutomationAccess(ctx context.Context, p value.Principal, project string) error {
	_, tx, err := r.automationRead(ctx, p, project, false)
	if err != nil {
		return err
	}
	return tx.Rollback(ctx)
}

// CheckAutomationCredential checks target ownership and version before storing a key.
// A prior receipt only allows reconciliation. Execute rechecks authority and exact content.
// CheckAutomationCredential проверяет владельца и версию перед сохранением ключа.
// Прежняя квитанция позволяет лишь сверку. Execute повторно проверяет права и содержимое.
func (r *Repository) CheckAutomationCredential(ctx context.Context, p value.Principal, k command.Kind, m value.Mutation, in command.AutomationInput) error {
	s, tx, err := r.automationRead(ctx, p, in.ProjectRef, k != command.RotateAutomationKey)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if k == command.CreateAutomationReceiver {
		return nil
	}
	var version *int64
	var receipt bool
	if err = tx.QueryRow(ctx, automationCredentialTarget, s.organizationID, s.authorityProjectID, s.actorID, "controlplane."+strings.ToLower(string(k)), m.IdempotencyKey, in.RuleRef, in.ReceiverRef).Scan(&receipt, &version); err != nil {
		return errs.ErrUnavailable
	}
	if version == nil {
		return errs.ErrNotFound
	}
	if m.ExpectedVersion == nil || *version != *m.ExpectedVersion && !receipt {
		return errs.ErrVersionMismatch
	}
	return nil
}

// automationReadError maps an absent selector separately from an unreadable stored projection.
// automationReadError отличает отсутствие объекта от недоступности сохранённого представления.
func automationReadError(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return errs.ErrNotFound
	}
	return errs.ErrUnavailable
}

// readAutomationRule constructs actions from lifecycle state and hides retired ingress addresses.
// readAutomationRule вычисляет действия по состоянию и скрывает отключённые адреса.
func (r *Repository) readAutomationRule(row rowScanner) (entity.AutomationRule, error) {
	var item entity.AutomationRule
	var draft, live []byte
	var endpoint string
	var rev entity.AutomationRevision
	var created *time.Time
	if err := row.Scan(&item.Ref, &item.ProjectRef, &item.Version, &item.Name, &item.State, &draft, &endpoint, &item.UpdatedAt, &rev.Revision, &rev.Digest, &live, &created); err != nil {
		return item, automationReadError(err)
	}
	if len(draft) > 0 && json.Unmarshal(draft, &item.Draft) != nil {
		return item, errs.ErrUnavailable
	}
	if rev.Revision > 0 {
		if created == nil || json.Unmarshal(live, &rev.Rule) != nil {
			return item, errs.ErrUnavailable
		}
		rev.CreatedAt = *created
		item.CurrentRevision = &rev
	}
	if item.State == "ARCHIVED" {
		item.NextActions = []string{"RESTORE"}
		return item, nil
	}
	item.NextActions = []string{"EDIT", "ARCHIVE"}
	source := rev.Rule.Source.Kind
	if item.Draft != nil {
		source = item.Draft.Source.Kind
	}
	if source == "WEBHOOK" || rev.Rule.Source.Kind == "WEBHOOK" {
		item.NextActions = append(item.NextActions, "ROTATE_KEY")
		if endpoint != "" && r.interactionPublicOrigin != "" {
			item.Endpoint = r.interactionPublicOrigin + "/api/v1/hooks/" + endpoint
		}
	}
	if item.Draft != nil && (source != "WEBHOOK" || endpoint != "") {
		item.NextActions = append(item.NextActions, "PUBLISH")
	}
	switch item.State {
	case "ACTIVE":
		item.NextActions = append(item.NextActions, "PAUSE")
	case "PAUSED":
		item.NextActions = append(item.NextActions, "RESUME")
	}
	return item, nil
}

// automationRuleTx reads a single rule in the same scope as its mutation.
// automationRuleTx читает правило в той же области, что и изменение.
func (r *Repository) automationRuleTx(ctx context.Context, tx pgx.Tx, s scope, ref string) (entity.AutomationRule, error) {
	if ref == "" {
		return entity.AutomationRule{}, errs.ErrInvalid
	}
	return r.readAutomationRule(tx.QueryRow(ctx, automationRules, s.organizationID, s.authorityProjectID, ref, "", "", "", 1))
}

// ListAutomationRules pages project rules without loading any signing material.
// ListAutomationRules возвращает правила проекта без чтения ключей подписи.
func (r *Repository) ListAutomationRules(ctx context.Context, p value.Principal, f query.Filter) ([]entity.AutomationRule, string, error) {
	s, tx, err := r.automationRead(ctx, p, f.ProjectRef, false)
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	n := boundedPage(f.Page)
	rows, err := tx.Query(ctx, automationRules, s.organizationID, s.authorityProjectID, "", f.State, strings.TrimSpace(f.Query), f.Page.Token, n+1)
	if err != nil {
		return nil, "", errs.ErrUnavailable
	}
	return readAccessRowsPage(ctx, tx, rows, n, r.readAutomationRule, func(v entity.AutomationRule) string { return v.Ref })
}

// GetAutomationRule resolves a rule by both its public reference and its signed project.
// GetAutomationRule разрешает правило по ссылке и подписанному проекту.
func (r *Repository) GetAutomationRule(ctx context.Context, p value.Principal, f query.Filter) (*entity.AutomationRule, error) {
	s, tx, err := r.automationRead(ctx, p, f.ProjectRef, false)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	item, err := r.automationRuleTx(ctx, tx, s, f.ResourceRef)
	if err != nil {
		return nil, err
	}
	return &item, nil
}

// ListAutomationRevisions uses a decreasing revision cursor, independent of saves to the current draft.
// ListAutomationRevisions использует убывающий номер ревизии без влияния правок текущего черновика.
func (r *Repository) ListAutomationRevisions(ctx context.Context, p value.Principal, f query.Filter) ([]entity.AutomationRevision, string, error) {
	s, tx, err := r.automationRead(ctx, p, f.ProjectRef, false)
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err = r.automationRuleTx(ctx, tx, s, f.ResourceRef); err != nil {
		return nil, "", err
	}
	n := boundedPage(f.Page)
	var cursor int64
	if f.Page.Token != "" {
		cursor, err = strconv.ParseInt(f.Page.Token, 10, 64)
		if err != nil || cursor <= 0 {
			return nil, "", errs.ErrInvalid
		}
	}
	rows, err := tx.Query(ctx, automationRevisions, s.organizationID, s.authorityProjectID, f.ResourceRef, cursor, n+1)
	if err != nil {
		return nil, "", errs.ErrUnavailable
	}
	return readAccessRowsPage(ctx, tx, rows, n, func(row rowScanner) (entity.AutomationRevision, error) {
		var item entity.AutomationRevision
		var raw []byte
		if row.Scan(&item.Revision, &item.Digest, &raw, &item.CreatedAt) != nil || json.Unmarshal(raw, &item.Rule) != nil {
			return item, errs.ErrUnavailable
		}
		return item, nil
	}, func(v entity.AutomationRevision) string { return strconv.FormatInt(v.Revision, 10) })
}

// readAutomationReceiver returns only public settings and permitted state changes.
// readAutomationReceiver возвращает только публичные настройки и разрешённые переходы.
func readAutomationReceiver(row rowScanner) (entity.AutomationReceiver, error) {
	var c entity.AutomationReceiver
	if err := row.Scan(&c.Ref, &c.ProjectRef, &c.Version, &c.Name, &c.Origin, &c.Path, &c.AuthScheme, &c.Idempotent, &c.Enabled); err != nil {
		return c, automationReadError(err)
	}
	c.NextActions = []string{"EDIT", "ENABLE"}
	if c.Enabled {
		c.NextActions = []string{"EDIT", "DISABLE", "TEST"}
	}
	return c, nil
}

// ListAutomationReceivers pages only the project's connections available to this manager.
// ListAutomationReceivers возвращает только доступные управляющему подключения проекта.
func (r *Repository) ListAutomationReceivers(ctx context.Context, p value.Principal, f query.Filter) ([]entity.AutomationReceiver, string, error) {
	s, tx, err := r.automationRead(ctx, p, f.ProjectRef, true)
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	n := boundedPage(f.Page)
	rows, err := tx.Query(ctx, automationReceivers, s.organizationID, s.authorityProjectID, "", f.Page.Token, n+1)
	if err != nil {
		return nil, "", errs.ErrUnavailable
	}
	return readAccessRowsPage(ctx, tx, rows, n, readAutomationReceiver, func(v entity.AutomationReceiver) string { return v.Ref })
}
