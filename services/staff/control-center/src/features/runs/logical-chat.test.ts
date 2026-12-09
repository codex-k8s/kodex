import { beforeEach, describe, expect, it, vi } from "vitest";

import type {
  LogicalWork,
  RunEvent,
} from "@/shared/api/generated/openapi/types.gen";
import { runActivityFixture } from "@/test-utils/run-activity-fixture";
import { readChatRecipient, readLogicalChat } from "./logical-chat";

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
