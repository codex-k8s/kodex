import { renderToString } from "@vue/server-renderer";
import { createI18n } from "vue-i18n";
import {
  createSSRApp,
  defineComponent,
  h,
  nextTick,
  reactive,
  ssrContextKey,
} from "vue";
import { afterEach, expect, it, vi } from "vitest";

import { AppProblem } from "@/shared/api/problem";
import type { MaintenanceState } from "@/shared/api/generated/openapi/types.gen";
import { createNoopRenderer } from "@/test-utils/create-noop-renderer";

const mocks = vi.hoisted(() => ({
  refreshMaintenance: vi.fn<() => Promise<MaintenanceState | undefined>>(),
  realtime: {
    maintenanceChangeSequence: 0,
    platformSequence: 0,
    platformState: { state: "live" },
  },
}));
vi.mock("@/features/platform/store", () => ({
  usePlatformStore: () => ({ refreshMaintenance: mocks.refreshMaintenance }),
}));
vi.mock("@/features/realtime/store", () => ({
  useRealtimeStore: () => mocks.realtime,
}));

import MaintenancePanel from "./MaintenancePanel.vue";

afterEach(() => {
  vi.useRealTimers();
  mocks.refreshMaintenance.mockReset();
});

async function renderVersion(enabled: boolean, version: number) {
  const state = { enabled, version, changedAt: "2026-12-05T00:00:00Z" };
  const app = createSSRApp({ render: () => h(MaintenancePanel, { state }) });
  app.use(createI18n({ legacy: false, locale: "ru", missingWarn: false }));
  return renderToString(app);
}

it("даёт скопировать подтверждённую версию режима", async () => {
  const html = await renderVersion(true, 42);
  expect(html).toMatch(/<code\b[^>]*>42<\/code>/);
  expect(html).toContain('aria-label="administration.maintenance.copyVersion"');
});

it("скрывает версию после окончания режима обслуживания", async () => {
  const html = await renderVersion(false, 42);
  expect(html).not.toContain("maintenance-version-value");
  expect(html).not.toContain("administration.maintenance.copyVersion");
});

it.each([0, Number.MAX_SAFE_INTEGER + 1])(
  "закрывает копирование для неподтверждённой версии %s",
  async (version) => {
    const html = await renderVersion(true, version);
    expect(html).toMatch(/<code\b[^>]*>—<\/code>/);
    expect(html).not.toContain("administration.maintenance.copyVersion");
  },
);

it("перечитывает режим с пустой очередью после сигнала и восстановления сокета", async () => {
  vi.useFakeTimers();
  const realtime = reactive(mocks.realtime);
  mocks.realtime = realtime;
  const state = reactive<MaintenanceState>({
    enabled: false,
    version: 1,
    changedAt: "2026-12-05T00:00:00Z",
  });
  let releaseRead!: () => void;
  const firstRead = new Promise<void>((resolve) => {
    releaseRead = resolve;
  });
  mocks.refreshMaintenance
    .mockImplementationOnce(async () => {
      await firstRead;
      Object.assign(state, {
        enabled: true,
        version: 2,
        activeRuns: 0,
        queuedRuns: 0,
      });
      return state;
    })
    .mockResolvedValue(undefined);
  const app = createNoopRenderer().createApp(
    defineComponent({ setup: () => () => h(MaintenancePanel, { state }) }),
  );
  app.use(createI18n({ legacy: false, locale: "ru", missingWarn: false }));
  app.provide(ssrContextKey, {});
  app.mount({});

  realtime.platformSequence = 1;
  await vi.advanceTimersByTimeAsync(500);
  expect(mocks.refreshMaintenance).not.toHaveBeenCalled();

  realtime.maintenanceChangeSequence = 2;
  await nextTick();
  await vi.advanceTimersByTimeAsync(500);
  expect(mocks.refreshMaintenance).toHaveBeenCalledOnce();

  realtime.maintenanceChangeSequence = 3;
  await nextTick();
  await vi.advanceTimersByTimeAsync(500);
  expect(mocks.refreshMaintenance).toHaveBeenCalledOnce();
  releaseRead();
  await vi.advanceTimersByTimeAsync(500);
  expect(mocks.refreshMaintenance).toHaveBeenCalledTimes(2);
  expect(state).toMatchObject({ enabled: true, activeRuns: 0, queuedRuns: 0 });

  realtime.platformState.state = "recovering";
  await nextTick();
  realtime.platformState.state = "live";
  await nextTick();
  await vi.advanceTimersByTimeAsync(500);
  expect(mocks.refreshMaintenance).toHaveBeenCalledTimes(3);

  realtime.maintenanceChangeSequence = 4;
  await nextTick();
  app.unmount();
  await vi.advanceTimersByTimeAsync(500);
  expect(mocks.refreshMaintenance).toHaveBeenCalledTimes(3);
});

it("выдерживает Retry-After даже при новых событиях и прекращает чтение после отзыва прав", async () => {
  vi.useFakeTimers();
  const realtime = reactive(mocks.realtime);
  mocks.realtime = realtime;
  const state = {
    enabled: true,
    version: 5,
    changedAt: "2026-12-05T00:00:00Z",
  };
  mocks.refreshMaintenance
    .mockRejectedValueOnce(
      new AppProblem({
        status: 429,
        code: "RATE_LIMITED",
        kind: "unavailable",
        retryable: true,
        retryAfterSeconds: 45,
      }),
    )
    .mockRejectedValueOnce(
      new AppProblem({
        status: 403,
        code: "FORBIDDEN",
        kind: "forbidden",
        retryable: false,
      }),
    );
  const app = createNoopRenderer().createApp(
    defineComponent({ setup: () => () => h(MaintenancePanel, { state }) }),
  );
  app.use(createI18n({ legacy: false, locale: "ru", missingWarn: false }));
  app.provide(ssrContextKey, {});
  app.mount({});
  await vi.advanceTimersByTimeAsync(10000);
  expect(mocks.refreshMaintenance).toHaveBeenCalledOnce();
  realtime.maintenanceChangeSequence++;
  await nextTick();
  await vi.advanceTimersByTimeAsync(44999);
  expect(mocks.refreshMaintenance).toHaveBeenCalledOnce();
  await vi.advanceTimersByTimeAsync(1);
  expect(mocks.refreshMaintenance).toHaveBeenCalledTimes(2);
  await vi.advanceTimersByTimeAsync(60000);
  expect(mocks.refreshMaintenance).toHaveBeenCalledTimes(2);
  app.unmount();
});
