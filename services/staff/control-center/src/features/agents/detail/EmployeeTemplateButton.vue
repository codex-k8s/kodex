<script setup lang="ts">
import { computed, ref, watch } from "vue";
import { useI18n } from "vue-i18n";
import ModalDialog from "@/shared/ui/ModalDialog.vue";
import { employeeTemplate } from "./employee-template";

const props = defineProps<{ current: string; disabled?: boolean }>();
const emit = defineEmits<{ apply: [source: string] }>();
const { locale } = useI18n();
const ru = computed(() => locale.value.startsWith("ru"));
const open = ref(false);
const generated = computed(() => employeeTemplate(locale.value));
const label = computed(() =>
  ru.value
    ? "Сгенерировать шаблон промпта со всем контекстом"
    : "Generate a prompt template with all context",
);
watch(
  [() => props.current, () => props.disabled, locale],
  () => {
    open.value = false;
  },
  { flush: "sync" },
);
function apply() {
  if (!open.value || props.disabled || generated.value === props.current)
    return;
  open.value = false;
  emit("apply", generated.value);
}
</script>
<template>
  <div class="employee-generator">
    <button
      class="button"
      type="button"
      :disabled="disabled"
      @click="open = true"
    >
      {{ label }}
    </button>
    <ModalDialog v-if="open" :title="label" size="xl" @close="open = false">
      <p>
        {{
          current === generated
            ? ru
              ? "В редакторе уже этот шаблон."
              : "This template is already in the editor."
            : ru
              ? "Текст будет заменён только в редакторе. Сохранение и публикация выполняются отдельно."
              : "This replaces only the text in the editor. Saving and publishing are separate actions."
        }}
      </p>
      <div class="employee-generator__columns">
        <section>
          <h3>{{ ru ? "Текущий текст" : "Current text" }}</h3>
          <pre tabindex="0">{{ current || (ru ? "Пусто" : "Empty") }}</pre>
        </section>
        <section>
          <h3>{{ ru ? "Новый шаблон" : "New template" }}</h3>
          <pre tabindex="0">{{ generated }}</pre>
        </section>
      </div>
      <template #actions>
        <button
          class="button"
          type="button"
          data-dialog-initial-focus
          @click="open = false"
        >
          {{ $t("common.cancel") }}
        </button>
        <button
          class="button button--primary"
          type="button"
          :disabled="disabled || generated === current"
          @click="apply"
        >
          {{ ru ? "Применить в редакторе" : "Apply to editor" }}
        </button>
      </template>
    </ModalDialog>
  </div>
</template>
<style scoped>
.employee-generator > .button {
  white-space: normal;
  height: auto;
  max-width: 100%;
}
.employee-generator__columns {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(100%, 320px), 1fr));
  gap: 16px;
}
.employee-generator__columns section {
  min-width: 0;
}
pre {
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  max-height: 46dvh;
  overflow: auto;
  padding: 12px;
  background: var(--surface);
  border: 1px solid var(--border);
  border-radius: 8px;
  font-size: 0.83rem;
}
</style>
