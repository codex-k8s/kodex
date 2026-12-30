import { requestSignal } from "@/shared/api/client";
import {
  getRunNodeRetry,
  retryRunNode,
} from "@/shared/api/generated/openapi/sdk.gen";
import type {
  Run,
  RunGraph,
  RunNode,
  RunNodeRetry,
} from "@/shared/api/generated/openapi/types.gen";
import { mutateWithRetry } from "@/shared/api/mutation";
import {
  assertOwnerRequest,
  ownerRequestSignal,
} from "@/shared/api/owner-lifetime";
import { unwrap } from "@/shared/api/problem";

// Выбор сессии без узла разрешает только единственное последнее продолжение её корня.
export function failedContinuation(
  run: Run,
  graph: RunGraph,
  nodeRef?: string,
): RunNode | undefined {
  if (
    run.ref !== run.rootRunRef ||
    graph.runRef !== run.ref ||
    run.state !== "FAILED" ||
    run.source !== "CONTROL_CENTER" ||
    run.target.type !== "WORKFLOW" ||
    !run.sessionRef
  )
    return;
  const candidates = graph.nodes.filter(
    (node) =>
      node.runRef === run.ref &&
      node.type === "AGENT_EXECUTION" &&
      node.state === "FAILED" &&
      node.safeErrorCode === "PROVIDER_UNAVAILABLE" &&
      !!node.turnRef &&
      !!node.agentRef &&
      graph.edges.some(
        (edge) =>
          edge.targetNodeRef === node.ref &&
          edge.sourceNodeRef === node.parentNodeRef &&
          (edge.type === "CONTINUES" || edge.type === "RETRY_OF"),
      ) &&
      !graph.edges.some((edge) => edge.sourceNodeRef === node.ref),
  );
  const node = candidates.length === 1 ? candidates[0] : undefined;
  return nodeRef && nodeRef !== node?.ref ? undefined : node;
}

function verifyRetry(view: RunNodeRetry, run: Run, node: RunNode) {
  if (
    view.runRef !== run.ref ||
    view.nodeRef !== node.ref ||
    node.runRef !== run.ref ||
    !Number.isSafeInteger(view.nodeVersion) ||
    view.nodeVersion < 1 ||
    !Object.is(view.allowed, true) ||
    view.retryDisposition !== "REVIEW_REQUIRED" ||
    view.effectState !== "UNKNOWN" ||
    view.failurePhase !== "UNKNOWN"
  )
    throw new Error("Invalid coordinator retry decision");
}

export async function inspectCoordinatorRetry(
  run: Run,
  node: RunNode,
  signal: AbortSignal,
) {
  const scope = AbortSignal.any([ownerRequestSignal(), signal]);
  const { data } = await unwrap(
    getRunNodeRetry({
      path: { runRef: run.ref, nodeRef: node.ref },
      signal: requestSignal(scope),
      cache: "no-store",
    }),
  );
  assertOwnerRequest(scope);
  if (!data.allowed) return;
  verifyRetry(data, run, node);
  return data;
}

export async function submitCoordinatorRetry(
  run: Run,
  node: RunNode,
  view: RunNodeRetry,
  reviewed: boolean,
) {
  if (!reviewed) throw new Error("Prior effects must be reviewed");
  verifyRetry(view, run, node);
  const scope = ownerRequestSignal();
  const { data } = await mutateWithRetry((headers) => {
    const match = headers["If-Match"];
    if (!match) throw new Error("Missing failed node version");
    return retryRunNode({
      path: { runRef: run.ref, nodeRef: node.ref },
      body: { effectsReviewed: true },
      headers: { ...headers, "If-Match": match },
      signal: requestSignal(scope),
    });
  }, view.nodeVersion);
  assertOwnerRequest(scope);
  const edges = data.graph.edges.filter(
    (edge) => edge.type === "RETRY_OF" && edge.sourceNodeRef === node.ref,
  );
  const fresh = data.graph.nodes.find(
    (item) => item.ref === edges[0]?.targetNodeRef,
  );
  if (
    data.run.ref !== run.ref ||
    data.run.rootRunRef !== run.ref ||
    data.run.sessionRef !== run.sessionRef ||
    data.run.projectRef !== run.projectRef ||
    data.run.state !== "RUNNING" ||
    data.graph.runRef !== run.ref ||
    edges.length !== 1 ||
    !fresh ||
    fresh.runRef !== run.ref ||
    fresh.parentNodeRef !== node.ref ||
    fresh.type !== "AGENT_EXECUTION" ||
    fresh.agentRef !== node.agentRef ||
    fresh.attempt !== node.attempt + 1 ||
    !fresh.turnRef ||
    fresh.turnRef === node.turnRef
  )
    throw new Error("Coordinator retry response changed identity");
  return fresh.ref;
}
