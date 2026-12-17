<script setup lang="ts">
import { computed } from "vue";
import { useI18n } from "vue-i18n";

const props = defineProps<{ source: string; disabled: boolean }>();
const emit = defineEmits<{ insert: [text: string] }>();
const { locale } = useI18n();
const ru = computed(() => locale.value.startsWith("ru"));
const marker = "{{task_message}}";
const count = computed(
  () => props.source.match(/\{\{\s*task_message\s*\}\}/g)?.length ?? 0,
);
const existing = computed(() =>
  /\{\{\s*(?:slot\s+"PURPOSE"|\.task)\s*\}\}/.test(props.source),
);
function insert() {
  const text = existing.value
    ? props.source.replace(/\{\{\s*(?:slot\s+"PURPOSE"|\.task)\s*\}\}/, marker)
    : [props.source, marker].filter(Boolean).join("\n\n");
  emit("insert", text);
}
</script>
<template>
  <div class="task-guide">
    <div class="task-guide__line">
      <code>{{ marker }}</code>
      <span>{{
        ru
          ? "Задание первого сообщения. Вставьте один раз вне условий и циклов."
          : "First message. Insert once outside loops and conditions."
      }}</span>
      <button
        v-if="!count"
        type="button"
        class="button"
        :disabled="disabled"
        @click="insert"
      >
        {{
          existing
            ? ru
              ? "Заменить прежнюю вставку"
              : "Replace previous insertion"
            : ru
              ? "Вставить задание"
              : "Insert task"
        }}
      </button>
      <strong v-if="count > 1" role="alert">{{
        ru ? "Удалите повторную вставку" : "Remove the duplicate"
      }}</strong>
    </div>
    <details>
      <summary>
        {{
          ru
            ? "Что Kodex добавит автоматически · пример"
            : "What Kodex adds automatically · example"
        }}
      </summary>
      <p>
        {{
          ru
            ? "Платформа подставит фактические права и доступные пути при запуске. Пример не даёт сотруднику дополнительных прав и не занимает место в шаблоне."
            : "Kodex inserts actual permissions and paths at launch. This example grants no permissions and is not included in your template."
        }}
      </p>
      <pre>{{
        ru
          ? `Проект «Документы», сотрудник «Аналитик».
Задание делегировал «Координатор» (agent_example), этап «Сверка».
Рабочие копии в work/input, готовые файлы в outbox.
Проверь доступные инструменты и материалы. Объясни, что изменил и что отправляешь.
Сеть и установка пакетов отключены.`
          : `Project “Documents”, employee “Analyst”.
Delegated by Coordinator (agent_example), step “Verification”.
Working copies in work/input, final files in outbox.
Check available tools and inputs. Describe changes and attached results.
Network and package installation are disabled.`
      }}</pre>
    </details>
  </div>
</template>
<style scoped>
.task-guide {
  display: grid;
  min-width: 0;
  gap: 8px;
  background: var(--surface);
  border: 1px solid var(--border);
  border-radius: 8px;
  padding: 12px;
  margin-block: 8px;
  font-size: 13px;
}
.task-guide__line {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  align-items: center;
}
.task-guide summary {
  cursor: pointer;
  font-weight: 600;
}
.task-guide pre {
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  line-height: 1.55;
  margin-bottom: 0;
}
</style>
