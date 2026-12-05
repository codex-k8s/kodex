import { createI18n } from "vue-i18n";
import { defineComponent, h, nextTick, reactive, ssrContextKey } from "vue";
import { afterEach, expect, it, vi } from "vitest";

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
