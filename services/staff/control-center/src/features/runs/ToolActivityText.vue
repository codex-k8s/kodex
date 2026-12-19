<script setup lang="ts">
import { computed, ref, watch } from "vue";
import { useI18n } from "vue-i18n";

const props = defineProps<{ value: string; copyLabel?: string }>();
const { locale } = useI18n();
const ru = computed(() => locale.value.startsWith("ru"));
const copied = ref<boolean>();
const structured = ref(false);
const formatted = computed(() => {
  const first = props.value.trimStart()[0];
  if (first !== "[" && first !== "{") return undefined;
  try {
    const data: unknown = JSON.parse(props.value);
    return JSON.stringify(data, null, 2);
  } catch {
    return undefined;
  }
});
const visible = computed(() =>
  structured.value && formatted.value ? formatted.value : props.value,
);
watch(visible, () => {
  copied.value = undefined;
});
watch(
  () => props.value,
  () => {
    structured.value = false;
    copied.value = undefined;
  },
);
async function copy() {
  const text = visible.value;
  try {
    await navigator.clipboard.writeText(text);
    if (visible.value === text) copied.value = true;
  } catch {
    if (visible.value === text) copied.value = false;
  }
}
</script>
<template>
  <p v-if="value === '•••'">{{ $t("runs.toolContentHidden") }}</p>
  <div v-else class="tool-activity-text">
    <div class="tool-activity-text__actions">
      <button
        v-if="formatted"
        type="button"
        class="button button--small"
        :aria-pressed="structured"
        @click="structured = !structured"
      >
        {{ structured ? (ru ? "Текст" : "Text") : "JSON" }}
      </button>
      <button
        type="button"
        class="button button--small"
        :aria-label="copyLabel"
        @click="copy"
      >
        {{ ru ? "Копировать" : "Copy" }}
      </button>
      <small role="status" v-if="copied !== undefined">{{
        copied
          ? ru
            ? "Скопировано"
            : "Copied"
          : ru
            ? "Не удалось скопировать"
            : "Copy failed"
      }}</small>
    </div>
    <pre class="run-tool-code" tabindex="0"><code>{{ visible }}</code></pre>
  </div>
</template>
<style scoped>
.tool-activity-text__actions {
  display: flex;
  align-items: center;
  gap: 6px;
  flex-wrap: wrap;
  margin-block: 4px;
}
.run-tool-code {
  max-height: 16rem;
  padding: 8px;
  overflow: auto;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  background: var(--surface);
}
</style>
