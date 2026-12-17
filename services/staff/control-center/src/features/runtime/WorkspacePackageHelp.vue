<script setup lang="ts">
import { useI18n } from "vue-i18n";
const { t } = useI18n();
</script>
<template>
  <details class="workspace-package-help">
    <summary>{{ t("runtime.packages.usage") }}</summary>
    <p>{{ t("runtime.packages.limits") }}</p>
    <p>{{ t("runtime.packages.offline") }}</p>
    <p>{{ t("runtime.packages.temporary") }}</p>
  </details>
</template>
<style scoped>
.workspace-package-help {
  margin-top: 6px;
  overflow-wrap: anywhere;
}
.workspace-package-help summary {
  cursor: pointer;
  font-weight: 600;
}
.workspace-package-help p {
  margin: 6px 0;
  color: var(--text-secondary);
}
</style>
