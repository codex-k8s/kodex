<script setup lang="ts">
import { computed, onBeforeUnmount, ref } from "vue";
import { useI18n } from "vue-i18n";
import {
  approvalSettingsIdentity,
  saveOperationApprovals,
} from "@/features/integrations/operation-approval";
import type { IntegrationConnection } from "@/shared/api/generated/openapi/types.gen";
import { idempotencyKey } from "@/shared/api/mutation";
import { asProblem, type AppProblem } from "@/shared/api/problem";
import ModalDialog from "@/shared/ui/ModalDialog.vue";
import ProblemNotice from "@/shared/ui/ProblemNotice.vue";
import IntegrationOperationApprovalFields from "./IntegrationOperationApprovalFields.vue";

const props = defineProps<{
  connection: IntegrationConnection;
  observedVersion?: number;
}>();
const emit = defineEmits<{
  close: [];
  saved: [connection: IntegrationConnection];
}>();
const { t } = useI18n();
const current = props.connection;
const initial = current.approvalMinimumPolicies ?? [];
const draft = ref([...initial]);
const busy = ref(false);
const problem = ref<AppProblem>();
const pending = ref<{ fingerprint: string; key: string }>();
const controller = new AbortController();
const updated = computed(
  () =>
    props.connection.ref !== current.ref ||
    props.connection.version !== current.version ||
    props.connection.definitionDigest !== current.definitionDigest ||
    (props.observedVersion ?? 0) > current.version ||
    problem.value?.code === "VERSION_OR_STATE_CONFLICT",
);
const changed = computed(
  () =>
    approvalSettingsIdentity(draft.value) !== approvalSettingsIdentity(initial),
);
const scopeKind =
  typeof current.publicConfiguration.scope_kind === "string"
    ? current.publicConfiguration.scope_kind
    : undefined;

async function submit(): Promise<void> {
  if (!changed.value || updated.value || busy.value) return;
  const policies = [...draft.value];
  const fingerprint = approvalSettingsIdentity(policies);
  const key =
    pending.value?.fingerprint === fingerprint
      ? pending.value.key
      : idempotencyKey();
  pending.value = { fingerprint, key };
  busy.value = true;
  problem.value = undefined;
  try {
    const saved = await saveOperationApprovals(
      current,
      policies,
      key,
      controller.signal,
    );
    if (!controller.signal.aborted) emit("saved", saved);
  } catch (error) {
    if (!controller.signal.aborted) problem.value = asProblem(error);
  } finally {
    busy.value = false;
  }
}

onBeforeUnmount(() => controller.abort());
</script>

<template>
  <ModalDialog
    :title="t('integrations.operationApprovalsTitle', { name: current.name })"
    :busy="busy"
    size="lg"
    @close="emit('close')"
  >
    <p
      v-if="problem?.code === 'STATE_CONFLICT'"
      class="notice notice--warning"
      role="alert"
    >
      {{ t("integrations.operationApprovalsConflict") }}
    </p>
    <ProblemNotice v-else-if="problem && !updated" :problem="problem" compact />
    <p v-if="updated" role="status" class="muted">
      {{ t("integrations.operationApprovalsUpdated") }}
    </p>
    <IntegrationOperationApprovalFields
      v-model="draft"
      :capabilities="current.capabilities"
      :definition-key="current.definitionKey"
      :scope-kind="scopeKind"
      :disabled="busy || updated"
      initial-focus
    />
    <template #actions>
      <button
        class="button"
        type="button"
        :disabled="busy"
        @click="emit('close')"
      >
        {{ t("common.cancel") }}
      </button>
      <button
        class="button button--primary"
        type="button"
        :disabled="busy || updated || !changed"
        @click="submit"
      >
        {{ t("common.save") }}
      </button>
    </template>
  </ModalDialog>
</template>
