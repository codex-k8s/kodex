<script setup lang="ts">
import { computed, ref } from "vue";
import { useI18n } from "vue-i18n";
import type { IntegrationGitSourcePreview } from "@/shared/api/generated/openapi/types.gen";

const props = defineProps<{
  preview: IntegrationGitSourcePreview;
  stale: boolean;
  disabled: boolean;
}>();
defineEmits<{ apply: [] }>();
const { t } = useI18n();
const expectedFileDigest = ref("");
const digestMismatch = computed(
  () =>
    !!expectedFileDigest.value.trim() &&
    expectedFileDigest.value.trim().toLowerCase() !==
      props.preview.rawContentSha256,
);
</script>

<template>
  <section class="git-source-preview" :aria-label="t('gitSource.previewTitle')">
    <div class="git-source-preview__heading">
      <div>
        <h4>{{ t("gitSource.previewTitle") }}</h4>
        <p>{{ preview.packageKey }} · {{ preview.packageVersion }}</p>
      </div>
      <button
        type="button"
        class="button button--primary"
        :disabled="disabled || stale || digestMismatch"
        @click="$emit('apply')"
      >
        {{ t("gitSource.publishPreview") }}
      </button>
    </div>
    <p v-if="stale" role="status">{{ t("gitSource.previewStale") }}</p>
    <p v-else>{{ t("gitSource.publishHelp") }}</p>
    <dl>
      <dt>{{ t("gitSource.commit") }}</dt>
      <dd>
        <code>{{ preview.commitSha }}</code>
      </dd>
      <dt>{{ t("gitSource.fileDigest") }}</dt>
      <dd>
        <code>{{ preview.rawContentSha256 }}</code>
      </dd>
      <dt>{{ t("gitSource.revisionDigest") }}</dt>
      <dd>
        <code>{{ preview.canonicalContentSha256 }}</code>
      </dd>
    </dl>
    <label class="git-source-preview__digest">
      {{ t("gitSource.expectedDigest") }}
      <input
        v-model="expectedFileDigest"
        :disabled="disabled || stale"
        autocomplete="off"
        spellcheck="false"
        :aria-invalid="digestMismatch"
      />
    </label>
    <p role="status" v-if="expectedFileDigest.trim()">
      {{
        t(digestMismatch ? "gitSource.digestMismatch" : "gitSource.digestMatch")
      }}
    </p>
    <dl
      v-if="
        preview.requiredConfigurationFields.length || preview.credentialKind
      "
    >
      <template v-if="preview.requiredConfigurationFields.length">
        <dt>{{ t("gitSource.requiredFields") }}</dt>
        <dd>
          <code
            v-for="field in preview.requiredConfigurationFields"
            :key="field"
          >
            {{ field }}
          </code>
        </dd>
      </template>
      <template v-if="preview.credentialKind">
        <dt>{{ t("integrations.credentials") }}</dt>
        <dd>
          <code>{{ preview.credentialKey || preview.credentialKind }}</code>
        </dd>
      </template>
    </dl>
    <table v-if="preview.operations.length">
      <caption>
        {{
          t("gitSource.previewOperations")
        }}
      </caption>
      <thead>
        <tr>
          <th scope="col">{{ t("gitSource.operation") }}</th>
          <th scope="col">{{ t("gitSource.risk") }}</th>
          <th scope="col">{{ t("gitSource.resourceScope") }}</th>
          <th scope="col">{{ t("gitSource.defaultApproval") }}</th>
        </tr>
      </thead>
      <tbody>
        <tr v-for="operation in preview.operations" :key="operation.key">
          <td>
            <code>{{ operation.key }}</code>
          </td>
          <td>
            {{ t(`integrations.risk.${operation.risk}`, operation.risk) }}
          </td>
          <td>
            {{
              t(
                `integrations.integrationResourceKinds.${operation.resourceScope}`,
                operation.resourceScope,
              )
            }}
          </td>
          <td>
            {{ t(`integrations.approvalPolicies.${operation.approvalPolicy}`) }}
          </td>
        </tr>
      </tbody>
    </table>
  </section>
</template>

<style scoped>
.git-source-preview {
  display: grid;
  min-width: 0;
  gap: 12px;
  padding: 16px;
  border: 1px solid var(--border);
  border-radius: 8px;
}
.git-source-preview__heading {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 12px;
}
.git-source-preview h4,
.git-source-preview p,
.git-source-preview dl,
.git-source-preview dd {
  margin: 0;
}
.git-source-preview dl {
  display: grid;
  gap: 6px 12px;
  grid-template-columns: minmax(0, 12rem) minmax(0, 1fr);
}
.git-source-preview dd {
  display: flex;
  flex-wrap: wrap;
  gap: 4px 12px;
}
.git-source-preview table {
  width: 100%;
  border-collapse: collapse;
  text-align: left;
  table-layout: fixed;
}
.git-source-preview caption {
  padding-block: 4px;
  font-weight: 600;
  text-align: left;
}
.git-source-preview th,
.git-source-preview td {
  border-bottom: 1px solid var(--border);
  padding: 8px;
  overflow-wrap: anywhere;
  vertical-align: top;
}
.git-source-preview th:first-child {
  width: 36%;
}
.git-source-preview code {
  max-width: 100%;
  overflow-wrap: anywhere;
}
.git-source-preview__digest {
  display: grid;
  gap: 6px;
  min-width: 0;
}
.git-source-preview__digest input {
  min-width: 0;
  width: 100%;
}
.git-source-preview [aria-invalid="true"] {
  border-color: var(--danger);
}
@media (max-width: 640px) {
  .git-source-preview dl {
    grid-template-columns: 1fr;
  }
}
</style>
