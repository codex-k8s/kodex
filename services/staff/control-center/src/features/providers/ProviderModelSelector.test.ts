import {
  defineComponent,
  reactive,
  ssrContextKey,
  type Ref,
  type SetupContext,
} from "vue";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { createDeferred } from "@/test-utils/create-deferred";
import { createNoopRenderer } from "@/test-utils/create-noop-renderer";
import { catalogStatusFixture } from "@/test-utils/runtime-catalog-fixture";
import ProviderModelSelector from "./ProviderModelSelector.vue";
import {
  resolveAccountModel,
  type AccountModelSnapshot,
  type ModelSelection,
} from "./model-catalog";

vi.mock("./model-catalog", async (original) => ({
  ...(await original<typeof import("./model-catalog")>()),
  resolveAccountModel: vi.fn(),
}));
vi.mock("vue-i18n", () => ({ useI18n: () => ({ t: (key: string) => key }) }));

const read = vi.mocked(resolveAccountModel);
function snapshot(
  accountRef: string,
  ttl: number,
  version = "a",
): AccountModelSnapshot {
  return {
    accountRef,
    providerDefinitionKey: "local",
    catalogStatus: {
      ...catalogStatusFixture,
      expiresAt: new Date(Date.now() + ttl).toISOString(),
    },
    catalogRevision: "mcat_" + version.repeat(64),
    catalogDigest: version.repeat(64),
    model: {
      id: "selected-model",
      providerDefinitionKey: "local",
      reasoningEfforts: [],
      defaultReasoningEffort: "",
      available: true,
      eligibleProviderAccountRefs: [accountRef],
      readinessBlockers: [],
    },
  };
}

let dispose: (() => void) | undefined;
function mount(accountRefs = ["first"]) {
  const props = reactive({
    definitionKey: "local",
    modelValue: "selected-model",
    accountRefs,
    disabled: false,
  });
  const selected = vi.fn<(value: ModelSelection | undefined) => void>();
  const available = vi.fn<(value: boolean) => void>();
  const update = vi.fn();
  let state!: {
    refreshModel(): void;
    choose(value: string): void;
    resolving: Ref<boolean>;
  };
  const source = ProviderModelSelector as unknown as {
    setup(props: object, context: SetupContext): typeof state;
  };
  const app = createNoopRenderer().createApp(
    defineComponent({
      emits: ["availability-change", "selection-change", "update:modelValue"],
      setup(_props, context) {
        state = source.setup(props, context);
        return () => null;
      },
    }),
    {
      onSelectionChange: selected,
      onAvailabilityChange: available,
      "onUpdate:modelValue": update,
    },
  );
  app.provide(ssrContextKey, {});
  app.mount({});
  dispose = () => app.unmount();
  return { props, state, selected, available, update };
}

beforeEach(() => {
  vi.useFakeTimers();
  read.mockReset();
});
afterEach(() => {
  dispose?.();
  dispose = undefined;
  vi.useRealTimers();
});

describe("повторная проверка модели в открытом черновике", () => {
  it("снимает старый допуск и один раз запрашивает все аккаунты по ближайшему сроку", async () => {
    const next = createDeferred<AccountModelSnapshot>();
    read
      .mockResolvedValueOnce(snapshot("first", 5000))
      .mockResolvedValueOnce(snapshot("second", 1000))
      .mockResolvedValueOnce(snapshot("first", 9000, "b"))
      .mockReturnValueOnce(next.promise);
    const { available, selected, update } = mount(["second", "first"]);
    await vi.advanceTimersByTimeAsync(999);
    expect(available).toHaveBeenLastCalledWith(true);
    expect(read).toHaveBeenCalledTimes(2);
    await vi.advanceTimersByTimeAsync(1);
    expect(available).toHaveBeenLastCalledWith(false);
    expect(selected).toHaveBeenLastCalledWith(undefined);
    expect(read).toHaveBeenCalledTimes(4);
    next.resolve(snapshot("second", 2000, "b"));
    await vi.advanceTimersByTimeAsync(0);
    expect(available).toHaveBeenLastCalledWith(true);
    expect(
      selected.mock.lastCall?.[0]?.accounts.map((item) => item.catalogDigest),
    ).toEqual(["b".repeat(64), "b".repeat(64)]);
    await vi.advanceTimersByTimeAsync(25 * 60_000);
    expect(available).toHaveBeenLastCalledWith(false);
    expect(read).toHaveBeenCalledTimes(4);
    expect(update).not.toHaveBeenCalled();
  });

  it("после просроченного ответа даёт вручную проверить тот же выбор без повтора по кругу", async () => {
    const next = createDeferred<AccountModelSnapshot>();
    read
      .mockResolvedValueOnce(snapshot("first", 1000))
      .mockResolvedValueOnce(snapshot("first", 1000))
      .mockReturnValueOnce(next.promise);
    const { available, state, selected, update, props } = mount();
    await vi.advanceTimersByTimeAsync(25 * 60_000);
    expect(read).toHaveBeenCalledTimes(2);
    expect(available).toHaveBeenLastCalledWith(false);
    expect(selected).toHaveBeenLastCalledWith(undefined);
    props.disabled = true;
    state.refreshModel();
    expect(read).toHaveBeenCalledTimes(2);
    props.disabled = false;
    state.refreshModel();
    state.refreshModel();
    expect(state.resolving.value).toBe(true);
    expect(read).toHaveBeenCalledTimes(3);
    expect(read).toHaveBeenLastCalledWith(
      "local",
      "first",
      "selected-model",
      expect.any(AbortSignal),
    );
    next.resolve(snapshot("first", 60_000, "b"));
    await vi.advanceTimersByTimeAsync(0);
    expect(available).toHaveBeenLastCalledWith(true);
    expect(selected.mock.lastCall?.[0]?.accounts[0]?.catalogDigest).toBe(
      "b".repeat(64),
    );
    expect(update).not.toHaveBeenCalled();
  });

  it("повторный выбор той же модели заново проверяет доступность, сохраняя значение поля", async () => {
    read
      .mockResolvedValueOnce(snapshot("first", -1))
      .mockResolvedValueOnce(snapshot("first", 1000, "b"));
    const { available, state, selected, update, props } = mount();
    await vi.advanceTimersByTimeAsync(60_000);
    expect(available).not.toHaveBeenCalledWith(true);
    expect(read).toHaveBeenCalledTimes(1);
    read.mockResolvedValueOnce(snapshot("first", 1000, "c"));
    state.choose(props.modelValue);
    await vi.advanceTimersByTimeAsync(0);
    expect(available).toHaveBeenLastCalledWith(false);
    expect(selected).toHaveBeenLastCalledWith(undefined);
    state.choose(props.modelValue);
    await vi.advanceTimersByTimeAsync(0);
    expect(available).toHaveBeenLastCalledWith(true);
    expect(update).not.toHaveBeenCalled();
    props.disabled = true;
    await vi.advanceTimersByTimeAsync(1000);
    expect(read).toHaveBeenCalledTimes(3);
    expect(available).toHaveBeenLastCalledWith(false);
  });

  it("игнорирует поздний ответ после смены аккаунта и снимает таймер при закрытии", async () => {
    const late = createDeferred<AccountModelSnapshot>();
    read
      .mockRejectedValueOnce(new Error("Catalog temporarily unavailable"))
      .mockReturnValueOnce(late.promise)
      .mockResolvedValueOnce(snapshot("second", 1000, "b"));
    const { available, state, selected, props } = mount();
    await vi.advanceTimersByTimeAsync(0);
    expect(available).toHaveBeenLastCalledWith(false);
    state.refreshModel();
    const signal = read.mock.lastCall?.[3];
    props.accountRefs = ["second"];
    expect(signal?.aborted).toBe(true);
    await vi.advanceTimersByTimeAsync(0);
    late.resolve(snapshot("first", 30_000));
    await vi.advanceTimersByTimeAsync(0);
    expect(selected.mock.lastCall?.[0]?.accounts[0]?.accountRef).toBe("second");
    dispose?.();
    dispose = undefined;
    await vi.advanceTimersByTimeAsync(60_000);
    expect(read).toHaveBeenCalledTimes(3);
  });
});
