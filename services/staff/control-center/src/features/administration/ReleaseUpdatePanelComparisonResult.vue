<script setup lang="ts">
import { computed } from "vue";
import { useI18n } from "vue-i18n";
import type { ReleaseUpdateStatus } from "@/shared/api/generated/openapi/types.gen";
import { schemaNames } from "./release-bundle";
import type {
  InstallationCheck,
  VerifiedBundle,
} from "./ReleaseUpdatePanelComparison";

const props = defineProps<{
  result: Extract<InstallationCheck, { ok: true }>;
  bundle?: VerifiedBundle;
  report?: ReleaseUpdateStatus;
}>();
const { t } = useI18n();
const comparison = computed(() => {
  const { snapshot } = props.result;
  const release = props.bundle?.manifest;
  return [
    {
      label: t("administration.releaseUpdate.installation.tag"),
      installed:
        snapshot.tag ?? t("administration.releaseUpdate.installation.unknown"),
      candidate: release?.tag,
    },
    {
      label: t("administration.releaseUpdate.installation.profile"),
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
    t(
      result.outcome
        ? "administration.releaseUpdate.installation.outcome." + result.outcome
        : "administration.releaseUpdate.installation.loaded",
    )
  }}</strong>
  <table :aria-label="t('administration.releaseUpdate.installation.table')">
    <thead>
      <tr>
        <th scope="col">
          {{ t("administration.releaseUpdate.installation.label") }}
        </th>
        <th scope="col">
          {{ t("administration.releaseUpdate.installation.snapshot") }}
        </th>
        <th v-if="bundle" scope="col">
          {{ t("administration.releaseUpdate.installation.release") }}
        </th>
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
    {{ t("administration.releaseUpdate.installation.sha") }}
    <code dir="ltr">{{ result.snapshotSHA256 }}</code>
  </p>
  <p v-if="result.matched">
    {{ t("administration.releaseUpdate.installation.matched") }}
  </p>
  <p v-if="result.stagedAt">
    {{
      t("administration.releaseUpdate.installation.staged", {
        time: result.stagedAt,
      })
    }}
  </p>
  <p>
    {{
      t(
        report
          ? "administration.releaseUpdate.installation.report"
          : "administration.releaseUpdate.installation.local",
      )
    }}
  </p>
  <small v-if="bundle">{{
    t(
      result.stagedAt
        ? "administration.releaseUpdate.installation.next"
        : result.outcome === "SAME_SCHEMA_CANDIDATE"
          ? "administration.releaseUpdate.installation.prepare"
          : "administration.releaseUpdate.installation.stop",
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
