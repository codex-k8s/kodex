import { beforeEach, describe, expect, it, vi } from "vitest";

import type {
  LogicalWork,
  RunEvent,
} from "@/shared/api/generated/openapi/types.gen";
import { runActivityFixture } from "@/test-utils/run-activity-fixture";
import {
  chatHeaderContext,
  readChatRecipient,
  readLogicalChat,
} from "./logical-chat";

const api = vi.hoisted(() => ({
  listRuns: vi.fn(),
  getRun: vi.fn(),
  getRunGraph: vi.fn(),
  listRunEvents: vi.fn(),
}));
vi.mock("@/shared/api/generated/openapi/sdk.gen", () => api);
vi.mock("@/shared/api/client", () => ({
  requestSignal: (signal: AbortSignal) => signal,
}));

const anchor = {
  ...runActivityFixture({
    activitySummary: "Синтетическая работа",
    lastEventSequence: 2,
  }),
  ref: "run_origin",
  rootRunRef: "run_origin",
};
const follow = { ...anchor, ref: "run_follow", rootRunRef: "run_follow" };
const work: LogicalWork = {
  rootRunRef: anchor.ref,
  latestRunRef: follow.ref,
  executionRootRefs: [anchor.ref, follow.ref],
  projectRef: anchor.projectRef,
  title: anchor.title,
  state: follow.state,
  target: anchor.target,
  initiatorName: anchor.initiator.displayName,
  source: anchor.source,
  lastUsedAt: follow.createdAt,
  sessions: [
    {
      sessionRef: anchor.sessionRef,
      runRef: follow.ref,
      title: anchor.title,
      state: follow.state,
      lastUsedAt: follow.createdAt,
    },
  ],
};
const scope = new AbortController().signal;
const organization = "org_fixture";

function event(
  ref: string,
  sequence: number,
): Pick<RunEvent, "ref" | "runRef" | "sequence" | "run"> {
  return {
    ref: `event_${ref}_${String(sequence)}`,
    runRef: ref,
    sequence,
    run: {
      ref,
      version: 1,
      state: "SUCCEEDED",
      graphRevision: 1,
      lastEventSequence: sequence,
      nextActions: [],
      usage: anchor.usage,
      artifactRefs: [],
      gateRefs: [],
    },
  };
}

function response<T>(data: T) {
  return { data, response: new Response(null, { status: 200 }) };
}

beforeEach(() => {
  vi.resetAllMocks();
  api.listRuns.mockResolvedValue(response({ works: [work], total: 1 }));
  api.getRun.mockImplementation(({ path }: { path: { runRef: string } }) =>
    Promise.resolve(response(path.runRef === anchor.ref ? anchor : follow)),
  );
  api.getRunGraph.mockImplementation(({ path }: { path: { runRef: string } }) =>
    Promise.resolve(
      response({
        run: path.runRef === anchor.ref ? anchor : follow,
        graph: { runRef: path.runRef, sequence: 2, nodes: [], edges: [] },
      }),
    ),
  );
  api.listRunEvents.mockImplementation(
    ({
      path,
      query,
    }: {
      path: { runRef: string };
      query: { afterSequence: number };
    }) =>
      Promise.resolve(
        response({
          items: [event(path.runRef, query.afterSequence + 1)],
          complete: query.afterSequence === 1,
        }),
      ),
  );
});

describe("История логической работы", () => {
  it("читает последние исполнения, догружает ранние и сохраняет незавершённые ветки", async () => {
    const refs = [
      anchor.ref,
      ...Array.from({ length: 10 }, (_, i) => "run_history_" + String(i)),
      follow.ref,
    ];
    const long: LogicalWork = {
      ...work,
      executionRootRefs: refs,
      state: "SUCCEEDED",
    };
    api.listRuns.mockResolvedValue(response({ works: [long], total: 1 }));
    api.getRunGraph.mockImplementation(
      ({ path }: { path: { runRef: string } }) =>
        response({
          run: {
            ...anchor,
            ref: path.runRef,
            rootRunRef: path.runRef,
            state: "SUCCEEDED",
          },
          graph: { runRef: path.runRef, sequence: 2, nodes: [], edges: [] },
        }),
    );
    const recent = await readLogicalChat(anchor, organization, false, scope);
    expect(recent.executions.map(({ run }) => run.ref)).toEqual(refs.slice(-4));
    expect(api.getRunGraph).toHaveBeenCalledTimes(4);
    expect(api.listRunEvents).toHaveBeenCalledTimes(8);
    const more = await readLogicalChat(
      anchor,
      organization,
      false,
      scope,
      recent,
      () => true,
      8,
    );
    expect(more.executions.map(({ run }) => run.ref)).toEqual(refs.slice(-8));
    expect(api.listRunEvents).toHaveBeenCalledTimes(16);
    const refreshed = await readLogicalChat(
      anchor,
      organization,
      false,
      scope,
      more,
    );
    expect(refreshed.executions.map(({ run }) => run.ref)).toEqual(
      refs.slice(-8),
    );
    const inProgress = {
      ...long,
      state: "RUNNING",
      earliestActiveRootRef: refs[2],
    };
    api.listRuns.mockResolvedValue(response({ works: [inProgress], total: 1 }));
    const active = await readLogicalChat(anchor, organization, false, scope);
    expect(active.executions.map(({ run }) => run.ref)).toEqual(refs.slice(2));
    api.listRuns.mockResolvedValue(
      response({
        works: [{ ...inProgress, earliestActiveRootRef: "run_foreign" }],
        total: 1,
      }),
    );
    await expect(
      readLogicalChat(anchor, organization, false, scope),
    ).rejects.toThrow("identity");
  });

  it("дочитывает отдельные курсоры обоих корней и продолжает ту же сессию", async () => {
    const snapshot = await readLogicalChat(anchor, organization, false, scope);
    expect(
      snapshot.executions.map((entry) =>
        entry.events.map((row) => row.sequence),
      ),
    ).toEqual([
      [1, 2],
      [1, 2],
    ]);
    expect(api.listRunEvents).toHaveBeenCalledTimes(4);
    expect(
      await readChatRecipient(snapshot, anchor.sessionRef, organization, scope),
    ).toEqual(follow);
    api.listRunEvents.mockClear();
    await readLogicalChat(anchor, organization, false, scope, snapshot);
    expect(api.listRunEvents).not.toHaveBeenCalled();
  });

  it("отклоняет чужой корень и не превращает пропущенное событие в пустую историю", async () => {
    api.listRunEvents.mockResolvedValue(
      response({ items: [event("run_foreign", 1)], complete: true }),
    );
    await expect(
      readLogicalChat(anchor, organization, true, scope),
    ).rejects.toThrow("Run chat history is inconsistent");
    expect(api.listRunEvents).toHaveBeenCalledWith(
      expect.objectContaining({
        query: { afterSequence: 0, limit: 500, debug: true },
      }),
    );
    api.listRunEvents.mockResolvedValue(
      response({ items: [], complete: true }),
    );
    await expect(
      readLogicalChat(anchor, organization, false, scope),
    ).rejects.toThrow("Run chat history ended before its snapshot");
  });

  it("закрывает точного получателя при смене его проекта", async () => {
    const snapshot = await readLogicalChat(anchor, organization, false, scope);
    api.getRun.mockResolvedValueOnce(
      response({ ...follow, projectRef: "prj_foreign" }),
    );
    await expect(
      readChatRecipient(snapshot, anchor.sessionRef, organization, scope),
    ).rejects.toThrow("Run chat recipient scope changed");
  });
});

async function headerFixture() {
  const snapshot = await readLogicalChat(anchor, organization, false, scope);
  const [first, last] = snapshot.executions;
  if (!first || !last) throw new Error("Missing execution fixture");
  return { snapshot, first, last };
}

describe("Шапка логического чата", () => {
  it("показывает ошибку продолжения и его граф после успешного исходного запуска", async () => {
    const { snapshot, first, last } = await headerFixture();
    first.run = { ...first.run, state: "SUCCEEDED" };
    last.run = { ...last.run, state: "FAILED", nextActions: ["RETRY"] };
    const latest = { ...snapshot, work: { ...work, state: "FAILED" as const } };
    const context = chatHeaderContext(latest);
    expect(context?.state).toBe("FAILED");
    expect(context?.execution?.run.ref).toBe(follow.ref);
    expect(context?.commandRun).toBe(last.run);
  });
  it("оставляет у дочерней сессии её состояние и граф без команд корня", async () => {
    const snapshot = await readLogicalChat(anchor, organization, false, scope);
    const child = { ...follow, ref: "child", sessionRef: "child-session" };
    const session = {
      title: child.title,
      lastUsedAt: child.createdAt,
      runRef: child.ref,
      sessionRef: child.sessionRef,
      state: "SUCCEEDED" as const,
    };
    const scopeWithChild = {
      ...snapshot,
      work: { ...work, sessions: [session] },
    };
    const context = chatHeaderContext(scopeWithChild, child.sessionRef, child);
    expect(context?.state).toBe("SUCCEEDED");
    expect(context?.execution?.run.ref).toBe(follow.ref);
    expect(context?.commandRun).toBeUndefined();
    expect(chatHeaderContext(scopeWithChild, "removed", child)).toBeUndefined();
  });
  it("учитывает выполняющуюся параллельную ветку даже после завершения последней", async () => {
    const { snapshot, first, last } = await headerFixture();
    last.run = { ...last.run, state: "SUCCEEDED" };
    const context = chatHeaderContext(snapshot);
    expect(context?.state).toBe("RUNNING");
    expect(context?.execution?.run.ref).toBe(first.run.ref);
  });
  it("не предлагает повтор сбоя из старой попытки при несовпадении снимков", async () => {
    const { snapshot, first, last } = await headerFixture();
    first.run = { ...first.run, state: "FAILED", nextActions: ["RETRY"] };
    const context = chatHeaderContext({
      ...snapshot,
      work: { ...work, state: "FAILED" },
    });
    expect(context?.execution?.run.ref).toBe(last.run.ref);
    expect(context?.commandRun).toBeUndefined();
  });
});
