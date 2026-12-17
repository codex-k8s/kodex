import {
  defineComponent,
  h,
  ssrContextKey,
  type Ref,
  type SetupContext,
} from "vue";
import { createI18n } from "vue-i18n";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { createNoopRenderer } from "@/test-utils/create-noop-renderer";
import RuntimeTimeoutDialog from "./RuntimeTimeoutDialog.vue";
import type { TimeoutSnapshot } from "./timeout-overview";

const server = vi.hoisted(() => ({ get: vi.fn(), readiness: vi.fn() }));
vi.mock("@/shared/api/generated/openapi/sdk.gen", () => ({
  getRuntimeEnvironmentSet: server.get,
  getRuntimeEnvironmentReadiness: server.readiness,
}));
vi.mock("@/shared/api/client", () => ({
  requestSignal: (signal: AbortSignal) => signal,
}));
vi.mock("./store", () => ({ useRuntimeStore: () => ({}) }));
vi.mock("@/features/projects/api", () => ({ searchProjects: vi.fn() }));
vi.mock("@/shared/api/problem", async (original) => ({
  ...(await original<typeof import("@/shared/api/problem")>()),
  unwrap: (value: unknown) => value,
}));

type Option = { ref: string; title: string };
interface Dialog {
  project: Ref<Option | undefined>;
  choice: Ref<Option | undefined>;
  snapshot: Ref<TimeoutSnapshot | undefined>;
  selectProject(item: Option): void;
  editor: Ref<string | undefined>;
  stale: Ref<boolean>;
  refreshing: Ref<boolean>;
  refresh: Ref<number>;
  problem: Ref<unknown>;
}
function open() {
  let state!: Dialog;
  const renderer = createNoopRenderer();
  const component = defineComponent({
    setup(props, ctx) {
      state = (
        RuntimeTimeoutDialog as unknown as {
          setup: (props: object, ctx: SetupContext) => Dialog;
        }
      ).setup(props, ctx);
      return () => h("div");
    },
  });
  const app = renderer
    .createApp(component)
    .use(createI18n({ legacy: false, locale: "ru" }));
  app.provide(ssrContextKey, {});
  app.mount({});
  return { state, close: () => app.unmount() };
}

const environment = {
  scopeKind: "PROJECT",
  ref: "env1",
  projectRef: "p1",
  version: 7,
  currentVersion: { ref: "published", digest: "digest" },
  nextActions: ["UPDATE"],
};
const readiness = {
  environmentRef: "env1",
  environmentVersion: 7,
  publishedVersionRef: "published",
  publishedVersionDigest: "digest",
  observedAt: "2026-12-17T00:00:00Z",
};
const project = { ref: "p1", title: "Проект" };
const option = { ref: "env1", title: "Окружение" };
beforeEach(() => {
  server.get.mockReset().mockResolvedValue({ data: environment });
  server.readiness.mockReset().mockResolvedValue({ data: readiness });
});
describe("Настройки окружения в обзоре", () => {
  it("выдаёт ссылку на редактирование только по актуальному разрешению сервера", async () => {
    const { state, close } = open();
    try {
      expect(server.get).not.toHaveBeenCalled();
      state.selectProject(project);
      state.choice.value = option;
      await vi.waitFor(() =>
        expect(state.editor.value).toBe(
          "/projects/p1/environments/env1#timeouts",
        ),
      );
      server.get.mockResolvedValue({
        data: { ...environment, nextActions: [] },
      });
      state.refresh.value++;
      expect(state.snapshot.value).toBeUndefined();
      await vi.waitFor(() => expect(state.snapshot.value).toBeDefined());
      expect(state.editor.value).toBeUndefined();
    } finally {
      close();
    }
  });
  it("не смешивает разные версии и не показывает данные другого проекта", async () => {
    const { state, close } = open();
    try {
      server.readiness.mockResolvedValueOnce({
        data: { ...readiness, environmentVersion: 4 },
      });
      state.selectProject(project);
      state.choice.value = option;
      await vi.waitFor(() => expect(state.stale.value).toBe(true));
      expect(state.snapshot.value).toBeUndefined();
      state.selectProject({ ref: "other", title: "Другой проект" });
      state.choice.value = option;
      await vi.waitFor(() => expect(state.problem.value).toBeDefined());
      expect(state.stale.value).toBe(false);
      expect(state.snapshot.value).toBeUndefined();
    } finally {
      close();
    }
  });
  it("отменяет предыдущую пару чтений при смене проекта и закрытии", () => {
    const { state, close } = open();
    const signals: AbortSignal[] = [];
    server.get.mockImplementation(({ signal }: { signal: AbortSignal }) => {
      signals.push(signal);
      return new Promise(() => {});
    });
    state.selectProject(project);
    state.choice.value = option;
    state.selectProject({ ref: "other", title: "Другой проект" });
    expect(signals[0]?.aborted).toBe(true);
    expect(state.choice.value).toBeUndefined();
    expect(state.refreshing.value).toBe(false);
    state.choice.value = option;
    close();
    expect(signals[1]?.aborted).toBe(true);
  });
});
