<script setup lang="ts">
import { computed } from "vue";
import { useI18n } from "vue-i18n";
import StatusBadge from "@/shared/ui/StatusBadge.vue";
import type {
  MyEmailMailbox,
  PersonalIntegrationConnection,
} from "@/shared/api/generated/openapi/types.gen";

const props = defineProps<{
  mailbox?: MyEmailMailbox;
  personal?: PersonalIntegrationConnection;
}>();
const { t } = useI18n();
const state = computed(() => {
  const mailbox = props.mailbox;
  if (mailbox) {
    if (mailbox.available) return "READY";
    if (mailbox.ownership.state === "REVOKED") return "REVOKED";
    return "NOT_CONFIGURED";
  }
  return props.personal?.credential?.state ?? "NOT_CONFIGURED";
});
const label = computed(() => {
  if (state.value === "READY") return t("integrations.credentialsReadyShort");
  if (state.value === "NOT_CONFIGURED") {
    const owner = props.mailbox?.ownership;
    return owner && !owner.ownerEligible && owner.state !== "UNCONFIGURED"
      ? t("personalEmail.ownerUnavailable")
      : t("integrations.credentialsMissingShort");
  }
  if (props.mailbox) return t("personalEmail.states.REVOKED");
  return t(`personalConnections.states.${state.value}`);
});
</script>

<template>
  <StatusBadge
    :state="state"
    :label="label"
    :tone="
      state === 'NOT_CONFIGURED' || state === 'CHECK_REQUIRED'
        ? 'warning'
        : state === 'INVALID'
          ? 'danger'
          : undefined
    "
  />
</template>
