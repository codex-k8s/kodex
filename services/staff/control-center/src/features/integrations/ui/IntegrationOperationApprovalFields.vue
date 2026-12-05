<script setup lang="ts">
import { computed, ref, useId } from "vue";
import { useI18n } from "vue-i18n";
import { connectionApprovalText } from "@/features/integrations/connection-field-text";
import { configurableApprovalOperations } from "@/features/integrations/operation-approval";
import type {
  IntegrationCapability,
  IntegrationOperationApprovalMinimum,
} from "@/shared/api/generated/openapi/types.gen";

const props = defineProps<{
  capabilities: readonly IntegrationCapability[];
  definitionKey: string;
  scopeKind?: string;
  modelValue: IntegrationOperationApprovalMinimum[];
  disabled?: boolean;
  initialFocus?: boolean;
}>();
const emit = defineEmits<{
  "update:modelValue": [value: IntegrationOperationApprovalMinimum[]];
}>();
const { locale, t } = useI18n();
const namespace = useId();
const query = ref("");
const configurable = computed(() =>
  configurableApprovalOperations(
    props.capabilities,
    props.definitionKey,
    props.scopeKind,
  ),
);
const filtered = computed(() => {
  const search = query.value.trim().toLocaleLowerCase(locale.value);
  return configurable.value.filter((capability) =>
    `${capability.name} ${capability.key}`
      .toLocaleLowerCase(locale.value)
      .includes(search),
  );
});
const choices = computed(
  () =>
    new Map(
      props.modelValue.map((value) => [value.capabilityKey, value.minimum]),
    ),
);

function choose(capability: IntegrationCapability, event: Event): void {
  const value = (event.target as HTMLSelectElement).value;
  const next = new Map(choices.value);
  if (!value) {
    next.delete(capability.key);
  } else {
    const policy = capability.allowedApprovalPolicies.find(
      (allowed) => allowed === value,
    );
    if (!policy) return;
    next.set(capability.key, policy);
  }
  emit(
    "update:modelValue",
    [...next]
      .sort(([left], [right]) => left.localeCompare(right, "en"))
      .map(([capabilityKey, minimum]) => ({ capabilityKey, minimum })),
  );
}
</script>

<template>
  <div v-if="configurable.length" class="operation-approvals">
    <p class="muted">{{ t("integrations.operationApprovalsHelp") }}</p>
    <label v-if="configurable.length > 8" class="field">
      <span>{{ t("integrations.operationApprovalsSearch") }}</span>
      <input
        v-model="query"
        type="search"
        :disabled="disabled"
        :data-dialog-initial-focus="initialFocus || undefined"
      />
    </label>
    <p v-if="!filtered.length" class="muted" role="status">
      {{ t("integrations.operationApprovalsEmpty") }}
    </p>
    <ul v-else class="operation-approvals__list">
      <li v-for="(capability, index) in filtered" :key="capability.key">
        <label :for="`${namespace}-${capability.key}`">
          {{ capability.name }}
        </label>
        <select
          :id="`${namespace}-${capability.key}`"
          :value="choices.get(capability.key) ?? ''"
          :disabled="disabled"
          :data-dialog-initial-focus="
            (initialFocus && configurable.length <= 8 && index === 0) ||
            undefined
          "
          @change="choose(capability, $event)"
        >
          <option value="">
            {{
              t("integrations.operationApprovalsInherited", {
                policy: connectionApprovalText(
                  capability.approvalPolicy,
                  locale,
                ),
              })
            }}
          </option>
          <option
            v-for="policy in capability.allowedApprovalPolicies"
            :key="policy"
            :value="policy"
          >
            {{ connectionApprovalText(policy, locale) }}
          </option>
        </select>
      </li>
    </ul>
  </div>
</template>

<style scoped>
.operation-approvals {
  display: grid;
  gap: 12px;
}

.operation-approvals p {
  margin: 0;
}

.operation-approvals__list {
  display: grid;
  max-block-size: 24rem;
  overflow: auto;
  margin: 0;
  padding: 2px;
  list-style: none;
}

.operation-approvals__list li {
  display: grid;
  grid-template-columns: minmax(0, 1fr) minmax(14rem, 0.9fr);
  align-items: center;
  gap: 12px;
  padding: 8px 0;
  border-bottom: 1px solid var(--border);
  overflow-wrap: anywhere;
}

.operation-approvals__list select {
  min-inline-size: 0;
}

@media (max-width: 600px) {
  .operation-approvals__list li {
    grid-template-columns: minmax(0, 1fr);
    gap: 6px;
  }
}
</style>
