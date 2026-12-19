<script setup lang="ts">
import {
  Cpu,
  Clock3,
  Files,
  Globe,
  HardDrive,
  Package,
  Send,
  Terminal,
} from "@lucide/vue";
import { policySections, type PolicySection } from "./environment-sections";

const section = defineModel<PolicySection>({ required: true });
defineProps<{ errors: ReadonlySet<PolicySection> }>();
const icons = {
  workspace: Terminal,
  files: Files,
  packages: Package,
  network: Globe,
  results: Send,
  resources: Cpu,
  timeouts: Clock3,
  volumes: HardDrive,
};
function move(event: KeyboardEvent, index: number) {
  if (event.ctrlKey || event.metaKey || event.altKey || event.shiftKey) return;
  const count = policySections.length;
  const next = (
    {
      ArrowDown: (index + 1) % count,
      ArrowUp: (index + count - 1) % count,
      Home: 0,
      End: count - 1,
    } as Record<string, number>
  )[event.key];
  if (next === undefined) return;
  const target = policySections[next];
  if (!target) return;
  event.preventDefault();
  section.value = target;
  const buttons = (
    event.currentTarget as HTMLElement
  ).parentElement?.querySelectorAll("button");
  buttons?.[next]?.focus();
}
</script>
<template>
  <div class="policy-navigation">
    <div
      role="tablist"
      aria-orientation="vertical"
      :aria-label="$t('runtime.jump.title')"
    >
      <button
        v-for="(key, index) in policySections"
        :key="key"
        role="tab"
        type="button"
        aria-controls="environment-policy-panel"
        :aria-selected="section === key"
        :tabindex="section === key ? 0 : -1"
        @click="section = key"
        @keydown="move($event, index)"
      >
        <component :is="icons[key]" :size="16" aria-hidden="true" />
        {{ $t("runtime.jump." + key) }}
        <span
          v-if="errors.has(key)"
          class="policy-error"
          :title="$t('runtime.jump.error')"
          :aria-label="$t('runtime.jump.error')"
          >!</span
        >
      </button>
    </div>
  </div>
</template>
<style scoped>
.policy-navigation {
  min-width: 0;
}
[role="tablist"] {
  display: grid;
  gap: 4px;
  padding-right: 14px;
  border-right: 1px solid var(--border);
}
button {
  display: flex;
  align-items: center;
  text-align: left;
  gap: 10px;
  border: 0;
  border-radius: 7px;
  min-height: 38px;
  padding: 8px 12px;
  color: var(--text-secondary);
  background: transparent;
  cursor: pointer;
}
button:hover {
  background: var(--surface-subtle);
  color: var(--text);
}
button[aria-selected="true"] {
  background: var(--accent-soft);
  color: var(--accent-strong);
  font-weight: 600;
}
.policy-error {
  color: var(--danger);
  margin-inline-start: auto;
  font-weight: 700;
}
@media (pointer: coarse) {
  button {
    min-height: 44px;
  }
}
@container environment-editor-page (width < 790px) {
  .policy-navigation {
    display: none;
  }
}
</style>
