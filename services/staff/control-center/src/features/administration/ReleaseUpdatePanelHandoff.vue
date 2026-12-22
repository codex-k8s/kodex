<script setup lang="ts">
import { onBeforeUnmount, ref, useId, useTemplateRef, watch } from "vue";
import { useI18n } from "vue-i18n";
import type { VerifiedBundle } from "./ReleaseUpdatePanelComparison";
import {
  verifyOutputLock,
  verifyPreviousRelease,
  type InspectedSnapshot,
  type PreviousCheck,
} from "./ReleaseUpdatePanelHandoff";
import ReleaseUpdatePanelImages from "./ReleaseUpdatePanelImages.vue";

const props = defineProps<{
  release: VerifiedBundle;
  checked: InspectedSnapshot;
  lifetime?: AbortSignal;
}>();
const { t } = useI18n();
const id = useId();
const previousFiles = useTemplateRef<HTMLInputElement>("previousFiles");
const outputFile = useTemplateRef<HTMLInputElement>("outputFile");
const source = ref("");
const lockSHA256 = ref("");
const previous = ref<PreviousCheck>();
const output = ref<Awaited<ReturnType<typeof verifyOutputLock>>>();
type Section = "previous" | "output";
const busy = ref<Section>();
let generation = 0;

function invalidate(section: Section) {
  if (busy.value === section) {
    generation++;
    busy.value = undefined;
  }
  if (section === "previous") previous.value = undefined;
  else output.value = undefined;
}
function reset(section: Section) {
  if (section === "previous") {
    if (previousFiles.value) previousFiles.value.value = "";
    lockSHA256.value = "";
    source.value = "";
  } else if (outputFile.value) outputFile.value.value = "";
  invalidate(section);
}
function close(event: Event, section: Section) {
  if (
    event.currentTarget instanceof HTMLDetailsElement &&
    !event.currentTarget.open
  )
    reset(section);
}
watch([source, lockSHA256], () => invalidate("previous"), { flush: "sync" });
watch(
  [() => props.release, () => props.checked],
  () => {
    reset("previous");
    reset("output");
  },
  { flush: "sync" },
);
onBeforeUnmount(() => {
  generation++;
});

async function compare() {
  if (busy.value || props.lifetime?.aborted || !props.checked.snapshot.tag)
    return;
  invalidate("previous");
  busy.value = "previous";
  const attempt = ++generation;
  const files = previousFiles.value?.files;
  const result = await verifyPreviousRelease({
    files: files?.length === 3 ? Array.from(files) : [],
    sourceSHA: source.value,
    lockSHA256: lockSHA256.value,
    snapshot: props.checked.snapshot,
    candidate: props.release,
  });
  if (attempt !== generation || props.lifetime?.aborted) return;
  busy.value = undefined;
  previous.value = result;
}
async function inspectOutput() {
  if (busy.value || props.lifetime?.aborted || !props.checked.stagedAt) return;
  invalidate("output");
  busy.value = "output";
  const attempt = ++generation;
  const checked = await verifyOutputLock(
    outputFile.value?.files?.[0],
    props.release.manifest.releaseLockSHA256,
  );
  if (attempt !== generation || props.lifetime?.aborted) return;
  busy.value = undefined;
  output.value = checked;
}
</script>
<template>
  <small v-if="!checked.snapshot.tag">{{
    t("administration.releaseUpdate.handoff.needTag")
  }}</small>
  <details v-else class="release-previous" @toggle="close($event, 'previous')">
    <summary>
      {{ t("administration.releaseUpdate.handoff.previousTitle") }}
    </summary>
    <div class="fields">
      <small :id="id + '-previous'">{{
        t("administration.releaseUpdate.handoff.previousHint", {
          tag: checked.snapshot.tag,
        })
      }}</small>
      <label
        >{{ t("administration.releaseUpdate.handoff.previousSource")
        }}<input
          v-model="source"
          type="text"
          dir="ltr"
          spellcheck="false"
          autocomplete="off"
          :disabled="!!busy"
          :aria-describedby="id + '-previous'"
      /></label>
      <label
        >{{ t("administration.releaseUpdate.handoff.previousLock")
        }}<input
          v-model="lockSHA256"
          type="text"
          dir="ltr"
          spellcheck="false"
          autocomplete="off"
          :disabled="!!busy"
          :aria-describedby="id + '-previous'"
      /></label>
      <label
        >{{ t("administration.releaseUpdate.handoff.previousFiles")
        }}<input
          ref="previousFiles"
          type="file"
          multiple
          accept=".json,.sig"
          :disabled="!!busy"
          :aria-describedby="id + '-previous'"
          @change="invalidate('previous')"
      /></label>
      <div class="actions">
        <button
          type="button"
          class="button"
          :disabled="!!busy"
          @click="compare"
        >
          {{ t("administration.releaseUpdate.handoff.previousButton") }}
        </button>
        <button type="button" class="button" @click="reset('previous')">
          {{
            t(
              busy === "administration.releaseUpdate.handoff.previous"
                ? "administration.releaseUpdate.handoff.cancel"
                : "administration.releaseUpdate.handoff.clear",
            )
          }}
        </button>
      </div>
      <p v-if="busy === 'previous'" role="status">
        {{ t("administration.releaseUpdate.handoff.busy") }}
      </p>
      <p v-else-if="previous && !previous.ok" role="alert">
        {{
          t("administration.releaseUpdate.handoff.errors." + previous.reason)
        }}
      </p>
      <template v-else-if="previous?.ok">
        <p role="status">
          {{ t("administration.releaseUpdate.handoff.previousDone") }}
        </p>
        <ReleaseUpdatePanelImages :previous="previous" :release="release" />
      </template>
    </div>
  </details>
  <details
    v-if="checked.stagedAt"
    class="release-output"
    @toggle="close($event, 'output')"
  >
    <summary>
      {{ t("administration.releaseUpdate.handoff.outputTitle") }}
    </summary>
    <div class="fields">
      <small :id="id + '-output'">{{
        t("administration.releaseUpdate.handoff.outputHint")
      }}</small>
      <label
        >{{ t("administration.releaseUpdate.handoff.outputFile")
        }}<input
          ref="outputFile"
          type="file"
          :disabled="!!busy"
          :aria-describedby="id + '-output'"
          @change="invalidate('output')"
      /></label>
      <div class="actions">
        <button
          type="button"
          class="button"
          :disabled="!!busy"
          @click="inspectOutput"
        >
          {{ t("administration.releaseUpdate.handoff.outputButton") }}
        </button>
        <button type="button" class="button" @click="reset('output')">
          {{
            t(
              busy === "administration.releaseUpdate.handoff.output"
                ? "administration.releaseUpdate.handoff.cancel"
                : "administration.releaseUpdate.handoff.clear",
            )
          }}
        </button>
      </div>
      <p v-if="busy === 'output'" role="status">
        {{ t("administration.releaseUpdate.handoff.busy") }}
      </p>
      <template v-else-if="output === 'matched'">
        <p role="status">
          {{ t("administration.releaseUpdate.handoff.outputDone") }}
        </p>
        <code dir="ltr">{{ release.manifest.releaseLockSHA256 }}</code>
      </template>
      <p v-else-if="output" role="alert">
        {{ t("administration.releaseUpdate.handoff.errors." + output) }}
      </p>
    </div>
  </details>
</template>
<style scoped>
summary {
  color: var(--accent);
  cursor: pointer;
  font-weight: 600;
}
details,
.fields,
label,
input {
  min-width: 0;
  max-width: 100%;
}
.fields,
label {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  gap: 8px;
}
.fields {
  margin-top: 8px;
}
.actions {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}
small {
  color: var(--muted);
}
p {
  margin: 0;
}
[role="alert"] {
  color: var(--danger);
}
code {
  overflow-wrap: anywhere;
  user-select: all;
  white-space: normal;
}
</style>
