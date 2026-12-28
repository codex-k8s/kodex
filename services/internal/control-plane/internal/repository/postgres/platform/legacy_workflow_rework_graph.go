package platform

import (
	"context"
	_ "embed"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/jackc/pgx/v5"
)

// queryLegacyReworkGraphLinks proves child retry edges from stored owner gates; its private pins never enter a public graph DTO.
// queryLegacyReworkGraphLinks доказывает child retry edges по сохранённым owner Gates; private pins не входят в публичный DTO.
//
//go:embed sql/legacy_workflow_rework__graph_links.sql
var queryLegacyReworkGraphLinks string

// queryDelegationGraphLinks ties failed delegates to their recorded retry permission and the receiving coordinator.
// queryDelegationGraphLinks сверяет разрешение повтора неудачного поручения с квитанцией координатора.
//
//go:embed sql/runtime_delegate__retry_graph_links.sql
var queryDelegationGraphLinks string

// queryLegacyReworkInsertRetry appends an exact physical retry edge without modifying either historical endpoint.
// queryLegacyReworkInsertRetry добавляет точное physical retry ребро без изменения исторических концов.
//
//go:embed sql/legacy_workflow_rework__insert_retry.sql
var queryLegacyReworkInsertRetry string

// childRetryGraphLink is an owner-read proof, not authority inferred from a caller's visible edge.
// childRetryGraphLink является owner-read доказательством, а не authority из видимого ребра вызывающего.
type childRetryGraphLink struct {
	PriorRun, Run, PriorNode, Node string
	Independent                    bool
}

// readChildRetryGraphLinksTx fetches private proofs only for a graph containing same-root child retry runs.
// readChildRetryGraphLinksTx читает private proofs лишь для графа с same-root child retry runs.
func readChildRetryGraphLinksTx(ctx context.Context, tx pgx.Tx, current scope, graph *entity.RunGraph, runs map[string]entity.Run) (map[string]childRetryGraphLink, error) {
	needed := false
	for _, run := range runs {
		needed = needed || run.Ref != graph.RunRef && run.RootRunRef == graph.RunRef && run.RetryOfRunRef != ""
	}
	if !needed {
		return nil, nil
	}
	query := queryLegacyReworkGraphLinks
	independent := runs[graph.RunRef].Target.Type == "AGENT"
	if independent {
		query = queryDelegationGraphLinks
	}
	rows, err := tx.Query(ctx, query, pgx.StrictNamedArgs{"organization_id": current.organizationID, "root_ref": graph.RunRef})
	if err != nil {
		return nil, errs.ErrUnavailable
	}
	defer rows.Close()
	links := map[string]childRetryGraphLink{}
	for rows.Next() {
		var ref string
		link := childRetryGraphLink{Independent: independent}
		if rows.Scan(&ref, &link.PriorRun, &link.Run, &link.PriorNode, &link.Node) != nil {
			return nil, errs.ErrUnavailable
		}
		if _, exists := links[ref]; exists {
			return nil, errs.ErrUnavailable
		}
		links[ref] = link
	}
	if rows.Err() != nil {
		return nil, errs.ErrUnavailable
	}
	return links, nil
}

// validChildRetryGraphLink requires exact owner pins and same-root physical retry identity; ordinary child retry remains rejected without a proof.
// validChildRetryGraphLink требует точные owner pins и same-root physical retry; без proof обычный child retry отклоняется.
func validChildRetryGraphLink(graphRef string, edge entity.RunEdge, oldNode, newNode entity.RunNode, prior, fresh entity.Run, proof childRetryGraphLink) bool {
	state := "SUCCEEDED"
	if proof.Independent {
		state = "FAILED"
		if prior.State != state || prior.Target.Ref != oldNode.AgentRef || fresh.Target.Ref != newNode.AgentRef ||
			prior.ParentRunRef != graphRef || fresh.ParentRunRef != graphRef || oldNode.ParentNodeRef == newNode.ParentNodeRef {
			return false
		}
	}
	return edge.Type == "RETRY_OF" && edge.RunRef == graphRef && prior.RootRunRef == graphRef && fresh.RootRunRef == graphRef &&
		prior.Ref != fresh.Ref && prior.Ref != graphRef && fresh.Ref != graphRef && prior.ProjectRef == fresh.ProjectRef &&
		fresh.RetryOfRunRef == prior.Ref && fresh.Attempt == prior.Attempt+1 && prior.Attempt > 0 &&
		oldNode.Type == "AGENT_EXECUTION" && newNode.Type == "AGENT_EXECUTION" && oldNode.State == state &&
		oldNode.AgentRef != "" && oldNode.AgentRef == newNode.AgentRef && oldNode.ParentNodeRef != "" && newNode.ParentNodeRef != "" &&
		proof.PriorRun == prior.Ref && proof.Run == fresh.Ref && proof.PriorNode == oldNode.Ref && proof.Node == newNode.Ref
}
