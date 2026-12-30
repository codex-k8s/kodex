import { defineComponent, ref, type Ref, type SetupContext } from "vue";
import { createPinia } from "pinia";
import {
  routeLocationKey,
  type RouteLocationNormalizedLoaded,
} from "vue-router";
import { assert, beforeEach, describe, expect, it, vi } from "vitest";
import { captureSetupState } from "@/test-utils/setup-harness";
import type {
  AgentRuntimeConfigurationView,
  ProviderAccountCandidateInput,
} from "@/shared/api/generated/openapi/types.gen";
import {
  overlaySchemaFixture,
  catalogStatusFixture,
} from "@/test-utils/runtime-catalog-fixture";
import type { RuntimeForm } from "./runtime-input";
import type { ModelSelection } from "@/features/providers/model-catalog";
const api = vi.hoisted(() => ({
  loadAgentRuntime: vi.fn(),
  loadRuntimeCatalog: vi.fn(),
  saveAgentRuntime: vi.fn(),
  saveOverlayDraft: vi.fn(),
  changeOverlay: vi.fn(),
}));
vi.mock("./runtime-api", () => api);
vi.mock("@/shared/ui/unsaved-changes", () => ({ useUnsavedChanges: vi.fn() }));
vi.mock("vue-i18n", () => ({
  useI18n: () => ({ locale: ref("ru"), t: (key: string) => key }),
}));
import AgentRuntimePanel from "./AgentRuntimePanel.vue";

function runtimeView(
  model = "model-one",
  content = "original",
): AgentRuntimeConfigurationView {
  return {
    agentVersion: 3,
    overlaySchema: overlaySchemaFixture,
    configuration: {
      runtimeProfileRef: "profile-one",
      model,
      provider: "openai-codex",
      providerPolicy: {
        mode: "FIXED",
        accountCandidates: [{ accountRef: "account-one", weight: 1 }],
      },
    },
    publishedOverlay: { content },
  } as AgentRuntimeConfigurationView;
}
interface State {
  view: Ref<AgentRuntimeConfigurationView | undefined>;
  form: RuntimeForm;
  modelSelection: Ref<ModelSelection | undefined>;
  catalogPinsChanged: Ref<boolean>;
  runtimeDirty: Ref<boolean>;
  extras: Ref<
    {
      candidate?: ProviderAccountCandidateInput;
      form: RuntimeForm;
      mode: "AUTO" | "BOTH" | "MANUAL";
    }[]
  >;
  overlayContent: Ref<string>;
  modelAvailable: Ref<boolean>;
  providerAccountEligibility: Ref<string>;
  providerSubmissionAllowed: Ref<boolean>;
  canEditRuntime: Ref<boolean>;
  busy: Ref<boolean>;
  load(): Promise<void>;
  reset(): void;
  updateOverlay(value: string): void;
  saveRuntime(): Promise<void>;
  saveOverlay(): Promise<void>;
  changeOverlay(action: "VALIDATE" | "PUBLISH"): Promise<void>;
}
async function panel(): Promise<State> {
  const setup = (
    AgentRuntimePanel as unknown as {
      setup: (
        props: { agentRef: string; canEdit: boolean },
        context: SetupContext,
      ) => Record<string, unknown>;
    }
  ).setup;
  const state = (await captureSetupState(
    defineComponent({
      setup(_props, context) {
        return setup({ agentRef: "agent-one", canEdit: true }, context);
      },
    }),
    (app) => {
      app.use(createPinia());
      app.provide(routeLocationKey, {
        fullPath: "/agent/runtime",
      } as RouteLocationNormalizedLoaded);
    },
  )) as unknown as State;
  await vi.waitFor(() => expect(state.view.value).toBeDefined());
  return state;
}
beforeEach(() => {
  vi.clearAllMocks();
  api.loadAgentRuntime.mockResolvedValue(runtimeView());
  api.loadRuntimeCatalog.mockResolvedValue([]);
});
describe("runtime editor: сохранение независимых черновиков", () => {
  it("сверяет сохранённые модели по настройкам и порядку, без ложного черновика", async () => {
    const current = runtimeView();
    for (const model of ["flash", "fast"]) {
      current.configuration.providerPolicy.accountCandidates.push({
        accountRef: "account-one",
        runtimeProfileRef: "profile-one",
        model,
        weight: 1,
        selectionMode: "BOTH",
        defaultReasoningEffort: "high",
      });
    }
    api.loadAgentRuntime.mockResolvedValue(current);
    const state = await panel();
    expect(state.runtimeDirty.value).toBe(false);
    const routes = state.extras.value;
    routes.reverse();
    expect(state.runtimeDirty.value).toBe(true);
    routes.reverse();
    expect(state.runtimeDirty.value).toBe(false);
    const first = routes[0];
    assert.isDefined(first);
    first.mode = "MANUAL";
    expect(state.runtimeDirty.value).toBe(true);
    first.mode = "BOTH";
    expect(state.runtimeDirty.value).toBe(false);
    first.form.model = "other";
    expect(state.runtimeDirty.value).toBe(true);
    first.form.model = "flash";
    expect(state.runtimeDirty.value).toBe(false);
    first.form.providerAccounts = [{ weight: 1, accountRef: "account-one" }];
    expect(state.runtimeDirty.value).toBe(false);
    first.form.providerAccounts = [{ accountRef: "account-two", weight: 1 }];
    expect(state.runtimeDirty.value).toBe(true);
  });
  it.each(["BOTH", "MANUAL"] as const)(
    "не даёт редактору без роли администратора снять выбор %s",
    async (mode) => {
      const current = runtimeView();
      if (mode === "MANUAL") {
        current.configuration.providerPolicy.accountCandidates.push({
          accountRef: "account-two",
          runtimeProfileRef: "profile-two",
          model: "model-two",
          weight: 1,
          selectionMode: mode,
          defaultReasoningEffort: "high",
        });
      } else {
        current.configuration.providerPolicy.accountCandidates = [
          {
            accountRef: "account-one",
            weight: 1,
            selectionMode: mode,
            defaultReasoningEffort: "high",
          },
        ];
      }
      api.loadAgentRuntime.mockResolvedValue(current);
      const state = await panel();
      expect(state.canEditRuntime.value).toBe(false);
      state.form.providerPolicyMode = "PERSONAL";
      await state.saveRuntime();
      expect(api.saveAgentRuntime).not.toHaveBeenCalled();
      state.updateOverlay("updated");
      expect(state.overlayContent.value).toBe("updated");
    },
  );
  it("требует повторной проверки после изменения схемы перед публикацией", async () => {
    const state = await panel();
    const current = runtimeView();
    current.draftOverlay = {
      ref: "draft-one",
      version: 1,
      revision: 1,
      content: "original",
      state: "VALID",
      digest: "a".repeat(64),
      createdAt: "2026-09-05T00:00:00Z",
      validationMessages: [],
      diagnostics: [],
      schemaRevision: "old-schema",
      schemaDigest: "b".repeat(64),
    };
    state.view.value = current;
    await state.changeOverlay("PUBLISH");
    expect(api.changeOverlay).not.toHaveBeenCalled();
    current.draftOverlay.schemaRevision = current.overlaySchema.revision;
    current.draftOverlay.schemaDigest = current.overlaySchema.digest;
    state.view.value = { ...current };
    api.changeOverlay.mockResolvedValue(runtimeView());
    await state.changeOverlay("PUBLISH");
    expect(api.changeOverlay).toHaveBeenCalledWith("agent-one", "PUBLISH", 3);
  });
  it("сохраняет несохранённый overlay при публикации модели и блокирует ввод во время запроса", async () => {
    const state = await panel();
    state.updateOverlay("unsaved overlay");
    state.form.model = "model-two";
    state.modelAvailable.value = true;
    state.modelSelection.value = {
      model: state.form.model,
      providerDefinitionKey: "openai-codex",
      accounts: [
        {
          accountRef: "account-one",
          providerDefinitionKey: "openai-codex",
          catalogRevision: `mcat_${"a".repeat(64)}`,
          catalogDigest: "a".repeat(64),
          catalogStatus: catalogStatusFixture,
          model: {
            id: state.form.model,
            providerDefinitionKey: "openai-codex",
            available: true,
            eligibleProviderAccountRefs: ["account-one"],
            readinessBlockers: [],
            reasoningEfforts: ["low", "high"],
            defaultReasoningEffort: "high",
          },
        },
      ],
    };
    state.providerAccountEligibility.value = "READY";
    state.providerSubmissionAllowed.value = true;
    api.saveAgentRuntime.mockResolvedValue(runtimeView("model-two"));
    const saving = state.saveRuntime();
    expect(state.busy.value).toBe(true);
    state.updateOverlay("late input");
    await state.saveRuntime();
    expect(api.saveAgentRuntime).toHaveBeenCalledOnce();
    await saving;
    expect(state.overlayContent.value).toBe("unsaved overlay");
    expect(state.form.model).toBe("model-two");
    expect(state.busy.value).toBe(false);
  });
  it.each(["основной", "резервной"])(
    "обновляет каталог %s модели без фиктивной смены настроек",
    async (role) => {
      const extra = role === "резервной";
      const current = runtimeView();
      const oldDigest = "a".repeat(64);
      const freshDigest = "b".repeat(64);
      current.configuration.providerPolicy.accountCandidates = [
        {
          accountRef: "account-one",
          weight: 1,
          catalogRevision: `mcat_${oldDigest}`,
          catalogDigest: oldDigest,
          providerDefinitionKey: "openai-codex",
          defaultReasoningEffort: "high",
        },
      ];
      const alternative = {
        accountRef: "account-two",
        weight: 1,
        model: "model-two",
        runtimeProfileRef: "profile-two",
        providerDefinitionKey: "openai-codex",
        catalogRevision: `mcat_${oldDigest}`,
        catalogDigest: oldDigest,
      };
      if (extra)
        current.configuration.providerPolicy.accountCandidates.push({
          ...alternative,
          defaultReasoningEffort: "high",
        });
      api.loadAgentRuntime.mockResolvedValue(current);
      const state = await panel();
      const primaryDigest = extra ? oldDigest : freshDigest;
      state.modelSelection.value = {
        model: "model-one",
        providerDefinitionKey: "openai-codex",
        accounts: [
          {
            accountRef: "account-one",
            providerDefinitionKey: "openai-codex",
            catalogRevision: `mcat_${primaryDigest}`,
            catalogDigest: primaryDigest,
            catalogStatus: catalogStatusFixture,
            model: {
              id: "model-one",
              providerDefinitionKey: "openai-codex",
              available: true,
              eligibleProviderAccountRefs: ["account-one"],
              readinessBlockers: [],
              reasoningEfforts: ["low", "high"],
              defaultReasoningEffort: "high",
            },
          },
        ],
      };
      state.modelAvailable.value = true;
      state.providerSubmissionAllowed.value = true;
      if (extra) {
        const row = state.extras.value[0];
        assert.isDefined(row);
        row.candidate = alternative;
        expect(state.catalogPinsChanged.value).toBe(false);
        row.candidate = {
          ...alternative,
          catalogRevision: `mcat_${freshDigest}`,
          catalogDigest: freshDigest,
        };
      }
      expect(state.runtimeDirty.value).toBe(false);
      expect(state.catalogPinsChanged.value).toBe(true);
      api.saveAgentRuntime.mockResolvedValue(runtimeView());
      await state.saveRuntime();
      const expected = [
        { accountRef: "account-one", catalogDigest: primaryDigest },
      ];
      if (extra)
        expected.push({
          accountRef: alternative.accountRef,
          catalogDigest: freshDigest,
        });
      expect(api.saveAgentRuntime.mock.calls[0]).toMatchObject([
        "agent-one",
        { providerAccounts: expected },
        3,
      ]);
    },
  );
  it("сохраняет несохранённую модель при сохранении overlay", async () => {
    const state = await panel();
    state.form.model = "unsaved-model";
    state.updateOverlay("saved overlay");
    api.saveOverlayDraft.mockResolvedValue(
      runtimeView("model-one", "saved overlay"),
    );
    await state.saveOverlay();
    expect(state.form.model).toBe("unsaved-model");
    expect(state.overlayContent.value).toBe("saved overlay");
  });
  it("не возвращает прежнего агента после закрытия или смены контекста", async () => {
    const state = await panel();
    let finish!: (value: AgentRuntimeConfigurationView) => void;
    api.saveOverlayDraft.mockReturnValue(
      new Promise<AgentRuntimeConfigurationView>((resolve) => {
        finish = resolve;
      }),
    );
    state.updateOverlay("pending");
    const saving = state.saveOverlay();
    state.reset();
    finish(runtimeView("old", "late"));
    await saving;
    expect(state.view.value).toBeUndefined();
    expect(state.overlayContent.value).toBe("");
    expect(state.busy.value).toBe(false);
  });
});
