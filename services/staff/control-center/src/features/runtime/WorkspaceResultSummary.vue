<script setup lang="ts">
import { computed } from "vue";
import { useI18n } from "vue-i18n";
import type { RuntimeWorkspaceLimits } from "@/shared/api/generated/openapi/types.gen";
import { publicationFields } from "./environment-form";
import { isByteQuota, quotaBytes, quotaWarnings } from "./workspace-quotas";

const props = defineProps<{ limits?: RuntimeWorkspaceLimits }>();
const { locale, t } = useI18n();
const configured = computed(() =>
  publicationFields.some((key) => props.limits?.[key] !== undefined),
);
function display(key: (typeof publicationFields)[number]) {
  const value = props.limits?.[key];
  if (value === undefined)
    return t(
      key === "resultExtensions"
        ? "runtime.resultLimits.anyFormat"
        : "runtime.resultLimits.optional",
    );
  if (typeof value === "number")
    return isByteQuota(key)
      ? quotaBytes(value, locale.value)
      : new Intl.NumberFormat(locale.value).format(value);
  return value;
}
</script>
<template>
  <div class="workspace-results">
    <dl v-if="configured">
      <div v-for="key in publicationFields" :key="key">
        <dt>{{ t("runtime.resultLimits." + key) }}</dt>
        <dd>{{ display(key) }}</dd>
      </div>
    </dl>
    <p v-else>{{ t("runtime.resultLimits.none") }}</p>
    <small v-for="warning in quotaWarnings(limits)" :key="warning">{{
      t("runtime.resultLimits." + warning)
    }}</small>
    <small>{{ t("runtime.resultLimits.transport") }}</small>
  </div>
</template>
<style scoped>
.workspace-results,
dl {
  display: grid;
  min-width: 0;
  gap: 6px;
}
p,
dl,
dd {
  margin: 0;
}
dl > div {
  display: flex;
  flex-wrap: wrap;
  gap: 4px 10px;
  justify-content: space-between;
}
dd {
  overflow-wrap: anywhere;
}
small,
dt {
  color: var(--text-secondary);
}
</style>
