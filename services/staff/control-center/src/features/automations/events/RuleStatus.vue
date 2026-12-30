<script setup lang="ts">
import { computed } from "vue";
import { useI18n } from "vue-i18n";
import StatusBadge from "@/shared/ui/StatusBadge.vue";
import { eventRuleMessages } from "./messages";
const props = defineProps<{ state: string }>();
const { t } = useI18n();
const text = computed(() =>
  Object.hasOwn(eventRuleMessages.ru.status, props.state)
    ? t("eventRules.status." + props.state)
    : t("common.unknownStatus"),
);
const tone = computed(() =>
  ["UNKNOWN", "RETRY_WAIT", "RATE_LIMITED", "PENDING"].includes(props.state)
    ? ("warning" as const)
    : undefined,
);
</script>
<template><StatusBadge :state="state" :label="text" :tone="tone" /></template>
