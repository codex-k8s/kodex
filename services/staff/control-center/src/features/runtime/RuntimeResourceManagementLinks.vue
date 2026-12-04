<script setup lang="ts">
import { Container, KeyRound, Plus, ServerCog } from "@lucide/vue";
import { computed } from "vue";
import { useRoute } from "vue-router";
import {
  runtimeResourceCatalogPath,
  type RuntimeResourceScope,
} from "./resource-scope";

const props = defineProps<{
  resourceScope: RuntimeResourceScope;
  returnTo?: string;
  beforeNavigate?: () => Promise<boolean>;
}>();
const route = useRoute();
const links = computed(() => {
  const imagePath = runtimeResourceCatalogPath(
    props.resourceScope,
    "role-images",
  );
  const secretPath = runtimeResourceCatalogPath(props.resourceScope, "secrets");
  const items = [
    { path: imagePath, label: "assistant.resources.images", icon: Container },
    {
      path: `${imagePath}/new`,
      label: "assistant.resources.createImage",
      icon: Plus,
    },
    { path: secretPath, label: "assistant.resources.secrets", icon: KeyRound },
  ];
  if (
    props.resourceScope.kind === "ORGANIZATION" &&
    route.name !== "system-assistant-environment"
  ) {
    items.push({
      path: "/organization/assistant/environment",
      label: "assistant.resources.environment",
      icon: ServerCog,
    });
  }
  return items;
});
const query = computed(() =>
  props.returnTo ? { returnTo: props.returnTo } : {},
);
let leaving = false;

async function follow(
  event: MouseEvent,
  navigate: (event?: MouseEvent) => Promise<unknown>,
): Promise<void> {
  const beforeNavigate = props.beforeNavigate;
  if (
    !beforeNavigate ||
    event.defaultPrevented ||
    event.button !== 0 ||
    event.altKey ||
    event.ctrlKey ||
    event.metaKey ||
    event.shiftKey
  ) {
    await navigate(event);
    return;
  }
  event.preventDefault();
  if (leaving) return;
  leaving = true;
  try {
    if (await beforeNavigate()) await navigate();
  } finally {
    leaving = false;
  }
}
</script>

<template>
  <nav
    class="runtime-resource-links"
    :aria-label="$t('assistant.resources.title')"
  >
    <RouterLink
      v-for="item in links"
      :key="item.path"
      v-slot="{ href, navigate, isExactActive }"
      :to="{ path: item.path, query }"
      custom
    >
      <a
        class="button"
        :href="href"
        :aria-current="isExactActive ? 'page' : undefined"
        @click="follow($event, navigate)"
      >
        <component :is="item.icon" :size="16" aria-hidden="true" />
        {{ $t(item.label) }}
      </a>
    </RouterLink>
  </nav>
</template>

<style scoped>
.runtime-resource-links {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  min-width: 0;
}
.runtime-resource-links .button {
  min-height: 32px;
  height: 32px;
  gap: 6px;
}
</style>
