import { createPinia, setActivePinia } from "pinia";
import {
  defineComponent,
  ssrContextKey,
  nextTick,
  type Ref,
  type SetupContext,
} from "vue";
import { createI18n } from "vue-i18n";
import { launchImageMessages } from "./launch-image-messages";
import { afterEach, expect, it, vi } from "vitest";
import { usePlatformStore } from "@/features/platform/store";
import { useRealtimeStore } from "@/features/realtime/store";
import type {
  AgentRuntimeConfigurationView,
  RoleImageRecipe,
  RunAttachmentEligibility,
} from "@/shared/api/generated/openapi/types.gen";
import { createNoopRenderer } from "@/test-utils/create-noop-renderer";
import { createDeferred } from "@/test-utils/create-deferred";
import { launchImageHint, projectAgentImage } from "./launch-image";
import LaunchImageNotice from "./components/LaunchImageNotice.vue";

const readRuntime = vi.hoisted(() => vi.fn());
vi.mock("@/features/agents/detail/runtime-api", () => ({
  loadAgentRuntime: readRuntime,
}));

const agentRef = "agt_fixture";
const projectRef = "prj_fixture";
const organizationRef = "org_fixture";
const image = {
  recipeRef: "rcp_fixture",
  recipeGeneration: 3,
  artifactRef: "art_fixture",
};
const view = {
  configuration: { agentRef },
  environmentBinding: {
    agentRef,
    environmentRef: "env_fixture",
    versionRef: "env_version",
  },
  environment: {
    ref: "env_fixture",
    state: "ACTIVE",
    scopeKind: "PROJECT",
    organizationRef,
    projectRef,
    currentVersion: { ref: "env_version", image },
  },
} as AgentRuntimeConfigurationView;

it("различает проверку окружения, смену процесса и недоступность файлов", () => {
  const available = {
    eligible: true,
    reason: "AVAILABLE",
    targetType: "WORKFLOW",
    workflowVersionRef: "ver_a",
  } as RunAttachmentEligibility;
  expect(launchImageHint(available, "ver_a")).toBe("checked");
  expect(launchImageHint(available, "ver_b")).toBe("revision");
  expect(
    launchImageHint(
      { ...available, eligible: false, reason: "RUNTIME_NOT_READY" },
      "ver_a",
    ),
  ).toBe("blocked");
  expect(
    launchImageHint(
      { ...available, eligible: false, reason: "AGENT_CAPABILITY_REQUIRED" },
      "ver_a",
    ),
  ).toBe("files");
  expect(launchImageHint()).toBe("unknown");
});

it("не переносит рецепт между сотрудниками, организациями, проектами или версиями окружения", () => {
  expect(
    projectAgentImage(view, agentRef, projectRef, organizationRef),
  ).toEqual(image);
  expect(
    projectAgentImage(view, "agt_other", projectRef, organizationRef),
  ).toBeUndefined();
  expect(
    projectAgentImage(view, agentRef, "prj_other", organizationRef),
  ).toBeUndefined();
  expect(
    projectAgentImage(view, agentRef, projectRef, "org_other"),
  ).toBeUndefined();
  expect(
    projectAgentImage(
      {
        ...view,
        environmentBinding: {
          ...view.environmentBinding,
          versionRef: "env_old",
        },
      },
      agentRef,
      projectRef,
      organizationRef,
    ),
  ).toBeUndefined();
});

afterEach(() => vi.unstubAllGlobals());

it.each(["open", "restricted", "no-edit", "revoked"] as const)(
  "ограничивает доступ к рецепту и чтение окружения при %s",
  async (mode) => {
    vi.stubGlobal("window", new EventTarget());
    const pinia = createPinia();
    setActivePinia(pinia);
    const platform = usePlatformStore();
    platform.bootstrap = { organizationRef } as NonNullable<
      typeof platform.bootstrap
    >;
    useRealtimeStore().platformState.state = "live";
    platform.markRealtimeSnapshot("ROLE_IMAGE_RECIPE", projectRef);
    const recipe = {
      scopeKind: "PROJECT",
      organizationRef,
      projectRef,
      ref: image.recipeRef,
      nextActions: mode === "restricted" ? [] : ["OPEN"],
    } as RoleImageRecipe;
    platform.roleImageRecipes[image.recipeRef] = recipe;
    const response = createDeferred<AgentRuntimeConfigurationView>();
    readRuntime.mockReset().mockReturnValue(response.promise);
    const props = {
      projectRef,
      agent: {
        ref: agentRef,
        projectRef,
        nextActions: mode === "no-edit" ? ["LAUNCH"] : ["EDIT"],
      },
      eligibility: {
        projectRef,
        targetType: "AGENT",
        targetRef: agentRef,
        reason: "RUNTIME_NOT_READY",
      },
      checking: false,
      reason: "review",
    };
    interface State {
      recipeLink: Ref<unknown>;
      recipes: Ref<RoleImageRecipe[]>;
    }
    let state!: State;
    const component = LaunchImageNotice as unknown as {
      setup(input: object, ctx: SetupContext): State;
    };
    const app = createNoopRenderer().createApp(
      defineComponent({
        setup(_, ctx) {
          state = component.setup(props, ctx);
          return () => null;
        },
      }),
    );
    app.provide(ssrContextKey, { modules: new Set<string>() });
    app
      .use(pinia)
      .use(
        createI18n({
          legacy: false,
          locale: "ru",
          messages: { ru: { launchImage: launchImageMessages.ru } },
        }),
      );
    app.mount({});
    try {
      expect(readRuntime).toHaveBeenCalledTimes(
        mode === "restricted" || mode === "no-edit" ? 0 : 1,
      );
      if (mode === "revoked") {
        Reflect.deleteProperty(platform.roleImageRecipes, image.recipeRef);
        await nextTick();
        expect((readRuntime.mock.calls[0]?.[1] as AbortSignal).aborted).toBe(
          true,
        );
      }
      response.resolve(view);
      await nextTick();
      if (mode === "open")
        expect(state.recipeLink.value).toMatchObject({
          name: "role-image",
          params: { projectRef, recipeRef: image.recipeRef },
        });
      else expect(state.recipeLink.value).toBeUndefined();
      expect(state.recipes.value.length).toBe(
        mode === "revoked" || mode === "restricted" ? 0 : 1,
      );
    } finally {
      app.unmount();
    }
  },
);
