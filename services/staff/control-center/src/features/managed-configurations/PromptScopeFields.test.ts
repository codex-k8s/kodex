import { afterEach, expect, it, vi } from "vitest";
import {
  defineComponent,
  reactive,
  ssrContextKey,
  type Ref,
  type SetupContext,
} from "vue";
import { createI18n } from "vue-i18n";
import { createNoopRenderer } from "@/test-utils/create-noop-renderer";
import type { PromptTemplatePreview } from "@/shared/api/generated/openapi/types.gen";
import type { PromptTarget } from "@/features/agents/detail/prompt-context";
import PromptTargetPreview from "@/features/agents/detail/PromptTargetPreview.vue";
import PromptScopeFields from "./PromptScopeFields.vue";

const getAgent = vi.hoisted(() => vi.fn());
vi.mock("@/shared/api/generated/openapi/sdk.gen", () => ({ getAgent }));
vi.mock("@/shared/api/client", () => ({
  requestSignal: (signal: AbortSignal) => signal,
}));
const disposers: Array<() => void> = [];
afterEach(() => disposers.splice(0).forEach((dispose) => dispose()));
function mount<T>(source: unknown, props: object) {
  const emit = vi.fn();
  const component = source as {
    setup: (props: object, context: SetupContext) => T;
  };
  let state: T | undefined;
  const app = createNoopRenderer().createApp(
    defineComponent({
      setup(_, context) {
        state = component.setup(props, { ...context, emit });
        return () => null;
      },
    }),
  );
  app.use(createI18n({ legacy: false, locale: "ru" }));
  app.provide(ssrContextKey, {});
  app.mount({});
  disposers.push(() => app.unmount());
  if (!state) throw new Error("Missing editor state");
  return { state, emit };
}

it("снимает прежнюю цель и запрещает действия над ней при переходе к этапу процесса", async () => {
  getAgent.mockResolvedValue({
    response: new Response(null),
    data: { ref: "employee", projectRef: "project", version: 3 },
  });
  const props = reactive({
    projectRef: "project",
    modelValue: {
      targetKind: "AGENT",
      targetRef: "employee",
      templateKind: "INSTRUCTIONS",
    },
    template: "{{task_message}}",
    disabled: false,
  });
  const { state, emit } = mount<{
    target: Ref<PromptTarget | undefined>;
    kind: Ref<string>;
  }>(PromptScopeFields, props);
  await vi.waitFor(() =>
    expect(state.target.value?.targetRef).toBe("employee"),
  );
  expect(emit).toHaveBeenLastCalledWith("valid", true);
  state.kind.value = "WORKFLOW_STAGE";
  expect(state.target.value).toBeUndefined();
  expect(emit).toHaveBeenLastCalledWith("valid", false);
  state.kind.value = "AGENT";
  expect(state.target.value?.targetRef).toBe("employee");
  props.projectRef = "other";
  expect(state.target.value).toBeUndefined();
  expect(emit).toHaveBeenLastCalledWith("valid", false);
});

it("при закрытии удаляет полный текст и секции, сохраняя исход предыдущей проверки", () => {
  const { state, emit } = mount<{
    preview: Ref<PromptTemplatePreview | undefined>;
    previewOpen: Ref<boolean>;
    closePreview(): void;
  }>(PromptTargetPreview, {});
  state.preview.value = {
    fullMaterializedPrompt: "example",
    sections: [{ content: "example" }],
  } as PromptTemplatePreview;
  state.previewOpen.value = true;
  state.closePreview();
  expect(state.preview.value).toBeUndefined();
  expect(state.previewOpen.value).toBe(false);
  expect(emit).not.toHaveBeenCalled();
});
