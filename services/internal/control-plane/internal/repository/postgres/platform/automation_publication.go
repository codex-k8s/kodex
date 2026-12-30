package platform

import (
	"context"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value/automation"
)

// checkAutomationTarget requires current visibility or launch rights for a server-resolved target version.
// checkAutomationTarget проверяет действующее право просмотра или запуска версии, разрешённой сервером.
func (r *Repository) checkAutomationTarget(ctx context.Context, tx pgx.Tx, s scope, project, kind, ref string, version int64, launch bool) error {
	permission := strings.ToLower(kind) + ".view"
	if launch {
		permission = strings.ToLower(kind) + ".launch"
	}
	if err := r.requireAccess(ctx, tx, s, permission, entity.AccessScope{Kind: "RESOURCE_INSTANCE", ResourceKind: kind, ProjectRef: project, ResourceRef: ref}); err != nil {
		return err
	}
	target := entity.RunTarget{Type: kind, Ref: ref}
	actual, digest, err := r.validateScheduleTarget(ctx, tx, s.organizationID, s.authorityProjectID, target)
	if err != nil {
		return err
	}
	if actual != version {
		return errs.ErrVersionMismatch
	}
	if launch {
		return r.requireNoninteractiveTargetCredentials(ctx, tx, s, s.authorityProjectID, target, "INTEGRATION", digest)
	}
	return nil
}

// checkAutomationBranch independently authorizes one execution or exact receiver version.
// checkAutomationBranch независимо проверяет один запуск или точную версию получателя.
func (r *Repository) checkAutomationBranch(ctx context.Context, tx pgx.Tx, s scope, project string, t automation.Target) error {
	if t.Kind != "WEBHOOK" {
		return r.checkAutomationTarget(ctx, tx, s, project, t.Kind, t.TargetRef, t.TargetVersion, true)
	}
	if err := r.automationAccess(ctx, tx, s, project, true); err != nil {
		return err
	}
	c, err := readAutomationReceiver(tx.QueryRow(ctx, automationReceivers, s.organizationID, s.authorityProjectID, t.ConnectionRef, "", 1))
	if err != nil {
		return err
	}
	if c.Version != t.ConnectionVersion {
		return errs.ErrVersionMismatch
	}
	if !c.Enabled {
		return errs.ErrConflict
	}
	return nil
}

// validatePublication checks pinned dependencies and the entire local graph while holding the project lock.
// validatePublication сверяет зависимости и полный местный граф под блокировкой проекта.
func (r *Repository) validatePublication(ctx context.Context, tx pgx.Tx, s scope, v entity.AutomationRule, d automation.Definition) error {
	if d.Validate() != nil {
		return errs.ErrInvalid
	}
	src := d.Source
	if src.Kind == "WEBHOOK" {
		if v.Endpoint == "" {
			return errs.ErrConflict
		}
	} else if err := r.checkAutomationTarget(ctx, tx, s, v.ProjectRef, src.TargetType, src.TargetRef, src.TargetVersion, false); err != nil {
		return err
	}
	edges := map[string][]string{}
	node := src.TargetType + ":" + src.TargetRef
	for _, t := range d.Targets {
		if err := r.checkAutomationBranch(ctx, tx, s, v.ProjectRef, t); err != nil {
			return err
		}
		if t.Kind != "WEBHOOK" && src.Kind == "RUN_FINISHED" {
			edges[node] = append(edges[node], t.Kind+":"+t.TargetRef)
		}
	}
	if len(edges) == 0 {
		return nil
	}
	rows, err := tx.Query(ctx, automationGraph, s.organizationID, s.authorityProjectID, v.Ref)
	if err != nil {
		return errs.ErrUnavailable
	}
	defer rows.Close()
	for rows.Next() {
		var a, b, c, d string
		if rows.Scan(&a, &b, &c, &d) != nil {
			return errs.ErrUnavailable
		}
		edges[a+":"+b] = append(edges[a+":"+b], c+":"+d)
	}
	if rows.Err() != nil {
		return errs.ErrUnavailable
	}
	if automation.ValidateChain(edges) != nil {
		return errs.ErrConflict
	}
	return nil
}
