<script setup lang="ts">
import { computed } from "vue";
import { useI18n } from "vue-i18n";
import type { ReleaseUpdateStatus } from "@/shared/api/generated/openapi/types.gen";
import { schemaNames, type BundleCheck } from "./release-bundle";
import ReleaseUpdatePanelImages from "./ReleaseUpdatePanelImages.vue";
import { components } from "./release-bundle-policy";

const props = defineProps<{
  result: Extract<BundleCheck, { ok: true }>;
  reportStatus?: ReleaseUpdateStatus["status"];
}>();
const { t } = useI18n();

// Три строки в формате sha256sum. Имена фиксированы и не берутся из ввода.
const checksums = computed(() =>
  [
    props.result.manifestSHA256 + "  release-manifest.json",
    props.result.signatureSHA256 + "  release-manifest.sig",
    props.result.manifest.releaseLockSHA256 + "  release-lock.json",
  ].join("\n"),
);
</script>
<template>
  <section class="bundle-evidence">
    <strong role="status">{{
      t(
        reportStatus
          ? "administration.releaseUpdate.bundle.matched"
          : "administration.releaseUpdate.bundle.standalone",
      )
    }}</strong>
    <dl>
      <dt>{{ t("administration.releaseUpdate.bundle.tag") }}</dt>
      <dd>
        <code dir="ltr">{{ result.manifest.tag }}</code>
      </dd>
      <dt>{{ t("administration.releaseUpdate.bundle.source") }}</dt>
      <dd>
        <code dir="ltr">{{ result.manifest.sourceSHA }}</code>
      </dd>
      <dt>{{ t("administration.releaseUpdate.bundle.profile") }}</dt>
      <dd>{{ result.manifest.profile }}</dd>
      <dt>{{ t("administration.releaseUpdate.bundle.images") }}</dt>
      <dd>{{ components.length }}</dd>
      <dt>{{ t("administration.releaseUpdate.bundle.schemas") }}</dt>
      <dd>
        <div v-for="name in schemaNames" :key="name" dir="ltr">
          {{ name }} {{ result.manifest.schemaHeads[name] }}
        </div>
      </dd>
      <dt>{{ t("administration.releaseUpdate.bundle.checksums") }}</dt>
      <dd>
        <pre dir="ltr">{{ checksums }}</pre>
      </dd>
    </dl>
    <ReleaseUpdatePanelImages :release="result" />
    <p v-if="reportStatus && reportStatus !== 'SAME_SCHEMA_CANDIDATE'">
      {{ t("administration.releaseUpdate.bundle.blocked") }}
    </p>
    <p>{{ t("administration.releaseUpdate.bundle.next") }}</p>
  </section>
</template>
<style scoped>
.bundle-evidence,
dl {
  display: grid;
  min-width: 0;
  grid-template-columns: minmax(0, 1fr);
  gap: 8px;
  overflow-wrap: anywhere;
}
dt {
  color: var(--muted);
}
p,
dl,
dd,
pre {
  margin: 0;
}
pre {
  background: var(--surface);
  padding: 8px;
  border: 1px solid var(--border);
  border-radius: 6px;
  white-space: pre-wrap;
  user-select: all;
}
</style>
