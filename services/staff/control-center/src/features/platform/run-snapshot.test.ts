import { createPinia, setActivePinia } from "pinia";
import { beforeEach, describe, expect, it } from "vitest";
import type { Run, RunGraph } from "@/shared/api/generated/openapi/types.gen";
import { failedContinuation } from "@/features/runs/coordinator-retry";
import { usePlatformStore } from "./store";
import { workflowRetrySnapshot } from "@/test/workflow-retry-snapshot";

function requiredFixture<T>(value: T | undefined): T {
  if (value === undefined) throw new Error("Missing required test fixture");
  return value;
}

function fixture(): { graph: RunGraph; runs: Run[] } {
  const root: Run = {
    ref: "run_root0001",
    rootRunRef: "run_root0001",
    version: 4,
    projectRef: "prj_project1",
    sessionRef: "ses_root0001",
    sessionReadiness: {
      sessionRef: "ses_root0001",
      storageState: "LIVE",
      reason: "NO_SESSION_BLOCKER",
    },
    source: "CONTROL_CENTER",
    target: {
      type: "AGENT",
      ref: "agt_fixture1",
      displayName: "Сотрудник",
      version: 1,
    },
    title: "Синтетический запуск",
    titleSource: "SERVER_DEFAULT",
    activitySummary: "",
    initiator: { ref: "actor_fixture1", displayName: "Владелец" },
    attempt: 1,
    state: "RUNNING",
    graphRevision: 4,
    lastEventSequence: 7,
    createdAt: "2026-08-23T00:00:00Z",
    artifactRefs: [],
    gateRefs: [],
    nextActions: [],
    usage: {
      totalTokens: 0,
      inputTokens: 0,
      cachedInputTokens: 0,
      cacheWriteInputTokens: 0,
      outputTokens: 0,
      reasoningOutputTokens: 0,
      modelContextWindow: 0,
    },
  };
  const child = structuredClone(root);
  child.ref = "run_child001";
  child.parentRunRef = root.ref;
  child.sessionRef = "ses_child001";
  requiredFixture(child.sessionReadiness).sessionRef = child.sessionRef;
  const graph: RunGraph = {
    runRef: root.ref,
    revision: 4,
    sequence: 7,
    edges: [],
    nodes: [
      {
        ref: "nod_child001",
        runRef: child.ref,
        type: "AGENT_EXECUTION",
        state: "RUNNING",
        displayName: "Сотрудник",
        attempt: 1,
        createdAt: root.createdAt,
        artifactRefs: [],
        childRunRefs: [],
        nextActions: [],
      },
    ],
  };
  return { graph, runs: [root, child] };
}

describe("SERVER business retry full snapshot", () => {
  beforeEach(() => setActivePinia(createPinia()));
  const make = (previous = 1, accepted = false) =>
    workflowRetrySnapshot(
      requiredFixture(fixture().runs[0]),
      previous,
      accepted,
    );
  for (const previous of [1, 2, 3])
    for (const accepted of [false, true])
      it(`принимает цепочку попытки ${String(previous + 1)} и accepted=${String(accepted)} после terminal`, () => {
        const value = make(previous, accepted),
          store = usePlatformStore();
        for (const run of value.runs)
          if (run.state === "RUNNING") run.state = "CANCELLED";
        for (const node of value.graph.nodes)
          if (node.state === "RUNNING" || node.state === "QUEUED")
            node.state = "CANCELLED";
        store.applyRunReadinessSnapshot(value.graph, value.runs);
        expect(
          store.hasRunReadinessSnapshot(
            value.graph.runRef,
            value.graph.sequence,
          ),
        ).toBe(true);
        expect(
          store.graphs[value.graph.runRef]?.edges.filter(
            (edge) => edge.serverWorkflowRetry,
          ),
        ).toHaveLength(previous);
        store.applyRunReadinessSnapshot(
          structuredClone(value.graph),
          structuredClone(value.runs),
        );
        expect(Object.keys(store.runs)).toHaveLength(value.runs.length);
      });
  const cases: [string, (value: ReturnType<typeof make>) => void][] = [
    [
      "нет technical edge",
      (v) => {
        v.graph.edges = v.graph.edges.filter(
          (edge) =>
            edge.type !== "CONTINUES" || edge.targetNodeRef !== v.final.ref,
        );
      },
    ],
    [
      "повтор technical edge",
      (v) => {
        const edge = requiredFixture(
          v.graph.edges.find(
            (edge) =>
              edge.type === "CONTINUES" && edge.targetNodeRef === v.final.ref,
          ),
        );
        v.graph.edges.push({ ...edge, ref: "edg_duplicate1" });
      },
    ],
    [
      "пропуск runtime attempt",
      (v) => {
        v.final.attempt = 5;
      },
    ],
    [
      "technical parent подменён root",
      (v) => {
        v.final.parentNodeRef = "nod_root0001";
      },
    ],
    [
      "чужой technical run",
      (v) => {
        requiredFixture(
          v.graph.nodes.find((node) => node.ref === "nod_technical2"),
        ).runRef = v.fresh.ref;
      },
    ],
    [
      "чужой technical agent",
      (v) => {
        requiredFixture(
          v.graph.nodes.find((node) => node.ref === "nod_technical2"),
        ).agentRef = "agt_foreign1";
      },
    ],
    [
      "null proof",
      (v) => {
        Object.assign(v.retry, { serverWorkflowRetry: null });
      },
    ],
    [
      "неполный proof",
      (v) => {
        Object.assign(v.retry, { serverWorkflowRetry: { stepKey: "work" } });
      },
    ],
    [
      "digest с newline",
      (v) => {
        requiredFixture(v.retry.serverWorkflowRetry).workflowVersionDigest =
          "a".repeat(64) + "\n";
      },
    ],
    [
      "step с newline",
      (v) => {
        requiredFixture(v.retry.serverWorkflowRetry).stepKey = "work\n";
      },
    ],
    [
      "ref с newline",
      (v) => {
        requiredFixture(v.retry.serverWorkflowRetry).workflowVersionRef += "\n";
      },
    ],
    [
      "нет proof",
      (v) => {
        delete v.retry.serverWorkflowRetry;
      },
    ],
    [
      "лишнее поле",
      (v) => {
        Object.assign(v.retry.serverWorkflowRetry ?? {}, {
          privateGrant: "not-authority",
        });
      },
    ],
    [
      "неизвестный origin",
      (v) => {
        requiredFixture(v.retry.serverWorkflowRetry).originNodeRef =
          "nod_foreign1";
      },
    ],
    [
      "неверный step",
      (v) => {
        requiredFixture(v.retry.serverWorkflowRetry).stepKey = "invalid.step";
      },
    ],
    [
      "пропуск попытки",
      (v) => {
        requiredFixture(v.retry.serverWorkflowRetry).businessAttempt = 4;
      },
    ],
    [
      "дробная попытка",
      (v) => {
        requiredFixture(v.retry.serverWorkflowRetry).previousBusinessAttempt =
          1.5;
      },
    ],
    [
      "пятая попытка",
      (v) => {
        const p = requiredFixture(v.retry.serverWorkflowRetry);
        p.previousBusinessAttempt = 4;
        p.businessAttempt = 5;
      },
    ],
    [
      "неверный digest",
      (v) => {
        requiredFixture(v.retry.serverWorkflowRetry).workflowVersionDigest =
          "G".repeat(64);
      },
    ],
    [
      "нет journal",
      (v) => {
        delete v.origin.workflowResults;
      },
    ],
    [
      "чужой journal run",
      (v) => {
        requiredFixture(v.origin.workflowResults?.[0]).runRef = "run_foreign1";
      },
    ],
    [
      "повтор journal",
      (v) => {
        const first = requiredFixture(v.origin.workflowResults?.[0]);
        v.origin.workflowResults?.push(first);
      },
    ],
    [
      "неверный agent",
      (v) => {
        v.current.agentRef = "agt_foreign1";
      },
    ],
    [
      "неверный parent",
      (v) => {
        v.current.parentNodeRef = "nod_foreign1";
      },
    ],
    [
      "неверный runtime attempt",
      (v) => {
        v.current.attempt = 2;
      },
    ],
    [
      "чужой root",
      (v) => {
        v.retry.runRef = "run_foreign1";
      },
    ],
    [
      "чужой project",
      (v) => {
        v.fresh.projectRef = "prj_foreign1";
      },
    ],
    [
      "подмена ordinary retry",
      (v) => {
        v.fresh.retryOfRunRef = v.final.runRef;
      },
    ],
    [
      "proof на CONTINUES",
      (v) => {
        v.retry.type = "CONTINUES";
      },
    ],
    [
      "дублирование slot",
      (v) => {
        v.graph.edges.push({ ...v.retry, ref: "edg_duplicate1" });
      },
    ],
  ];
  for (const [name, mutate] of cases)
    it("закрыто отклоняет " + name, () => {
      const value = make(),
        store = usePlatformStore();
      mutate(value);
      expect(() =>
        store.applyRunReadinessSnapshot(value.graph, value.runs),
      ).toThrow();
      expect(Object.keys(store.runs)).toEqual([]);
    });
  it("не смешивает версии proof в одной цепочке", () => {
    const value = make(3),
      store = usePlatformStore();
    requiredFixture(value.retry.serverWorkflowRetry).workflowVersionRef =
      "wfv_foreign1";
    expect(() =>
      store.applyRunReadinessSnapshot(value.graph, value.runs),
    ).toThrow();
  });
  it("требует собственное proof первого physical node прежней business attempt", () => {
    const value = make(3),
      store = usePlatformStore();
    value.graph.edges = value.graph.edges.filter(
      (edge) => edge.serverWorkflowRetry?.businessAttempt !== 2,
    );
    expect(() =>
      store.applyRunReadinessSnapshot(value.graph, value.runs),
    ).toThrow();
  });
});

describe("полный owner run snapshot", () => {
  beforeEach(() => setActivePinia(createPinia()));
  it("сохраняет INITIALIZING и запрет продолжения до первого checkpoint", () => {
    const store = usePlatformStore(),
      value = fixture();
    const run = requiredFixture(value.runs[1]);
    const readiness = requiredFixture(run.sessionReadiness);
    readiness.storageState = "INITIALIZING";
    readiness.reason = "STORAGE_NOT_LIVE";
    run.nextActions = [];
    store.applyRunReadinessSnapshot(value.graph, value.runs);
    expect(store.runs[run.ref]?.sessionReadiness).toEqual(readiness);
    expect(store.runs[run.ref]?.nextActions).toEqual([]);
  });
  it("обновляет shared child storage при прежних Run.version и graph cursor без HTTP", () => {
    const store = usePlatformStore(),
      value = fixture();
    store.applyRunReadinessSnapshot(value.graph, value.runs);
    requiredFixture(
      requiredFixture(value.runs[1]).sessionReadiness,
    ).storageState = "ERROR";
    requiredFixture(requiredFixture(value.runs[1]).sessionReadiness).reason =
      "STORAGE_NOT_LIVE";
    store.applyRunReadinessSnapshot(value.graph, structuredClone(value.runs));
    expect(store.runs.run_child001?.sessionReadiness?.storageState).toBe(
      "ERROR",
    );
    expect(store.hasRunReadinessSnapshot(value.graph.runRef, 7)).toBe(true);
  });
  it("принимает workspace blocker с прежним LIVE и прежним курсором графа", () => {
    const store = usePlatformStore();
    const value = fixture();
    store.applyRunReadinessSnapshot(value.graph, value.runs);
    const child = requiredFixture(value.runs[1]);
    const readiness = requiredFixture(child.sessionReadiness);
    readiness.reason = "WORKSPACE_SNAPSHOT_FAILED";
    store.applyRunReadinessSnapshot(value.graph, structuredClone(value.runs));
    expect(store.runs[child.ref]?.sessionReadiness).toMatchObject({
      storageState: "LIVE",
      reason: "WORKSPACE_SNAPSHOT_FAILED",
    });
    expect(store.hasRunReadinessSnapshot(value.graph.runRef, 7)).toBe(true);
  });

  it("принимает точный canonical child root из graph", () => {
    const store = usePlatformStore(),
      value = fixture();
    requiredFixture(value.runs[1]).rootRunRef = requiredFixture(
      value.runs[1],
    ).ref;
    requiredFixture(value.graph.nodes[0]).runRef = value.graph.runRef;
    requiredFixture(value.graph.nodes[0]).childRunRefs = [
      requiredFixture(value.runs[1]).ref,
    ];
    store.applyRunReadinessSnapshot(value.graph, value.runs);
    expect(store.runs.run_child001?.parentRunRef).toBe(value.graph.runRef);
  });
  for (const [name, mutate] of [
    ["omitted", (v: ReturnType<typeof fixture>) => v.runs.pop()],
    [
      "duplicate graph node",
      (v: ReturnType<typeof fixture>) =>
        v.graph.nodes.push(requiredFixture(v.graph.nodes[0])),
    ],
    [
      "duplicate",
      (v: ReturnType<typeof fixture>) =>
        (v.runs[1] = requiredFixture(v.runs[0])),
    ],
    [
      "malformed child locator",
      (v: ReturnType<typeof fixture>) =>
        requiredFixture(v.graph.nodes[0]).childRunRefs.push("private/foreign"),
    ],
    [
      "foreign child locator",
      (v: ReturnType<typeof fixture>) =>
        requiredFixture(v.graph.nodes[0]).childRunRefs.push("run_foreign1"),
    ],
    [
      "unknown storage",
      (v: ReturnType<typeof fixture>) => {
        requiredFixture(
          requiredFixture(v.runs[1]).sessionReadiness,
        ).storageState = "UNKNOWN_STATE" as "ERROR";
      },
    ],
    [
      "foreign",
      (v: ReturnType<typeof fixture>) =>
        (requiredFixture(v.runs[1]).projectRef = "prj_foreign1"),
    ],
    [
      "unrelated",
      (v: ReturnType<typeof fixture>) =>
        (requiredFixture(v.runs[1]).rootRunRef = "run_foreign1"),
    ],
    [
      "missing parent",
      (v: ReturnType<typeof fixture>) => {
        requiredFixture(v.runs[1]).rootRunRef = requiredFixture(v.runs[1]).ref;
        delete requiredFixture(v.runs[1]).parentRunRef;
      },
    ],
    [
      "foreign parent",
      (v: ReturnType<typeof fixture>) => {
        requiredFixture(v.runs[1]).rootRunRef = requiredFixture(v.runs[1]).ref;
        requiredFixture(v.runs[1]).parentRunRef = "run_foreign1";
      },
    ],
    [
      "missing readiness",
      (v: ReturnType<typeof fixture>) =>
        delete requiredFixture(v.runs[1]).sessionReadiness,
    ],
    [
      "session mismatch",
      (v: ReturnType<typeof fixture>) =>
        (requiredFixture(
          requiredFixture(v.runs[1]).sessionReadiness,
        ).sessionRef = "ses_foreign1"),
    ],
    ["stale graph", (v: ReturnType<typeof fixture>) => v.graph.sequence--],
    [
      "stale version",
      (v: ReturnType<typeof fixture>) => requiredFixture(v.runs[1]).version--,
    ],
    [
      "overflow",
      (v: ReturnType<typeof fixture>) => {
        while (v.runs.length <= 128) v.runs.push(requiredFixture(v.runs[1]));
      },
    ],
  ] as const) {
    it("атомарно отклоняет " + name, () => {
      const store = usePlatformStore(),
        initial = fixture();
      store.applyRunReadinessSnapshot(
        initial.graph,
        structuredClone(initial.runs),
      );
      const before = JSON.stringify({ runs: store.runs, graphs: store.graphs });
      const corrupt = fixture();
      mutate(corrupt);
      expect(() =>
        store.applyRunReadinessSnapshot(corrupt.graph, corrupt.runs),
      ).toThrow();
      expect(JSON.stringify({ runs: store.runs, graphs: store.graphs })).toBe(
        before,
      );
    });
  }
  it("отзыв очищает только ранее подтверждённые root/child refs", () => {
    const store = usePlatformStore(),
      value = fixture();
    requiredFixture(value.runs[1]).rootRunRef = requiredFixture(
      value.runs[1],
    ).ref;
    store.applyRunReadinessSnapshot(value.graph, value.runs);
    const foreign = structuredClone(requiredFixture(value.runs[0]));
    foreign.ref = foreign.rootRunRef = "run_foreign1";
    store.runs[foreign.ref] = foreign;
    store.graphs.run_child001 = { ...value.graph, runRef: "run_child001" };
    store.clearRunReadinessSnapshot(value.graph.runRef);
    expect(store.runs.run_root0001).toBeUndefined();
    expect(store.runs.run_child001).toBeUndefined();
    expect(store.graphs.run_child001).toBeUndefined();
    expect(store.runs.run_foreign1).toBeDefined();
    expect(store.hasRunReadinessSnapshot(value.graph.runRef, 7)).toBe(false);
  });
  it("принимает root без graph nodes", () => {
    const store = usePlatformStore(),
      value = fixture();
    value.graph.nodes = [];
    value.runs.pop();
    store.applyRunReadinessSnapshot(value.graph, value.runs);
    expect(store.runs.run_root0001).toBeDefined();
  });
  const retryFixture = () => {
    const value = fixture(),
      root = requiredFixture(value.runs[0]),
      old = requiredFixture(value.runs[1]);
    old.rootRunRef = old.ref;
    delete old.parentRunRef;
    old.state = "CANCELLED";
    root.retryOfRunRef = old.ref;
    const previous = {
      ...requiredFixture(value.graph.nodes[0]),
      ref: "nod_previous",
      runRef: old.ref,
      type: "ROOT_PROCESS" as const,
    };
    const current = { ...previous, ref: "nod_current1", runRef: root.ref };
    value.graph.nodes = [previous, current];
    value.graph.edges = [
      {
        ref: "edg_retry001",
        runRef: root.ref,
        sourceNodeRef: previous.ref,
        targetNodeRef: current.ref,
        type: "RETRY_OF",
        label: "",
      },
    ];
    return value;
  };
  it("принимает cancelled retry predecessor по exact edge и owner pin", () => {
    const store = usePlatformStore(),
      value = retryFixture();
    store.applyRunReadinessSnapshot(value.graph, value.runs);
    expect(store.runs.run_child001?.state).toBe("CANCELLED");
  });
  it.each(["SYSTEM", "PROJECT"] as const)(
    "принимает повтор %s помощника только с точной привязкой",
    (scope) => {
      for (const defect of [
        "",
        "agent",
        "parent",
        "target",
        "pin",
        "session",
        "attempt",
        "continuation",
        "missing pin",
      ]) {
        const store = usePlatformStore(),
          value = retryFixture();
        store.bootstrap = { organizationRef: "org_fixture1" } as NonNullable<
          typeof store.bootstrap
        >;
        const root = requiredFixture(value.runs[0]),
          old = requiredFixture(value.runs[1]);
        for (const run of value.runs) {
          run.source = "SYSTEM_ASSISTANT";
          run.target = {
            type: "SYSTEM_ASSISTANT",
            ref: "agt_fixture1",
            displayName: "Помощник",
            version: 1,
          };
          run.assistantPin = {
            scope,
            organizationRef: "org_fixture1",
            conversationRef: "cnv_fixture1",
            assistantRef: "agt_fixture1",
            projectRef: run.projectRef,
            ...(scope === "PROJECT" ? { profileRef: "asp_fixture1" } : {}),
          };
        }
        old.sessionRef = root.sessionRef;
        requiredFixture(old.sessionReadiness).sessionRef = requiredFixture(
          root.sessionRef,
        );
        old.attempt = 1;
        root.attempt = 2;
        for (const node of value.graph.nodes) {
          node.type = "AGENT_EXECUTION";
          node.agentRef = "agt_fixture1";
          delete node.parentNodeRef;
        }
        const node = requiredFixture(value.graph.nodes[0]);
        if (defect === "agent") node.agentRef = "agt_foreign1";
        if (defect === "parent") node.parentNodeRef = "nod_foreign1";
        if (defect === "target") old.target.type = "AGENT";
        if (defect === "pin")
          requiredFixture(root.assistantPin).conversationRef = "cnv_foreign1";
        if (defect === "session") root.sessionRef = "ses_foreign1";
        if (defect === "attempt") root.attempt = 1;
        if (defect === "missing pin") delete old.assistantPin;
        if (defect === "continuation") {
          requiredFixture(value.graph.edges[0]).type = "CONTINUES";
          old.state = "SUCCEEDED";
          delete root.retryOfRunRef;
        }
        if (!defect)
          expect(() =>
            store.applyRunReadinessSnapshot(value.graph, value.runs),
          ).not.toThrow();
        else
          expect(() =>
            store.applyRunReadinessSnapshot(value.graph, value.runs),
          ).toThrow();
      }
    },
  );
  const continuationFixture = () => {
    const value = retryFixture(),
      root = requiredFixture(value.runs[0]),
      old = requiredFixture(value.runs[1]);
    delete root.retryOfRunRef;
    old.state = "SUCCEEDED";
    old.sessionRef = root.sessionRef;
    requiredFixture(old.sessionReadiness).sessionRef = requiredFixture(
      root.sessionRef,
    );
    requiredFixture(value.graph.edges[0]).type = "CONTINUES";
    return value;
  };
  it.each(["SUCCEEDED", "FAILED", "CANCELLED"] as const)(
    "принимает завершённого предшественника %s той же сессии",
    (state) => {
      const store = usePlatformStore(),
        value = continuationFixture();
      requiredFixture(value.runs[1]).state = state;
      store.applyRunReadinessSnapshot(value.graph, value.runs);
      expect(store.runs.run_child001?.state).toBe(state);
    },
  );
  for (const name of [
    "missing",
    "session",
    "state",
    "node",
    "retry",
    "duplicate",
  ] as const) {
    it("отклоняет неподтверждённый continuation: " + name, () => {
      const store = usePlatformStore(),
        value = continuationFixture(),
        old = requiredFixture(value.runs[1]);
      if (name === "missing") value.graph.edges = [];
      if (name === "session") old.sessionRef = "ses_foreign1";
      if (name === "state") old.state = "RUNNING";
      if (name === "node")
        requiredFixture(value.graph.nodes[0]).type = "AGENT_EXECUTION";
      if (name === "retry")
        requiredFixture(value.runs[0]).retryOfRunRef = old.ref;
      if (name === "duplicate")
        value.graph.edges.push(requiredFixture(value.graph.edges[0]));
      expect(() =>
        store.applyRunReadinessSnapshot(value.graph, value.runs),
      ).toThrow();
      expect(store.runs).toEqual({});
    });
  }
  for (const [name, mutate] of [
    [
      "missing retry edge",
      (v: ReturnType<typeof fixture>) => {
        v.graph.edges = [];
      },
    ],
    [
      "foreign retry node",
      (v: ReturnType<typeof fixture>) => {
        requiredFixture(v.graph.edges[0]).sourceNodeRef = "nod_foreign1";
      },
    ],
    [
      "retry pin mismatch",
      (v: ReturnType<typeof fixture>) => {
        requiredFixture(v.runs[0]).retryOfRunRef = "run_foreign1";
      },
    ],
    [
      "duplicate retry edge",
      (v: ReturnType<typeof fixture>) => {
        v.graph.edges.push(requiredFixture(v.graph.edges[0]));
      },
    ],
    [
      "retry cycle",
      (v: ReturnType<typeof fixture>) => {
        requiredFixture(v.runs[1]).retryOfRunRef = requiredFixture(
          v.runs[0],
        ).ref;
        v.graph.edges.push({
          ...requiredFixture(v.graph.edges[0]),
          ref: "edg_reverse1",
          runRef: requiredFixture(v.runs[1]).ref,
          sourceNodeRef: "nod_current1",
          targetNodeRef: "nod_previous",
        });
      },
    ],
  ] as const)
    it("отклоняет " + name, () => {
      const store = usePlatformStore(),
        value = retryFixture();
      mutate(value);
      expect(() =>
        store.applyRunReadinessSnapshot(value.graph, value.runs),
      ).toThrow();
      expect(Object.keys(store.runs)).toEqual([]);
    });
});

function delegationRetryFixture() {
  const { graph, runs } = fixture(),
    root = requiredFixture(runs[0]),
    prior = requiredFixture(runs[1]);
  prior.source = "AGENT_DELEGATION";
  prior.state = "FAILED";
  prior.target.ref = "agt_child001";
  const fresh = structuredClone(prior);
  fresh.ref = "run_child002";
  fresh.attempt = 2;
  fresh.retryOfRunRef = prior.ref;
  fresh.state = "RUNNING";
  fresh.sessionRef = "ses_child002";
  requiredFixture(fresh.sessionReadiness).sessionRef = fresh.sessionRef;
  runs.push(fresh);
  const x = requiredFixture(graph.nodes[0]);
  x.agentRef = prior.target.ref;
  const a = {
      ...x,
      ref: "nod_first001",
      runRef: root.ref,
      agentRef: root.target.ref,
    },
    b = { ...a, ref: "nod_second01", attempt: 2 };
  const y = {
    ...x,
    ref: "nod_child002",
    runRef: fresh.ref,
    parentNodeRef: b.ref,
  };
  x.state = "FAILED";
  x.parentNodeRef = a.ref;
  graph.nodes.push(a, b, y);
  const link = (
    type: RunGraph["edges"][number]["type"],
    sourceNodeRef: string,
    targetNodeRef: string,
  ) => {
    graph.edges.push({
      ref: "edg_" + sourceNodeRef + targetNodeRef,
      type,
      runRef: root.ref,
      sourceNodeRef,
      targetNodeRef,
      label: "",
    });
  };
  link("DELEGATED_TO", a.ref, x.ref);
  link("CALLBACK_TO", x.ref, a.ref);
  link("CONTINUES", a.ref, b.ref);
  link("DELEGATED_TO", b.ref, y.ref);
  link("RETRY_OF", x.ref, y.ref);
  return { graph, runs, root, prior, fresh, a, b, x, y, link };
}

it("сохраняет историю независимого повтора только при подтверждённой цепочке передачи", () => {
  setActivePinia(createPinia());
  const { graph, runs, root } = delegationRetryFixture();
  const store = usePlatformStore();
  store.applyRunReadinessSnapshot(graph, runs);
  expect(store.hasRunReadinessSnapshot(root.ref, graph.sequence)).toBe(true);
  for (const edge of graph.edges) {
    expect(() =>
      store.applyRunReadinessSnapshot(
        { ...graph, edges: graph.edges.filter((item) => item !== edge) },
        runs,
      ),
    ).toThrow();
  }
});

it("показывает доработку успешного этапа только с закрытым решением и точными связями координатора", () => {
  setActivePinia(createPinia());
  const { graph, runs, root, prior, fresh, a, b, x, y, link } =
    delegationRetryFixture();
  root.target = { ...root.target, type: "WORKFLOW", ref: "wfl_fixture1" };
  prior.state = "SUCCEEDED";
  x.state = "SUCCEEDED";
  y.attempt = 2;
  a.state = "SUCCEEDED";
  b.state = "CANCELLED";
  b.parentNodeRef = a.ref;
  a.childRunRefs = [prior.ref];
  b.childRunRefs = [fresh.ref];
  const gate = {
    ...x,
    ref: "nod_approval1",
    type: "HUMAN_GATE" as const,
    parentNodeRef: x.ref,
  };
  delete gate.agentRef;
  graph.nodes.push(gate);
  link("WAITING_FOR", x.ref, gate.ref);
  link("CALLBACK_TO", y.ref, b.ref);
  const store = usePlatformStore();
  store.applyRunReadinessSnapshot(graph, runs);
  expect(store.hasRunReadinessSnapshot(root.ref, graph.sequence)).toBe(true);
  for (const edge of graph.edges) {
    expect(() =>
      store.applyRunReadinessSnapshot(
        { ...graph, edges: graph.edges.filter((e) => e !== edge) },
        runs,
      ),
    ).toThrow();
    expect(() =>
      store.applyRunReadinessSnapshot(
        {
          ...graph,
          edges: [...graph.edges, { ...edge, ref: "edg_duplicate" }],
        },
        runs,
      ),
    ).toThrow();
  }
  for (const change of [
    { ...gate, runRef: fresh.ref },
    { ...gate, state: "WAITING" as const },
    { ...b, agentRef: "agt_foreign1" },
    { ...b, childRunRefs: [] },
    { ...y, attempt: y.attempt + 1 },
    { ...x, state: "FAILED" as const },
  ]) {
    expect(() =>
      store.applyRunReadinessSnapshot(
        {
          ...graph,
          nodes: graph.nodes.map((n) => (n.ref === change.ref ? change : n)),
        },
        runs,
      ),
    ).toThrow();
  }
  for (const swap of [
    { ...fresh, projectRef: "prj_foreign1" },
    { ...fresh, retryOfRunRef: "run_foreign1" },
    { ...prior, state: "FAILED" as const },
  ]) {
    expect(() =>
      store.applyRunReadinessSnapshot(
        graph,
        runs.map((run) => (run.ref === swap.ref ? swap : run)),
      ),
    ).toThrow();
  }
});

describe("Повтор одного хода координатора в той же сессии", () => {
  beforeEach(() => setActivePinia(createPinia()));
  function coordinator() {
    const { runs, graph } = fixture();
    const root = requiredFixture(runs[0]);
    root.target.type = "WORKFLOW";
    root.state = "FAILED";
    const source = requiredFixture(graph.nodes[0]);
    source.runRef = root.ref;
    source.agentRef = "agt_fixture1";
    source.turnRef = "trn_previous1";
    source.state = "SUCCEEDED";
    const failed = {
      ...source,
      state: "FAILED" as const,
      ref: "nod_failed01",
      turnRef: "trn_failed01",
      attempt: 2,
      safeErrorCode: "PROVIDER_UNAVAILABLE",
      parentNodeRef: source.ref,
    };
    graph.nodes.push(failed);
    graph.edges.push({
      ref: "edg_previous1",
      type: "CONTINUES",
      label: "",
      runRef: root.ref,
      sourceNodeRef: source.ref,
      targetNodeRef: failed.ref,
    });
    function retry() {
      const fresh = {
        ...source,
        state: "QUEUED" as const,
        ref: "nod_retry001",
        turnRef: "trn_retry001",
        attempt: 3,
        parentNodeRef: failed.ref,
      };
      graph.nodes.push(fresh);
      root.state = "RUNNING";
      graph.edges.push({
        ref: "edg_retry001",
        type: "RETRY_OF",
        label: "",
        runRef: root.ref,
        sourceNodeRef: failed.ref,
        targetNodeRef: fresh.ref,
      });
      return fresh;
    }
    return { graph, root, source, failed, retry };
  }
  it("выбирает только последнее неудачное продолжение и принимает следующую попытку", () => {
    const { graph, root, source, failed, retry } = coordinator();
    expect(failedContinuation(root, graph)).toBe(failed);
    expect(failedContinuation(root, graph, failed.ref)).toBe(failed);
    expect(failedContinuation(root, graph, source.ref)).toBeUndefined();
    expect(
      failedContinuation({ ...root, rootRunRef: "run_other001" }, graph),
    ).toBeUndefined();
    retry();
    expect(
      failedContinuation({ ...root, state: "FAILED" }, graph),
    ).toBeUndefined();
    const store = usePlatformStore();
    store.applyRunReadinessSnapshot(graph, [root]);
    expect(store.graphs[root.ref]?.nodes).toHaveLength(3);
  });
  for (const problem of [
    "сотрудник",
    "ход",
    "попытка",
    "родитель",
    "ребро",
    "сессия",
  ]) {
    it("отвергает снимок при несовпадении привязки — " + problem, () => {
      const { graph, root, source, failed, retry } = coordinator();
      const fresh = retry();
      if (problem === "сотрудник") fresh.agentRef = "agt_other001";
      if (problem === "ход") fresh.turnRef = failed.turnRef;
      if (problem === "попытка") fresh.attempt++;
      if (problem === "родитель") fresh.parentNodeRef = source.ref;
      if (problem === "ребро")
        graph.edges.push({
          ...requiredFixture(graph.edges[1]),
          ref: "edg_retry002",
        });
      if (problem === "сессия") root.sessionRef = "";
      expect(() =>
        usePlatformStore().applyRunReadinessSnapshot(graph, [root]),
      ).toThrow("Invalid coordinator retry lineage");
    });
  }
});
