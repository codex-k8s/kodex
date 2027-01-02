<script setup lang="ts">
import { computed, onBeforeUnmount, reactive, ref, useId, watch } from "vue";
import { useI18n } from "vue-i18n";
import { type AppProblem, asProblem } from "@/shared/api/problem";
import { requestConfirmation } from "@/shared/ui/confirmation";
import ModalDialog from "@/shared/ui/ModalDialog.vue";
import ProblemNotice from "@/shared/ui/ProblemNotice.vue";
import RuleBranch from "./RuleBranch.vue";
import RuleTargetPicker from "./RuleTargetPicker.vue";
import {
  addBranch,
  eventTypes,
  exampleEvent,
  maxBranches,
  newRule,
  newTarget,
  samplePaths,
  validateRule,
  type RuleDecision,
  type RecipientOption,
  recipientAvailable,
  type RuleForm,
} from "./form";

const props = defineProps<{
  projectRef: string;
  initial?: RuleForm;
  recipients: readonly RecipientOption[];
  busy: boolean;
  problem?: AppProblem;
  preview: (
    form: RuleForm,
    sample: string,
    signal: AbortSignal,
  ) => Promise<RuleDecision[]>;
}>();
const emit = defineEmits<{ close: []; save: [rule: RuleForm]; change: [] }>();
const { t } = useI18n();
const prefix = "event-rule-" + useId();
const listId = prefix + "-paths";
const initial = JSON.stringify(props.initial ?? newRule());
const form = reactive(JSON.parse(initial) as RuleForm);
const sample = ref("");
const types = computed(() =>
  form.source === "WEBHOOK" ? eventTypes(form.eventTypes) : undefined,
);
const paths = computed(() => samplePaths(sample.value, types.value));
const error = computed(
  () =>
    validateRule(form) ??
    (form.branches.some(
      (branch) =>
        branch.kind === "WEBHOOK" &&
        !recipientAvailable(branch, props.recipients),
    )
      ? "recipient"
      : undefined),
);
const sampleError = computed(
  () => sample.value.length > 0 && paths.value === undefined,
);
const results = ref<RuleDecision[]>();
const previewProblem = ref<AppProblem>();
const calculating = ref(false);
const touched = ref(false);
let controller: AbortController | undefined;
let confirming = false;
const lifecycle = new AbortController();
onBeforeUnmount(() => lifecycle.abort());
function clearPreview() {
  controller?.abort();
  calculating.value = false;
  results.value = undefined;
  previewProblem.value = undefined;
}
onBeforeUnmount(clearPreview);
watch(sample, clearPreview, { flush: "sync" });
watch(
  form,
  () => {
    clearPreview();
    emit("change");
  },
  { flush: "sync" },
);

async function calculate() {
  if (props.busy || calculating.value) return;
  touched.value = true;
  if (error.value || !paths.value) return;
  clearPreview();
  const current = new AbortController();
  controller = current;
  calculating.value = true;
  try {
    const response = await props.preview(form, sample.value, current.signal);
    if (!current.signal.aborted) results.value = response;
  } catch (e) {
    if (!current.signal.aborted) previewProblem.value = asProblem(e);
  } finally {
    if (!current.signal.aborted) calculating.value = false;
  }
}
function save() {
  touched.value = true;
  if (!props.busy && !calculating.value && !error.value) emit("save", form);
}
async function close() {
  if (props.busy || confirming) return;
  if (JSON.stringify(form) === initial) {
    emit("close");
    return;
  }
  confirming = true;
  const confirmed = await requestConfirmation(
    {
      title: t("automations.unsavedChanges"),
      message: t("automations.discardChanges"),
      confirmLabel: t("automations.closeWithoutSaving"),
      cancelLabel: t("automations.continueEditing"),
      tone: "danger",
    },
    lifecycle.signal,
  );
  confirming = false;
  if (confirmed) emit("close");
}

function move(index: number, offset: number) {
  const next = index + offset;
  const branch = form.branches[index];
  if (
    !branch ||
    branch.default ||
    !form.branches[next] ||
    form.branches[next].default
  )
    return;
  form.branches.splice(index, 1);
  form.branches.splice(next, 0, branch);
}
function remove(index: number) {
  if (
    form.branches.length < 2 ||
    (form.branches.length === 2 && index === 0 && form.branches[1]?.default)
  )
    return;
  form.branches.splice(index, 1);
}
function switchSource(event: Event) {
  const kind = (event.target as HTMLSelectElement).value;
  if (kind !== "WEBHOOK" && kind !== "RUN_FINISHED") return;
  form.source = kind;
  sample.value = "";
  if (kind === "WEBHOOK")
    for (const branch of form.branches) {
      branch.files = [];
      if (branch.kind === "WEBHOOK") {
        branch.kind = "AGENT";
        branch.target = newTarget();
        branch.connectionRef = "";
        branch.connectionVersion = undefined;
      }
    }
}
</script>
<template>
  <ModalDialog
    :title="props.initial ? t('eventRules.editRule') : t('eventRules.newRule')"
    :busy="busy"
    size="lg"
    @close="close"
  >
    <form
      :id="prefix"
      class="rule-editor"
      autocomplete="off"
      :inert="busy"
      @submit.prevent="save"
    >
      <section>
        <div class="rule-grid">
          <label class="field">
            <span>{{ t("eventRules.name") }}</span>
            <input
              v-model="form.name"
              required
              maxlength="160"
              data-dialog-initial-focus
            />
          </label>
          <label class="field">
            <span>{{ t("eventRules.source") }}</span>
            <select
              :value="form.source"
              :disabled="!!props.initial"
              @change="switchSource"
            >
              <option value="WEBHOOK">{{ t("eventRules.inbound") }}</option>
              <option value="RUN_FINISHED">
                {{ t("eventRules.finished") }}
              </option>
            </select>
          </label>
        </div>
        <template v-if="form.source === 'WEBHOOK'">
          <label class="field">
            <span>{{ t("eventRules.eventTypes") }}</span>
            <input
              v-model="form.eventTypes"
              required
              placeholder="ticket.created, ticket.updated"
            />
          </label>
          <small>{{ t("eventRules.sourceHint") }}</small>
        </template>
        <template v-else>
          <div class="rule-grid">
            <label class="field">
              <span>{{ t("eventRules.sourceKind") }}</span>
              <select
                :value="form.sourceTarget.type"
                @change="
                  form.sourceTarget = newTarget(
                    form.sourceTarget.type === 'AGENT' ? 'WORKFLOW' : 'AGENT',
                  )
                "
              >
                <option value="AGENT">{{ t("eventRules.agent") }}</option>
                <option value="WORKFLOW">{{ t("eventRules.workflow") }}</option>
              </select>
            </label>
            <RuleTargetPicker
              v-model="form.sourceTarget"
              :project-ref="projectRef"
              :label="t('eventRules.sourceTarget')"
            />
          </div>
          <div class="rule-row">
            <strong>{{ t("eventRules.sourceState") }}</strong>
            <label
              v-for="state in ['SUCCEEDED', 'FAILED', 'CANCELLED']"
              :key="state"
            >
              <input v-model="form.outcomes" type="checkbox" :value="state" />{{
                t("states." + state)
              }}
            </label>
          </div>
        </template>
      </section>

      <section>
        <div class="rule-grid">
          <label class="field">
            <span>{{ t("eventRules.mode") }}</span>
            <select v-model="form.mode">
              <option value="FIRST">{{ t("eventRules.FIRST") }}</option>
              <option value="ALL">{{ t("eventRules.ALL") }}</option>
            </select>
          </label>
          <label class="field">
            <span>{{ t("eventRules.limit") }}</span>
            <input
              v-model.number="form.maxConcurrent"
              type="number"
              min="1"
              step="1"
              required
            />
          </label>
          <label class="field">
            <span>{{ t("eventRules.attempts") }}</span>
            <input
              v-model.number="form.maxAttempts"
              type="number"
              min="1"
              step="1"
              required
            />
          </label>
        </div>
        <small>{{ t("eventRules.modeHelp") }}</small>
      </section>
      <section>
        <label class="field">
          <span>{{ t("eventRules.sample") }}</span>
          <textarea
            v-model="sample"
            spellcheck="false"
            rows="5"
            autocomplete="off"
            class="rule-json"
          ></textarea>
        </label>
        <small>{{ t("eventRules.sampleHelp") }}</small>
        <button
          type="button"
          class="button"
          :disabled="!!sample"
          @click="sample = exampleEvent(form.source, types?.[0] || undefined)"
        >
          {{ t("eventRules.preset") }}
        </button>
        <p v-if="sampleError" class="field-error" role="alert">
          {{
            t(
              form.source === "WEBHOOK"
                ? "eventRules.incomingSample"
                : "eventRules.previewRequired",
            )
          }}
        </p>
        <datalist :id="listId">
          <option v-for="path in paths" :key="path" :value="path" />
        </datalist>
      </section>
      <RuleBranch
        v-for="(branch, index) in form.branches"
        :key="index"
        :model-value="branch"
        :index="index"
        :count="form.branches.length"
        :has-default="!!form.branches.at(-1)?.default"
        :path-list="listId"
        :project-ref="projectRef"
        :recipients="recipients"
        :support-files="form.source === 'RUN_FINISHED'"
        @update:model-value="form.branches[index] = $event"
        @move="move(index, $event)"
        @remove="remove(index)"
      />
      <button
        type="button"
        class="button"
        :disabled="form.branches.length >= maxBranches"
        @click="addBranch(form.branches)"
      >
        {{ t("eventRules.addBranch") }}
      </button>
      <section>
        <h3>{{ t("eventRules.previewResult") }}</h3>
        <p>{{ t("eventRules.previewHelp") }}</p>
        <button
          type="button"
          class="button"
          :disabled="calculating || !paths"
          @click="calculate"
        >
          {{ t("eventRules.preview") }}
        </button>
        <p v-if="touched && error" role="alert" class="field-error">
          {{ t("eventRules.error." + error) }}
        </p>
        <ProblemNotice
          v-if="previewProblem"
          :problem="previewProblem"
          compact
        />
        <ol v-if="results" role="status">
          <li v-for="decision in results" :key="decision.key">
            <strong>{{ decision.key }}</strong> ·
            {{ t("eventRules.reason." + decision.reason) }}
            <code v-if="decision.field">{{ decision.field }}</code>
            <pre v-if="decision.inputJson" class="rule-json">{{
              decision.inputJson
            }}</pre>
          </li>
        </ol>
      </section>
      <ProblemNotice v-if="problem" :problem="problem" compact />
    </form>
    <template #actions>
      <button type="button" class="button" :disabled="busy" @click="close">
        {{ t("common.cancel") }}
      </button>
      <button
        type="submit"
        class="button button--primary"
        :form="prefix"
        :disabled="busy || calculating"
      >
        {{ t("eventRules.saveDraft") }}
      </button>
    </template>
  </ModalDialog>
</template>
<style scoped>
.rule-editor,
.rule-editor > section {
  display: grid;
  min-width: 0;
  gap: 14px;
  overflow-wrap: anywhere;
}
.rule-editor > section {
  gap: 10px;
}
.rule-editor :deep(.rule-grid) {
  display: grid;
  gap: 10px;
  grid-template-columns: repeat(auto-fit, minmax(min(100%, 180px), 1fr));
  align-items: end;
  min-width: 0;
}
.rule-editor :deep(.rule-row) {
  display: flex;
  align-items: center;
  gap: 8px 14px;
  flex-wrap: wrap;
}
.rule-editor :deep(.rule-row label),
.rule-editor :deep(.rule-grid label:not(.field)) {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  min-height: 44px;
}
.rule-editor :deep(.field),
.rule-editor :deep(input),
.rule-editor :deep(select),
.rule-editor :deep(textarea) {
  min-width: 0;
  max-width: 100%;
}
.rule-editor :deep(small),
.rule-editor :deep(p:not(.field-error)) {
  color: var(--muted);
  font-size: 0.875rem;
}
.rule-editor :deep(h4),
.rule-editor :deep(h3),
.rule-editor :deep(p) {
  margin: 0;
}
.rule-editor > .button,
.rule-editor > section > .button {
  justify-self: start;
}
.rule-json {
  font-family: monospace;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  max-height: 240px;
  overflow: auto;
  min-width: 0;
}
</style>
