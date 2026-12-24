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
		root.GetRef() != graph.GetRunRef() || root.GetRootRunRef() != root.GetRef() || root.GetTarget().GetAgentRef() == "" ||
		old.GetAgentRef() == "" || next.GetAgentRef() != old.GetAgentRef() || old.GetState() != cp.RunNodeState_RUN_NODE_STATE_FAILED ||
		prior.GetState() != cp.RunState_RUN_STATE_FAILED || prior.GetAttempt() < 1 || fresh.GetAttempt() <= prior.GetAttempt() ||
		fresh.GetAttempt()-prior.GetAttempt() != 1 || fresh.GetRetryOfRunRef() != prior.GetRef() || fresh.GetRef() == prior.GetRef() ||
		a.GetRef() == b.GetRef() || a.GetAgentRef() != root.GetTarget().GetAgentRef() || b.GetAgentRef() != a.GetAgentRef() ||
		a.GetRunRef() != root.GetRef() || b.GetRunRef() != root.GetRef() {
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
