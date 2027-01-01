import { executionFiles } from "@/features/runs/run-progress";
import { runActivityNodeFixture } from "@/test-utils/run-activity-fixture";
import { setSupportContext } from "@/shared/api/support-context";
import { createDeferred } from "@/test-utils/create-deferred";
import { createNoopRenderer } from "@/test-utils/create-noop-renderer";
import { createPinia } from "pinia";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  defineComponent,
  nextTick,
  ssrContextKey,
  type ComputedRef,
  type SetupContext,
} from "vue";
import { createI18n } from "vue-i18n";
import { createMemoryHistory, createRouter } from "vue-router";
import type {
  Artifact,
  BootstrapState,
  Run,
  RunGraph,
  RunWorkspace,
} from "@/shared/api/generated/openapi/types.gen";
import { selectProjectRef } from "@/shared/project-context";

const api = vi.hoisted(() => ({
  listRuns: vi.fn(),
  getArtifact: vi.fn(),
  getRunGraph: vi.fn(),
  listRunEvents: vi.fn(),
  listOwnerGates: vi.fn(),
}));
const streams = vi.hoisted(() => ({
  state: {} as Record<string, { state: string; problemCode?: string }>,
  platformState: { state: "live" },
  platformSequence: 0,
  openRun: vi.fn(),
  closeRun: vi.fn(),
}));
vi.mock("@/features/realtime/store", () => ({
  useRealtimeStore: () => streams,
}));
vi.mock("@/shared/api/generated/openapi/sdk.gen", async (original) => ({
  ...(await original<
    typeof import("@/shared/api/generated/openapi/sdk.gen")
  >()),
  ...api,
}));
vi.mock("@/shared/api/client", () => ({
  requestSignal: (parent?: AbortSignal) =>
    parent ?? new AbortController().signal,
}));
import { usePlatformStore } from "@/features/platform/store";
import RunPage from "./RunPage.vue";

const runRef = "run_route_fixture";
const projectRef = "prj_route_fixture";
const bootstrap = {
  organizationRef: "org_route_fixture",
  currentUser: { ref: "usr_route_fixture" },
} as BootstrapState;
const disposers: (() => void)[] = [];

function workspace(version = 1): RunWorkspace {
  const run: Run = {
    ref: runRef,
    rootRunRef: runRef,
    version,
    projectRef,
    sessionRef: "ses_route_fixture",
    target: {
      type: "WORKFLOW",
      ref: "wfl_route_fixture",
      displayName: "Проверка процесса",
      version: 1,
    },
    title: "Живой родительский запуск",
    titleSource: "USER_EDITED",
    activitySummary: "Выполняется процесс",
    source: "CONTROL_CENTER",
    initiator: { ref: "usr_route_fixture", displayName: "Владелец" },
    state: "RUNNING",
    attempt: 1,
    graphRevision: version,
    lastEventSequence: 0,
    usage: {
      totalTokens: 0,
      inputTokens: 0,
      cachedInputTokens: 0,
      cacheWriteInputTokens: 0,
      outputTokens: 0,
      reasoningOutputTokens: 0,
      modelContextWindow: 0,
    },
    artifactRefs: [],
    gateRefs: [],
    incidents: [],
    createdAt: "2026-10-06T00:00:00Z",
    nextActions: [],
  };
  return {
    run,
    graph: { runRef, revision: version, sequence: 0, nodes: [], edges: [] },
  };
}

beforeEach(() => {
  vi.resetAllMocks();
  streams.state = {};
  selectProjectRef(projectRef);
  vi.stubGlobal("window", {
    setTimeout,
    clearTimeout,
    addEventListener: vi.fn(),
    removeEventListener: vi.fn(),
    location: { origin: "https://kodex.test" },
  });
  api.listRuns.mockResolvedValue({
    data: { works: [] },
    response: new Response(null, { status: 200 }),
  });
  api.getRunGraph.mockResolvedValue({
    data: workspace(),
    response: new Response(null, { status: 200 }),
  });
  api.listRunEvents.mockResolvedValue({
    data: { items: [], currentSequence: 0, complete: true },
    response: new Response(null, { status: 200 }),
  });
  api.listOwnerGates.mockResolvedValue({
    data: { items: [] },
    response: new Response(null, { status: 200 }),
  });
});
afterEach(() => {
  for (const dispose of disposers.splice(0)) dispose();
  selectProjectRef(undefined);
  setSupportContext("");
  vi.unstubAllGlobals();
});

async function mount(view?: string) {
  const pinia = createPinia();
  const platform = usePlatformStore(pinia);
  if (view) setSupportContext(view);
  platform.bootstrap = view
    ? { ...bootstrap, supportViewRef: view }
    : bootstrap;
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: "/projects/:projectRef/runs/:runRef", component: RunPage },
    ],
  });
  const path = `/projects/${projectRef}/runs/${runRef}`;
  await router.push(path);
  await router.isReady();
  let state!: {
    artifactList: ComputedRef<Artifact[]>;
    progressArtifacts: ComputedRef<Artifact[]>;
    run: ComputedRef<Run | undefined>;
    graph: ComputedRef<RunGraph | undefined>;
    hasAuthoritativeSnapshot: ComputedRef<boolean>;
    fatalLoadProblem: ComputedRef<{ status: number } | undefined>;
  };
  const source = RunPage as unknown as {
    setup(props: object, context: SetupContext): typeof state;
  };
  const renderer = createNoopRenderer();
  const app = renderer.createApp(
    defineComponent({
      setup(props, context) {
        state = source.setup(props, context);
        return () => null;
      },
    }),
  );
  app
    .use(pinia)
    .use(router)
    .use(
      createI18n({
        legacy: false,
        locale: "ru",
        messages: { ru: {} },
        missingWarn: false,
      }),
    );
  app.provide(ssrContextKey, {});
  app.mount({});
  let mounted = true;
  const unmount = () => {
    if (!mounted) return;
    mounted = false;
    app.unmount();
  };
  disposers.push(unmount);
  await vi.waitFor(() =>
    expect(state.hasAuthoritativeSnapshot.value).toBe(true),
  );
  await nextTick();
  return { platform, router, state, path, unmount };
}

describe("Восстановление точного Run route", () => {
  it.each(["доступ", "отказ", "чужой ход"] as const)(
    "дочитывает пропущенное событие файла при новом снимке графа — %s",
    async (mode) => {
      const { platform, state } = await mount();
      const childRef = "run_child_fixture";
      const file = {
        ref: "art_child",
        projectRef,
        runRef: childRef,
        sessionRef: "ses_example",
        version: 1,
        currentRevisionRef: "rev_child",
        digest: "sha256:" + "a".repeat(64),
        lifecycleState: "ACTIVE",
        scanState: "CLEAN",
        source: "AGENT_RESULT",
        fileName: "report.md",
        mediaType: "text/markdown",
        nextActions: mode === "отказ" ? [] : ["DOWNLOAD"],
      } as Artifact;
      const node = {
        ...runActivityNodeFixture(childRef),
        state: "SUCCEEDED" as const,
        turnRef: "trn_example",
        artifactRefs: [file.ref],
      };
      const run = workspace(2).run;
      const event = {
        run,
        runRef,
        type: "ARTIFACT_AVAILABLE",
        messageKind: "ARTIFACT",
        sequence: 1,
        nodeRef: node.ref,
        execution: {
          runRef: childRef,
          sessionRef: file.sessionRef,
          turnRef: mode === "чужой ход" ? "trn_other" : node.turnRef,
          nodeRef: node.ref,
          turnNumber: 1,
          attempt: 1,
        },
        artifact: file,
        artifactRef: file.ref,
      };
      api.getArtifact.mockResolvedValue({
        data: file,
        response: new Response(null, { status: 200 }),
      });
      api.listRunEvents.mockResolvedValue({
        data: { items: [event], currentSequence: 1, complete: true },
        response: new Response(null, { status: 200 }),
      });
      const graph = { ...workspace(2).graph, sequence: 1, nodes: [node] };
      platform.graphs[runRef] = graph;
      await vi.waitFor(() =>
        expect(state.progressArtifacts.value).toHaveLength(1),
      );
      if (mode !== "отказ") {
        await vi.waitFor(() =>
          expect(platform.runTranscriptSequence(runRef)).toBe(1),
        );
      }
      const files = executionFiles(
        graph,
        platform.events[runRef] ?? {},
        state.progressArtifacts.value,
        projectRef,
      );
      if (mode === "доступ") expect(files.get(node.ref)).toEqual([file]);
      else expect(files.size).toBe(0);
      platform.graphs[runRef] = { ...graph, sequence: 2, revision: 3 };
      await nextTick();
      expect(api.listRunEvents).toHaveBeenCalledTimes(mode === "отказ" ? 0 : 1);
    },
  );
  it("дочитывает только заменённый результат, пока загружается второй файл", async () => {
    const snapshot = workspace();
    snapshot.run.artifactRefs = ["art_arithmetic", "art_shift"];
    api.getRunGraph.mockResolvedValue({
      data: snapshot,
      response: new Response(null, { status: 200 }),
    });
    const file = (ref: string) => ({
      data: {
        ref,
        projectRef,
        runRef,
        version: 1,
        currentRevisionRef: "rev_" + ref,
        digest: "same",
        nextActions: ["DOWNLOAD"],
      } as Artifact,
      response: new Response(null, { status: 200 }),
    });
    const second = createDeferred<ReturnType<typeof file>>();
    const refs: string[] = [];
    api.getArtifact.mockImplementation(
      ({ path }: { path: { artifactRef: string } }) => {
        refs.push(path.artifactRef);
        return path.artifactRef === "art_shift"
          ? second.promise
          : file(path.artifactRef);
      },
    );
    const { platform, state } = await mount();
    await vi.waitFor(() =>
      expect(state.progressArtifacts.value.map((f) => f.ref)).toEqual([
        "art_arithmetic",
      ]),
    );
    platform.artifacts.art_arithmetic = file("art_arithmetic").data;
    await nextTick();
    expect(state.progressArtifacts.value).toHaveLength(0);
    second.resolve(file("art_shift"));
    await vi.waitFor(() =>
      expect(state.progressArtifacts.value).toHaveLength(2),
    );
    expect(refs).toEqual(["art_arithmetic", "art_shift", "art_arithmetic"]);
  });
  it("перепроверяет файл этапа после замены объекта событием с той же версией", async () => {
    const snapshot = workspace();
    snapshot.run.artifactRefs = ["art_balance"];
    api.getRunGraph.mockResolvedValue({
      data: snapshot,
      response: new Response(null, { status: 200 }),
    });
    const file = {
      ref: "art_balance",
      projectRef,
      runRef,
      version: 1,
      currentRevisionRef: "rev_result",
      createdAt: "2027-01-01T14:59:18.99594Z",
      digest: "same",
      nextActions: ["DOWNLOAD"],
    } as Artifact;
    api.getArtifact.mockImplementation(() => ({
      data: { ...file },
      response: new Response(null, { status: 200 }),
    }));
    const { platform, state } = await mount();
    await vi.waitFor(() =>
      expect(state.progressArtifacts.value).toHaveLength(1),
    );
    api.getArtifact.mockClear();
    const verified = state.progressArtifacts.value[0];
    platform.applyPlatformSnapshot("ARTIFACT", projectRef, {
      catalog: {
        artifacts: [{ ...file, createdAt: "2027-01-01T14:59:18.995940Z" }],
      },
    });
    expect(state.progressArtifacts.value[0]).toBe(verified);
    await nextTick();
    expect(api.getArtifact).not.toHaveBeenCalled();
    platform.artifacts[file.ref] = { ...file };
    await nextTick();
    await vi.waitFor(() =>
      expect(state.progressArtifacts.value).toHaveLength(1),
    );
    expect(api.getArtifact).toHaveBeenCalledTimes(1);
    api.getArtifact.mockResolvedValue({
      error: { status: 403, code: "FORBIDDEN", retryable: false },
      response: new Response(null, { status: 403 }),
    });
    platform.artifacts[file.ref] = { ...file };
    await vi.waitFor(() => expect(api.getArtifact).toHaveBeenCalledTimes(2));
    expect(state.progressArtifacts.value).toHaveLength(0);
  });
  it("перепроверяет права на файлы при неизменном запуске и дожидается долгого чтения", async () => {
    const view = "view_current";
    const snapshot = workspace();
    snapshot.run.artifactRefs = ["art_private", "art_shared"];
    api.getRunGraph.mockResolvedValue({
      data: snapshot,
      response: new Response(null, { status: 200 }),
    });
    const file = (ref: string, allowed = true) => ({
      data: {
        ref,
        projectRef,
        runRef,
        version: 1,
        currentRevisionRef: "rev_" + ref,
        digest: "same",
        nextActions: allowed ? ["DOWNLOAD"] : [],
      },
      response: new Response(null, { status: 200 }),
    });
    let mode = "initial";
    const slow = createDeferred<ReturnType<typeof file>>();
    api.getArtifact.mockImplementation(
      ({ path }: { path: { artifactRef: string } }) => {
        const ref = path.artifactRef;
        if (ref === "art_shared") return file(ref);
        if (mode === "slow") return slow.promise;
        if (mode === "deny")
          return {
            error: { status: 404, code: "NOT_FOUND", retryable: false },
            response: new Response(null, { status: 404 }),
          };
        return file(ref, mode !== "preview");
      },
    );
    const { platform, state, unmount } = await mount(view);
    await vi.waitFor(() => expect(state.artifactList.value).toHaveLength(2));
    vi.stubGlobal("document", { hidden: false, removeEventListener: vi.fn() });
    platform.refreshSupportData("view_previous");
    await nextTick();
    expect(api.getArtifact).toHaveBeenCalledTimes(2);
    mode = "preview";
    platform.refreshSupportData(view);
    await vi.waitFor(() =>
      expect(
        state.artifactList.value.find((a) => a.ref === "art_private")
          ?.nextActions,
      ).toEqual([]),
    );
    mode = "slow";
    platform.refreshSupportData(view);
    await vi.waitFor(() => expect(api.getArtifact).toHaveBeenCalledTimes(6));
    platform.refreshSupportData(view);
    await nextTick();
    expect(api.getArtifact).toHaveBeenCalledTimes(6);
    mode = "deny";
    slow.resolve(file("art_private", false));
    await vi.waitFor(() =>
      expect(state.artifactList.value.map((a) => a.ref)).toEqual([
        "art_shared",
      ]),
    );
    expect(api.getArtifact).toHaveBeenCalledTimes(8);
    mode = "allow";
    platform.refreshSupportData(view);
    await vi.waitFor(() => expect(state.artifactList.value).toHaveLength(2));
    expect(api.getRunGraph).toHaveBeenCalledTimes(1);
    expect(api.getArtifact).toHaveBeenCalledTimes(10);
    unmount();
    platform.refreshSupportData(view);
    await nextTick();
    expect(api.getArtifact).toHaveBeenCalledTimes(10);
  });

  it.each(["success", "denied", "error", "owner", "project"])(
    "сохраняет открытый чат до ответа по точному маршруту и сбрасывает при потере доступа — %s",
    async (outcome) => {
      const { platform, router, state, path } = await mount();
      platform.bootstrap = {
        ...bootstrap,
        currentUser: { ref: "usr_fixture" },
      } as BootstrapState;
      await router.push(path + "?chat=1");
      let resolve!: (value: object) => void;
      api.getRunGraph.mockReturnValueOnce(
        new Promise((ready) => {
          resolve = ready;
        }),
      );
      platform.applyRealtimeAvailability([], projectRef);
      expect(platform.runs[runRef]).toBeUndefined();
      expect(state.hasAuthoritativeSnapshot.value).toBe(false);
      expect(state.run.value?.version).toBe(1);
      await vi.waitFor(() => expect(api.getRunGraph).toHaveBeenCalledTimes(2));
      expect(state.run.value?.version).toBe(1);
      if (outcome === "owner") platform.bootstrap = undefined;
      if (outcome === "project")
        await router.push(path.replace(projectRef, "prj_other") + "?chat=1");
      if (outcome === "owner" || outcome === "project")
        expect(state.run.value).toBeUndefined();
      if (outcome === "success") {
        resolve({
          data: workspace(2),
          response: new Response(null, { status: 200 }),
        });
        await vi.waitFor(() => expect(state.run.value?.version).toBe(2));
        expect(state.hasAuthoritativeSnapshot.value).toBe(true);
      } else {
        const status = outcome === "denied" ? 403 : 400;
        resolve({
          error: { status, code: "UNAVAILABLE", retryable: false },
          response: new Response(null, { status }),
        });
        await vi.waitFor(() => expect(state.run.value).toBeUndefined());
      }
    },
  );
  it("восстанавливает exact route после потери snapshot во время уже активного чтения", async () => {
    const { platform, state } = await mount();
    platform.runLoading[runRef] = true;
    platform.applyRealtimeAvailability([], projectRef);
    await nextTick();
    expect(state.hasAuthoritativeSnapshot.value).toBe(false);
    expect(api.getRunGraph).toHaveBeenCalledTimes(1);
    api.getRunGraph.mockResolvedValue({
      data: workspace(2),
      response: new Response(null, { status: 200 }),
    });
    platform.runLoading[runRef] = false;
    await vi.waitFor(() =>
      expect(state.hasAuthoritativeSnapshot.value).toBe(true),
    );
    await nextTick();
    expect(api.getRunGraph).toHaveBeenCalledTimes(2);
    expect(state.run.value?.version).toBe(2);
  });
  it("не возобновляет stream после ухода со страницы во время exact readback", async () => {
    const { platform, unmount } = await mount();
    let resolve!: (value: { data: RunWorkspace; response: Response }) => void;
    api.getRunGraph.mockReturnValueOnce(
      new Promise((ready) => {
        resolve = ready;
      }),
    );
    platform.applyRealtimeAvailability([], projectRef);
    await vi.waitFor(() => expect(api.getRunGraph).toHaveBeenCalledTimes(2));
    unmount();
    resolve({
      data: workspace(2),
      response: new Response(null, { status: 200 }),
    });
    await vi.waitFor(() => expect(platform.runs[runRef]?.version).toBe(2));
    await nextTick();
    expect(streams.openRun).toHaveBeenCalledTimes(1);
  });
  it("смена route запускает одно чтение нового ref, а не второй recovery запрос", async () => {
    const { router, state } = await mount();
    const nextRef = "run_next_route_fixture";
    const next = workspace(2);
    next.run.ref = nextRef;
    next.run.rootRunRef = nextRef;
    next.graph.runRef = nextRef;
    api.getRunGraph.mockResolvedValue({
      data: next,
      response: new Response(null, { status: 200 }),
    });
    await router.push(`/projects/${projectRef}/runs/${nextRef}`);
    await vi.waitFor(() => expect(state.run.value?.ref).toBe(nextRef));
    expect(api.getRunGraph).toHaveBeenCalledTimes(2);
    expect(api.getRunGraph).toHaveBeenLastCalledWith(
      expect.objectContaining({ path: { runRef: nextRef } }),
    );
  });
  it("повторно читает exact Run после availability snapshot, не используя старый граф как PASS", async () => {
    const { platform, router, state, path } = await mount();
    api.getRunGraph.mockResolvedValue({
      data: workspace(2),
      response: new Response(null, { status: 200 }),
    });
    platform.applyRealtimeAvailability([], projectRef);
    expect(state.run.value).toBeUndefined();
    expect(state.graph.value?.revision).toBe(1);
    await vi.waitFor(() => expect(api.getRunGraph).toHaveBeenCalledTimes(2));
    await vi.waitFor(() => expect(state.run.value?.version).toBe(2));
    expect(state.graph.value?.revision).toBe(2);
    expect(router.currentRoute.value.fullPath).toBe(path);
    expect(api.getRunGraph).toHaveBeenLastCalledWith(
      expect.objectContaining({ path: { runRef } }),
    );
  });

  it("обновляет текущий запуск без сброса задержки повтора подписки", async () => {
    const { platform, state } = await mount();
    api.getRunGraph.mockResolvedValue({
      data: workspace(2),
      response: new Response(null, { status: 200 }),
    });
    streams.state[runRef] = {
      state: "recovering",
      problemCode: "RUN_UNAVAILABLE",
    };
    platform.clearRunReadinessSnapshot(runRef);
    expect(state.hasAuthoritativeSnapshot.value).toBe(false);
    await vi.waitFor(() => expect(state.run.value?.version).toBe(2));
    expect(api.getRunGraph).toHaveBeenCalledTimes(2);
    expect(streams.closeRun).not.toHaveBeenCalled();
    expect(streams.openRun).toHaveBeenCalledTimes(1);
  });

  it("возвращает прежний route после нового owner bootstrap и fresh readback", async () => {
    const { platform, router, state, path } = await mount();
    platform.clearOwnerState();
    await nextTick();
    expect(state.hasAuthoritativeSnapshot.value).toBe(false);
    expect(api.getRunGraph).toHaveBeenCalledTimes(1);
    api.getRunGraph.mockResolvedValue({
      data: workspace(3),
      response: new Response(null, { status: 200 }),
    });
    platform.bootstrap = { ...bootstrap };
    await vi.waitFor(() => expect(state.run.value?.version).toBe(3));
    expect(state.graph.value?.revision).toBe(3);
    expect(router.currentRoute.value.fullPath).toBe(path);
  });

  it.each([403, 404])(
    "после HTTP %s прежний граф и поздняя строка каталога не открывают запуск",
    async (status) => {
      const { platform, state } = await mount();
      api.getRunGraph.mockResolvedValueOnce({
        error: {
          status,
          code: status === 403 ? "FORBIDDEN" : "NOT_FOUND",
          retryable: false,
        },
        response: new Response(null, { status }),
      });
      await platform.loadRun(runRef);
      await nextTick();
      expect(state.fatalLoadProblem.value?.status).toBe(status);
      expect(state.graph.value).toBeUndefined();
      expect(state.run.value).toBeUndefined();
      expect(streams.closeRun).toHaveBeenCalledWith(runRef);
      api.listRuns.mockResolvedValueOnce({
        data: { items: [workspace().run], total: 1 },
        response: new Response(null, { status: 200 }),
      });
      await platform.loadRuns(projectRef);
      expect(platform.problems.runs).toBeUndefined();
      expect(platform.runs[runRef]).toBeUndefined();
      // Запоздалое обновление другой подписки также не подтверждает маршрут.
      platform.runs[runRef] = workspace().run;
      platform.applyRunSnapshot(workspace().graph);
      expect(state.run.value).toBeUndefined();
      api.getRunGraph.mockResolvedValueOnce({
        error: { status: 503, code: "UNAVAILABLE", retryable: true },
        response: new Response(null, { status: 503 }),
      });
      await platform.loadRun(runRef);
      expect(state.fatalLoadProblem.value?.status).toBe(503);
      expect(state.run.value).toBeUndefined();
      const reload = platform.loadRun(runRef);
      expect(state.run.value).toBeUndefined();
      await reload;
      expect(state.hasAuthoritativeSnapshot.value).toBe(true);
      expect(state.run.value?.ref).toBe(runRef);
    },
  );

  it.each([403, 404])(
    "после HTTP %s сверка каталога возвращает подписку на открытой странице без перехода",
    async (status) => {
      const { platform, state, router, path } = await mount();
      expect(streams.openRun).toHaveBeenCalledTimes(1);
      api.getRunGraph.mockResolvedValueOnce({
        error: {
          status,
          code: status === 403 ? "FORBIDDEN" : "NOT_FOUND",
          retryable: false,
        },
        response: new Response(null, { status }),
      });
      await platform.loadRun(runRef);
      await nextTick();
      expect(streams.closeRun).toHaveBeenCalledExactlyOnceWith(runRef);
      expect(state.hasAuthoritativeSnapshot.value).toBe(false);
      const controller = new AbortController();
      api.getRunGraph.mockResolvedValueOnce({
        data: workspace(2),
        response: new Response(null, { status: 200 }),
      });
      platform.recheckDeniedRun(runRef, controller.signal);
      expect(streams.openRun).toHaveBeenCalledTimes(1);
      await vi.waitFor(() => expect(state.graph.value?.revision).toBe(2));
      await nextTick();
      expect(state.run.value?.version).toBe(2);
      expect(streams.openRun.mock.calls).toEqual([[runRef], [runRef]]);
      expect(streams.closeRun).toHaveBeenCalledTimes(1);
      expect(router.currentRoute.value.fullPath).toBe(path);
    },
  );

  it("сверка каталога после ухода со страницы не возвращает её подписку", async () => {
    const { platform, unmount } = await mount();
    api.getRunGraph.mockResolvedValueOnce({
      error: { status: 403, code: "FORBIDDEN", retryable: false },
      response: new Response(null, { status: 403 }),
    });
    await platform.loadRun(runRef);
    await nextTick();
    const response = createDeferred<{
      data: RunWorkspace;
      response: Response;
    }>();
    api.getRunGraph.mockReturnValueOnce(response.promise);
    platform.recheckDeniedRun(runRef, new AbortController().signal);
    unmount();
    response.resolve({
      data: workspace(2),
      response: new Response(null, { status: 200 }),
    });
    await vi.waitFor(() =>
      expect(platform.runReadDenials.has(runRef)).toBe(false),
    );
    await nextTick();
    expect(streams.openRun).toHaveBeenCalledExactlyOnceWith(runRef);
    expect(streams.closeRun).toHaveBeenCalledExactlyOnceWith(runRef);
  });

  it("при отказе дочернему запуску удаляет только его корневую историю", async () => {
    const { platform, state } = await mount();
    const rootRef = "run_other_root";
    const childRef = "run_other_child";
    platform.runs[rootRef] = {
      ...workspace().run,
      ref: rootRef,
      rootRunRef: rootRef,
    };
    platform.runs[childRef] = {
      ...workspace().run,
      ref: childRef,
      rootRunRef: rootRef,
    };
    platform.graphs[rootRef] = { ...workspace().graph, runRef: rootRef };
    platform.events[rootRef] = {};
    api.getRunGraph.mockResolvedValueOnce({
      error: { status: 404, code: "NOT_FOUND", retryable: false },
      response: new Response(null, { status: 404 }),
    });
    await platform.loadRun(childRef);
    expect(platform.events[rootRef]).toBeUndefined();
    expect(platform.graphs[rootRef]).toBeUndefined();
    expect(platform.runs[childRef]).toBeUndefined();
    expect(platform.events[runRef]).toBeDefined();
    expect(state.hasAuthoritativeSnapshot.value).toBe(true);
    expect(state.run.value?.ref).toBe(runRef);
  });

  it("ошибка 503 оставляет действующий снимок и подписку", async () => {
    const { platform, state } = await mount();
    api.getRunGraph.mockResolvedValueOnce({
      error: { status: 503, code: "UNAVAILABLE", retryable: true },
      response: new Response(null, { status: 503 }),
    });
    await platform.loadRun(runRef);
    expect(platform.runProblems[runRef]?.status).toBe(503);
    expect(state.hasAuthoritativeSnapshot.value).toBe(true);
    expect(state.run.value?.ref).toBe(runRef);
    expect(streams.closeRun).not.toHaveBeenCalled();
  });

  it.each([403, 404])(
    "закрывает подписку после подтверждённого HTTP %s",
    async (status) => {
      const { platform, state } = await mount();
      api.getRunGraph.mockResolvedValue({
        error: {
          status,
          code: status === 403 ? "FORBIDDEN" : "NOT_FOUND",
          retryable: false,
        },
        response: new Response(null, { status }),
      });
      streams.state[runRef] = {
        state: "recovering",
        problemCode: "RUN_UNAVAILABLE",
      };
      platform.clearRunReadinessSnapshot(runRef);
      await vi.waitFor(() =>
        expect(state.fatalLoadProblem.value?.status).toBe(status),
      );
      await nextTick();
      expect(state.run.value).toBeUndefined();
      expect(state.hasAuthoritativeSnapshot.value).toBe(false);
      expect(api.getRunGraph).toHaveBeenCalledTimes(2);
      await vi.waitFor(() =>
        expect(streams.closeRun).toHaveBeenCalledWith(runRef),
      );
      expect(streams.openRun).toHaveBeenCalledTimes(1);
    },
  );
});
