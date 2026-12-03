<script setup lang="ts">
import { CircleCheck, CircleX, Info, TriangleAlert } from "@lucide/vue";
import { computed } from "vue";
import { useI18n } from "vue-i18n";

type StatusBadgeTone = "success" | "danger" | "warning" | "accent" | "neutral";

const props = defineProps<{
  state: string;
  label?: string;
  tone?: StatusBadgeTone;
  variant?: "badge" | "message";
}>();
const translator = useI18n();
const label = computed(() => {
  if (props.label) return props.label;
  return translator.te(`states.${props.state}`)
    ? translator.t(`states.${props.state}`)
    : translator.t("common.unknownStatus");
});
const tone = computed(() => {
  if (props.tone) return props.tone;
  if (["PUBLISHED", "APPLIED"].includes(props.state)) return "accent";
  if (
    [
      "READY",
      "ACTIVE",
      "SUCCEEDED",
      "PUBLISHED",
      "CONNECTED",
      "AUTHORIZED",
      "CLEAN",
      "APPROVED",
      "ACCEPTED",
      "PROMOTED",
      "OUTCOME_SUCCEEDED",
    ].includes(props.state)
  )
    return "success";
  if (
    [
      "FAILED",
      "REJECTED",
      "REVOKED",
      "QUARANTINED",
      "EXPIRED",
      "OUTCOME_FAILED",
    ].includes(props.state)
  )
    return "danger";
  if (
    [
      "WAITING",
      "WAITING_HUMAN",
      "OPEN",
      "NEEDS_ATTENTION",
      "NOT_SCANNED",
      "CANCELLING",
      "RECOVERING",
      "PROMOTING",
      "DEGRADED",
      "STALE",
      "OUTCOME_NEEDS_ATTENTION",
    ].includes(props.state)
  )
    return "warning";
  if (props.state === "OUTCOME_CANCELLED") return "neutral";
  return "neutral";
});
const messageIcon = computed(
  () =>
    ({
      success: CircleCheck,
      danger: CircleX,
      warning: TriangleAlert,
      accent: Info,
      neutral: Info,
    })[tone.value],
);
const compactStatusLength = 28;
const message = computed(() =>
  props.variant
    ? props.variant === "message"
    : Array.from(label.value).length > compactStatusLength,
);
</script>

<template>
  <span
    class="status-badge"
    :class="[`status-badge--${tone}`, { 'status-badge--message': message }]"
    :data-state="state"
  >
    <component
      :is="messageIcon"
      v-if="message"
      class="status-badge__icon"
      :size="16"
      aria-hidden="true"
    />
    <span v-else class="status-badge__dot" aria-hidden="true" />
    <span class="status-badge__label">{{ label }}</span>
  </span>
</template>
