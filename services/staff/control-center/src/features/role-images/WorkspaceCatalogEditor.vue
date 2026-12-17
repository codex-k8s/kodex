<script setup lang="ts">
import { computed, ref, shallowRef, watch } from "vue";
import { useI18n } from "vue-i18n";
import { downloadBlob } from "@/shared/ui/download-blob";
import {
  catalogDownload,
  catalogLimit,
  workspaceCatalog,
  type PackageLine,
} from "./workspace-catalog";

const { t } = useI18n();
const lines = ref<(PackageLine & { id: number })[]>([]);
let nextId = 0;
function add(manager: PackageLine["manager"]) {
  if (lines.value.length < catalogLimit)
    lines.value.push({
      id: ++nextId,
      manager,
      name: "",
      version: "",
      sha256: "",
    });
}
const catalog = computed(() => workspaceCatalog(lines.value));
const prepared = shallowRef<Awaited<ReturnType<typeof catalogDownload>>>();
const unavailable = ref(false);
// Смена состава каталога немедленно отзывает предыдущее скачивание.
// Отложенный расчёт старой контрольной суммы не может вернуть кнопку.
watch(
  catalog,
  async (snapshot, _, onCleanup) => {
    prepared.value = undefined;
    unavailable.value = false;
    if (!snapshot.text) return;
    const calculation = new AbortController();
    onCleanup(() => calculation.abort());
    try {
      const file = await catalogDownload(snapshot.text);
      if (!calculation.signal.aborted) prepared.value = file;
    } catch {
      if (!calculation.signal.aborted) unavailable.value = true;
    }
  },
  { flush: "sync" },
);
function save() {
  if (!prepared.value) return;
  try {
    downloadBlob(prepared.value.file, "catalog.json");
  } catch {
    unavailable.value = true;
  }
}
</script>
<template>
  <details class="workspace-catalog">
    <summary>{{ t("runtime.packages.title") }}</summary>
    <div class="workspace-catalog__body">
      <p>{{ t("runtime.packages.local") }}</p>
      <p>{{ t("runtime.packages.pin") }}</p>
      <fieldset
        v-for="(row, index) in lines"
        :key="row.id"
        class="workspace-catalog__row"
      >
        <legend>{{ index + 1 }} · {{ row.manager }}</legend>
        <label class="field">
          <span>{{
            t(
              row.manager === "pip"
                ? "runtime.packages.wheel"
                : "runtime.packages.module",
            )
          }}</span>
          <input
            v-model="row.name"
            :placeholder="
              row.manager === 'pip'
                ? 'sample-1.0.0-py3-none-any.whl'
                : 'report-utils'
            "
            autocomplete="off"
            spellcheck="false"
            autocapitalize="off"
          />
        </label>
        <label v-if="row.manager === 'npm'" class="field">
          <span>{{ t("runtime.packages.version") }}</span>
          <input
            v-model="row.version"
            placeholder="1.2.3"
            autocomplete="off"
            spellcheck="false"
          />
        </label>
        <label class="field workspace-catalog__digest">
          <span>{{ t("runtime.packages.digest") }}</span>
          <input
            v-model="row.sha256"
            autocomplete="off"
            autocapitalize="off"
            spellcheck="false"
          />
        </label>
        <button
          type="button"
          class="button"
          :aria-label="t('runtime.packages.removeRow', { row: index + 1 })"
          @click="lines.splice(index, 1)"
        >
          {{ t("runtime.packages.remove") }}
        </button>
      </fieldset>
      <div class="workspace-catalog__actions">
        <button
          type="button"
          class="button"
          :disabled="lines.length >= catalogLimit"
          @click="add('pip')"
        >
          {{ t("runtime.packages.addWheel") }}
        </button>
        <button
          type="button"
          class="button"
          :disabled="lines.length >= catalogLimit"
          @click="add('npm')"
        >
          {{ t("runtime.packages.addNode") }}
        </button>
        <button
          type="button"
          class="button"
          :disabled="!prepared"
          @click="save"
        >
          {{ t("runtime.packages.save") }}
        </button>
      </div>
      <div aria-live="polite">
        <p v-if="unavailable" class="field-error">
          {{ t("runtime.packages.unavailable") }}
        </p>
        <p v-else-if="catalog.error && lines.length" class="field-error">
          {{ t("runtime.packages.row", { row: catalog.row }) }}
          {{ t("runtime.packages.errors." + catalog.error) }}
        </p>
        <p v-else-if="prepared">
          <strong>catalogSha256</strong> <code>{{ prepared.hash }}</code>
        </p>
      </div>
      <details>
        <summary>{{ t("runtime.packages.steps") }}</summary>
        <ol>
          <li>{{ t("runtime.packages.approve") }}</li>
          <li>{{ t("runtime.packages.mirror") }}</li>
          <li>
            {{ t("runtime.packages.prepare") }}
            <pre>
python3 -IB tools/dev/workspace_packages.py --profile "$ADMIN/profile.json" --catalog "$ADMIN/catalog.json" --output "$ADMIN/prepared"</pre
            >
          </li>
          <li>{{ t("runtime.packages.publish") }}</li>
          <li>{{ t("runtime.packages.drop") }}</li>
        </ol>
      </details>
    </div>
  </details>
</template>
<style scoped>
.workspace-catalog,
.workspace-catalog__row {
  min-width: 0;
  border: 1px solid var(--border);
  border-radius: 8px;
  padding: 12px;
}
.workspace-catalog summary {
  cursor: pointer;
  font-weight: 600;
}
.workspace-catalog__body,
.workspace-catalog__row {
  display: grid;
  gap: 12px;
}
.workspace-catalog__body {
  padding-top: 12px;
  overflow-wrap: anywhere;
}
.workspace-catalog__row {
  grid-template-columns: repeat(auto-fit, minmax(min(100%, 190px), 1fr));
  align-items: end;
  margin: 0;
}
.workspace-catalog__digest {
  grid-column: 1/-1;
}
.workspace-catalog__row input,
.workspace-catalog__row label {
  min-width: 0;
  max-width: 100%;
}
.workspace-catalog__row button {
  justify-self: start;
}
.workspace-catalog__actions {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}
.workspace-catalog p,
.workspace-catalog ol {
  color: var(--text-secondary);
  margin: 0;
}
.workspace-catalog ol {
  padding-inline-start: 20px;
}
.workspace-catalog li {
  margin-top: 8px;
}
.workspace-catalog pre {
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
</style>
