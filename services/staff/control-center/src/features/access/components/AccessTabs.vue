<script setup lang="ts">
import { vSectionTabs } from "@/shared/ui/section-tabs";
import type { AccessSection } from "@/features/access/model";

defineProps<{ active: AccessSection }>();
const emit = defineEmits<{ select: [section: AccessSection] }>();

const sections: AccessSection[] = [
  "participants",
  "groups",
  "roles",
  "bindings",
  "effective",
];
</script>

<template>
  <nav
    v-section-tabs="active"
    class="access-tabs"
    :aria-label="$t('access.sections.label')"
  >
    <button
      v-for="section in sections"
      :key="section"
      class="access-tab"
      :class="{ 'access-tab--active': active === section }"
      type="button"
      :aria-current="active === section ? 'page' : undefined"
      @click="emit('select', section)"
    >
      <span>{{ $t(`access.sections.${section}`) }}</span>
    </button>
  </nav>
</template>

<style scoped>
.access-tabs {
  display: flex;
  align-items: stretch;
  gap: 2px;
  margin-bottom: 18px;
  overflow-x: auto;
  border-bottom: 1px solid var(--border);
  scrollbar-width: thin;
}
.access-tab {
  display: inline-flex;
  flex: 0 0 auto;
  align-items: center;
  gap: 8px;
  min-height: 44px;
  padding: 0 14px;
  border: 0;
  border-bottom: 2px solid transparent;
  color: var(--muted);
  font-weight: 500;
  background: transparent;
  cursor: pointer;
}
.access-tab--active {
  border-bottom-color: var(--accent);
  color: var(--accent-strong);
}
@media (max-width: 720px) {
  .access-tab {
    padding-inline: 10px;
  }
}
</style>
