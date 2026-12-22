<script setup lang="ts">
import { onBeforeUnmount, ref, useId, useTemplateRef, watch } from "vue";
import { useI18n } from "vue-i18n";
import type { ReleaseUpdateStatus } from "@/shared/api/generated/openapi/types.gen";
import ReleaseUpdatePanelHandoff from "./ReleaseUpdatePanelHandoff.vue";
import ReleaseUpdatePanelComparisonResult from "./ReleaseUpdatePanelComparisonResult.vue";
import {
  checkInstallation,
  type InstallationCheck,
  type VerifiedBundle,
  type Channel,
} from "./ReleaseUpdatePanelComparison";
import { installationMessages } from "./ReleaseUpdatePanelMessages";

const props = defineProps<{
  bundle?: VerifiedBundle;
  report?: ReleaseUpdateStatus;
  lifetime?: AbortSignal;
}>();
const emit = defineEmits<{ selected: [present: boolean] }>();
const { t } = useI18n({ useScope: "local", messages: installationMessages });
const id = useId();
const snapshot = useTemplateRef<HTMLInputElement>("snapshot");
const receipt = useTemplateRef<HTMLInputElement>("receipt");
const channel = ref<Channel>(props.report?.channel ?? "stable");
const exact = ref(false);
const staged = ref(false);
const expectedSHA256 = ref("");
const receiptSHA256 = ref("");
const lockSHA256 = ref("");
const result = ref<InstallationCheck>();
const busy = ref(false);
let generation = 0;

function invalidate() {
  generation++;
  busy.value = false;
  result.value = undefined;
}
function resetStage() {
  if (receipt.value) receipt.value.value = "";
  receiptSHA256.value = "";
  lockSHA256.value = "";
  invalidate();
}
function selectionChanged() {
  emit(
    "selected",
    Boolean(snapshot.value?.files?.length || expectedSHA256.value),
  );
  invalidate();
}
function selectSnapshot() {
  selectionChanged();
  resetStage();
}
function reset() {
  if (snapshot.value) snapshot.value.value = "";
  expectedSHA256.value = "";
  emit("selected", false);
  resetSelection();
}
function resetSelection() {
  staged.value = false;
  exact.value = false;
  channel.value = props.report?.channel ?? "stable";
  resetStage();
}
watch(expectedSHA256, selectionChanged, { flush: "sync" });
watch([receiptSHA256, lockSHA256], invalidate, { flush: "sync" });
watch([staged, exact, channel], resetStage, { flush: "sync" });
watch(() => props.bundle, resetSelection, { flush: "sync" });
onBeforeUnmount(invalidate);
function toggle(event: Event) {
  if (
    event.currentTarget instanceof HTMLDetailsElement &&
    !event.currentTarget.open
  )
    reset();
}
async function inspect() {
  if (busy.value || props.lifetime?.aborted) return;
  invalidate();
  const attempt = generation;
  busy.value = true;
  const checked = await checkInstallation({
    file: snapshot.value?.files?.[0],
    expectedSHA256: expectedSHA256.value,
    bundle: props.bundle,
    report: props.report,
    channel: channel.value,
    exact: exact.value,
    stage:
      props.bundle && staged.value
        ? {
            file: receipt.value?.files?.[0],
            receiptSHA256: receiptSHA256.value,
            lockSHA256: lockSHA256.value,
          }
        : undefined,
  });
  if (attempt !== generation || props.lifetime?.aborted) return;
  result.value = checked;
  busy.value = false;
}
</script>
<template>
  <details class="installation-check" @toggle="toggle">
    <summary>{{ t("title") }}</summary>
    <div class="inputs">
      <small :id="id + '-help'">{{ t("help") }}</small>
      <label
        >{{ t("snapshot") }}
        <input
          ref="snapshot"
          type="file"
          accept=".json"
          :aria-describedby="id + '-help'"
          :disabled="busy"
          @change="selectSnapshot"
        />
      </label>
      <label
        >{{ t("expected") }}
        <input
          v-model="expectedSHA256"
          type="text"
          dir="ltr"
          spellcheck="false"
          autocomplete="off"
          :aria-describedby="id + '-expected'"
          :disabled="busy"
        />
      </label>
      <small :id="id + '-expected'">{{ t("expectedHint") }}</small>
      <template v-if="bundle">
        <label
          >{{ t("channel") }}
          <select v-model="channel" :disabled="busy || !!report">
            <option value="stable">{{ t("stable") }}</option>
            <option value="rc">{{ t("rc") }}</option>
          </select>
        </label>
        <label class="choice"
          ><input type="checkbox" v-model="exact" :disabled="busy" />{{
            t("exact")
          }}</label
        >
        <small v-if="exact">{{ t("exactHint") }}</small>
        <label class="choice"
          ><input type="checkbox" v-model="staged" :disabled="busy" />{{
            t("stage")
          }}</label
        >
        <template v-if="staged">
          <small :id="id + '-hint'">{{ t("stageHint") }}</small>
          <label
            >{{ t("stageFile") }}
            <input
              ref="receipt"
              type="file"
              accept=".json"
              :disabled="busy"
              :aria-describedby="id + '-hint'"
              @change="invalidate"
            />
          </label>
          <label
            >{{ t("receiptDigest") }}
            <input
              v-model="receiptSHA256"
              type="text"
              dir="ltr"
              spellcheck="false"
              autocomplete="off"
              :disabled="busy"
            />
          </label>
          <label
            >{{ t("lockDigest") }}
            <input
              v-model="lockSHA256"
              type="text"
              dir="ltr"
              spellcheck="false"
              autocomplete="off"
              :disabled="busy"
            />
          </label>
        </template>
      </template>
      <div class="actions">
        <button type="button" class="button" :disabled="busy" @click="inspect">
          {{ t(bundle ? "compare" : "inspect") }}
        </button>
        <button type="button" class="button" @click="reset">
          {{ t(busy ? "cancel" : "clear") }}
        </button>
      </div>
      <p v-if="busy" role="status">{{ t("working") }}</p>
      <p v-else-if="result && !result.ok" role="alert">
        {{ t("errors." + result.reason) }}
      </p>
      <template v-else-if="result?.ok">
        <ReleaseUpdatePanelComparisonResult
          :result="result"
          :bundle="bundle"
          :report="report"
        />
        <ReleaseUpdatePanelHandoff
          v-if="bundle"
          :release="bundle"
          :checked="result"
          :lifetime="lifetime"
        />
      </template>
    </div>
  </details>
</template>
<style scoped>
.installation-check {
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
.inputs,
label {
  display: grid;
  min-width: 0;
  gap: 8px;
  grid-template-columns: minmax(0, 1fr);
}
.inputs {
  margin-top: 12px;
}
.choice {
  display: flex;
  align-items: center;
}
input,
select {
  min-width: 0;
  max-width: 100%;
}
input[type="text"] {
  font-family: var(--font-mono);
}
small {
  color: var(--muted);
}
.actions {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}
[role="alert"] {
  margin: 0;
  color: var(--danger);
}
</style>
