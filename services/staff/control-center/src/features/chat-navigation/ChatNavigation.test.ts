import { createPinia } from "pinia";
import {
  h,
  nextTick,
  ssrContextKey,
  type Component,
  type SetupContext,
  type Ref,
  type VNodeChild,
} from "vue";
import { createMemoryHistory, createRouter } from "vue-router";
import { afterEach, expect, it, vi } from "vitest";
import { i18n } from "@/app/i18n";
import { usePlatformStore } from "@/features/platform/store";
import { useRealtimeStore } from "@/features/realtime/store";
import { tabOwnerKey } from "@/shared/lib/tab-state";
import { apiResponse } from "@/test-utils/api-response";
import { memoryStorage } from "@/test-utils/memory-storage";
import { runActivityFixture } from "@/test-utils/run-activity-fixture";
import { createNoopRenderer } from "@/test-utils/create-noop-renderer";
import ChatNavigation from "./ChatNavigation.vue";
import ChatProjectSection from "./ChatProjectSection.vue";
import AssistantChatBranch from "./AssistantChatBranch.vue";

type ProjectRequest = { path: { projectRef: string } };
const reads = vi.hoisted(() => ({
  listChatPins: vi.fn(),
  listProjects: vi.fn(),
  getProject: vi.fn(),
  listOrganizationAgents: vi.fn(),
  getProjectAssistant: vi.fn(),
  listAssistantConversations: vi.fn(),
  listRuns: vi.fn(),
}));
vi.mock("@/shared/api/generated/openapi/sdk.gen", () => reads);
vi.mock("@/shared/api/client", () => ({
  requestSignal: (signal?: AbortSignal) =>
    signal ?? new AbortController().signal,
}));
vi.mock("@/shared/locale", () => ({ currentLocale: () => "ru" }));

const projects = ["one", "two"].map((ref) => ({
  ref,
  name: ref,
  version: 1,
  lifecycle: "ACTIVE",
  nextActions: [],
}));
const run = {
  ...runActivityFixture({ activitySummary: "", lastEventSequence: 0 }),
  projectRef: "one",
  state: "FAILED" as const,
};
const retry = {
  ...run,
  rootRunRef: "run_retry",
  ref: "run_retry",
  attempt: 2,
  state: "RUNNING" as const,
};
const work = {
  rootRunRef: run.ref,
  latestRunRef: retry.ref,
  executionRootRefs: [run.ref, retry.ref],
  projectRef: run.projectRef,
  title: run.title,
  state: retry.state,
  target: run.target,
  sessions: [
    {
      runRef: retry.ref,
      sessionRef: retry.sessionRef,
      state: retry.state,
      title: run.title,
    },
  ],
};

// Vitest компилирует SFC для SSR. Сохраняем setup, props и события настоящих
// компонентов, монтируем только раскрытые ветки без браузерной разметки.
function branch(
  component: unknown,
  children: (state: unknown) => VNodeChild,
): Component {
  const source = component as {
    setup: (props: object, context: SetupContext) => unknown;
  };
  return {
    ...source,
    setup(props: object, context: SetupContext) {
      const state = source.setup(props, context);
      return () => h("div", [children(state)]);
    },
  };
}
const conversations = branch(AssistantChatBranch, () => null);
const agents = branch(ChatProjectSection, (state) => {
  const { assistant } = state as {
    assistant: Ref<
      { projectRef: string; ref: string; agentRef: string } | undefined
    >;
  };
  return assistant.value
    ? h(conversations, {
        scope: "PROJECT",
        projectRef: assistant.value.projectRef,
        profileRef: assistant.value.ref,
        assistantRef: assistant.value.agentRef,
        entryTitle: "Помощник",
      })
    : null;
});
const navigationTree = branch(ChatNavigation, (state) => {
  const tree = state as {
    projects: Ref<Array<{ ref: string; cardRevision: number }>>;
    assistantRevision: Ref<number>;
    owner: () => string;
    ensureProjectWorks: (ref: string) => void;
  };
  return tree.projects.value.map((project) =>
    h(agents, {
      key: project.ref,
      projectRef: project.ref,
      section: "agents",
      owner: tree.owner(),
      expanded: {},
      lastUsed: {},
      readThrough: {},
      pinned: new Set(),
      pinDisabled: false,
      assistantCheck: {
        revision: tree.assistantRevision.value,
        card:
          tree.assistantRevision.value === project.cardRevision
            ? project
            : undefined,
      },
      onLoadWorks: () => tree.ensureProjectWorks(project.ref),
    }),
  );
});
let unmount: (() => void) | undefined;
afterEach(() => {
  unmount?.();
  unmount = undefined;
  vi.useRealTimers();
  vi.unstubAllGlobals();
  vi.resetAllMocks();
  vi.restoreAllMocks();
});

async function navigation(hidden = false, initialRef = "run_example") {
  vi.useFakeTimers();
  const storage = memoryStorage();
  const owner = tabOwnerKey("org", "user");
  function remember(context: string, key: string, value: unknown) {
    storage.setItem(
      `kodex.tab.${JSON.stringify([owner, context, key])}`,
      JSON.stringify(value),
    );
  }
  for (const { ref } of projects)
    remember(
      JSON.stringify(["PROJECT", ref, `profile_${ref}`]),
      "assistant-dialogs-expanded",
      true,
    );
  vi.stubGlobal(
    "window",
    Object.assign(new EventTarget(), { sessionStorage: storage }),
  );
  vi.stubGlobal("document", Object.assign(new EventTarget(), { hidden }));
  vi.stubGlobal("navigator", { onLine: true });
  vi.stubGlobal("BroadcastChannel", undefined);
  vi.stubGlobal("WebSocket", vi.fn());
  reads.listProjects.mockImplementation(() => apiResponse({ items: projects }));
  reads.getProject.mockImplementation(({ path }: ProjectRequest) =>
    apiResponse(projects.find((project) => project.ref === path.projectRef)),
  );
  reads.listChatPins.mockImplementation(() =>
    apiResponse({ items: [], version: 1 }),
  );
  reads.listOrganizationAgents.mockImplementation(() =>
    apiResponse({ items: [] }),
  );
  reads.getProjectAssistant.mockImplementation(
    ({ path: { projectRef } }: ProjectRequest) =>
      apiResponse({
        ref: `profile_${projectRef}`,
        projectRef,
        agentRef: `agent_${projectRef}`,
        name: "Помощник",
        state: "ACTIVE",
      }),
  );
  reads.listAssistantConversations.mockImplementation(() =>
    apiResponse({ items: [] }),
  );
  reads.listRuns.mockImplementation(
    ({ query }: { query: { projectRef: string } }) =>
      apiResponse(
        query.projectRef === "one"
          ? { works: [work], total: 1 }
          : { works: [], total: 0 },
      ),
  );
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: "/projects/:projectRef/runs/:runRef", component: ChatNavigation },
    ],
  });
  await router.push(`/projects/one/runs/${initialRef}?chat=1`);
  const pinia = createPinia();
  const platform = usePlatformStore(pinia);
  const realtime = useRealtimeStore(pinia);
  platform.bootstrap = {
    organizationRef: "org",
    currentUser: { ref: "user", displayName: "Пользователь" },
  } as NonNullable<typeof platform.bootstrap>;
  const app = createNoopRenderer().createApp(navigationTree, {
    owner,
    readThrough: {},
  });
  app.provide(ssrContextKey, { modules: new Set<string>() });
  app.use(pinia).use(router).use(i18n);
  app.mount({});
  unmount = () => app.unmount();
  return { platform, realtime };
}

it.each([
  "запуск",
  "продолжение",
  "отказ до чтения",
  "доступная вторая страница",
])(
  "поиск по ссылке учитывает отказ и видимость работы — %s",
  async (scenario) => {
    const next = scenario === "доступная вторая страница";
    const { platform, realtime } = await navigation(false, run.ref);
    const requests: (string | undefined)[] = [];
    const other = {
      ...work,
      rootRunRef: "run_other",
      executionRootRefs: ["run_other"],
    };
    reads.listRuns.mockImplementation(
      ({ query }: { query: { projectRef: string; pageToken?: string } }) => {
        if (query.projectRef !== "one")
          return apiResponse({ works: [], total: 0 });
        requests.push(query.pageToken);
        const first = next || scenario === "отказ до чтения" ? other : work;
        return apiResponse(
          query.pageToken
            ? { works: [first === work ? other : work], total: 2 }
            : { works: [first], nextPageToken: "page_two", total: 2 },
        );
      },
    );
    if (scenario === "отказ до чтения") platform.runReadDenials.add(run.ref);
    realtime.platformState.state = "live";
    await vi.advanceTimersByTimeAsync(500);
    if (!next)
      platform.runReadDenials.add(
        scenario === "продолжение" ? retry.ref : run.ref,
      );
    await vi.advanceTimersByTimeAsync(2000);
    expect(requests).toEqual(next ? [undefined, "page_two"] : [undefined]);
  },
);

it("читает дерево двух раскрытых проектов один раз после начальных снимков и обновляет его по изменениям", async () => {
  const { platform, realtime } = await navigation();
  realtime.platformState.state = "connecting";
  await nextTick();
  realtime.platformState.state = "recovering";
  platform.applyPlatformSnapshot("PROJECT", undefined, {
    catalog: { projects, nextActions: [] },
  });
  await nextTick();
  platform.applyPlatformSnapshot("AGENT", undefined, {
    catalog: { agents: [] },
  });
  platform.runs[run.ref] = run;
  platform.runs[retry.ref] = retry;
  platform.markRealtimeSnapshot("RUN", undefined, { runs: [run, retry] });
  await nextTick();
  platform.applyRealtimeAvailability(["PROJECT", "RUN", "AGENT"], undefined);
  realtime.platformState.state = "live";
  await vi.advanceTimersByTimeAsync(1200);
  expect(reads.listChatPins).toHaveBeenCalledTimes(1);
  expect(reads.listProjects).toHaveBeenCalledTimes(1);
  expect(reads.getProject).not.toHaveBeenCalled();
  for (const read of [
    reads.listOrganizationAgents,
    reads.getProjectAssistant,
    reads.listAssistantConversations,
    reads.listRuns,
  ])
    expect(read).toHaveBeenCalledTimes(2);
  realtime.platformState.state = "recovering";
  platform.applyRealtimeAvailability(["PROJECT", "RUN", "AGENT"], undefined);
  realtime.platformState.state = "live";
  await vi.advanceTimersByTimeAsync(30);
  expect(reads.getProjectAssistant).toHaveBeenCalledTimes(4);
  expect(reads.listAssistantConversations).toHaveBeenCalledTimes(4);
  platform.runs[retry.ref] = { ...retry, state: "FAILED" };
  platform.applyPlatformSnapshot("PROJECT", undefined, {
    catalog: {
      projects: projects.map((item) => ({ ...item, version: 2 })),
      nextActions: [],
    },
  });
  await vi.advanceTimersByTimeAsync(399);
  expect(reads.listRuns).toHaveBeenCalledTimes(2);
  await vi.advanceTimersByTimeAsync(1201);
  expect(reads.listRuns).toHaveBeenCalledTimes(3);
  expect(reads.listChatPins).toHaveBeenCalledTimes(2);
  expect(reads.listProjects).toHaveBeenCalledTimes(2);
});

it("после восстановления окна не запрашивает дерево скрытой вкладки до её показа", async () => {
  const { realtime } = await navigation(true);
  realtime.platformState.state = "live";
  await vi.advanceTimersByTimeAsync(500);
  expect(reads.listChatPins).not.toHaveBeenCalled();
  expect(reads.listProjects).not.toHaveBeenCalled();
  Object.assign(document, { hidden: false });
  document.dispatchEvent(new Event("visibilitychange"));
  await vi.advanceTimersByTimeAsync(500);
  expect(reads.listChatPins).toHaveBeenCalledTimes(1);
  expect(reads.listProjects).toHaveBeenCalledTimes(1);
});

it.each(["отказ", "таймер", "возврат"])(
  "загружает дерево без готовности потока — %s",
  async (mode) => {
    const { realtime } = await navigation();
    if (mode === "отказ") realtime.platformState.attempt++;
    if (mode === "возврат")
      document.dispatchEvent(new Event("visibilitychange"));
    await vi.advanceTimersByTimeAsync(mode === "таймер" ? 400 : 1);
    expect(reads.listChatPins).toHaveBeenCalledTimes(1);
    expect(reads.listProjects).toHaveBeenCalledTimes(1);
    await vi.advanceTimersByTimeAsync(500);
    expect(reads.listProjects).toHaveBeenCalledTimes(1);
  },
);

it.each([
  { random: 0, delay: 400 },
  { random: 0.9999, delay: 1599 },
])(
  "после резервного чтения учитывает поздний снимок прав и изменение сотрудника при задержке $delay мс",
  async ({ random, delay }) => {
    vi.spyOn(Math, "random").mockReturnValue(random);
    const { platform, realtime } = await navigation();
    realtime.platformState.state = "recovering";
    await vi.advanceTimersByTimeAsync(400);
    expect(reads.getProjectAssistant).toHaveBeenCalledTimes(2);
    platform.applyPlatformSnapshot("PROJECT", undefined, {
      catalog: { projects, nextActions: [] },
    });
    await vi.advanceTimersByTimeAsync(600);
    platform.applyPlatformSnapshot("AGENT", undefined, {
      catalog: { agents: [] },
    });
    platform.runs[run.ref] = run;
    platform.runs[retry.ref] = retry;
    const due = Date.now() + delay;
    platform.markRealtimeSnapshot("RUN", undefined, { runs: [run, retry] });
    await vi.advanceTimersByTimeAsync(600);
    platform.applyPlatformSnapshot("MEMBERSHIP", undefined, {
      catalog: { memberships: [], nextActions: [] },
    });
    await vi.advanceTimersByTimeAsync(600);
    expect(reads.getProjectAssistant).toHaveBeenCalledTimes(2);
    platform.applyRealtimeAvailability(
      ["AGENT", "MEMBERSHIP", "PROJECT", "RUN"],
      undefined,
    );
    realtime.platformState.state = "live";
    await vi.advanceTimersByTimeAsync(5);
    expect(reads.getProjectAssistant).toHaveBeenCalledTimes(4);
    expect(reads.getProject).toHaveBeenCalledTimes(2);
    expect(reads.listAssistantConversations).toHaveBeenCalledTimes(4);
    expect(reads.listProjects).toHaveBeenCalledTimes(1);
    // Подтверждение доступа не ускоряет уже назначенное чтение дерева.
    if (due > Date.now()) {
      expect(reads.listRuns).toHaveBeenCalledTimes(2);
      await vi.advanceTimersByTimeAsync(due - Date.now());
    }
    // Состав сессий логической работы нельзя доказать снимком физических запусков.
    expect(reads.listRuns).toHaveBeenCalledTimes(3);
    expect(reads.listChatPins).toHaveBeenCalledTimes(1);
    platform.applyPlatformSnapshot("AGENT", undefined, {
      catalog: { agents: [] },
    });
    await vi.advanceTimersByTimeAsync(5);
    expect(reads.getProjectAssistant).toHaveBeenCalledTimes(6);
  },
);

it("не выполняет отложенное чтение закрытого дерева", async () => {
  const { realtime } = await navigation();
  unmount?.();
  unmount = undefined;
  document.dispatchEvent(new Event("visibilitychange"));
  realtime.platformState.state = "live";
  await vi.advanceTimersByTimeAsync(500);
  expect(reads.listProjects).not.toHaveBeenCalled();
  expect(reads.listChatPins).not.toHaveBeenCalled();
  expect(reads.listRuns).not.toHaveBeenCalled();
});

it("проверяет расхождение первых версий и не теряет изменения при обрыве потока", async () => {
  const { platform, realtime } = await navigation();
  realtime.platformState.state = "recovering";
  await vi.advanceTimersByTimeAsync(450);
  platform.applyPlatformSnapshot("PROJECT", undefined, {
    catalog: {
      projects: projects.map((item) => ({ ...item, version: 2 })),
      nextActions: [],
    },
  });
  await vi.advanceTimersByTimeAsync(550);
  expect(reads.listProjects).toHaveBeenCalledTimes(2);
  expect(reads.listChatPins).toHaveBeenCalledTimes(2);
  realtime.platformState.state = "offline";
  realtime.platformState.attempt++;
  await vi.advanceTimersByTimeAsync(5);
  expect(reads.getProjectAssistant).toHaveBeenCalledTimes(4);
});
