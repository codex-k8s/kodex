<script setup lang="ts">
import { computed, shallowRef, watch } from "vue";
import { RouterLink } from "vue-router";
import { loadRoleImageDetail } from "@/features/role-images/api";
import { requestSignal } from "@/shared/api/client";
import {
  environmentImageEditorLink,
  validEnvironmentImagePin,
  type EnvironmentImageEditorRecipe,
  type EnvironmentImagePin,
} from "./environment-image-editor-link";
import {
  runtimeResourceScopeKey,
  type RuntimeResourceScope,
} from "./resource-scope";

const props = defineProps<{
  resourceScope: RuntimeResourceScope;
  image: EnvironmentImagePin;
  pinned: boolean;
  recipe?: EnvironmentImageEditorRecipe;
}>();
const fallbackRecipe = shallowRef<EnvironmentImageEditorRecipe>();
const recipe = computed(() => props.recipe ?? fallbackRecipe.value);
const scopeKey = computed(() => runtimeResourceScopeKey(props.resourceScope));
const recipeRef = computed(() =>
  validEnvironmentImagePin(props.image) ? props.image.recipeRef : undefined,
);
const link = computed(() =>
  recipe.value
    ? environmentImageEditorLink(
        props.resourceScope,
        props.image,
        recipe.value,
        props.pinned,
      )
    : undefined,
);

watch(
  [scopeKey, recipeRef, () => props.recipe],
  async ([, recipeRef, observed], _previous, onCleanup) => {
    fallbackRecipe.value = undefined;
    if (!recipeRef || observed) return;
    const scope = props.resourceScope;
    const controller = new AbortController();
    onCleanup(() => controller.abort());
    try {
      const { recipe: current } = await loadRoleImageDetail(
        scope.kind === "PROJECT" ? scope.projectRef : scope,
        recipeRef,
        requestSignal(controller.signal),
      );
      if (!controller.signal.aborted) fallbackRecipe.value = current;
    } catch {
      // Доступность редактора независима от закреплённого образа и состава программ.
    }
  },
  { immediate: true },
);
</script>

<template>
  <RouterLink v-if="link" class="button image-editor-link" :to="link.to">
    {{ $t(link.label) }}
  </RouterLink>
</template>

<style scoped>
.image-editor-link {
  justify-self: start;
  width: fit-content;
  margin-top: 6px;
}
</style>
