<script setup lang="ts">
import { computed } from "vue";
import { useI18n } from "vue-i18n";
import type {
  MyEmailMailbox,
  PersonalIntegrationConnection,
} from "@/shared/api/generated/openapi/types.gen";

const props = defineProps<{
  mailbox?: MyEmailMailbox;
  personal?: PersonalIntegrationConnection;
}>();
const emit = defineEmits<{
  open: [connection: PersonalIntegrationConnection];
}>();
const { t } = useI18n();
const status = computed(() => {
  const mailbox = props.mailbox;
  if (mailbox) {
    if (mailbox.available) return t("states.READY");
    if (mailbox.ownership.state === "REVOKED")
      return t("personalEmail.states.REVOKED");
    if (
      mailbox.ownership.ownerEligible ||
      mailbox.ownership.state === "UNCONFIGURED"
    )
      return t("integrationsRedesign.personalSetupNeeded");
    return t("personalEmail.ownerUnavailable");
  }
  return t(
    `personalConnections.states.${props.personal?.credential?.state ?? "NOT_CONFIGURED"}`,
  );
});
</script>

<template>
  <div class="personal-credential">
    <small v-if="mailbox">{{
      t("integrationsRedesign.personalMailbox")
    }}</small>
    <span>{{ status }}</span>
    <RouterLink
      v-if="mailbox"
      class="button"
      :to="{
        name: 'integrations',
        query: {
          ...$route.query,
          connectionRef: mailbox.ownership.connectionRef,
        },
      }"
    >
      {{ t("personalEmail.open") }}
    </RouterLink>
    <button
      v-else-if="personal"
      class="button"
      type="button"
      @click="emit('open', personal)"
    >
      {{ t("integrationsRedesign.personalSettings") }}
    </button>
  </div>
</template>

<style scoped>
.personal-credential {
  display: grid;
  justify-items: start;
  gap: 5px;
}
</style>
