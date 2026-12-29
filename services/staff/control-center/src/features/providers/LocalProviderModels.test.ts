import { renderToString } from "@vue/server-renderer";
import {
  createSSRApp,
  defineComponent,
  reactive,
  ssrContextKey,
  type SetupContext,
} from "vue";
import { createI18n } from "vue-i18n";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { ModelCapabilityPage } from "@/shared/api/generated/openapi/types.gen";
import { createDeferred } from "@/test-utils/create-deferred";
import { createNoopRenderer } from "@/test-utils/create-noop-renderer";
import { catalogStatusFixture } from "@/test-utils/runtime-catalog-fixture";
import LocalProviderModels from "./LocalProviderModels.vue";
import type { ProviderAccount } from "./model";
import { loadModelCatalog } from "./model-catalog";
import { routeReviewMessages } from "./route-review-messages";

vi.mock("./model-catalog", async (original) => ({
  ...(await original<typeof import("./model-catalog")>()),
  loadModelCatalog: vi.fn(),
}));

const read = vi.mocked(loadModelCatalog);
const local = routeReviewMessages.ru.local;
const pending: ModelCapabilityPage = {
  catalogStatus: { state: "PENDING", failure: "AUTHORIZATION_REJECTED" },
  items: [],
  total: 0,
  nextPageToken: "",
  catalogDigest: "a".repeat(64),
  catalogRevision: `mcat_${"a".repeat(64)}`,
};
const ready: ModelCapabilityPage = {
  catalogStatus: catalogStatusFixture,
  catalogDigest: "b".repeat(64),
  catalogRevision: `mcat_${"b".repeat(64)}`,
  items: [
    {
      id: "model-local",
      providerDefinitionKey: "local",
      reasoningEfforts: [],
      defaultReasoningEffort: "",
      available: true,
      eligibleProviderAccountRefs: ["pacc_first"],
      readinessBlockers: [],
    },
  ],
  total: 1,
  nextPageToken: "",
};

let dispose: (() => void) | undefined;
function mount() {
  const account: ProviderAccount = {
    ref: "pacc_first",
    version: 1,
    definitionKey: "local",
    name: "Локальный",
    state: "AUTHORIZED",
    enabled: true,
    ready: true,
    maximumConcurrentExecutions: 1,
    externalAccountMasked: "",
    nextActions: ["REFRESH_AUTHORIZATION"],
    createdAt: "2026-09-01T00:00:00Z",
    updatedAt: "2026-09-01T00:00:00Z",
  };
  const props = reactive({ account, checking: false, canProbe: false });
  const refresh = vi.fn();
  const probe = vi.fn();
  type State = { load(): Promise<void> };
  const source = LocalProviderModels as unknown as {
    setup(props: object, context: SetupContext): State;
  };
  let state!: State;
  const app = createNoopRenderer().createApp(
    defineComponent({
      emits: ["refresh", "probe"],
      setup(_props, context) {
        state = source.setup(props, context);
        return () => null;
      },
    }),
    { onRefresh: refresh, onProbe: probe },
  );
  app.provide(ssrContextKey, {});
  app.mount({});
  dispose = () => app.unmount();

  // Отображаем состояние работающей карточки, не запуская setup и запрос заново.
  async function html() {
    const view = createSSRApp({ ...source, setup: () => state }, props);
    view.use(
      createI18n({
        legacy: false,
        locale: "ru",
        messages: {
          ru: {
            routeReview: routeReviewMessages.ru,
            modelDiscovery: { offer: { admissionAllowed: "Доступна" } },
            common: {
              error: "Ошибка",
              unavailable: "Недоступно",
              loading: "Загрузка",
            },
            errors: { default: "Ошибка запроса", connectionLost: "Нет связи" },
          },
        },
      }),
    );
    return renderToString(view);
  }
  return { props, html, refresh, probe, reload: () => state.load() };
}

beforeEach(() => {
  vi.useFakeTimers();
  read.mockReset().mockResolvedValue(pending);
});
afterEach(() => {
  dispose?.();
  dispose = undefined;
  vi.useRealTimers();
});

describe("каталог локального подключения", () => {
  it("дожидается нового снимка без повторной команды и устаревшей ошибки", async () => {
    read
      .mockResolvedValueOnce(pending)
      .mockResolvedValueOnce(pending)
      .mockResolvedValue(ready);
    const { html, refresh, probe } = mount();
    await vi.advanceTimersByTimeAsync(0);
    const waiting = await html();
    expect(waiting).toContain(local.polling);
    expect(waiting).not.toContain(local.failure.AUTHORIZATION_REJECTED);
    expect(waiting).not.toContain(local.reload);
    expect(waiting).not.toContain(local.refresh);
    await vi.advanceTimersByTimeAsync(2999);
    expect(read).toHaveBeenCalledTimes(2);
    await vi.advanceTimersByTimeAsync(60000);
    expect(read).toHaveBeenCalledTimes(3);
    expect(read).toHaveBeenLastCalledWith(
      "local",
      "pacc_first",
      "",
      undefined,
      expect.any(AbortSignal),
      undefined,
    );
    const loaded = await html();
    expect(loaded).toContain("model-local");
    expect(loaded).toContain(local.refresh);
    expect(refresh).not.toHaveBeenCalled();
    expect(probe).not.toHaveBeenCalled();
  });
  it("ограничивает опрос пятью повторами и разрешает ручную загрузку", async () => {
    const { html, reload, refresh } = mount();
    await vi.advanceTimersByTimeAsync(120000);
    expect(read).toHaveBeenCalledTimes(6);
    const waiting = await html();
    expect(waiting).toContain(local.stillPending);
    expect(waiting).toContain(local.reload);
    read.mockResolvedValue({ ...ready, items: [], total: 0 });
    await reload();
    expect(await html()).toContain(local.empty);
    expect(refresh).not.toHaveBeenCalled();
  });
  it("после ошибки сервера предлагает новую проверку лишь при наличии права", async () => {
    read.mockResolvedValueOnce(pending).mockResolvedValue({
      ...pending,
      catalogStatus: { state: "FAILED", failure: "AUTHORIZATION_REJECTED" },
    });
    const { html, props } = mount();
    await vi.advanceTimersByTimeAsync(60000);
    expect(read).toHaveBeenCalledTimes(2);
    const failed = await html();
    expect(failed).toContain(local.failure.AUTHORIZATION_REJECTED);
    expect(failed).toContain(local.refresh);
    props.account.nextActions = [];
    expect(await html()).not.toContain(local.refresh);
  });
  it("останавливается при сбое чтения и позволяет запросить результат без проверки ключа", async () => {
    read
      .mockResolvedValueOnce(pending)
      .mockRejectedValueOnce(new Error("Internal details"));
    const { html, refresh } = mount();
    await vi.advanceTimersByTimeAsync(60000);
    const failed = await html();
    expect(failed).toContain('role="alert"');
    expect(failed).not.toContain("Internal details");
    expect(failed).toContain(local.reload);
    expect(read).toHaveBeenCalledTimes(2);
    expect(refresh).not.toHaveBeenCalled();
  });
  it("останавливает ожидание при закрытии карточки", async () => {
    mount();
    await vi.advanceTimersByTimeAsync(500);
    dispose?.();
    dispose = undefined;
    await vi.advanceTimersByTimeAsync(60000);
    expect(read).toHaveBeenCalledTimes(1);
  });
  it("отменяет чтение при закрытии и не возобновляет опрос на позднем ответе", async () => {
    const late = createDeferred<ModelCapabilityPage>();
    read.mockResolvedValueOnce(pending).mockReturnValueOnce(late.promise);
    mount();
    await vi.advanceTimersByTimeAsync(1000);
    const signal = read.mock.calls[1]?.[4];
    expect(signal?.aborted).toBe(false);
    dispose?.();
    dispose = undefined;
    expect(signal?.aborted).toBe(true);
    late.resolve(pending);
    await vi.advanceTimersByTimeAsync(60000);
    expect(read).toHaveBeenCalledTimes(2);
  });
  it("не совмещает запросы и отбрасывает запоздалый результат другого аккаунта", async () => {
    const late = createDeferred<ModelCapabilityPage>();
    read
      .mockResolvedValueOnce(pending)
      .mockReturnValueOnce(late.promise)
      .mockResolvedValue({ ...ready, items: [], total: 0 });
    const { props, html } = mount();
    await vi.advanceTimersByTimeAsync(60000);
    expect(read).toHaveBeenCalledTimes(2);
    const signal = read.mock.calls[1]?.[4];
    expect(signal?.aborted).toBe(false);
    props.account.ref = "pacc_second";
    expect(signal?.aborted).toBe(true);
    late.resolve(ready);
    await vi.advanceTimersByTimeAsync(60000);
    expect(read).toHaveBeenCalledTimes(3);
    expect(read.mock.calls[2]?.[1]).toBe("pacc_second");
    expect(await html()).toContain(local.empty);
  });
  it("останавливает опрос при замене ключа и начинает с новой версии после проверки", async () => {
    const { props, html } = mount();
    await vi.advanceTimersByTimeAsync(500);
    props.checking = true;
    props.account.version++;
    const checking = await html();
    expect(checking).toContain(local.refresh);
    expect(checking).toContain("disabled");
    await vi.advanceTimersByTimeAsync(60000);
    expect(read).toHaveBeenCalledTimes(1);
    read.mockResolvedValueOnce(pending).mockResolvedValue(ready);
    props.checking = false;
    await vi.advanceTimersByTimeAsync(1000);
    expect(read).toHaveBeenCalledTimes(3);
    expect(await html()).toContain("model-local");
  });
});
