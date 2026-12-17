<script setup lang="ts">
import { computed, shallowRef, watch } from "vue";
import { useI18n } from "vue-i18n";
import { loadAgentRuntime } from "@/features/agents/detail/runtime-api";
import { usePlatformStore } from "@/features/platform/store";
import { useRealtimeStore } from "@/features/realtime/store";
import {
  environmentImageEditorLink,
  type EnvironmentImagePin,
} from "@/features/runtime/environment-image-editor-link";
import type {
  Agent,
  RunAttachmentEligibility,
} from "@/shared/api/generated/openapi/types.gen";
import { launchImageHint, projectAgentImage } from "../launch-image";
import { launchImageMessages } from "../launch-image-messages";

const props = defineProps<{
  reason: "pending" | "review";
  projectRef: string;
  agent?: Agent;
  workflowRevision?: string;
  eligibility?: RunAttachmentEligibility;
  checking: boolean;
  correlationId?: string;
}>();
defineEmits<{ refresh: [] }>();
const { t } = useI18n({ useScope: "local", messages: launchImageMessages });
const platform = usePlatformStore();
const realtime = useRealtimeStore();
const live = computed(() => realtime.platformState.state === "live");
const hint = computed(() => {
  if (!live.value) return "unknown";
  if (props.checking) return "checking";
  return launchImageHint(props.eligibility, props.workflowRevision);
});

const recipes = computed(() => {
  const org = platform.bootstrap?.organizationRef;
  if (
    !org ||
    !live.value ||
    props.eligibility?.projectRef !== props.projectRef ||
    !platform.realtimeSnapshot("ROLE_IMAGE_RECIPE", props.projectRef)
  )
    return [];
  return Object.values(platform.roleImageRecipes).filter(
    (recipe) =>
      recipe.scopeKind === "PROJECT" &&
      recipe.projectRef === props.projectRef &&
      recipe.organizationRef === org &&
      recipe.nextActions.includes("OPEN"),
  );
});
const pin = shallowRef<EnvironmentImagePin>();
watch(
  () => {
    const { agent, eligibility, projectRef } = props;
    const organizationRef = platform.bootstrap?.organizationRef;
    if (
      !organizationRef ||
      !recipes.value.length ||
      eligibility?.targetType !== "AGENT" ||
      eligibility.reason === "TARGET_UNAVAILABLE" ||
      !agent ||
      agent.ref !== eligibility.targetRef ||
      agent.projectRef !== projectRef ||
      !agent.nextActions.includes("EDIT")
    )
      return;
    return { agentRef: agent.ref, projectRef, organizationRef };
  },
  async (scope, _, onCleanup) => {
    pin.value = undefined;
    if (!scope) return;
    const controller = new AbortController();
    onCleanup(() => controller.abort());
    try {
      const view = await loadAgentRuntime(scope.agentRef, controller.signal);
      if (!controller.signal.aborted)
        pin.value = projectAgentImage(
          view,
          scope.agentRef,
          scope.projectRef,
          scope.organizationRef,
        );
    } catch {
      // При отказе в доступе к окружению остаётся только разрешённый каталог.
    }
  },
  { immediate: true },
);
const recipeLink = computed(() => {
  const image = pin.value;
  const recipe = recipes.value.find((item) => item.ref === image?.recipeRef);
  if (!image || !recipe) return;
  return environmentImageEditorLink(
    { kind: "PROJECT", projectRef: props.projectRef },
    image,
    recipe,
    true,
  )?.to;
});
</script>

<template>
  <section class="panel stack">
    <strong>{{ t(reason) }}</strong>
    <p role="status">{{ t(hint) }}</p>
    <p v-if="hint === 'blocked' || hint === 'unknown'">{{ t("action") }}</p>
    <p>{{ t("draft") }}</p>
    <div class="actions">
      <button
        class="button button--secondary"
        type="button"
        :disabled="checking || !live"
        @click="$emit('refresh')"
      >
        {{ t("refresh") }}
      </button>
      <RouterLink
        v-if="recipes.length"
        :to="recipeLink ?? { name: 'role-images', params: { projectRef } }"
        target="_blank"
        rel="noopener noreferrer"
      >
        {{ t(recipeLink ? "recipe" : "catalog") }}
      </RouterLink>
    </div>
    <small v-if="correlationId">{{ correlationId }}</small>
  </section>
</template>
