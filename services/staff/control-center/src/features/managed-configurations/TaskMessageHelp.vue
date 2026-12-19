<script setup lang="ts">
import { computed, onBeforeUnmount, shallowRef, ref, watch } from "vue";
import { useI18n } from "vue-i18n";
import type { PromptTemplatePreview } from "@/shared/api/generated/openapi/types.gen";
import {
  previewContextPrompt,
  type PromptTarget,
} from "@/features/agents/detail/prompt-context";
import { asProblem, type AppProblem } from "@/shared/api/problem";
import ProblemNotice from "@/shared/ui/ProblemNotice.vue";
import {
  taskMarker,
  insertTask,
  taskPosition,
  contextEstimate,
  instructionSize,
  type InstructionLimitKind,
} from "./task-message";

const props = defineProps<{
  source: string;
  disabled: boolean;
  target?: PromptTarget;
  preview?: PromptTemplatePreview;
  agentDraft?: boolean;
  limitKind?: InstructionLimitKind;
  publishedSource?: boolean;
}>();
const emit = defineEmits<{ insert: [text: string] }>();
const { locale, n } = useI18n();
const ru = computed(() => locale.value.startsWith("ru"));
const position = computed(() => taskPosition(props.source));
const size = computed(() =>
  instructionSize(
    props.source,
    props.limitKind ?? (props.agentDraft ? "agent" : "template"),
  ),
);
const request = shallowRef<AbortController>();
let expanded = false;
let refreshTimer: ReturnType<typeof setTimeout> | undefined;
const error = ref<AppProblem>();
const sample = shallowRef<PromptTemplatePreview>();
const current = computed(() => sample.value ?? props.preview);
const full = computed(() => sample.value?.fullMaterializedPrompt);
const firstMessage = computed(() => {
  if (!props.agentDraft || !full.value || !position.value.valid) return;
  return current.value?.sections
    .filter(({ source, userKind, slot }) =>
      source === "USER_TEMPLATE"
        ? userKind === "BASE_TEMPLATE"
        : slot === "PURPOSE",
    )
    .map(({ content }) => content)
    .join("");
});
const estimate = computed(() =>
  contextEstimate(full.value ?? props.preview?.editorPreview ?? props.source),
);
const fields = computed(() => [
  ...new Set([
    ...(current.value?.exampleVariables ?? []),
    ...(current.value?.dependencies ?? [])
      .filter((item) => item.stability === "TURN_LIVE")
      .map((item) => item.path),
  ]),
]);
const canUpgrade = computed(
  () =>
    props.publishedSource &&
    !props.disabled &&
    (position.value.missing || !!position.value.replace),
);
const hint = computed(() => {
  if (canUpgrade.value)
    return ru.value
      ? "В этой версии нет вставки {{task_message}}. Подготовьте новую версию, проверьте место вставки и сохраните черновик. Исходная версия останется в истории."
      : "This revision is missing {{task_message}}. Prepare a new revision, check the insertion point and save the draft. The original version stays in history.";
  if (position.value.line)
    return ru.value
      ? `Задание первого сообщения · строка ${n(position.value.line)}`
      : `First message · line ${n(position.value.line)}`;
  if (position.value.duplicate)
    return ru.value
      ? "Оставьте одну вставку задания."
      : "Keep a single task insertion.";
  if (position.value.replace)
    return ru.value
      ? "Замените прежнюю переменную задания."
      : "Replace the previous task variable.";
  if (position.value.missing && props.agentDraft)
    return ru.value
      ? "Для публикации вставьте задание один раз в нужном месте шаблона."
      : "Insert the task once where you want it to appear before publishing.";
  if (position.value.missing)
    return ru.value
      ? "Для публикации вставьте задание один раз."
      : "Insert the task once to publish.";
  return ru.value
    ? "Разместите задание отдельно, вне условий, циклов и преобразований."
    : "Insert the task directly, outside conditions, loops and transformations.";
});
function clear() {
  clearTimeout(refreshTimer);
  request.value?.abort();
  request.value = undefined;
  sample.value = undefined;
  error.value = undefined;
}
watch(
  () => [
    props.source,
    props.target,
    props.disabled,
    props.preview?.contextPin?.digest,
    locale.value,
  ],
  () => {
    clear();
    if (expanded && !props.agentDraft)
      refreshTimer = setTimeout(() => void load(false), 350);
  },
  { flush: "sync" },
);
onBeforeUnmount(clear);
async function load(includeFull: boolean) {
  if (
    !props.target ||
    !props.source.trim() ||
    !size.value.valid ||
    request.value
  )
    return;
  clear();
  const active = new AbortController();
  request.value = active;
  try {
    const result = await previewContextPrompt(
      props.target,
      props.source,
      active.signal,
      includeFull,
      false,
      props.agentDraft ? props.preview?.contextPin?.digest : undefined,
    );
    if (active.signal.aborted) return;
    if (
      !props.agentDraft &&
      props.preview?.contextPin?.digest &&
      props.preview.contextPin.digest !== result.contextPin?.digest
    )
      throw new Error("Prompt preview context changed");
    if (includeFull && result.complete && !result.fullMaterializedPrompt)
      throw new Error("Missing authorized prompt preview");
    sample.value = result;
  } catch (cause) {
    if (!active.signal.aborted) error.value = asProblem(cause);
  } finally {
    if (request.value === active) request.value = undefined;
  }
}
function toggle(event: Event) {
  expanded = (event.target as HTMLDetailsElement).open;
  if (!expanded) clear();
  else if (!props.agentDraft && !current.value) void load(false);
}
</script>
<template>
  <div class="task-guide">
    <div class="task-guide__line">
      <code>{{ taskMarker }}</code>
      <span
        :role="!position.valid && !position.missing ? 'alert' : undefined"
        >{{ hint }}</span
      >
      <button
        v-if="position.missing || position.replace"
        type="button"
        class="button"
        :disabled="disabled"
        @click="emit('insert', insertTask(source))"
      >
        {{
          canUpgrade
            ? ru
              ? "Подготовить новую версию"
              : "Prepare new version"
            : position.replace
              ? ru
                ? "Заменить прежнюю вставку"
                : "Replace previous insertion"
              : ru
                ? "Вставить задание"
                : "Insert task"
        }}
      </button>
    </div>
    <div class="task-guide__estimate">
      {{
        full
          ? ru
            ? "Полный текст с разметкой секций"
            : "Full preview"
          : preview?.editorPreview !== undefined
            ? ru
              ? "Первое сообщение с примерами значений"
              : "First message with sample values"
            : ru
              ? "Исходный шаблон"
              : "Source template"
      }}
      · {{ n(estimate.bytes) }} {{ ru ? "байт" : "bytes" }} · ≈
      {{ n(estimate.tokens) }} {{ ru ? "токенов" : "tokens" }}
    </div>
    <p v-if="!size.valid" role="alert" class="task-guide__overflow">
      <template v-if="size.bytes > size.byteLimit">
        {{
          ru
            ? `Объём шаблона в UTF-8 — ${n(size.bytes)} байт. Сократите текст до ${n(size.byteLimit)} байт, сохранив вставку задания.`
            : `The UTF-8 template is ${n(size.bytes)} bytes. Shorten it to ${n(size.byteLimit)} bytes and keep the task insertion.`
        }}
      </template>
      <template v-else-if="size.characters && size.characterLimit">
        {{
          ru
            ? `В шаблоне ${n(size.characters)} символов. Сократите текст до ${n(size.characterLimit)} символов, сохранив вставку задания.`
            : `The template has ${n(size.characters)} characters. Shorten it to ${n(size.characterLimit)} characters and keep the task insertion.`
        }}
      </template>
    </p>
    <details v-if="size.valid" @toggle="toggle">
      <summary>
        {{
          ru
            ? "Данные запуска и расход контекста"
            : "Run data and context usage"
        }}
      </summary>
      <p>
        {{
          ru
            ? "Платформа вставляет задание один раз как текст. Состав и значения служебных полей зависят от запуска."
            : "The task is inserted once as plain text. Platform fields and values are resolved at launch."
        }}
      </p>
      <p>
        {{
          ru
            ? "Оценка учитывает примерно три байта UTF-8 на токен. Фактический расход зависит от модели и данных запуска."
            : "The estimate uses about three UTF-8 bytes per token. Actual usage depends on the model and run data."
        }}
        {{
          !full
            ? ru
              ? "Системные данные запуска, память, навыки и схемы инструментов в эту оценку не входят."
              : "Run data, memory, skills and tool schemas are excluded from this estimate."
            : ""
        }}
      </p>
      <template v-if="current">
        <strong
          >{{ $t("promptDetails.service") }} ·
          {{ current.serviceTemplateRevision }}</strong
        >
        <p v-if="fields.length">
          {{
            ru
              ? "Поля с примером значения или подстановкой при запуске"
              : "Example or turn-specific values"
          }}
          · <code>{{ fields.join(", ") }}</code>
        </p>
        <p v-if="current.complete === false" role="status">
          {{ $t("promptDetails.incomplete") }}
          {{
            current.diagnostics
              .map((item) => item.variableName)
              .filter(Boolean)
              .join(", ")
          }}
        </p>
        <template v-if="firstMessage">
          <h4>
            {{ ru ? "Первое сообщение с заданием" : "First message with task" }}
          </h4>
          <pre tabindex="0">{{ firstMessage }}</pre>
          <h4>
            {{
              ru
                ? "Все секции до распределения по ролям"
                : "All sections before role assignment"
            }}
          </h4>
        </template>
        <ol>
          <li v-for="(section, index) in current.sections" :key="index">
            <strong v-if="section.slot === 'PURPOSE'">{{ taskMarker }}</strong>
            <span v-else>{{
              section.slot
                ? $t("promptDetails.slots." + section.slot)
                : $t("promptDetails." + section.source)
            }}</span>
            <small v-if="section.source === 'PLATFORM'">
              · {{ $t("promptDetails.PLATFORM") }}</small
            >
            <template v-if="full">
              <small>
                · ≈ {{ n(contextEstimate(section.content).tokens) }}
                {{ ru ? "токенов" : "tokens" }}</small
              >
              <pre>{{ section.content }}</pre>
            </template>
          </li>
        </ol>
      </template>
      <p v-if="!target">
        {{
          ru
            ? "Для примера выберите сотрудника или этап процесса."
            : "Select an employee or workflow stage for a preview."
        }}
      </p>
      <template v-else>
        <p>
          {{
            ru
              ? "Полный пример показывает секции Kodex до распределения по ролям. В первом сообщении отправляются текст сотрудника и задание. Остальные секции передаются отдельно. Системные сообщения OpenCode, память, навыки и схемы инструментов зависят от запуска. Сервер проверит право на просмотр и давность входа."
              : "The full example shows Kodex sections before role assignment. Employee text and the task form the first message. Other sections are sent separately. OpenCode system messages, memory, skills and tool schemas depend on the run. The server checks permission and recent sign-in."
          }}
        </p>
        <button
          v-if="!full"
          class="button"
          type="button"
          :disabled="!!request || !source.trim()"
          @click="load(true)"
        >
          {{
            request
              ? $t("agents.liveInstructionUpdating")
              : ru
                ? "Показать полный пример"
                : "Show full example"
          }}
        </button>
        <button v-else class="button" type="button" @click="clear">
          {{ ru ? "Скрыть полный пример" : "Hide full example" }}
        </button>
        <ProblemNotice v-if="error" :problem="error" compact />
      </template>
    </details>
  </div>
</template>
<style scoped>
.task-guide {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  min-width: 0;
  gap: 8px;
  background: var(--surface);
  border: 1px solid var(--border);
  border-radius: 8px;
  padding: 12px;
  margin-block: 8px;
  font-size: 13px;
  overflow-wrap: anywhere;
}
.task-guide__overflow {
  margin: 0;
  color: var(--danger);
}
.task-guide__line {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  align-items: center;
}
.task-guide__estimate,
.task-guide small {
  color: var(--muted);
}
.task-guide summary {
  cursor: pointer;
  font-weight: 600;
}
.task-guide ol {
  padding-inline-start: 22px;
  max-height: 42vh;
  overflow: auto;
}
.task-guide li {
  padding-block: 3px;
}
.task-guide pre {
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  line-height: 1.55;
  margin-bottom: 8px;
}
</style>
