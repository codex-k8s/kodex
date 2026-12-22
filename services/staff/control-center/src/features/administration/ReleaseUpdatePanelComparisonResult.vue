<script setup lang="ts">
import { computed } from "vue";
import { useI18n } from "vue-i18n";
import type { ReleaseUpdateStatus } from "@/shared/api/generated/openapi/types.gen";
import { schemaNames } from "./release-bundle";
import type {
  InstallationCheck,
  VerifiedBundle,
} from "./ReleaseUpdatePanelComparison";
import { installationMessages } from "./ReleaseUpdatePanelMessages";

const props = defineProps<{
  result: Extract<InstallationCheck, { ok: true }>;
  bundle?: VerifiedBundle;
  report?: ReleaseUpdateStatus;
}>();
const { t } = useI18n({ useScope: "local", messages: installationMessages });
const comparison = computed(() => {
  const { snapshot } = props.result;
  const release = props.bundle?.manifest;
  return [
    {
      label: t("tag"),
      installed: snapshot.tag ?? t("unknown"),
      candidate: release?.tag,
    },
    {
      label: t("profile"),
      installed: snapshot.profile,
      candidate: release?.profile,
    },
    ...schemaNames.map((name) => ({
      label: name,
      installed: snapshot.schemaHeads[name],
      candidate: release?.schemaHeads[name],
    })),
  ];
});
</script>
<template>
  <strong role="status">{{
    t(result.outcome ? "outcome." + result.outcome : "loaded")
  }}</strong>
  <table :aria-label="t('table')">
    <thead>
      <tr>
        <th scope="col">{{ t("label") }}</th>
        <th scope="col">{{ t("snapshot") }}</th>
        <th v-if="bundle" scope="col">{{ t("release") }}</th>
      </tr>
    </thead>
    <tbody>
      <tr v-for="row in comparison" :key="row.label">
        <th scope="row">{{ row.label }}</th>
        <td dir="ltr">{{ row.installed }}</td>
        <td v-if="bundle" dir="ltr">
          <strong v-if="row.candidate !== row.installed">{{
            row.candidate
          }}</strong
          ><template v-else>{{ row.candidate }}</template>
        </td>
      </tr>
    </tbody>
  </table>
  <p>
    {{ t("sha") }} <code dir="ltr">{{ result.snapshotSHA256 }}</code>
  </p>
  <p v-if="result.matched">{{ t("matched") }}</p>
  <p v-if="result.stagedAt">
    {{ t("staged", { time: result.stagedAt }) }}
  </p>
  <p>{{ t(report ? "report" : "local") }}</p>
  <small v-if="bundle">{{
    t(
      result.stagedAt
        ? "next"
        : result.outcome === "SAME_SCHEMA_CANDIDATE"
          ? "prepare"
          : "stop",
    )
  }}</small>
</template>
<style scoped>
small {
  color: var(--muted);
}
p {
  margin: 0;
}
table {
  width: 100%;
  table-layout: fixed;
  border-collapse: collapse;
  font-size: 0.85rem;
}
th,
td {
  border-bottom: 1px solid var(--border);
  padding: 6px 4px;
  white-space: normal;
  text-align: start;
  overflow-wrap: anywhere;
}
</style>
