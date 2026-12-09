import {
  defineComponent,
  reactive,
  ssrContextKey,
  type Ref,
  type SetupContext,
} from "vue";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { captureSetupState } from "@/test-utils/setup-harness";
import { createNoopRenderer } from "@/test-utils/create-noop-renderer";
import { createDeferred } from "@/test-utils/create-deferred";
import { AppProblem } from "@/shared/api/problem";
import { providerUsageFixture } from "@/test-utils/provider-usage-fixture";
import type {
  ProviderAccount,
  ProviderAccountPage,
  ProviderAccountUsageContext,
} from "@/shared/api/generated/openapi/types.gen";
import type { AsyncEntityLoadRequest } from "@/shared/ui/async-entity-picker";
const api = vi.hoisted(() => ({
  loadProviderAccount: vi.fn(),
  loadProviderAccounts: vi.fn(),
}));
vi.mock("./api", () => api);
vi.mock("vue-i18n", () => ({ useI18n: () => ({ t: (key: string) => key }) }));
vi.mock("vue-router", () => ({ useRoute: () => ({ fullPath: "/agent-one" }) }));
import ProviderAccountSelector from "./ProviderAccountSelector.vue";

const context: ProviderAccountUsageContext = {
  purpose: "CONFIGURE",
  agentRef: "agent-one",
  runtimeProfileRef: "profile-one",
  providerDefinitionKey: "openai-codex",
  model: "model-one",
};
function account(selectedContext = context): ProviderAccount {
  return {
    ref: "account-one",
    version: 1,
    name: "Account",
    definitionKey: "openai-codex",
    enabled: true,
    ready: true,
    maximumConcurrentExecutions: 10,
    state: "AUTHORIZED",
    externalAccountMasked: "",
    nextActions: [],
    createdAt: "2026-09-05T00:00:00Z",
    updatedAt: "2026-09-05T00:00:00Z",
    usage: providerUsageFixture(selectedContext),
  };
}
async function setup() {
  const props = reactive({
    modelValue: [] as { accountRef: string; weight: number }[],
    definitionKey: "openai-codex",
    policyMode: "FIXED",
    usageContext: { ...context },
    disabled: false,
  });
  const state = (await captureSetupState(
    ProviderAccountSelector,
    undefined,
    props,
  )) as unknown as {
    resolved: Ref<Record<string, ProviderAccount>>;
    selectionEligible: Ref<boolean>;
    submissionAllowed: Ref<boolean>;
    freshness: Ref<number>;
    loadAccounts(
      request: AsyncEntityLoadRequest,
    ): Promise<{ items: unknown[] }>;
  };
  return { props, state };
}
beforeEach(() => vi.clearAllMocks());
describe("контекстный account selector", () => {
  it("не публикует позднюю страницу после переключения профиля того же провайдера", async () => {
    const { props, state } = await setup();
    let finish!: (page: ProviderAccountPage) => void;
    api.loadProviderAccounts.mockImplementation(
      () =>
        new Promise<ProviderAccountPage>((resolve) => {
          finish = resolve;
        }),
    );
    const pending = state.loadAccounts({
      query: "",
      cursor: undefined,
      signal: new AbortController().signal,
    });
    props.usageContext = { ...context, runtimeProfileRef: "profile-two" };
    finish({ items: [account()], nextPageToken: "", nextActions: [] });
    expect((await pending).items).toEqual([]);
    expect(state.resolved.value).toEqual({});
    expect(state.submissionAllowed.value).toBe(false);
  });
  it("отдельно разрешает выбор до модели и submit при занятой capacity", async () => {
    const { props, state } = await setup();
    props.modelValue = [{ accountRef: "account-one", weight: 1 }];
    props.usageContext = { ...context, model: undefined };
    state.resolved.value = { "account-one": account(props.usageContext) };
    expect(state.selectionEligible.value).toBe(true);
    expect(state.submissionAllowed.value).toBe(false);
    props.usageContext = { ...context };
    state.resolved.value = { "account-one": account() };
    expect(state.submissionAllowed.value).toBe(true);
    state.freshness.value = Date.parse("2100-01-01T00:00:00Z");
    expect(state.submissionAllowed.value).toBe(false);
  });
});

function mountSelection(initialRef: string | null = "account-one") {
  const props = reactive({
    modelValue: initialRef ? [{ accountRef: initialRef, weight: 1 }] : [],
    definitionKey: "openai-codex",
    policyMode: "FIXED",
    usageContext: { ...context },
    disabled: false,
  });
  const submission = vi.fn<(allowed: boolean) => void>();
  const selection = vi.fn();
  let state!: {
    resolved: Ref<Record<string, ProviderAccount>>;
    submissionAllowed: Ref<boolean>;
    choiceMessage: Ref<string | undefined>;
    loadAccounts(
      request: AsyncEntityLoadRequest,
    ): Promise<{ items: unknown[] }>;
    setOpen(value: boolean): void;
    choose(value: string | null | readonly string[]): Promise<void>;
  };
  const source = ProviderAccountSelector as unknown as {
    setup(value: typeof props, context: SetupContext): typeof state;
  };
  const app = createNoopRenderer().createApp(
    defineComponent({
      emits: [
        "submission-allowed-change",
        "eligibility-state-change",
        "update:modelValue",
      ],
      setup(_props, context) {
        state = source.setup(props, context);
        return () => null;
      },
    }),
    { onSubmissionAllowedChange: submission, "onUpdate:modelValue": selection },
  );
  app.provide(ssrContextKey, {});
  app.mount({});
  return { props, state, submission, selection, unmount: () => app.unmount() };
}

function currentAccount(selectedContext = context): ProviderAccount {
  return {
    ...account(selectedContext),
    usage: providerUsageFixture(selectedContext, {
      observedAt: new Date().toISOString(),
      expiresAt: new Date(Date.now() + 10_000).toISOString(),
    }),
  };
}

describe("выбор записи из открытого списка после истечения проверки", () => {
  async function loadOptions(
    state: ReturnType<typeof mountSelection>["state"],
    items: ProviderAccount[],
  ) {
    api.loadProviderAccounts.mockResolvedValueOnce({
      items,
      nextPageToken: "",
      nextActions: [],
    });
    state.setOpen(true);
    await state.loadAccounts({
      query: "",
      cursor: undefined,
      signal: new AbortController().signal,
    });
  }

  it("перепроверяет точную запись и выбирает только после свежего ответа", async () => {
    vi.useFakeTimers();
    const pending = createDeferred<ProviderAccount>();
    api.loadProviderAccount.mockReturnValueOnce(pending.promise);
    const { state, selection, unmount } = mountSelection(null);
    try {
      await loadOptions(state, [currentAccount()]);
      await vi.advanceTimersByTimeAsync(10_001);
      const choice = state.choose("account-one");
      expect(api.loadProviderAccount).toHaveBeenCalledWith(
        "account-one",
        expect.any(AbortSignal),
        context,
      );
      expect(state.choiceMessage.value).toBe(
        "providerUsage.refreshingSelection",
      );
      expect(selection).not.toHaveBeenCalled();
      pending.resolve(currentAccount());
      await choice;
      expect(selection).toHaveBeenCalledExactlyOnceWith([
        { accountRef: "account-one", weight: 1 },
      ]);
    } finally {
      pending.resolve(currentAccount());
      unmount();
      vi.useRealTimers();
    }
  });

  it("оставляет прежний выбор и показывает причину отказа точного ответа", async () => {
    vi.useFakeTimers();
    const selected = { ...account(), ref: "account-two" };
    api.loadProviderAccount.mockResolvedValueOnce(selected);
    const { props, state, selection, unmount } = mountSelection(selected.ref);
    try {
      await loadOptions(state, [currentAccount()]);
      await vi.advanceTimersByTimeAsync(10_001);
      api.loadProviderAccount.mockResolvedValueOnce({
        ...currentAccount(),
        usage: providerUsageFixture(context, {
          eligibleForSelection: false,
          lifecycle: {
            state: "BLOCKED",
            reason: "ACCOUNT_DISABLED",
            remediation: "ENABLE_ACCOUNT",
          },
        }),
      });
      await state.choose("account-one");
      expect(state.choiceMessage.value).toBe(
        "providerUsage.reasons.ACCOUNT_DISABLED",
      );
      expect(selection).not.toHaveBeenCalled();
      expect(props.modelValue).toEqual([
        { accountRef: selected.ref, weight: 1 },
      ]);
    } finally {
      unmount();
      vi.useRealTimers();
    }
  });

  it.each(["другого выбора", "смены scope"])(
    "игнорирует позднее подтверждение после %s",
    async (reason) => {
      vi.useFakeTimers();
      const pending = createDeferred<ProviderAccount>();
      api.loadProviderAccount.mockReturnValueOnce(pending.promise);
      const { props, state, selection, unmount } = mountSelection(null);
      try {
        await loadOptions(state, [
          currentAccount(),
          { ...account(), ref: "account-two" },
        ]);
        await vi.advanceTimersByTimeAsync(10_001);
        const first = state.choose("account-one");
        const signal = api.loadProviderAccount.mock
          .calls[0]?.[1] as AbortSignal;
        if (reason === "другого выбора") await state.choose("account-two");
        else
          props.usageContext = { ...context, runtimeProfileRef: "profile-two" };
        expect(signal.aborted).toBe(true);
        pending.resolve(currentAccount());
        await first;
        if (reason === "другого выбора")
          expect(selection).toHaveBeenCalledExactlyOnceWith([
            { accountRef: "account-two", weight: 1 },
          ]);
        else expect(selection).not.toHaveBeenCalled();
      } finally {
        pending.resolve(currentAccount());
        unmount();
        vi.useRealTimers();
      }
    },
  );
});

describe("фоновое продление проверки учётной записи", () => {
  it("сохраняет допуск до исходного срока и закрывает его, если чтение задержалось", async () => {
    vi.useFakeTimers();
    const pending = createDeferred<ProviderAccount>();
    api.loadProviderAccount
      .mockResolvedValueOnce(currentAccount())
      .mockReturnValueOnce(pending.promise);
    const { state, submission, unmount } = mountSelection();
    try {
      await vi.advanceTimersByTimeAsync(0);
      expect(state.submissionAllowed.value).toBe(true);
      submission.mockClear();

      await vi.advanceTimersByTimeAsync(8_000);
      expect(api.loadProviderAccount).toHaveBeenCalledTimes(2);
      expect(state.submissionAllowed.value).toBe(true);
      expect(submission).not.toHaveBeenCalled();

      await vi.advanceTimersByTimeAsync(2_000);
      expect(state.submissionAllowed.value).toBe(false);
      expect(submission).toHaveBeenLastCalledWith(false);

      pending.resolve(currentAccount());
      await vi.advanceTimersByTimeAsync(0);
      expect(state.submissionAllowed.value).toBe(true);
      expect(submission).toHaveBeenLastCalledWith(true);
    } finally {
      unmount();
      vi.useRealTimers();
    }
  });

  it("закрывает допуск и удаляет прежние данные после авторитетного отказа", async () => {
    vi.useFakeTimers();
    api.loadProviderAccount
      .mockResolvedValueOnce(currentAccount())
      .mockRejectedValueOnce(
        new AppProblem({
          kind: "forbidden",
          code: "FORBIDDEN",
          status: 403,
          retryable: false,
        }),
      );
    const { state, unmount } = mountSelection();
    try {
      await vi.advanceTimersByTimeAsync(0);
      expect(state.submissionAllowed.value).toBe(true);
      await vi.advanceTimersByTimeAsync(8_000);
      expect(state.submissionAllowed.value).toBe(false);
      expect(state.resolved.value).toEqual({});
    } finally {
      unmount();
      vi.useRealTimers();
    }
  });

  it("отменяет продление при смене контекста и игнорирует поздний ответ", async () => {
    vi.useFakeTimers();
    const previous = createDeferred<ProviderAccount>();
    const latest = createDeferred<ProviderAccount>();
    api.loadProviderAccount
      .mockResolvedValueOnce(currentAccount())
      .mockReturnValueOnce(previous.promise)
      .mockReturnValueOnce(latest.promise);
    const { props, state, unmount } = mountSelection();
    try {
      await vi.advanceTimersByTimeAsync(8_000);
      expect(state.submissionAllowed.value).toBe(true);
      const previousSignal = api.loadProviderAccount.mock
        .calls[1]?.[1] as AbortSignal;
      expect(previousSignal.aborted).toBe(false);

      props.usageContext = { ...context, model: "model-two" };
      await vi.advanceTimersByTimeAsync(0);
      expect(previousSignal.aborted).toBe(true);
      expect(state.submissionAllowed.value).toBe(false);
      previous.resolve(currentAccount());
      await vi.advanceTimersByTimeAsync(0);
      expect(state.submissionAllowed.value).toBe(false);
      expect(state.resolved.value).toEqual({});

      latest.resolve(currentAccount(props.usageContext));
      await vi.advanceTimersByTimeAsync(0);
      expect(state.submissionAllowed.value).toBe(true);
    } finally {
      unmount();
      vi.useRealTimers();
    }
  });
});
