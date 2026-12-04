<script setup lang="ts">
import { SlidersHorizontal } from "@lucide/vue";
import { useId, watch } from "vue";
import { useI18n } from "vue-i18n";
import {
  credentialPolicySupported,
  useCredentialPolicy,
} from "../credential-policy";
import type {
  IntegrationConnection,
  IntegrationDefinition,
} from "@/shared/api/generated/openapi/types.gen";
import ModalDialog from "@/shared/ui/ModalDialog.vue";
import ProblemNotice from "@/shared/ui/ProblemNotice.vue";

const props = defineProps<{
  connection: IntegrationConnection;
  definition?: IntegrationDefinition;
  blocked?: boolean;
}>();
const emit = defineEmits<{ changed: [] }>();
const { t } = useI18n();
const fieldId = useId();
const formId = useId();
const model = useCredentialPolicy(
  () => props.definition,
  () => emit("changed"),
);
watch(
  [
    () => props.connection.ref,
    () => props.connection.definitionDigest,
    () => props.definition?.digest,
  ],
  () => model.close(),
  { flush: "sync" },
);
watch(
  () => props.connection,
  (value) => model.observe(value),
  { flush: "sync" },
);
const {
  opened,
  connection: current,
  selection,
  busy,
  problem,
  requiresRefresh,
  saved,
  allowed,
} = model;
</script>

<template>
  <button
    v-if="credentialPolicySupported(connection, definition)"
    class="icon-button"
    type="button"
    :disabled="props.blocked || busy"
    :aria-label="t('credentialPolicy.choose')"
    :title="t('credentialPolicy.choose')"
    @click="model.open(connection)"
  >
    <SlidersHorizontal :size="17" aria-hidden="true" />
  </button>
  <ModalDialog
    v-if="opened"
    :title="t('credentialPolicy.title')"
    :busy="busy"
    size="sm"
    @close="model.close()"
  >
    <form
      :id="formId"
      class="credential-policy-form"
      @submit.prevent="model.save()"
    >
      <p class="credential-policy-name">
        {{ current?.name ?? connection.name }}
      </p>
      <p>{{ t("credentialPolicy.description") }}</p>
      <p v-if="!allowed && !busy && !requiresRefresh" role="status">
        {{ t("credentialPolicy.idleRequired") }}
      </p>
      <p v-if="busy" role="status">{{ t("credentialPolicy.loading") }}</p>
      <ProblemNotice v-if="problem" :problem="problem" />
      <p v-if="requiresRefresh && !busy" role="alert">
        {{ t("credentialPolicy.refreshRequired") }}
      </p>
      <p v-if="saved" role="status">{{ t("credentialPolicy.saved") }}</p>
      <label :for="fieldId">{{ t("credentialPolicy.title") }}</label>
      <select
        :id="fieldId"
        v-model="selection"
        :disabled="!allowed || props.blocked"
      >
        <option value="PROJECT_SHARED">
          {{ t("credentialPolicy.modes.PROJECT_SHARED") }}
        </option>
        <option value="INITIATOR_REQUIRED">
          {{ t("credentialPolicy.modes.INITIATOR_REQUIRED") }}
        </option>
      </select>
      <p>
        {{
          t(
            selection === "INITIATOR_REQUIRED"
              ? "credentialPolicy.personalHelp"
              : "credentialPolicy.sharedHelp",
          )
        }}
      </p>
      <RouterLink
        v-if="current?.credentialPolicy === 'INITIATOR_REQUIRED'"
        :to="{ path: '/integrations', query: { connections: 'mine' } }"
        @click="model.close()"
      >
        {{ t("credentialPolicy.myConnections") }}
      </RouterLink>
    </form>
    <template #actions>
      <button
        v-if="requiresRefresh && !busy"
        class="button"
        type="button"
        @click="model.refresh()"
      >
        {{ t("credentialPolicy.retryReadback") }}
      </button>
      <button
        v-else
        class="button"
        type="button"
        :disabled="busy"
        @click="model.close()"
      >
        {{ t("common.cancel") }}
      </button>
      <button
        class="button button--primary"
        type="submit"
        :form="formId"
        :disabled="
          !allowed || props.blocked || selection === current?.credentialPolicy
        "
      >
        {{ t("credentialPolicy.save") }}
      </button>
    </template>
  </ModalDialog>
</template>

<style scoped>
.credential-policy-form {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  gap: 10px;
}
.credential-policy-form p {
  margin: 0;
}
.credential-policy-name {
  font-weight: 600;
}
.credential-policy-form a {
  justify-self: start;
}
</style>
