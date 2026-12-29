<script setup lang="ts">
import {
  onMounted,
  onBeforeUnmount,
  ref,
  shallowRef,
  watch,
  useId,
  useTemplateRef,
} from "vue";
import { useI18n } from "vue-i18n";
import type { ReleaseUpdateStatus } from "@/shared/api/generated/openapi/types.gen";
import { ownerRequestSignal } from "@/shared/api/owner-lifetime";
import { documentRequestsResumed } from "@/shared/api/document-lifetime";
import {
  reportCandidate,
  verifyReleaseBundle,
  type BundleCheck,
} from "./release-bundle";
import ReleaseTagPicker from "./ReleaseTagPicker.vue";
import ReleaseUpdatePanelInstallation from "./ReleaseUpdatePanelInstallation.vue";
import ReleaseUpdatePanelEvidence from "./ReleaseUpdatePanelEvidence.vue";

const props = defineProps<{ update: ReleaseUpdateStatus }>();
const { t } = useI18n();
const id = useId();
const files = useTemplateRef<HTMLInputElement>("files");
const snapshotRevision = ref(0);
const snapshotSelected = ref(false);
const manualTag = ref("");
const source = ref("");
const candidate = ref(reportCandidate(props.update));
const busy = ref(false);
const result = ref<BundleCheck>();
const changed = ref(false);
let generation = 0;
let expiry: number | undefined;
const lifetime = shallowRef<AbortSignal>();

function invalidate() {
  generation++;
  result.value = undefined;
  busy.value = false;
  changed.value = false;
}
function reset() {
  snapshotRevision.value++;
  snapshotSelected.value = false;
  manualTag.value = "";
  source.value = "";
  if (files.value) files.value.value = "";
  invalidate();
}
function useTag(tag: string) {
  if (busy.value || lifetime.value?.aborted || candidate.value) return;
  reset();
  manualTag.value = tag;
}
function snapshotChanged(present: boolean) {
  snapshotSelected.value = present;
  if (present) changed.value = false;
}
function refreshReport() {
  const hadInput = Boolean(
    snapshotSelected.value ||
    manualTag.value ||
    source.value ||
    files.value?.files?.length ||
    result.value,
  );
  reset();
  changed.value = hadInput;
  window.clearTimeout(expiry);
  candidate.value = reportCandidate(props.update);
  if (candidate.value)
    expiry = window.setTimeout(
      refreshReport,
      candidate.value.expires - Date.now() + 1,
    );
}
function bindLifetime() {
  lifetime.value?.removeEventListener("abort", reset);
  lifetime.value = ownerRequestSignal();
  lifetime.value.addEventListener("abort", reset, { once: true });
}
onMounted(() => {
  bindLifetime();
  window.addEventListener(documentRequestsResumed, bindLifetime);
  refreshReport();
});
onBeforeUnmount(() => {
  window.clearTimeout(expiry);
  lifetime.value?.removeEventListener("abort", reset);
  window.removeEventListener(documentRequestsResumed, bindLifetime);
  reset();
});

watch([manualTag, source], invalidate, { flush: "sync" });
watch(
  [
    () => props.update.status,
    () => props.update.channel,
    () => props.update.checkedAt,
    () => props.update.currentTag,
    () => props.update.candidateTag,
  ],
  refreshReport,
);

function toggle(event: Event) {
  if (
    event.currentTarget instanceof HTMLDetailsElement &&
    !event.currentTarget.open
  )
    reset();
}
async function check() {
  if (busy.value || lifetime.value?.aborted) return;
  if (candidate.value?.tag !== reportCandidate(props.update)?.tag) {
    refreshReport();
    return;
  }
  invalidate();
  const attempt = generation;
  busy.value = true;
  const selection = files.value?.files;
  const checked = await verifyReleaseBundle(
    selection?.length === 3 ? Array.from(selection) : [],
    candidate.value?.tag ?? manualTag.value,
    source.value,
  );
  if (attempt !== generation) return;
  if (candidate.value?.tag !== reportCandidate(props.update)?.tag) {
    refreshReport();
    return;
  }
  busy.value = false;
  result.value = checked;
}
</script>

<template>
  <details class="release-bundle" @toggle="toggle">
    <summary>{{ t("administration.releaseUpdate.bundle.title") }}</summary>
    <div class="bundle-fields">
      <p>{{ t("administration.releaseUpdate.bundle.intro") }}</p>
      <small>{{ t("administration.releaseUpdate.bundle.search") }}</small>
      <p v-if="candidate">
        {{ t("administration.releaseUpdate.bundle.reportTag") }}
        <code dir="ltr">{{ candidate.tag }}</code>
      </p>
      <template v-else>
        <ReleaseTagPicker
          :key="snapshotRevision"
          :disabled="busy"
          @select="useTag"
        />
        <p :id="id + '-tag'">
          {{ t("administration.releaseUpdate.bundle.noReport") }}
        </p>
        <label
          >{{ t("administration.releaseUpdate.bundle.manualTag") }}
          <input
            v-model="manualTag"
            type="text"
            dir="ltr"
            spellcheck="false"
            autocomplete="off"
            :aria-describedby="id + '-tag'"
            :disabled="busy"
          />
        </label>
      </template>
      <label
        >{{ t("administration.releaseUpdate.bundle.source") }}
        <input
          v-model="source"
          type="text"
          dir="ltr"
          spellcheck="false"
          autocomplete="off"
          :aria-describedby="id + '-source'"
          :disabled="busy"
        />
      </label>
      <small :id="id + '-source'">{{
        t("administration.releaseUpdate.bundle.sourceHint")
      }}</small>
      <label
        >{{ t("administration.releaseUpdate.bundle.files") }}
        <input
          ref="files"
          type="file"
          multiple
          accept=".json,.sig"
          :aria-describedby="id + '-files'"
          :disabled="busy"
          @change="invalidate"
        />
      </label>
      <small :id="id + '-files'">{{
        t("administration.releaseUpdate.bundle.filesHint")
      }}</small>
      <div class="bundle-actions">
        <button
          class="button button--primary"
          type="button"
          :disabled="busy"
          @click="check"
        >
          {{ t("administration.releaseUpdate.bundle.verify") }}
        </button>
        <button class="button" type="button" @click="reset">
          {{
            t(
              busy
                ? "administration.releaseUpdate.bundle.cancel"
                : "administration.releaseUpdate.bundle.clear",
            )
          }}
        </button>
      </div>
      <p v-if="changed" role="status">
        {{ t("administration.releaseUpdate.bundle.changed") }}
      </p>
      <p v-else-if="busy" role="status">
        {{ t("administration.releaseUpdate.bundle.busy") }}
      </p>
      <p v-else-if="result && !result.ok" role="alert">
        {{ t("administration.releaseUpdate.bundle.errors." + result.reason) }}
      </p>
      <ReleaseUpdatePanelEvidence
        v-else-if="result?.ok"
        :result="result"
        :report-status="candidate ? update.status : undefined"
      />
      <ReleaseUpdatePanelInstallation
        :key="snapshotRevision"
        :bundle="result?.ok ? result : undefined"
        :report="candidate ? update : undefined"
        :lifetime="lifetime"
        @selected="snapshotChanged"
      />
    </div>
  </details>
</template>
<style scoped>
.release-bundle {
  min-width: 0;
  overflow-wrap: anywhere;
  border-top: 1px solid var(--border);
  padding-top: 10px;
}
summary {
  color: var(--accent);
  cursor: pointer;
  font-weight: 600;
}
.bundle-fields,
label {
  display: grid;
  min-width: 0;
  gap: 8px;
  grid-template-columns: minmax(0, 1fr);
}
summary,
label {
  line-height: 1.5;
}
summary + .bundle-fields {
  margin-top: 12px;
}
p {
  margin: 0;
}
small {
  color: var(--muted);
}
input {
  min-width: 0;
  width: 100%;
  max-width: 100%;
}
input[type="text"] {
  font-family: var(--font-mono);
}
.bundle-actions {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}
[role="alert"] {
  color: var(--danger);
}
</style>
