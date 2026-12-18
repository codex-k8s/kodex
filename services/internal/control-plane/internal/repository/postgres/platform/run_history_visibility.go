package platform

import (
	"context"
	_ "embed"
	"slices"
	"strconv"
	"time"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/jackc/pgx/v5"
)

// queryRunHistoryVisibility resolves the current actor's exact run access for a physical event
// stream and its explicit outgoing child links.
// queryRunHistoryVisibility разрешает доступ субъекта к точным запускам физического
// потока событий и явно связанным дочерним работам.
//
//go:embed sql/run_history_visibility.sql
var queryRunHistoryVisibility string

// runHistoryVisibility distinguishes the exact event family from other visible child links
// and ties each graph node to its current owner within the same authorization snapshot.
// runHistoryVisibility отделяет физическую семью событий от иных дочерних связей и
// привязывает каждый узел к актуальному владельцу в том же снимке авторизации.
type runHistoryVisibility struct {
	runs, family        map[string]bool
	nodeRuns            map[string]string
	complete, initiator bool
}

// readRunHistoryVisibility evaluates the standard run.view rule in the same transaction that
// reads event data. Absence of an exact known run or node never grants visibility.
// readRunHistoryVisibility проверяет стандартное право run.view в транзакции чтения событий.
// Отсутствие известного точного запуска или узла не выдаёт доступ.
func readRunHistoryVisibility(ctx context.Context, tx pgx.Tx, current scope, rootRef string) (runHistoryVisibility, error) {
	visibility := runHistoryVisibility{runs: make(map[string]bool), family: make(map[string]bool),
		nodeRuns: make(map[string]string), complete: true}
	rows, err := tx.Query(ctx, queryRunHistoryVisibility, pgx.StrictNamedArgs{
		"organization_id": current.organizationID, "root_run_ref": rootRef, "actor_id": current.actorID,
		"authority_project_id": current.authorityProjectID,
	})
	if err != nil {
		return runHistoryVisibility{}, errs.ErrUnavailable
	}
	defer rows.Close()
	for rows.Next() {
		var ref string
		var inFamily, allowed bool
		var nodes []string
		if err := rows.Scan(&ref, &inFamily, &allowed, &nodes, &visibility.initiator); err != nil {
			return runHistoryVisibility{}, errs.ErrUnavailable
		}
		visibility.runs[ref] = allowed
		if inFamily {
			visibility.family[ref] = allowed
			visibility.complete = visibility.complete && allowed
		}
		for _, nodeRef := range nodes {
			visibility.nodeRuns[nodeRef] = ref
		}
	}
	if _, found := visibility.family[rootRef]; rows.Err() != nil || !found {
		return runHistoryVisibility{}, errs.ErrUnavailable
	}
	return visibility, nil
}

// allowsEvent checks every exact owner identified by a stored event binding. The root delta
// belongs to the stream header and cannot substitute for missing event provenance.
// allowsEvent проверяет всех владельцев, установленных точными сохранёнными связями события.
// Корневой delta описывает поток и не подменяет отсутствующее происхождение события.
func (visibility runHistoryVisibility) allowsEvent(event entity.RunEvent, aggregateRef string) bool {
	hasOrigin := false
	if allowed, found := visibility.family[aggregateRef]; found {
		if !allowed {
			return false
		}
		hasOrigin = true
	}
	delta := event.Delta
	if node := delta.Node; node != nil || event.NodeRef != "" {
		if node == nil || node.Ref != event.NodeRef || visibility.nodeRuns[node.Ref] != node.RunRef || !visibility.family[node.RunRef] {
			return false
		}
		hasOrigin = true
	}
	if execution := delta.Execution; execution != nil {
		if execution.NodeRef != event.NodeRef || visibility.nodeRuns[execution.NodeRef] != execution.RunRef || !visibility.family[execution.RunRef] {
			return false
		}
		hasOrigin = true
	} else if delta.Message != nil || delta.ModelMeasurement != nil || delta.ModelCostEstimate != nil || event.MessageKind == "TOOL_CALL" {
		return false
	}
	if edge := delta.Edge; edge != nil || event.EdgeRef != "" {
		if edge == nil || edge.Ref != event.EdgeRef || !visibility.allowsEdge(*edge) {
			return false
		}
		hasOrigin = true
	}
	if gate := delta.Gate; gate != nil || event.GateRef != "" {
		if gate == nil || gate.Ref != event.GateRef || !visibility.family[gate.RunRef] ||
			(gate.NodeRef != "" && !visibility.family[visibility.nodeRuns[gate.NodeRef]]) {
			return false
		}
		hasOrigin = true
	}
	if artifact := delta.Artifact; artifact != nil || event.ArtifactRef != "" {
		if artifact == nil || artifact.Ref != event.ArtifactRef || !visibility.family[artifact.RunRef] ||
			(artifact.NodeRef != "" && !visibility.family[visibility.nodeRuns[artifact.NodeRef]]) {
			return false
		}
		hasOrigin = true
	}
	if incident := delta.Incident; incident != nil {
		if !visibility.family[incident.RunRef] {
			return false
		}
		hasOrigin = true
	}
	return hasOrigin
}

// allowsEdge requires visibility of both real endpoints, including a previous execution
// reached through a recorded continuation edge.
// allowsEdge требует доступа к обоим концам, включая предыдущее выполнение, связанное
// сохранённым ребром продолжения.
func (visibility runHistoryVisibility) allowsEdge(edge entity.RunEdge) bool {
	return visibility.runs[visibility.nodeRuns[edge.SourceNodeRef]] &&
		visibility.runs[visibility.nodeRuns[edge.TargetNodeRef]]
}

// restrictDelegationEdge lets a recipient read its own delegated task while withholding the
// source edge when its other endpoint is not visible. The task retains its exact node binding.
// restrictDelegationEdge сохраняет собственную задачу адресата и скрывает ребро с чужим концом,
// оставляя точную привязку задачи к узлу.
func (visibility runHistoryVisibility) restrictDelegationEdge(event *entity.RunEvent) {
	if event.Type == "DELEGATION_CREATED" && event.Delta.Node != nil && event.Delta.Edge != nil &&
		visibility.family[event.Delta.Node.RunRef] && event.Delta.Edge.Ref == event.EdgeRef &&
		event.Delta.Edge.TargetNodeRef == event.NodeRef && !visibility.allowsEdge(*event.Delta.Edge) {
		event.EdgeRef, event.Delta.Edge = "", nil
	}
}

// restrictNodeLinks removes graph references that would expose another run through a node the
// actor can see.
// restrictNodeLinks убирает из доступного узла ссылки, раскрывающие чужой запуск.
func (visibility runHistoryVisibility) restrictNodeLinks(node *entity.RunNode) {
	node.ChildRunRefs = slices.DeleteFunc(node.ChildRunRefs, func(ref string) bool { return !visibility.runs[ref] })
	if !visibility.family[visibility.nodeRuns[node.ParentNodeRef]] {
		node.ParentNodeRef = ""
	}
	if !visibility.complete {
		node.CallbackSummary = ""
		node.WorkflowResults = nil
	}
}

// restrictGraph drops unapproved nodes and edges crossing their boundary without changing the
// root sequence or the identity of the originally selected run.
// restrictGraph исключает недоступные узлы и рёбра через границу доступа, сохраняя курсор
// корня и идентификатор выбранного запуска.
func (visibility runHistoryVisibility) restrictGraph(graph *entity.RunGraph) {
	graph.Nodes = slices.DeleteFunc(graph.Nodes, func(node entity.RunNode) bool {
		return visibility.nodeRuns[node.Ref] != node.RunRef || !visibility.runs[node.RunRef]
	})
	for index := range graph.Nodes {
		visibility.restrictNodeLinks(&graph.Nodes[index])
	}
	graph.Edges = slices.DeleteFunc(graph.Edges, func(edge entity.RunEdge) bool { return !visibility.allowsEdge(edge) })
}

// restrictRunGrouping clears physical-family rollups for a partially visible graph. Exact
// selected-run lifecycle and per-run actions remain available through their normal read path.
// restrictRunGrouping убирает сводные данные физической семьи при частичном доступе к
// графу. Состояние и действия выбранного запуска остаются доступны штатным чтением.
func restrictRunGrouping(run *entity.Run) {
	run.ArtifactRefs, run.GateRefs = nil, nil
	if run.Ref == run.RootRunRef {
		run.Usage = entity.TokenUsage{}
		run.ResultSummary, run.SafeErrorCode, run.SafeErrorMessage, run.ActivitySummary = "", "", "", ""
	}
}

// restrictEventGrouping removes the shared root rollup and any hidden graph references from an
// otherwise authorized event if the caller lacks access to some of the physical family.
// restrictEventGrouping убирает общую сводку корня и скрытые графовые связи из разрешённого события
// при частичном доступе к физической семье.
func (visibility runHistoryVisibility) restrictEventGrouping(event *entity.RunEvent) {
	if event.Delta.Node != nil {
		visibility.restrictNodeLinks(event.Delta.Node)
	}
	if visibility.complete {
		return
	}
	if event.Delta.Node == nil && event.Delta.Edge == nil && event.Delta.Gate == nil &&
		event.Delta.Artifact == nil && event.Delta.Incident == nil {
		event.Summary, event.Progress = " ", ""
	}
	root := event.Delta.Run
	root.ResultSummary, root.SafeErrorCode, root.SafeErrorMessage = "", "", ""
	root.ArtifactRefs, root.GateRefs, root.NextActions = nil, nil, nil
	root.Usage = entity.TokenUsage{}
	if visibility.family[event.RunRef] {
		root.NextActions = []string{"OPEN"}
	} else {
		root.Version, root.State, root.QueueReason = 1, "QUEUED", ""
		root.StartedAt, root.FinishedAt = nil, nil
		event.RunState = ""
	}
}

// redactedRunHistoryEventRefPrefix identifies an authorization cursor without exposing stored event identity.
// redactedRunHistoryEventRefPrefix обозначает курсор авторизации без раскрытия ссылки события.
const redactedRunHistoryEventRefPrefix = "evt_redacted_"

// redactedRunHistoryEvent keeps only the opaque stream cursor, with fixed neutral values for
// required fields. The synthetic reference never overlaps the ordinary evt_ plus 24-byte encoding.
// redactedRunHistoryEvent сохраняет только курсор потока и нейтральные значения обязательных
// полей. Синтетическая ссылка не пересекается с форматом обычных событий.
func redactedRunHistoryEvent(rootRef string, sequence, graphRevision int64) entity.RunEvent {
	return entity.RunEvent{
		Ref:    redactedRunHistoryEventRefPrefix + digestBytes([]byte(rootRef+":"+strconv.FormatInt(sequence, 10))),
		RunRef: rootRef, Sequence: sequence, GraphRevision: graphRevision,
		Type: "RUN_METADATA_UPDATED", Summary: " ", MessageKind: "STATE",
		OccurredAt: time.Unix(0, 0).UTC(), Actor: entity.RunEventActor{Kind: "PLATFORM", Ref: "platform", Name: "Platform"},
		Delta: entity.RunEventDelta{Run: &entity.RunDelta{
			Ref: rootRef, State: "QUEUED", Version: 1, GraphRevision: graphRevision, EventSequence: sequence,
		}},
	}
}
