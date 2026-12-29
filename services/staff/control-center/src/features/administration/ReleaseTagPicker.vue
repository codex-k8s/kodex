<script setup lang="ts">
import { onBeforeUnmount, ref, useTemplateRef } from "vue";
import { useI18n } from "vue-i18n";
import { latestTag } from "./release-tag-selection";

defineProps<{ disabled: boolean }>();
const emit = defineEmits<{ select: [tag: string] }>();
const { t } = useI18n();
const input = useTemplateRef<HTMLInputElement>("list");
const channel = ref<"stable" | "rc">("stable");
const selected = ref<string>();
const issue = ref<"tagsInvalid" | "tagsEmpty">();
let attempt = 0;

function reset() {
  attempt++;
  issue.value = undefined;
  selected.value = undefined;
}
onBeforeUnmount(reset);

async function choose() {
  reset();
  const current = attempt;
  const file = input.value?.files?.[0];
  if (!file) return;
  if (!file.size || file.size > 1024 * 1024) {
    issue.value = "tagsInvalid";
    return;
  }
  try {
    const bytes = await file.arrayBuffer();
    if (attempt !== current) return;
    if (bytes.byteLength !== file.size) {
      issue.value = "tagsInvalid";
      return;
    }
    const text = new TextDecoder("utf-8", {
      fatal: true,
      ignoreBOM: true,
    }).decode(bytes);
    selected.value = latestTag(JSON.parse(text), channel.value);
    if (!selected.value) issue.value = "tagsEmpty";
  } catch {
    if (attempt === current) issue.value = "tagsInvalid";
  }
}
</script>

<template>
  <details class="tag-picker">
    <summary>{{ t("administration.releaseUpdate.bundle.pick") }}</summary>
    <label
      >{{ t("administration.releaseUpdate.bundle.tagsChannel") }}
      <select v-model="channel" :disabled="disabled" @change="choose">
        <option value="stable">
          {{ t("administration.releaseUpdate.channels.stable") }}
        </option>
        <option value="rc">
          {{ t("administration.releaseUpdate.channels.rc") }}
        </option>
      </select>
    </label>
    <label
      >{{ t("administration.releaseUpdate.bundle.tagsFile") }}
      <input
        ref="list"
        type="file"
        accept=".json"
        :disabled="disabled"
        @change="choose"
      />
    </label>
    <p v-if="issue" role="status">
      {{ t("administration.releaseUpdate.bundle." + issue) }}
    </p>
    <button
      v-if="selected"
      type="button"
      class="button"
      :disabled="disabled"
      @click="emit('select', selected)"
    >
      {{ t("administration.releaseUpdate.bundle.tagsApply") }}
      <code dir="ltr">{{ selected }}</code>
    </button>
  </details>
</template>

<style scoped>
.tag-picker,
input,
select,
button {
  min-width: 0;
  max-width: 100%;
}
summary {
  color: var(--accent);
  cursor: pointer;
}
label {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  gap: 4px;
  margin-block: 8px;
}
code {
  overflow-wrap: anywhere;
  white-space: normal;
}
</style>
