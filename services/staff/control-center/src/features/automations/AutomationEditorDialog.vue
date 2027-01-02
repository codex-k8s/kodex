<script setup lang="ts">
import VoiceTextarea from "@/shared/ui/VoiceTextarea.vue";
import { CalendarClock, Save } from "@lucide/vue";
import { computed, onMounted, reactive, ref, useId, watch } from "vue";
import { useI18n } from "vue-i18n";

import { scheduleInput } from "@/features/automations/model";
import { loadSchedulePreview } from "@/features/automations/api";
import AutomationPromptPreview from "./AutomationPromptPreview.vue";
import {
  automationTimezoneOptions,
  scheduleTimePreview,
} from "./prompt-preview";
import {
  createExecutionTargetPickerLoader,
  targetRefAfterTypeChange,
  type ExecutionTargetPickerOption,
} from "@/shared/api/execution-target-picker";
import type {
  Schedule,
  ScheduleInput,
  SchedulePreview,
  UserSummary,
} from "@/shared/api/generated/openapi/types.gen";
import { asProblem, type AppProblem } from "@/shared/api/problem";
import AsyncEntityPicker from "@/shared/ui/AsyncEntityPicker.vue";
import type { AsyncEntityOption } from "@/shared/ui/async-entity-picker";
import { requestConfirmation } from "@/shared/ui/confirmation";
import ModalDialog from "@/shared/ui/ModalDialog.vue";
import ProblemNotice from "@/shared/ui/ProblemNotice.vue";

const props = defineProps<{
  busy?: boolean;
  problem?: AppProblem;
  projectRef: string;
  schedule?: Schedule;
  draftTargetName?: string;
  currentUser?: UserSummary;
}>();
const emit = defineEmits<{
  change: [];
  close: [];
  submit: [input: ScheduleInput, current?: Schedule];
}>();
const { locale, t } = useI18n();
const fieldPrefix = `automation-editor-${useId()}`;
// Версия зафиксирована при открытии. Обновление каталога не позволяет
// перезаписать чужое изменение тем же открытым черновиком.
const baseline = props.schedule;
const initial =
  baseline?.draft ?? (baseline ? scheduleInput(baseline) : undefined);
const baseInput = { ...(initial?.input ?? {}) };
const selectedTarget = ref<ExecutionTargetPickerOption>();
const form = reactive({
  name: initial?.name ?? "",
  targetType: initial?.targetType ?? ("AGENT" as "AGENT" | "WORKFLOW"),
  targetRef: initial?.targetRef ?? "",
  preset: initial?.preset ?? ("DAILY" as ScheduleInput["preset"]),
  cronExpression: initial?.cronExpression ?? "",
  misfirePolicy:
    initial?.misfirePolicy ?? ("COALESCE" as ScheduleInput["misfirePolicy"]),
  overlapPolicy:
    initial?.overlapPolicy ?? ("FORBID" as ScheduleInput["overlapPolicy"]),
  automationText: initial?.automationText ?? "",
  timeOfDay: initial?.timeOfDay ?? "09:00",
  dayOfWeek:
    initial?.dayOfWeek ?? ("MONDAY" as NonNullable<ScheduleInput["dayOfWeek"]>),
  timezone:
    initial?.timezone ||
    Intl.DateTimeFormat().resolvedOptions().timeZone ||
    "UTC",
  sessionPolicy:
    initial?.sessionPolicy ??
    ("NEW_EACH_RUN" as ScheduleInput["sessionPolicy"]),
  notificationPolicy:
    initial?.notificationPolicy ??
    ("CONTROL_CENTER_ONLY" as ScheduleInput["notificationPolicy"]),
});
const initialForm = JSON.stringify(form);
let confirmingClose = false;

async function close(): Promise<void> {
  if (props.busy || confirmingClose) return;
  if (JSON.stringify(form) === initialForm) {
    emit("close");
    return;
  }
  confirmingClose = true;
  const confirmed = await requestConfirmation({
    title: t("automations.unsavedChanges"),
    message: t("automations.discardChanges"),
    confirmLabel: t("automations.closeWithoutSaving"),
    cancelLabel: t("automations.continueEditing"),
    tone: "danger",
  });
  confirmingClose = false;
  if (confirmed) emit("close");
}

const custom = computed(() =>
  locale.value.startsWith("en")
    ? {
        agent: "AI employee",
        editTitle: "Edit automation",
        schedule: "Schedule",
        task: "Task",
        nextTimes: "Next scheduled starts",
        cronLabel: "Schedule expression",
        advancedSchedule: "Advanced schedule",
        targetType: "Target type",
        versionHint: props.schedule
          ? `A draft based on version ${String(baseline?.version)} does not change the active schedule until published.`
          : "The automation will be created after server validation.",
        workflow: "Process",
      }
    : {
        agent: "ИИ-сотрудник",
        editTitle: "Изменить автоматизацию",
        schedule: "Расписание",
        task: "Задача",
        nextTimes: "Ближайшие запуски",
        cronLabel: "Выражение расписания",
        advancedSchedule: "Расширенное расписание",
        targetType: "Тип цели",
        versionHint: props.schedule
          ? `Черновик на основе версии ${String(baseline?.version)} изменит расписание только после публикации.`
          : "Автоматизация будет создана только после проверки сервером.",
        workflow: "Процесс",
      },
);
const timezoneOptions = computed(() =>
  automationTimezoneOptions(form.timezone),
);
const preview = ref<SchedulePreview>();
const previewProblem = ref<AppProblem>();
const previewBusy = ref(false);
const schedulePreviewInput = computed(() => scheduleTimePreview(form));
function formatOccurrence(time: string): string {
  return new Intl.DateTimeFormat(locale.value, {
    timeZone: form.timezone,
    weekday: "short",
    day: "2-digit",
    month: "short",
    hour: "2-digit",
    minute: "2-digit",
  }).format(new Date(time));
}
onMounted(() =>
  watch(
    schedulePreviewInput,
    (input, _previous, onCleanup) => {
      const controller = new AbortController();
      preview.value = undefined;
      previewProblem.value = undefined;
      previewBusy.value = true;
      const timer = setTimeout(() => {
        void loadSchedulePreview(input, controller.signal)
          .then((value) => {
            if (!controller.signal.aborted) preview.value = value;
          })
          .catch((error: unknown) => {
            if (!controller.signal.aborted)
              previewProblem.value = asProblem(error);
          })
          .finally(() => {
            if (!controller.signal.aborted) previewBusy.value = false;
          });
      }, 500);
      onCleanup(() => {
        clearTimeout(timer);
        controller.abort();
      });
    },
    { immediate: true },
  ),
);
const targetLoader = computed(() =>
  createExecutionTargetPickerLoader(props.projectRef, form.targetType),
);
const selectedTargetOption = computed<
  ExecutionTargetPickerOption | AsyncEntityOption | undefined
>(() => {
  if (selectedTarget.value?.ref === form.targetRef) return selectedTarget.value;
  if (
    props.schedule?.target.type === form.targetType &&
    props.schedule.target.ref === form.targetRef
  ) {
    return {
      ref: props.schedule.target.ref,
      title: props.schedule.target.displayName,
      meta: `v${String(props.schedule.targetVersion)}`,
    };
  }
  if (
    baseline?.draft?.targetRef === form.targetRef &&
    baseline.draft.targetType === form.targetType
  )
    return {
      ref: form.targetRef,
      title: props.draftTargetName || form.targetRef,
    };
  return undefined;
});

function selectTarget(
  option: ExecutionTargetPickerOption | AsyncEntityOption,
): void {
  if (!("target" in option) || !("targetType" in option)) return;
  if (option.targetType !== form.targetType) return;
  selectedTarget.value = option;
  form.targetRef = option.ref;
}

function selectTargetType(nextType: "AGENT" | "WORKFLOW"): void {
  const nextRef = targetRefAfterTypeChange(
    form.targetType,
    nextType,
    form.targetRef,
  );
  form.targetType = nextType;
  form.targetRef = nextRef;
  if (!nextRef) selectedTarget.value = undefined;
}

function handleTargetTypeChange(event: Event): void {
  const target = event.target;
  if (!(target instanceof HTMLSelectElement)) return;
  if (target.value === "AGENT" || target.value === "WORKFLOW")
    selectTargetType(target.value);
}

watch(
  () => props.projectRef,
  () => {
    form.targetRef = "";
    selectedTarget.value = undefined;
  },
);

const draftInput = computed<ScheduleInput>(() => ({
  name: form.name.trim(),
  targetType: form.targetType,
  targetRef: form.targetRef,
  preset: form.preset,
  ...(form.preset !== "CUSTOM"
    ? { timeOfDay: form.preset === "HOURLY" ? "00:00" : form.timeOfDay }
    : {}),
  ...(form.preset === "WEEKLY" ? { dayOfWeek: form.dayOfWeek } : {}),
  timezone: form.timezone,
  input: { ...baseInput },
  sessionPolicy: form.sessionPolicy,
  notificationPolicy: form.notificationPolicy,
  ...(form.preset === "CUSTOM"
    ? { cronExpression: form.cronExpression.trim() }
    : {}),
  dstGapPolicy: "SHIFT_FORWARD",
  dstFoldPolicy: "RUN_ONCE_EARLIEST",
  misfirePolicy: form.misfirePolicy,
  overlapPolicy: form.overlapPolicy,
  automationText: form.automationText,
  promptInputs: { ...initial?.promptInputs },
}));
watch(draftInput, () => emit("change"), { deep: true });
function submit(): void {
  if (
    props.busy ||
    confirmingClose ||
    previewBusy.value ||
    !preview.value ||
    previewProblem.value ||
    !form.automationText.trim()
  )
    return;
  const input: ScheduleInput = {
    ...draftInput.value,
    ...(form.preset === "CUSTOM"
      ? { cronExpression: preview.value.normalizedCronExpression }
      : {}),
  };
  emit("submit", input, baseline);
}
</script>

<template>
  <ModalDialog
    :title="schedule ? custom.editTitle : $t('automations.new')"
    :busy="busy"
    size="lg"
    @close="close"
  >
    <form
      id="automation-editor-form"
      class="automation-editor"
      :inert="busy"
      @submit.prevent="submit"
    >
      <div class="automation-editor__notice">
        <CalendarClock :size="18" aria-hidden="true" />
        <span>{{ custom.versionHint }}</span>
      </div>

      <section>
        <label class="field">
          <span>{{ $t("common.name") }}</span>
          <input
            :id="`${fieldPrefix}-name`"
            :name="`${fieldPrefix}-name`"
            v-model="form.name"
            required
            maxlength="160"
            autocomplete="off"
            data-dialog-initial-focus
          />
        </label>
        <div class="automation-editor__target-grid">
          <label class="field">
            <span>{{ custom.targetType }}</span>
            <select
              :value="form.targetType"
              :id="`${fieldPrefix}-target-type`"
              :name="`${fieldPrefix}-target-type`"
              @change="handleTargetTypeChange"
            >
              <option value="AGENT">{{ custom.agent }}</option>
              <option value="WORKFLOW">{{ custom.workflow }}</option>
            </select>
          </label>
          <div class="field">
            <span>{{ $t("common.target") }}</span>
            <AsyncEntityPicker
              :key="`${projectRef}:${form.targetType}`"
              v-model="form.targetRef"
              :load-page="targetLoader"
              :selected="selectedTargetOption"
              :trigger-label="$t('common.target')"
              :placeholder="$t('automations.chooseTarget')"
              :search-placeholder="$t('automations.chooseTarget')"
              @select="selectTarget"
            />
          </div>
        </div>
      </section>

      <section>
        <h3>{{ custom.schedule }}</h3>
        <div class="automation-editor__schedule-grid">
          <label class="field">
            <span>{{ $t("automations.preset") }}</span>
            <select
              v-model="form.preset"
              :id="`${fieldPrefix}-preset`"
              :name="`${fieldPrefix}-preset`"
            >
              <option value="HOURLY">{{ $t("automations.hourly") }}</option>
              <option value="DAILY">{{ $t("automations.daily") }}</option>
              <option value="WEEKDAYS">{{ $t("automations.weekdays") }}</option>
              <option value="WEEKLY">{{ $t("automations.weekly") }}</option>
              <option value="CUSTOM">Cron</option>
            </select>
          </label>
          <details v-if="form.preset === 'CUSTOM'" open>
            <summary>{{ custom.advancedSchedule }}</summary>
            <label class="field"
              ><span>Cron</span
              ><input
                :id="`${fieldPrefix}-cron`"
                :name="`${fieldPrefix}-cron`"
                v-model="form.cronExpression"
                class="automation-editor__cron"
                required
                maxlength="256"
                spellcheck="false"
            /></label>
          </details>
          <label
            v-if="form.preset !== 'HOURLY' && form.preset !== 'CUSTOM'"
            class="field"
          >
            <span>{{ $t("automations.timeOfDay") }}</span>
            <input
              v-model="form.timeOfDay"
              :id="`${fieldPrefix}-time`"
              :name="`${fieldPrefix}-time`"
              type="time"
              required
            />
          </label>
          <label v-if="form.preset === 'WEEKLY'" class="field">
            <span>{{ $t("automations.dayOfWeek") }}</span>
            <select
              v-model="form.dayOfWeek"
              :id="`${fieldPrefix}-day`"
              :name="`${fieldPrefix}-day`"
            >
              <option
                v-for="day in [
                  'MONDAY',
                  'TUESDAY',
                  'WEDNESDAY',
                  'THURSDAY',
                  'FRIDAY',
                  'SATURDAY',
                  'SUNDAY',
                ]"
                :key="day"
                :value="day"
              >
                {{ $t(`automations.day.${day}`) }}
              </option>
            </select>
          </label>
          <label class="field">
            <span>{{ $t("automations.timezone") }}</span>
            <select
              v-model="form.timezone"
              :id="`${fieldPrefix}-timezone`"
              :name="`${fieldPrefix}-timezone`"
              required
            >
              <option
                v-for="timezone in timezoneOptions"
                :key="timezone"
                :value="timezone"
              >
                {{ timezone }}
              </option>
            </select>
          </label>
        </div>
        <div class="automation-editor__schedule-grid">
          <label class="field"
            ><span>{{ $t("automations.misfire") }}</span
            ><select
              v-model="form.misfirePolicy"
              :id="`${fieldPrefix}-misfire`"
              :name="`${fieldPrefix}-misfire`"
            >
              <option
                v-for="value in ['COALESCE', 'CATCH_UP_ONE', 'SKIP']"
                :key="value"
                :value="value"
              >
                {{ $t(`automations.policies.${value}`) }}
              </option>
            </select></label
          >
          <label class="field"
            ><span>{{ $t("automations.overlap") }}</span
            ><select
              v-model="form.overlapPolicy"
              :id="`${fieldPrefix}-overlap`"
              :name="`${fieldPrefix}-overlap`"
            >
              <option value="FORBID">
                {{ $t("automations.policies.FORBID") }}
              </option>
              <option value="ALLOW">
                {{ $t("automations.policies.ALLOW") }}
              </option>
            </select></label
          >
        </div>
        <ProblemNotice v-if="previewProblem" :problem="previewProblem" />
        <p v-if="previewBusy" role="status">{{ $t("common.loading") }}</p>
        <div v-else-if="preview" class="automation-editor__preview">
          <p class="automation-editor__preview-label">{{ custom.nextTimes }}</p>
          <ol>
            <li v-for="time in preview.occurrences" :key="time">
              <time :datetime="time">{{ formatOccurrence(time) }}</time>
            </li>
          </ol>
          <p class="automation-editor__preview-expression">
            {{ custom.cronLabel }}:
            <code>{{ preview.normalizedCronExpression }}</code>
          </p>
        </div>
      </section>

      <section>
        <label class="field">
          <span>{{ custom.task }}</span>
          <VoiceTextarea
            v-model="form.automationText"
            :disabled="busy"
            rows="5"
            required
            maxlength="32768"
          ></VoiceTextarea>
        </label>
        <div class="automation-editor__policy-grid">
          <label class="field">
            <span>{{ $t("automations.sessionPolicy") }}</span>
            <select
              v-model="form.sessionPolicy"
              :id="`${fieldPrefix}-session-policy`"
              :name="`${fieldPrefix}-session-policy`"
            >
              <option value="NEW_EACH_RUN">
                {{ $t("automations.newSession") }}
              </option>
              <option value="CONTINUE_ONE">
                {{ $t("automations.continueSession") }}
              </option>
            </select>
          </label>
          <label class="field">
            <span>{{ $t("automations.notifications") }}</span>
            <select
              v-model="form.notificationPolicy"
              :id="`${fieldPrefix}-notification-policy`"
              :name="`${fieldPrefix}-notification-policy`"
            >
              <option value="CONTROL_CENTER_ONLY">
                {{ $t("automations.controlCenterOnly") }}
              </option>
              <option value="CONTROL_CENTER_AND_OPTIONAL_CHANNELS">
                {{ $t("automations.optionalChannels") }}
              </option>
            </select>
          </label>
        </div>
      </section>
      <AutomationPromptPreview
        :current-user="currentUser"
        :project-ref="projectRef"
        :draft="draftInput"
        :schedule="schedule"
        :disabled="busy"
      />
      <ProblemNotice v-if="problem" :problem="problem" compact />
    </form>
    <template #actions>
      <button class="button" type="button" :disabled="busy" @click="close">
        {{ $t("common.cancel") }}
      </button>
      <button
        class="button button--primary"
        form="automation-editor-form"
        type="submit"
        :disabled="
          busy ||
          previewBusy ||
          !preview ||
          Boolean(previewProblem) ||
          !form.automationText.trim()
        "
      >
        <Save :size="16" aria-hidden="true" />
        {{
          schedule ? $t("eventRules.saveScheduleDraft") : $t("common.create")
        }}
      </button>
    </template>
  </ModalDialog>
</template>

<style scoped>
.automation-editor__cron {
  font-family: monospace;
}
.automation-editor {
  display: grid;
  width: 100%;
  gap: 0;
}
.automation-editor__notice {
  display: flex;
  align-items: flex-start;
  gap: 9px;
  padding: 10px 12px;
  border: 1px solid var(--border);
  border-radius: 7px;
  color: var(--muted);
  background: var(--panel);
  font-size: 0.82rem;
}
.automation-editor section {
  display: grid;
  gap: 12px;
  padding: 18px 0;
  border-bottom: 1px solid var(--border);
}
.automation-editor section:last-of-type {
  border-bottom: 0;
}
.automation-editor h3 {
  margin: 0;
  font-size: 0.88rem;
}
.automation-editor__target-grid,
.automation-editor__policy-grid {
  display: grid;
  grid-template-columns: minmax(160px, 0.7fr) minmax(240px, 1.3fr);
  gap: 12px;
}
.automation-editor__target-grid :deep(.async-picker__trigger-row) {
  width: 100%;
}
.automation-editor__preview {
  padding: 12px;
  border: 1px solid var(--border);
  border-radius: 7px;
  background: var(--panel);
}
.automation-editor__preview-label {
  margin: 0 0 8px;
  font-weight: 600;
}
.automation-editor__preview ol {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(180px, 1fr));
  gap: 6px 16px;
  margin: 0;
  padding-left: 20px;
}
.automation-editor__preview-expression {
  margin: 10px 0 0;
  color: var(--muted);
  font-size: 0.78rem;
}
.automation-editor__schedule-grid {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 12px;
}
.automation-editor__schedule-grid + .automation-editor__schedule-grid {
  grid-template-columns: repeat(2, minmax(0, 1fr));
}
.automation-editor .field {
  min-width: 0;
}
.automation-editor .field > span {
  display: block;
  margin-bottom: 6px;
  color: var(--muted);
  font-size: 0.78rem;
  font-weight: 600;
}
.automation-editor input,
.automation-editor select,
.automation-editor :deep(textarea) {
  width: 100%;
}
.automation-editor :deep(textarea) {
  resize: vertical;
}
@media (max-width: 760px) {
  .automation-editor {
    width: auto;
  }
  .automation-editor__target-grid,
  .automation-editor__policy-grid,
  .automation-editor__schedule-grid {
    grid-template-columns: 1fr;
  }
  .automation-editor__schedule-grid + .automation-editor__schedule-grid {
    grid-template-columns: 1fr;
  }
}
</style>
