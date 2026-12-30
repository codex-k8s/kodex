package platform

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/jackc/pgx/v5"
	"slices"

	"github.com/codex-k8s/kodex/libs/go/internalrpcauth"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value/automation"
)

// advanceAutomation keeps each owner transition independent of the scheduler's calendar leases.
// advanceAutomation отделяет переходы владельца от календарных аренд планировщика.
func (r *Repository) advanceAutomation(ctx context.Context, p value.Principal, step func(context.Context, pgx.Tx, scope) error) error {
	worker, tx, err := r.beginScopedTransaction(ctx, p, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if maintenance, err := lockMaintenanceAdmission(ctx, tx); err != nil || maintenance {
		return err
	}
	if err = step(ctx, tx, worker); err != nil {
		return err
	}
	if tx.Commit(ctx) != nil {
		return errs.ErrUnavailable
	}
	return nil
}

// publishedAuthority refreshes the publishing subject and requires access to the exact source run.
// publishedAuthority проверяет издателя и его доступ к точному исходному запуску.
func (r *Repository) publishedAuthority(ctx context.Context, tx pgx.Tx, worker scope, actor, projectID, project, source string, outbound bool) (scope, error) {
	s, err := resolveScopeFrom(ctx, tx, value.Principal{ActorID: actor, AuthorityTenant: worker.organizationRef, ProjectRef: projectID, CorrelationRef: worker.correlationRef}, nil)
	if err != nil {
		return s, err
	}
	if err = r.automationAccess(ctx, tx, s, project, outbound); err != nil {
		return s, err
	}
	if source != "" {
		err = r.requireAccess(ctx, tx, s, "run.view", entity.AccessScope{Kind: "RESOURCE_INSTANCE", ResourceKind: "RUN", ProjectRef: project, ResourceRef: source})
	}
	return s, err
}

// dispatchAutomationResult resolves a single terminal event. Paused rules retain their place.
// dispatchAutomationResult обрабатывает одно окончательное событие. Приостановленные правила сохраняют очередь.
func (r *Repository) dispatchAutomationResult(ctx context.Context, tx pgx.Tx, worker scope) error {
	var project string
	err := tx.QueryRow(ctx, automationPendingProject, worker.organizationID).Scan(&worker.authorityProjectID, &project)
	if errors.Is(err, pgx.ErrNoRows) {
		// Use the idle poll and its maintenance guard. Active and uncertain work never expires here.
		// Используем свободный такт под защитой обслуживания. Активные и спорные задания сохраняются.
		if _, err := tx.Exec(ctx, automationExpireInputs, worker.organizationID); err != nil {
			return errs.ErrUnavailable
		}
		return nil
	}
	if err != nil {
		return errs.ErrUnavailable
	}
	if err = lockAutomationGraph(ctx, tx, worker, project); err != nil {
		return err
	}
	var id, kind, runID, actor, runRef string
	var version int64
	var active bool
	var d automation.Definition
	err = tx.QueryRow(ctx, automationPendingResult, worker.organizationID, worker.authorityProjectID).Scan(&id, &kind, &runID, &version, &active, &d, &actor)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return errs.ErrUnavailable
	}
	finish := func(state, reason string) error {
		return writeAutomation(ctx, tx, automationRouteEvent, id, state, reason)
	}
	if !active {
		return finish("CANCELLED", "REVISION_RETIRED")
	}
	if d.Validate() != nil || d.Source.Kind != "RUN_FINISHED" {
		return finish("REJECTED", "INVALID_RULE")
	}
	if !slices.Contains(d.Source.Outcomes, kind) {
		return finish("FILTERED", "EVENT_TYPE")
	}
	err = tx.QueryRow(ctx, automationSourceIdentity, worker.organizationID, worker.authorityProjectID, runID, version, kind, d.Source.TargetType, d.Source.TargetRef, d.Source.TargetVersion).Scan(&runRef)
	if errors.Is(err, pgx.ErrNoRows) {
		return finish("REJECTED", "SOURCE_CHANGED")
	}
	if err != nil {
		return errs.ErrUnavailable
	}
	s, err := r.publishedAuthority(ctx, tx, worker, actor, worker.authorityProjectID, project, runRef, false)
	if errors.Is(err, errs.ErrUnavailable) {
		return err
	}
	if err != nil {
		return finish("REJECTED", "SOURCE_UNAVAILABLE")
	}
	var input json.RawMessage
	var summary, code string
	if err = tx.QueryRow(ctx, automationSourceResult, worker.organizationID, worker.authorityProjectID, runID, version).Scan(&input, &summary, &code); err != nil {
		return automationReadError(err)
	}
	result := map[string]any{"summary": summary, "errorCode": code}
	var parsed map[string]any
	if kind == "SUCCEEDED" && len(summary) <= 256<<10 && internalrpcauth.DecodeStrictJSON([]byte(summary), &parsed) == nil && parsed != nil {
		result["data"] = parsed
	}
	raw, err := json.Marshal(map[string]any{"state": kind, "runRef": runRef, "input": input, "result": result})
	if err != nil || len(raw) > 256<<10 {
		return finish("REJECTED", "RESULT_TOO_LARGE")
	}
	return r.routeAutomation(ctx, tx, s, d, routeSource{eventID: id, project: project, sourceRun: runRef, data: raw})
}
