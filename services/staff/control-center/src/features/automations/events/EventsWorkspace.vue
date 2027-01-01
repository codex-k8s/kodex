<script setup lang="ts">
import { computed, onBeforeUnmount, ref, shallowRef, watch } from "vue";
import { useI18n } from "vue-i18n";
import type {
  AutomationAction,
  AutomationEvent,
  AutomationRule,
  AutomationReceiver,
  TestAutomationReceiverInput,
} from "@/shared/api/generated/openapi/types.gen";
import { supportViewRef } from "@/shared/api/support-context";
import { asProblem, type AppProblem } from "@/shared/api/problem";
import { requestConfirmation } from "@/shared/ui/confirmation";
import ProblemNotice from "@/shared/ui/ProblemNotice.vue";
import { eventLabel } from "./history";
import { useEventCatalog } from "./catalog";
import { editRule } from "./definition";
import type { RuleForm } from "./form";
import type { SigningMaterial, Registration } from "./signing";
import * as api from "./api";
import RuleDetails from "./RuleDetails.vue";
import RuleEditor from "./RuleEditor.vue";
import RuleReceivers from "./RuleReceivers.vue";
import RuleSigningDialog from "./RuleSigningDialog.vue";
import RuleTestDialog from "./RuleTestDialog.vue";
import RuleStatus from "./RuleStatus.vue";
import EventLog from "./EventLog.vue";

const props = defineProps<{
  projectRef: string;
  ruleRef: string;
  runRef: string;
}>();
const emit = defineEmits<{ select: [ref: string] }>();
const { t, locale } = useI18n();
const section = ref<"overview" | "versions" | "history" | "connections">(
  props.runRef || !props.ruleRef ? "history" : "overview",
);
const modal = shallowRef<
  | { kind: "EDITOR"; initial?: RuleForm; rule?: AutomationRule }
  | { kind: "INCOMING"; rule: AutomationRule }
  | { kind: "OUTGOING"; receiver: AutomationReceiver; initial: Registration }
  | { kind: "NEW" }
  | {
      kind: "TEST";
      receiver: AutomationReceiver;
      rule: AutomationRule;
      branch: string;
    }
>();
const busy = ref(false);
const {
  canCreate,
  canManageReceivers,
  owner,
  rules,
  history,
  versions,
  receivers,
  selectedRef,
  selected,
  loading,
  problem,
  load,
  select,
  refresh,
} = useEventCatalog(
  () => props.projectRef,
  () => props.ruleRef,
  () => props.runRef,
  () => section.value === "history",
  () => busy.value || !!modal.value,
);
const allowed = computed(
  () => canCreate.value && !!owner.value && !supportViewRef(),
);
const recipients = computed(() =>
  receivers.value.filter((item) => item.enabled),
);
const failure = ref<AppProblem>();
const notice = ref("");
const copyName = ref("");
const locked = computed(() => busy.value || loading.value);
const commandKeys = ["PUBLISH", "PAUSE", "RESUME", "ARCHIVE"] as const;
const selectedCommands = computed(() =>
  commandKeys.filter((key) => selected.value?.nextActions.includes(key)),
);
const selectedSource = computed(
  () =>
    selected.value?.draft?.source ??
    selected.value?.currentRevision?.rule.source,
);
const lifecycle = new AbortController();
onBeforeUnmount(() => lifecycle.abort());

function close() {
  modal.value = undefined;
  failure.value = undefined;
}
watch([owner, selectedRef], () => {
  close();
  if (!canManageReceivers.value && section.value === "connections")
    section.value = "history";
  copyName.value = "";
  notice.value = "";
});
watch([selected, receivers, problem, busy], () => {
  const view = modal.value;
  if (!view || busy.value) return;
  if (
    problem.value ||
    ("rule" in view &&
      view.rule &&
      (selected.value?.ref !== view.rule.ref ||
        selected.value.version !== view.rule.version ||
        (view.kind !== "TEST" &&
          !selected.value.nextActions.includes(
            view.kind === "EDITOR" ? "EDIT" : "ROTATE_KEY",
          )))) ||
    ("receiver" in view &&
      !receivers.value.some(
        (item) =>
          item.ref === view.receiver.ref &&
          item.version === view.receiver.version &&
          item.nextActions.includes(view.kind === "TEST" ? "TEST" : "EDIT"),
      ))
  ) {
    close();
    notice.value = t("eventRules.stale");
  }
});

async function choose(reference: string) {
  if (locked.value) return;
  // Выбор правила уже загружает журнал вместе со сводкой.
  const loadingRule = select(reference);
  section.value = reference ? "overview" : "history";
  emit("select", reference);
  await loadingRule;
}
function openEditor(rule?: AutomationRule) {
  if (
    locked.value ||
    !allowed.value ||
    (rule && !rule.nextActions.includes("EDIT"))
  )
    return;
  close();
  try {
    const snapshot = rule?.draft ?? rule?.currentRevision?.rule;
    if (rule && !snapshot) throw new Error("Automation revision is absent");
    modal.value = {
      kind: "EDITOR",
      rule,
      initial: snapshot ? editRule(snapshot) : undefined,
    };
  } catch (error) {
    failure.value = asProblem(error);
  }
}
function openSigning(receiver?: AutomationReceiver) {
  if (!allowed.value || !canManageReceivers.value || locked.value) return;
  close();
  if (!receiver) {
    modal.value = { kind: "NEW" };
    return;
  }
  if (
    !receiver.nextActions.includes("EDIT") ||
    (receiver.authScheme !== "HMAC_SHA256" &&
      receiver.authScheme !== "HMAC_SHA256_BEARER")
  )
    return;
  modal.value = {
    kind: "OUTGOING",
    receiver,
    initial: {
      origin: receiver.origin,
      path: receiver.path,
      name: receiver.name,
      authScheme: receiver.authScheme,
      idempotent: receiver.idempotent,
    },
  };
}
function openTest(receiver: AutomationReceiver, branch: string) {
  if (
    !allowed.value ||
    locked.value ||
    !selected.value ||
    !receiver.enabled ||
    !receiver.nextActions.includes("TEST")
  )
    return;
  close();
  modal.value = { kind: "TEST", rule: selected.value, receiver, branch };
}
function preview(form: RuleForm, sample: string, signal: AbortSignal) {
  return api.previewRule(props.projectRef, form, sample, signal);
}

// Снимок формы сохраняет исходную версию. Изменение доступа или проекта
// прекращает показ результата запроса из предыдущей области.
async function apply(work: () => Promise<AutomationRule> | Promise<void>) {
  if (!allowed.value || locked.value || problem.value) return;
  const scope = owner.value;
  busy.value = true;
  failure.value = undefined;
  notice.value = "";
  try {
    const rule = await work();
    if (owner.value !== scope || lifecycle.signal.aborted) return;
    close();
    if (rule) {
      selectedRef.value = rule.ref;
      section.value = "overview";
      emit("select", rule.ref);
    }
    await refresh();
  } catch (error) {
    if (owner.value !== scope || lifecycle.signal.aborted) return;
    failure.value = asProblem(error);
    if ([403, 404, 409, 412].includes(failure.value.status)) await refresh();
  } finally {
    busy.value = false;
  }
}
async function confirm(
  key:
    | api.RuleCommand
    | "ENABLE"
    | "DISABLE"
    | "CANCEL"
    | "REPROCESS"
    | "RETRY",
  name: string,
) {
  if (!allowed.value || locked.value) return false;
  return requestConfirmation(
    {
      title: t("eventRules.command." + key),
      message: name + "\n" + t("eventRules.confirm." + key),
      confirmLabel: t("eventRules.command." + key),
      tone:
        key === "PUBLISH" || key === "RESUME" || key === "ENABLE"
          ? "primary"
          : "danger",
    },
    lifecycle.signal,
  );
}
async function runCommand(rule: AutomationRule, command: api.RuleCommand) {
  if (!(await confirm(command, rule.name))) return;
  if (
    selected.value?.ref !== rule.ref ||
    selected.value.version !== rule.version ||
    !selected.value.nextActions.includes(command)
  )
    return;
  await apply(() => api.commandRule(rule, command));
}
function restore(rule: AutomationRule) {
  const name = copyName.value.trim();
  if (!name || !rule.nextActions.includes("RESTORE")) return;
  void apply(() => api.restoreRule(rule, name));
}
function save(form: RuleForm) {
  const view = modal.value;
  if (view?.kind !== "EDITOR") return;
  void apply(() => api.saveRule(props.projectRef, form, view.rule));
}
async function sign(keys: SigningMaterial, registration?: Registration) {
  const view = modal.value;
  if (!view) return;
  if (view.kind === "INCOMING")
    await apply(() => api.rotateKey(view.rule, keys));
  else if (
    canManageReceivers.value &&
    registration &&
    (view.kind === "OUTGOING" || view.kind === "NEW")
  )
    await apply(async () => {
      await api.saveReceiver(
        props.projectRef,
        registration,
        keys,
        view.kind === "NEW" ? undefined : view.receiver,
      );
    });
}
async function toggle(receiver: AutomationReceiver) {
  const action = receiver.enabled ? "DISABLE" : "ENABLE";
  if (
    !(await confirm(action, receiver.name)) ||
    !receivers.value.some(
      (item) =>
        item.ref === receiver.ref &&
        item.version === receiver.version &&
        item.nextActions.includes(action),
    )
  )
    return;
  await apply(async () => {
    await api.enableReceiver(receiver);
  });
}
async function test(body: TestAutomationReceiverInput) {
  const view = modal.value;
  if (
    view?.kind !== "TEST" ||
    body.ruleRef !== view.rule.ref ||
    body.branchKey !== view.branch
  )
    return;
  await apply(async () => {
    await api.sendTest(view.receiver, body);
    section.value = "history";
    notice.value = t("eventRules.testSent");
  });
}
async function eventCommand(
  event: AutomationEvent,
  command: "CANCEL" | "REPROCESS",
) {
  if (
    !(await confirm(command, eventLabel(event, t))) ||
    !history.value.items.some(
      (item) =>
        item.ref === event.ref &&
        item.version === event.version &&
        item.nextActions.includes(command),
    )
  )
    return;
  await apply(async () => {
    await api.changeEvent(props.projectRef, event, command);
  });
}
async function retry(action: AutomationAction) {
  if (
    !(await confirm("RETRY", action.branchKey)) ||
    !history.value.items.some((event) =>
      event.actions.some(
        (item) =>
          item.ref === action.ref &&
          item.version === action.version &&
          item.nextActions.includes("RETRY"),
      ),
    )
  )
    return;
  await apply(async () => {
    await api.retryBranch(props.projectRef, action);
  });
}
</script>
<template>
  <section
    class="event-workspace"
    :aria-label="t('eventRules.events')"
    :aria-busy="locked"
  >
    <div class="event-row">
      <button
        v-if="allowed"
        class="button button--primary"
        :disabled="locked"
        type="button"
        @click="openEditor()"
      >
        {{ t("eventRules.newRule") }}
      </button>
      <button class="button" :disabled="locked" type="button" @click="refresh">
        {{ t("eventRules.refresh") }}
      </button>
      <span v-if="runRef">{{ t("eventRules.filteredRun") }}</span>
    </div>
    <ProblemNotice v-if="problem" :problem="problem" @retry="refresh" />
    <ProblemNotice v-if="failure && !modal" :problem="failure" compact />
    <p v-if="notice" role="status">{{ notice }}</p>
    <div v-if="owner && !problem" class="event-workspace__grid">
      <nav :aria-label="t('eventRules.rules')" class="event-workspace__list">
        <button
          type="button"
          :aria-pressed="!selectedRef"
          :disabled="busy"
          @click="choose('')"
        >
          {{ t("eventRules.allRules") }}
        </button>
        <button
          v-for="rule in rules.items"
          :key="rule.ref"
          type="button"
          :aria-pressed="selectedRef === rule.ref"
          :disabled="busy"
          @click="choose(rule.ref)"
        >
          <strong>{{ rule.name }}</strong>
          <small
            ><RuleStatus :state="rule.state" /> · v{{ rule.version }}</small
          >
        </button>
        <button
          v-if="rules.nextPageToken"
          type="button"
          class="button"
          :disabled="locked"
          @click="load('rules')"
        >
          {{ t("eventRules.more") }}
        </button>
        <p v-if="!rules.items.length && !loading">
          {{ t("eventRules.noRules") }}
        </p>
      </nav>
      <div class="event-workspace__detail">
        <div v-if="selected" class="event-row">
          <h2>{{ selected.name }}</h2>
          <RuleStatus :state="selected.state" />
          <small v-if="selected.draft">{{ t("eventRules.draftEdited") }}</small>
        </div>
        <div class="event-row">
          <template
            v-for="tab in [
              'overview',
              'versions',
              'history',
              'connections',
            ] as const"
            :key="tab"
          >
            <button
              v-if="
                tab === 'connections'
                  ? canManageReceivers
                  : selected || tab === 'history'
              "
              type="button"
              class="button"
              :aria-pressed="section === tab"
              :disabled="locked"
              @click="section = tab"
            >
              {{ t("eventRules." + tab) }}
            </button>
          </template>
        </div>
        <template v-if="section === 'overview' && selected">
          <template v-if="selectedSource?.kind === 'WEBHOOK' && allowed">
            <label v-if="selected.endpoint" class="field">
              <span>{{ t("eventRules.endpoint") }}</span>
              <input
                type="text"
                readonly
                :value="selected.endpoint"
                @focus="($event.target as HTMLInputElement).select()"
              />
            </label>
            <p v-else-if="selected.state === 'DRAFT'">
              {{ t("eventRules.noEndpoint") }}
            </p>
          </template>
          <section v-if="selected.draft">
            <h3>{{ t("eventRules.draft") }}</h3>
            <RuleDetails
              :project-ref="projectRef"
              :rule="selected.draft"
              :receivers="receivers"
            />
          </section>
          <section v-if="selected.currentRevision">
            <h3>
              {{ t("eventRules.published") }} · v{{
                selected.currentRevision.revision
              }}
            </h3>
            <RuleDetails
              :project-ref="projectRef"
              :rule="selected.currentRevision.rule"
              :receivers="receivers"
            />
          </section>
          <div v-if="allowed" class="event-row">
            <button
              v-if="selected.nextActions.includes('EDIT')"
              type="button"
              class="button"
              :disabled="locked"
              @click="openEditor(selected)"
            >
              {{ t("eventRules.editRule") }}
            </button>
            <button
              v-if="
                selected.nextActions.includes('ROTATE_KEY') &&
                selectedSource?.kind === 'WEBHOOK'
              "
              type="button"
              class="button"
              :disabled="locked"
              @click="modal = { kind: 'INCOMING', rule: selected }"
            >
              {{ t("eventRules.rotateKey") }}
            </button>
            <button
              v-for="key in selectedCommands"
              :key="key"
              type="button"
              class="button"
              :class="{ 'button--primary': key === 'PUBLISH' }"
              :disabled="locked"
              @click="runCommand(selected, key)"
            >
              {{ t("eventRules.command." + key) }}
            </button>
          </div>
          <form
            v-if="allowed && selected.nextActions.includes('RESTORE')"
            class="event-row"
            @submit.prevent="restore(selected)"
          >
            <label class="field">
              <span>{{ t("eventRules.copyName") }}</span>
              <input
                v-model="copyName"
                required
                maxlength="160"
                autocomplete="off"
              />
            </label>
            <button
              class="button"
              type="submit"
              :disabled="locked || !copyName.trim()"
            >
              {{ t("eventRules.command.RESTORE") }}
            </button>
            <small>{{ t("eventRules.restoreHint") }}</small>
          </form>
        </template>
        <template v-if="section === 'versions' && selected">
          <p v-if="!versions.items.length && !loading">
            {{ t("eventRules.noRevisions") }}
          </p>
          <details v-for="version in versions.items" :key="version.revision">
            <summary>
              {{ t("eventRules.version", { n: version.revision }) }} ·
              {{ new Date(version.createdAt).toLocaleString(locale) }}
            </summary>
            <RuleDetails
              :project-ref="projectRef"
              :rule="version.rule"
              :receivers="receivers"
            />
            <code>{{ version.digest }}</code>
          </details>
          <button
            v-if="versions.nextPageToken"
            class="button"
            type="button"
            :disabled="locked"
            @click="load('versions')"
          >
            {{ t("eventRules.more") }}
          </button>
        </template>
        <EventLog
          v-if="section === 'history'"
          :project-ref="projectRef"
          :items="history.items"
          :busy="locked"
          :allowed="allowed"
          :more="!!history.nextPageToken"
          :rules="rules.items"
          @rule="choose"
          @more="load('history')"
          @command="eventCommand"
          @retry="retry"
        />
        <RuleReceivers
          v-if="section === 'connections' && canManageReceivers"
          :items="receivers"
          :allowed="allowed"
          :busy="locked"
          :selected="selected"
          @sign="openSigning"
          @toggle="toggle"
          @test="openTest"
        />
      </div>
    </div>
    <template v-if="modal && allowed">
      <RuleEditor
        v-if="modal.kind === 'EDITOR'"
        :initial="modal.initial"
        :busy="locked"
        :problem="failure"
        :project-ref="projectRef"
        :recipients="recipients"
        :preview="preview"
        @save="save"
        @close="close"
        @change="failure = undefined"
      />
      <RuleTestDialog
        v-else-if="modal.kind === 'TEST'"
        :receiver="modal.receiver"
        :rule="modal.rule"
        :branch="modal.branch"
        :busy="locked"
        :problem="failure"
        @close="close"
        @submit="test"
      />
      <RuleSigningDialog
        v-else
        :initial="modal.kind === 'OUTGOING' ? modal.initial : undefined"
        :title="modal.kind === 'INCOMING' ? modal.rule.name : undefined"
        :mode="modal.kind"
        :busy="locked"
        :problem="failure"
        :submit="sign"
        @close="close"
      />
    </template>
  </section>
</template>
<style scoped>
.event-workspace {
  display: grid;
  align-content: start;
  gap: 14px;
  min-width: 0;
  min-height: 0;
  overflow: auto;
  container-type: inline-size;
  padding-bottom: 24px;
}
.event-workspace__grid {
  display: grid;
  grid-template-columns: minmax(210px, 30%) minmax(0, 1fr);
  align-items: start;
  gap: 16px;
  min-width: 0;
}
.event-workspace__list,
.event-workspace__detail {
  display: grid;
  gap: 10px;
  min-width: 0;
  background: var(--surface);
  padding: 14px;
  border: 1px solid var(--border);
  border-radius: 10px;
  overflow-wrap: anywhere;
}
.event-workspace__list > button {
  display: grid;
  min-width: 0;
  justify-items: start;
  text-align: start;
  gap: 6px;
  min-height: 44px;
  background: transparent;
  padding: 10px;
  border: 1px solid var(--border);
  border-radius: 8px;
  color: inherit;
  cursor: pointer;
  overflow-wrap: anywhere;
}
.event-workspace [aria-pressed="true"] {
  border-color: var(--accent);
  color: var(--accent);
  background: var(--accent-soft);
}
.event-workspace :deep(.rule-version-hint) {
  color: var(--warning);
  overflow-wrap: anywhere;
}
.event-workspace :deep(.event-row) {
  display: flex;
  align-items: center;
  gap: 8px 12px;
  flex-wrap: wrap;
  min-width: 0;
}
.event-workspace :deep(.button) {
  white-space: normal;
  overflow-wrap: anywhere;
  min-height: 44px;
}
.event-workspace small,
.event-workspace p {
  color: var(--muted);
  font-size: 0.875rem;
}
.event-workspace h2,
.event-workspace h3,
.event-workspace p {
  margin: 0;
}
.event-workspace h2 {
  font-size: 1.125rem;
}
.event-workspace h3 {
  font-size: 1rem;
  margin-bottom: 8px;
}
.event-workspace summary {
  min-height: 44px;
  cursor: pointer;
}
.event-workspace__detail > * {
  min-width: 0;
}
@container (max-width:720px) {
  .event-workspace__grid {
    grid-template-columns: minmax(0, 1fr);
  }
  .event-workspace__list {
    max-height: 30dvh;
    overflow: auto;
  }
}
</style>
