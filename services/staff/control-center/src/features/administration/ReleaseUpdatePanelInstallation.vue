<script setup lang="ts">
import { onBeforeUnmount, ref, useId, useTemplateRef, watch } from "vue";
import { useI18n } from "vue-i18n";
import type { ReleaseUpdateStatus } from "@/shared/api/generated/openapi/types.gen";
import { automaticReleaseVersion } from "@/shared/lib/release-update-tag";
import ReleaseUpdatePanelHandoff from "./ReleaseUpdatePanelHandoff.vue";
import ReleaseUpdatePanelComparisonResult from "./ReleaseUpdatePanelComparisonResult.vue";
import {
  checkInstallation,
  type InstallationCheck,
  type VerifiedBundle,
  type Channel,
} from "./ReleaseUpdatePanelComparison";

const props = defineProps<{
  bundle?: VerifiedBundle;
  report?: ReleaseUpdateStatus;
  lifetime?: AbortSignal;
}>();
const emit = defineEmits<{ selected: [present: boolean] }>();
const { t } = useI18n();
const id = useId();
const snapshot = useTemplateRef<HTMLInputElement>("snapshot");
const receipt = useTemplateRef<HTMLInputElement>("receipt");
const channel = ref<Channel>(props.report?.channel ?? "stable");
const offline = ref(false);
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
  offline.value = false;
  staged.value = false;
  exact.value = false;
  channel.value = props.report?.channel ?? "stable";
  resetStage();
}
watch(expectedSHA256, selectionChanged, { flush: "sync" });
watch([receiptSHA256, lockSHA256], invalidate, { flush: "sync" });
watch(
  offline,
  () => {
    staged.value = false;
    exact.value = false;
    resetStage();
  },
  { flush: "sync" },
);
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
    offline: offline.value,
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
    <summary>
      {{ t("administration.releaseUpdate.installation.title") }}
    </summary>
    <div class="inputs">
      <small :id="id + '-help'">{{
        t("administration.releaseUpdate.installation.help")
      }}</small>
      <label
        >{{ t("administration.releaseUpdate.installation.snapshot") }}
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
        >{{ t("administration.releaseUpdate.installation.expected") }}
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
      <small :id="id + '-expected'">{{
        t("administration.releaseUpdate.installation.expectedHint")
      }}</small>
      <template v-if="bundle">
        <label v-if="!report" class="choice">
          <input type="checkbox" v-model="offline" :disabled="busy" />
          {{ t("administration.releaseUpdate.installation.offline") }}
        </label>
        <small v-if="offline">{{
          t("administration.releaseUpdate.installation.offlineHint")
        }}</small>
        <template v-else>
          <small
            v-if="
              !report && !automaticReleaseVersion(bundle.manifest.tag, 'rc')
            "
            >{{
              t("administration.releaseUpdate.installation.manualTagHint")
            }}</small
          >
          <label
            >{{ t("administration.releaseUpdate.installation.channel") }}
            <select v-model="channel" :disabled="busy || !!report">
              <option value="stable">
                {{ t("administration.releaseUpdate.installation.stable") }}
              </option>
              <option value="rc">
                {{ t("administration.releaseUpdate.installation.rc") }}
              </option>
            </select>
          </label>
          <label class="choice"
            ><input type="checkbox" v-model="exact" :disabled="busy" />{{
              t("administration.releaseUpdate.installation.exact")
            }}</label
          >
          <small v-if="exact">{{
            t("administration.releaseUpdate.installation.exactHint")
          }}</small>
          <label class="choice"
            ><input type="checkbox" v-model="staged" :disabled="busy" />{{
              t("administration.releaseUpdate.installation.stage")
            }}</label
          >
          <template v-if="staged">
            <small :id="id + '-hint'">{{
              t("administration.releaseUpdate.installation.stageHint")
            }}</small>
            <label
              >{{ t("administration.releaseUpdate.installation.stageFile") }}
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
              >{{
                t("administration.releaseUpdate.installation.receiptDigest")
              }}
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
              >{{ t("administration.releaseUpdate.installation.lockDigest") }}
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
      </template>
      <div class="actions">
        <button type="button" class="button" :disabled="busy" @click="inspect">
          {{
            t(
              bundle
                ? "administration.releaseUpdate.installation.compare"
                : "administration.releaseUpdate.installation.inspect",
            )
          }}
        </button>
        <button type="button" class="button" @click="reset">
          {{
            t(
              busy
                ? "administration.releaseUpdate.installation.cancel"
                : "administration.releaseUpdate.installation.clear",
            )
          }}
        </button>
      </div>
      <p v-if="busy" role="status">
        {{ t("administration.releaseUpdate.installation.working") }}
      </p>
      <p v-else-if="result && !result.ok" role="alert">
        {{
          t("administration.releaseUpdate.installation.errors." + result.reason)
        }}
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
