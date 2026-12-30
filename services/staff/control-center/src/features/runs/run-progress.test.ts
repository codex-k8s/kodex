import { describe, expect, it } from "vitest";
import type {
  Artifact,
  RunEvent,
  RunGraph,
  WorkflowAcceptedResult,
  WorkflowAttemptResult,
} from "@/shared/api/generated/openapi/types.gen";
import {
  runActivityFixture,
  runActivityNodeFixture,
} from "@/test-utils/run-activity-fixture";
import {
  currentStageProgress,
  elapsedRunTime,
  executionFiles,
  hasUnknownAction,
  stageFile,
} from "./run-progress";

const run = runActivityFixture({ activitySummary: "", lastEventSequence: 3 });
const node = runActivityNodeFixture(run.ref);
const graph: RunGraph = {
  runRef: run.ref,
  revision: 1,
  sequence: 3,
  nodes: [node],
  edges: [],
};
const execution = {
  runRef: run.ref,
  nodeRef: node.ref,
  sessionRef: "ses_example",
  turnRef: "trn_example",
  turnNumber: 1,
  attempt: 1,
};
const invocationRef = "inv_fixture123";
const digest = "a".repeat(64);

function call(state = "WAITING_APPROVAL", blocked = false): RunEvent {
  return {
    run,
    execution,
    ref: "evt_tool",
    runRef: run.ref,
    nodeRef: node.ref,
    sequence: 1,
    graphRevision: 1,
    occurredAt: run.createdAt,
    type: "TOOL_CALL_RECORDED",
    messageKind: "TOOL_CALL",
    summary: "",
    toolCall: {
      ref: "tcl_fixture123",
      tool: "invoke_integration",
      state: "SUCCEEDED",
      revision: 2,
      durationMs: 20,
      safeParameters: {},
      safeResult: JSON.stringify({
        version: 1,
        invocationRef,
        state,
        inputSHA256: digest,
        ...(blocked
          ? {
              admissionBlocked: true,
              admissionBlockReason: "CURRENT_ADMISSION_DENIED",
            }
          : {}),
      }),
    },
  };
}
const unknown: RunEvent = {
  ...call(),
  ref: "evt_unknown",
  sequence: 2,
  type: "TURN_PROGRESS",
  messageKind: "INTERMEDIATE_MESSAGE",
  summary: "i18n:INTEGRATION_ACTION_OUTCOME_UNKNOWN",
  integrationInvocationRef: invocationRef,
  toolCall: undefined,
};
const done: RunEvent = {
  ...unknown,
  ref: "evt_success",
  sequence: 3,
  summary: "i18n:INTEGRATION_ACTION_SUCCEEDED",
};

describe("Сводка этапов запуска", () => {
  it("различает ожидание решения, неизвестный исход и последующую сверку", () => {
    expect(hasUnknownAction(run, graph, { 1: call() })).toBe(false);
    expect(hasUnknownAction(run, graph, { 1: call(), 2: unknown })).toBe(true);
    expect(
      hasUnknownAction(run, graph, { 1: call(), 2: unknown, 3: done }),
    ).toBe(false);
    expect(hasUnknownAction(run, graph, { 1: call("UNKNOWN_OUTCOME") })).toBe(
      true,
    );
    expect(
      hasUnknownAction(run, graph, { 1: call("UNKNOWN_OUTCOME"), 3: done }),
    ).toBe(false);
    expect(hasUnknownAction(run, graph, { 1: call("READY", true) })).toBe(
      false,
    );
  });
  it("не связывает произвольный текст, чужие попытки и ещё не полученные графом события", () => {
    for (const patch of [
      { messageKind: "USER_MESSAGE" as const },
      { integrationInvocationRef: undefined },
      { integrationInvocationRef: "inv_different" },
      { execution: { ...execution, attempt: 2 } },
      { runRef: "run_foreign" },
      { sequence: 4 },
    ])
      expect(
        hasUnknownAction(run, graph, {
          1: call(),
          2: { ...unknown, ...patch },
        }),
      ).toBe(false);
    expect(hasUnknownAction(run, graph, { 2: unknown })).toBe(false);
    expect(
      hasUnknownAction(
        run,
        { ...graph, runRef: "run_other" },
        { 1: call(), 2: unknown },
      ),
    ).toBe(false);
    expect(
      hasUnknownAction(run, graph, {
        1: call(),
        2: unknown,
        3: { ...done, execution: { ...execution, attempt: 2 } },
      }),
    ).toBe(true);
  });
  it("не подменяет длительность лимитом, прогнозом или нулём", () => {
    expect(elapsedRunTime(run)).toBeUndefined();
    expect(
      elapsedRunTime({ ...run, finishedAt: "неизвестно" }),
    ).toBeUndefined();
    expect(
      elapsedRunTime({ ...run, finishedAt: "2026-08-28T07:59:59Z" }),
    ).toBeUndefined();
    expect(elapsedRunTime({ ...run, finishedAt: run.createdAt })).toBe(
      "00:00:00",
    );
    expect(elapsedRunTime({ ...run, finishedAt: "2026-08-29T11:01:02Z" })).toBe(
      "27:01:02",
    );
  });
  it("различает параллельные работы, зависимость и незакрытую доработку", () => {
    const retry = { ...node, ref: "nod_retry", displayName: "Проверка" };
    const pending: WorkflowAttemptResult = {
      attempt: 1,
      runRef: run.ref,
      accepted: false,
      effectiveState: "REWORK_PENDING",
      reason: "CHANGES_REQUIRED",
      results: [],
    };
    const progress = currentStageProgress({
      ...graph,
      nodes: [
        node,
        retry,
        {
          ...node,
          ref: "nod_rework",
          state: "WAITING",
          workflowResults: [pending],
        },
      ],
      edges: [
        {
          ref: "edg_wait",
          runRef: run.ref,
          sourceNodeRef: node.ref,
          targetNodeRef: "nod_rework",
          type: "WAITING_FOR",
          label: "",
        },
      ],
    });
    expect(progress.active).toEqual([node.displayName, retry.displayName]);
    expect(progress.incoming.get("nod_rework")).toEqual([node.displayName]);
    expect(progress.rework).toBe(true);
    expect(progress.accepted).toBe(0);
  });
  it("не засчитывает исторический PASS, отозванную зависимость или неоднозначную попытку", () => {
    const first: WorkflowAttemptResult = {
      attempt: 1,
      runRef: run.ref,
      accepted: true,
      effectiveState: "CURRENT",
      reason: "",
      results: [{ key: "QA", kind: "QA", verdict: "PASS", digest }],
    };
    function count(...workflowResults: WorkflowAttemptResult[]) {
      return currentStageProgress({
        ...graph,
        nodes: [{ ...node, workflowResults }],
      }).accepted;
    }
    expect(count(first)).toBe(1);
    expect(count(first, { ...first, attempt: 2 })).toBe(0);
    for (const effectiveState of [
      undefined,
      "STALE_DEPENDENCY",
      "HISTORICAL",
      "BLOCKED",
      "WAITING_OWNER",
    ] as const)
      expect(count({ ...first, effectiveState })).toBe(0);
  });
  it("открывает только точную, доступную и допущенную редакцию результата своего проекта", () => {
    const artifact: Artifact = {
      ref: "art_result",
      runRef: run.ref,
      sessionRef: execution.sessionRef,
      version: 1,
      projectRef: run.projectRef,
      fileName: "report.csv",
      mediaType: "text/csv",
      sizeBytes: 12,
      digest: "sha256:" + digest,
      scanState: "CLEAN",
      source: "AGENT_RESULT",
      revision: 1,
      currentRevisionRef: "rev_first",
      lifecycleState: "ACTIVE",
      agentBindings: [],
      previewAvailable: true,
      createdAt: run.createdAt,
      nextActions: ["DOWNLOAD"],
    };
    const result: WorkflowAcceptedResult = {
      key: "report",
      kind: "ARTIFACT",
      artifactRef: artifact.ref,
      artifactRevision: artifact.currentRevisionRef,
      digest,
    };
    expect(stageFile(result, [artifact], run.projectRef)).toBe(artifact);
    expect(stageFile(result, [artifact])).toBeUndefined();
    const snapshot = {
      ...graph,
      nodes: [
        { ...node, turnRef: execution.turnRef, artifactRefs: [artifact.ref] },
      ],
    };
    const event: RunEvent = {
      ...unknown,
      type: "ARTIFACT_AVAILABLE",
      messageKind: "ARTIFACT",
      summary: "",
      artifact,
      artifactRef: artifact.ref,
      integrationInvocationRef: undefined,
    };
    const published = (file: Artifact, eventOverride = event) =>
      executionFiles(
        snapshot,
        { 2: eventOverride },
        [file],
        run.projectRef,
      ).get(node.ref);
    expect(published(artifact)).toEqual([artifact]);
    expect(
      published(artifact, {
        ...event,
        execution: { ...execution, attempt: 2 },
      }),
    ).toBeUndefined();
    expect(
      published(artifact, {
        ...event,
        execution: { ...execution, sessionRef: "ses_foreign" },
      }),
    ).toBeUndefined();
    const service = {
      ...artifact,
      fileName: "result.md",
      mediaType: "text/markdown",
    };
    expect(published(service, { ...event, artifact: service })).toBeUndefined();
    const changes: Partial<Artifact>[] = [
      { projectRef: "prj_foreign" },
      { ref: "art_other" },
      { currentRevisionRef: "rev_new" },
      { digest: "b".repeat(64) },
      { lifecycleState: "DELETED" },
      { scanState: "QUARANTINED" },
      { nextActions: [] },
    ];
    for (const change of changes) {
      expect(published({ ...artifact, ...change })).toBeUndefined();
      expect(
        stageFile(result, [{ ...artifact, ...change }], run.projectRef),
      ).toBeUndefined();
    }
  });
});
