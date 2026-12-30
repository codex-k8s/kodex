package platform

import (
	"context"
	"sort"
	"strconv"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/jackc/pgx/v5"
)

// maximumGraphRunSnapshots bounds distinct root/node/child run snapshots read for one graph to128.
// It limits projection work, not the number of executable child runs or a caller permission scope.
// maximumGraphRunSnapshots ограничивает число различных снимков root/node/child запусков одного
// графа до128. Ограничивает работу проекции, а не число исполнимых дочерних запусков и не область
// прав вызывающего субъекта.
const maximumGraphRunSnapshots = 128

// attachGraphRuns collects bounded valid node/child refs, sorts them and reuses the fully
// projected root from the caller snapshot. It reads each other run with session readiness
// in that same snapshot and enforces exact project and
// root/parent/retry-predecessor lineage before assigning graph.Runs. Root cursor/version is not a
// SessionStorage version; errors do not publish a partial graph run list or commit.
// attachGraphRuns собирает ограниченные корректные ссылки узлов и дочерних запусков, сортирует их
// и повторно использует полную проекцию корня из снимка вызывающего кода. Остальные запуски читает
// вместе с готовностью сессии из того же снимка. Проверяет точные проект и
// root/parent/retry-predecessor связи до назначения graph.Runs. Версия и курсор root не являются
// версией SessionStorage; ошибки не публикуют частичный список запусков графа и не завершают
// транзакцию.
func (repository *Repository) attachGraphRuns(ctx context.Context, tx pgx.Tx, current scope, graph *entity.RunGraph, root entity.Run) error {
	if root.RootRunRef != graph.RunRef || root.Ref != graph.RunRef {
		return errs.ErrUnavailable
	}
	refs := map[string]bool{graph.RunRef: true}
	for _, node := range graph.Nodes {
		if !validOverlayHistoryRef(node.RunRef) {
			return errs.ErrUnavailable
		}
		refs[node.RunRef] = true
		for _, ref := range node.ChildRunRefs {
			if !validOverlayHistoryRef(ref) {
				return errs.ErrUnavailable
			}
			refs[ref] = true
		}
		if len(refs) > maximumGraphRunSnapshots {
			return errs.ErrUnavailable
		}
	}
	keys := make([]string, 0, len(refs))
	for ref := range refs {
		keys = append(keys, ref)
	}
	sort.Strings(keys)
	values := make([]entity.Run, 0, len(keys))
	byRef := make(map[string]entity.Run, len(keys))
	for _, ref := range keys {
		item := root
		if ref != root.Ref {
			other, err := repository.readRunProjection(ctx, tx, current, ref, true)
			if err != nil {
				return err
			}
			item = other
		}
		if item.Ref != ref || item.ProjectRef != root.ProjectRef {
			return errs.ErrUnavailable
		}
		values = append(values, item)
		byRef[item.Ref] = item
	}
	reworkLinks, err := readChildRetryGraphLinksTx(ctx, tx, current, graph, byRef)
	if err != nil {
		return err
	}
	if root.Target.Type == "WORKFLOW" {
		reworkLinks, err = attachCoordinatorProofs(ctx, tx, current, graph, reworkLinks)
		if err != nil {
			return err
		}
	}
	predecessors, valid := graphRetryPredecessorsWithRework(graph, byRef, reworkLinks)
	if !valid {
		return errs.ErrUnavailable
	}
	for _, item := range values {
		crossRoot := item.Ref == item.RootRunRef && item.ParentRunRef != item.Ref && refs[item.ParentRunRef]
		if item.RootRunRef != graph.RunRef && !crossRoot && !predecessors[item.Ref] {
			return errs.ErrUnavailable
		}
	}
	graph.Runs = values
	return nil
}

// graphRetryPredecessors validates root-to-root RETRY_OF/CONTINUES edges against already read
// owner run rows, rejecting ambiguous predecessor links, mismatched retry/session/state and
// cycles. Same-run CONTINUES attempt edges are ignored. It returns admitted predecessor refs
// without extra reads or proving the entire graph execution lifecycle.
// graphRetryPredecessors проверяет root-to-root рёбра RETRY_OF/CONTINUES по уже прочитанным
// строкам владельца, отклоняя неоднозначных предшественников, несовпадение retry/session/state и
// циклы. Внутренние CONTINUES рёбра попыток одного запуска пропускаются. Возвращает допустимые
// ссылки предшественников без дополнительных чтений и без доказательства всего жизненного цикла
// графа.
func graphRetryPredecessors(graph *entity.RunGraph, runs map[string]entity.Run) (map[string]bool, bool) {
	return graphRetryPredecessorsWithRework(graph, runs, nil)
}

// graphRetryPredecessorsWithRework keeps the original cross-root checks and admits only child links proved by a gate or callback receipt.
// graphRetryPredecessorsWithRework сохраняет прежние cross-root проверки и допускает только связи, подтверждённые решением или квитанцией.
func graphRetryPredecessorsWithRework(graph *entity.RunGraph, runs map[string]entity.Run, reworkLinks map[string]childRetryGraphLink) (map[string]bool, bool) {
	nodes := make(map[string]entity.RunNode, len(graph.Nodes))
	for _, node := range graph.Nodes {
		nodes[node.Ref] = node
	}
	links := map[string]string{}
	predecessors := map[string]bool{}
	serverTargets, serverSlots := map[string]bool{}, map[string]bool{}
	serverVersion := ""
	for _, edge := range graph.Edges {
		if proof := edge.ServerWorkflowRetry; proof != nil {
			version := proof.WorkflowVersionRef + ":" + proof.WorkflowVersionDigest
			slot := proof.OriginNodeRef + ":" + strconv.FormatInt(int64(proof.BusinessAttempt), 10)
			if !validWorkflowRetrySnapshot(graph, edge, nodes, runs) || serverTargets[edge.TargetNodeRef] || serverSlots[slot] ||
				serverVersion != "" && serverVersion != version {
				return nil, false
			}
			serverVersion = version
			serverTargets[edge.TargetNodeRef], serverSlots[slot] = true, true
			continue
		}
		if edge.Type != "RETRY_OF" && edge.Type != "CONTINUES" {
			continue
		}
		oldNode, oldOK := nodes[edge.SourceNodeRef]
		newNode, newOK := nodes[edge.TargetNodeRef]
		// CONTINUES внутри одного run также связывает agent attempts. Только
		// отдельное root-to-root ребро доказывает predecessor другой root lineage.
		if edge.Type == "CONTINUES" && oldOK && newOK && oldNode.RunRef == newNode.RunRef {
			continue
		}
		old, oldRunOK := runs[oldNode.RunRef]
		fresh, newRunOK := runs[newNode.RunRef]
		if proof, exists := reworkLinks[edge.Ref]; exists {
			if proof.PriorRun == graph.RunRef && proof.Run == graph.RunRef &&
				oldRunOK && newRunOK && old.Ref == graph.RunRef && fresh.Ref == graph.RunRef &&
				old.Target.Type == "WORKFLOW" && old.Source == "CONTROL_CENTER" &&
				edge.Type == "RETRY_OF" && edge.RunRef == graph.RunRef &&
				oldNode.Type == "AGENT_EXECUTION" && newNode.Type == oldNode.Type && oldNode.State == "FAILED" &&
				oldNode.Ref == proof.PriorNode && newNode.Ref == proof.Node && newNode.ParentNodeRef == oldNode.Ref &&
				oldNode.AgentRef != "" && newNode.AgentRef == oldNode.AgentRef && newNode.Attempt == oldNode.Attempt+1 &&
				newNode.TurnRef != "" && oldNode.TurnRef != "" && newNode.TurnRef != oldNode.TurnRef {
				continue
			}
			if !oldOK || !newOK || !oldRunOK || !newRunOK || links[fresh.Ref] != "" || !validChildRetryGraphLink(graph.RunRef, edge, oldNode, newNode, old, fresh, proof) {
				return nil, false
			}
			links[fresh.Ref] = old.Ref
			continue
		}
		if !oldOK || !newOK || !oldRunOK || !newRunOK || !validPredecessorAnchors(edge.Type, oldNode, newNode, old, fresh) || old.RootRunRef != old.Ref || fresh.RootRunRef != fresh.Ref || edge.RunRef != fresh.Ref || old.Ref == fresh.Ref || links[fresh.Ref] != "" {
			return nil, false
		}
		if (edge.Type == "RETRY_OF" && fresh.RetryOfRunRef != old.Ref) ||
			(edge.Type == "CONTINUES" && (old.SessionRef == "" || fresh.SessionRef != old.SessionRef ||
				!contains([]string{"SUCCEEDED", "FAILED", "CANCELLED"}, old.State) || fresh.RetryOfRunRef != "")) {
			return nil, false
		}
		links[fresh.Ref] = old.Ref
		predecessors[old.Ref] = true
	}
	for _, run := range runs {
		if run.RetryOfRunRef != "" {
			if _, present := runs[run.RetryOfRunRef]; present && links[run.Ref] != run.RetryOfRunRef {
				return nil, false
			}
		}
	}
	for ref := range links {
		seen := map[string]bool{}
		for current := ref; current != ""; current = links[current] {
			if seen[current] {
				return nil, false
			}
			seen[current] = true
		}
	}
	return predecessors, true
}

// validPredecessorAnchors accepts ordinary process roots or exact assistant retry anchors. Assistant identity, session and increasing attempt come from owner-read runs; no caller field grants cross-root access.
// validPredecessorAnchors принимает корни обычного процесса либо точные узлы повтора помощника. Помощник, сессия и возрастающая попытка берутся из прочитанных владельцем запусков; поле клиента не даёт межкорневого доступа.
func validPredecessorAnchors(edgeType string, oldNode, newNode entity.RunNode, old, fresh entity.Run) bool {
	if oldNode.Type == "ROOT_PROCESS" && newNode.Type == "ROOT_PROCESS" {
		return true
	}
	if edgeType != "RETRY_OF" || oldNode.Type != "AGENT_EXECUTION" || newNode.Type != "AGENT_EXECUTION" || oldNode.ParentNodeRef != "" || newNode.ParentNodeRef != "" {
		return false
	}
	pin, next := old.AssistantPin, fresh.AssistantPin
	return old.Source == "SYSTEM_ASSISTANT" && fresh.Source == "SYSTEM_ASSISTANT" &&
		old.Target.Type == "SYSTEM_ASSISTANT" && fresh.Target.Type == "SYSTEM_ASSISTANT" &&
		pin != nil && next != nil && *pin == *next && pin.AssistantRef != "" &&
		old.Target.Ref == pin.AssistantRef && fresh.Target.Ref == pin.AssistantRef &&
		oldNode.AgentRef == pin.AssistantRef && newNode.AgentRef == pin.AssistantRef &&
		old.SessionRef != "" && old.SessionRef == fresh.SessionRef && old.Attempt > 0 && fresh.Attempt > old.Attempt && fresh.Attempt-old.Attempt == 1
}
