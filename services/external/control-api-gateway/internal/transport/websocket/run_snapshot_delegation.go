package websockettransport

import cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"

// validDelegationRetry checks the public part of a retry proved by the control plane's private receipt.
// validDelegationRetry проверяет публичную часть повтора, подтверждённого сохранённой квитанцией сервера.
func validDelegationRetry(graph *cp.RunGraph, edge *cp.RunEdge, nodes map[string]*cp.RunNode, runs map[string]*cp.Run) bool {
	root := runs[graph.GetRunRef()]
	old, next := nodes[edge.GetSourceNodeRef()], nodes[edge.GetTargetNodeRef()]
	prior, fresh := runs[old.GetRunRef()], runs[next.GetRunRef()]
	a, b := nodes[old.GetParentNodeRef()], nodes[next.GetParentNodeRef()]
	if edge.GetType() != cp.RunEdgeType_RUN_EDGE_TYPE_RETRY_OF || edge.GetRunRef() != graph.GetRunRef() ||
		root.GetRef() != graph.GetRunRef() || root.GetRootRunRef() != root.GetRef() || root.GetRef() == "" ||
		old.GetAgentRef() == "" || next.GetAgentRef() != old.GetAgentRef() ||
		prior.GetAttempt() < 1 || fresh.GetAttempt() <= prior.GetAttempt() ||
		fresh.GetAttempt()-prior.GetAttempt() != 1 || fresh.GetRetryOfRunRef() != prior.GetRef() || fresh.GetRef() == prior.GetRef() ||
		b.GetRunRef() != root.GetRef() || b.GetAgentRef() == "" {
		return false
	}
	for _, node := range []*cp.RunNode{a, b, old, next} {
		if node.GetType() != cp.RunNodeType_RUN_NODE_TYPE_AGENT_EXECUTION {
			return false
		}
	}
	for _, child := range []*cp.Run{prior, fresh} {
		if child.GetParentRunRef() != root.GetRef() || child.GetRootRunRef() != root.GetRef() || child.GetRef() == root.GetRef() ||
			child.GetProjectRef() != root.GetProjectRef() || child.GetSource() != cp.RunSource_RUN_SOURCE_AGENT_DELEGATION ||
			child.GetTarget().GetAgentRef() != old.GetAgentRef() {
			return false
		}
	}
	if root.GetTarget().GetWorkflowRef() != "" {
		return prior.GetState() == cp.RunState_RUN_STATE_SUCCEEDED && old.GetState() == cp.RunNodeState_RUN_NODE_STATE_SUCCEEDED &&
			validWorkflowReworkLinks(graph, nodes, old, next, b)
	}
	if a.GetRef() == b.GetRef() || a.GetAgentRef() != root.GetTarget().GetAgentRef() || b.GetAgentRef() != a.GetAgentRef() ||
		a.GetRunRef() != root.GetRef() || prior.GetState() != cp.RunState_RUN_STATE_FAILED || old.GetState() != cp.RunNodeState_RUN_NODE_STATE_FAILED {
		return false
	}
	// Вторая попытка ещё может выполняться, поэтому её ответ не обязателен.
	unique := func(kind cp.RunEdgeType, source, target string) bool {
		count := 0
		for _, candidate := range graph.GetEdges() {
			if candidate.GetType() == kind && candidate.GetSourceNodeRef() == source && candidate.GetTargetNodeRef() == target && candidate.GetRunRef() == root.GetRef() {
				count++
			}
		}
		return count == 1
	}
	return unique(cp.RunEdgeType_RUN_EDGE_TYPE_DELEGATED_TO, a.GetRef(), old.GetRef()) &&
		unique(cp.RunEdgeType_RUN_EDGE_TYPE_CALLBACK_TO, old.GetRef(), a.GetRef()) &&
		unique(cp.RunEdgeType_RUN_EDGE_TYPE_CONTINUES, a.GetRef(), b.GetRef()) &&
		unique(cp.RunEdgeType_RUN_EDGE_TYPE_DELEGATED_TO, b.GetRef(), next.GetRef())
}

// validWorkflowReworkLinks checks the public part of a human-requested workflow revision. The
// control plane verifies the private decision, workflow version, step and retry identity.
// validWorkflowReworkLinks проверяет видимые связи доработки по решению человека. Закрытое
// решение, версию процесса, этап и точную привязку повторной попытки сверяет Control Plane.
func validWorkflowReworkLinks(graph *cp.RunGraph, nodes map[string]*cp.RunNode, old, next, coordinator *cp.RunNode) bool {
	if old.GetAttempt() < 1 || next.GetAttempt() <= old.GetAttempt() || next.GetAttempt()-old.GetAttempt() != 1 ||
		len(old.GetWorkflowResults()) != 0 || len(next.GetWorkflowResults()) != 0 {
		return false
	}
	// Внутренние продолжения исполнителя и координатора не меняют физический запуск.
	in, out := map[string]*cp.RunEdge{}, map[string]*cp.RunEdge{}
	gates := 0
	for _, edge := range graph.GetEdges() {
		from, to := edge.GetSourceNodeRef(), edge.GetTargetNodeRef()
		switch edge.GetType() {
		case cp.RunEdgeType_RUN_EDGE_TYPE_WAITING_FOR:
			if from != old.GetRef() {
				continue
			}
			gate := nodes[to]
			if edge.GetRunRef() != graph.GetRunRef() || gate.GetType() != cp.RunNodeType_RUN_NODE_TYPE_HUMAN_GATE ||
				gate.GetState() != cp.RunNodeState_RUN_NODE_STATE_SUCCEEDED || gate.GetRunRef() != old.GetRunRef() || gate.GetParentNodeRef() != from {
				return false
			}
			gates++
		case cp.RunEdgeType_RUN_EDGE_TYPE_CONTINUES:
			if nodes[from].GetRunRef() != nodes[to].GetRunRef() {
				continue
			}
			if _, ok := in[to]; ok {
				in[to] = nil
			} else {
				in[to] = edge
			}
			if _, ok := out[from]; ok {
				out[from] = nil
			} else {
				out[from] = edge
			}
		}
	}
	if gates != 1 {
		return false
	}
	// Находим первый узел исполнителя и предшественника координатора без развилок.
	trace := func(node *cp.RunNode, stop string) *cp.RunNode {
		for range len(nodes) {
			if node.GetRef() == stop {
				return node
			}
			edge, found := in[node.GetRef()]
			if !found && stop == "" {
				return node
			}
			parent := nodes[node.GetParentNodeRef()]
			if edge == nil || edge.GetRunRef() != graph.GetRunRef() || edge.GetSourceNodeRef() != parent.GetRef() || out[parent.GetRef()] != edge ||
				parent.GetType() != cp.RunNodeType_RUN_NODE_TYPE_AGENT_EXECUTION || parent.GetState() != cp.RunNodeState_RUN_NODE_STATE_SUCCEEDED ||
				parent.GetRunRef() != node.GetRunRef() || parent.GetAgentRef() != node.GetAgentRef() || parent.GetAttempt() < 1 ||
				node.GetAttempt() <= parent.GetAttempt() || node.GetAttempt()-parent.GetAttempt() != 1 {
				return nil
			}
			node = parent
		}
		return nil
	}
	first := trace(old, "")
	parent := nodes[first.GetParentNodeRef()]
	if first == nil || parent == nil || parent.GetRunRef() != graph.GetRunRef() || parent.GetAgentRef() != coordinator.GetAgentRef() || trace(coordinator, parent.GetRef()) == nil {
		return false
	}
	paired := func(agent, child *cp.RunNode) bool {
		children, delegations, callbacks := 0, 0, 0
		for _, ref := range agent.GetChildRunRefs() {
			if ref == child.GetRunRef() {
				children++
			}
		}
		for _, edge := range graph.GetEdges() {
			if edge.GetType() == cp.RunEdgeType_RUN_EDGE_TYPE_DELEGATED_TO && edge.GetTargetNodeRef() == child.GetRef() {
				if edge.GetRunRef() != graph.GetRunRef() || edge.GetSourceNodeRef() != agent.GetRef() {
					return false
				}
				delegations++
			}
			if edge.GetType() == cp.RunEdgeType_RUN_EDGE_TYPE_CALLBACK_TO && edge.GetSourceNodeRef() == child.GetRef() {
				if edge.GetRunRef() != graph.GetRunRef() || edge.GetTargetNodeRef() != agent.GetRef() {
					return false
				}
				callbacks++
			}
		}
		return children == 1 && delegations == 1 && callbacks == 1
	}
	return paired(parent, first) && paired(coordinator, next)
}
