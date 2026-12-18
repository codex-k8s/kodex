<script setup lang="ts">
import { commandsBlockedByFiles } from "@/features/runtime/workspace-permissions";
import RuntimeSchedulingSummary from "@/features/runtime/RuntimeSchedulingSummary.vue";
import AgentEnvironmentSettings from "./AgentEnvironmentSettings.vue";
import { Layers3, Save, Search } from "@lucide/vue";
import { computed, onBeforeUnmount, ref, watch } from "vue";
import { useI18n } from "vue-i18n";

import { agentDetailCopy } from "@/features/agents/detail/copy";
import { needsEnvironmentBinding } from "@/features/agents/detail/environment-binding";
import type { ApplyBoundary } from "@/features/agents/detail/model";
import {
  bindRuntimeEnvironment,
  loadAgentRuntime,
  loadRuntimeEnvironment,
  searchRuntimeEnvironments,
} from "@/features/agents/detail/runtime-api";
import type { RuntimeEnvironmentSet } from "@/shared/api/generated/openapi/types.gen";
import { invalidSearchResult } from "@/shared/api/search-result";
import { asProblem, type AppProblem } from "@/shared/api/problem";
import AsyncState from "@/shared/ui/AsyncState.vue";
import AsyncEntityPicker from "@/shared/ui/AsyncEntityPicker.vue";
import type {
  AsyncEntityOption,
  AsyncEntityOptionPage,
} from "@/shared/ui/async-entity-picker";
import StatusBadge from "@/shared/ui/StatusBadge.vue";
import { environmentReadinessMessage } from "@/features/runtime/environment-readiness-message";

const props = defineProps<{
  agentRef: string;
  projectRef?: string;
  canEdit: boolean;
}>();
const emit = defineEmits<{
  "apply-state": [
    state: "APPLIED" | "DRAFT" | "RUNNING" | "FAILED",
    scope: string,
    boundary: ApplyBoundary,
  ];
}>();

const { locale, t } = useI18n();
const copy = computed(() => agentDetailCopy(locale.value));
const view = ref<Awaited<ReturnType<typeof loadAgentRuntime>>>();
const selectedEnvironment = ref("");
interface EnvironmentPickerOption extends AsyncEntityOption {
  environment: RuntimeEnvironmentSet;
}
const selectedCandidate = ref<EnvironmentPickerOption>();
const busy = ref(false);
const versionChanged = ref(false);
function commandsBlocked(environment: RuntimeEnvironmentSet): boolean {
  const policy = environment.currentVersion.policy;
  return (
    !!policy.managedWorkspace &&
    commandsBlockedByFiles(policy.resources.workspacePermissions)
  );
}
function expandedCommands(environment: RuntimeEnvironmentSet): boolean {
  const { managedWorkspace, resources } = environment.currentVersion.policy;
  const mode = resources.workspaceCommands?.mode;
  return !!managedWorkspace && (mode === "YOLO" || mode === "DENYLIST");
}
function inScope(environment: RuntimeEnvironmentSet): boolean {
  return props.projectRef
    ? environment.scopeKind === "PROJECT" &&
        environment.projectRef === props.projectRef
    : environment.scopeKind === "ORGANIZATION" && !environment.projectRef;
}
const exactBinding = computed(() => {
  const current = view.value;
  if (!current) return false;
  const { environmentBinding, environment } = current;
  return (
    inScope(environment) &&
    environmentBinding.agentRef === props.agentRef &&
    environmentBinding.environmentRef === environment.ref &&
    environmentBinding.versionRef === environment.currentVersion.ref
  );
});
const loading = ref(false);
const problem = ref<AppProblem>();
const currentEnvironmentHead = ref<RuntimeEnvironmentSet>();
let request: AbortController | undefined;

const dirty = computed(() => {
  const current = view.value;
  const candidate = selectedOption.value;
  return Boolean(
    props.canEdit &&
    current &&
    exactBinding.value &&
    candidate?.ref === selectedEnvironment.value &&
    candidate.environment.ref === candidate.ref &&
    candidate.environment.organizationRef ===
      current.environment.organizationRef &&
    candidate.environment.state === "ACTIVE" &&
    inScope(candidate.environment) &&
    needsEnvironmentBinding(
      current.environmentBinding.environmentRef,
      current.environmentBinding.versionRef,
      candidate.ref,
      candidate.environment.currentVersion.ref,
      candidate.environment.ready,
    ),
  );
});

function environmentLink(environment: RuntimeEnvironmentSet) {
  const projectRef = props.projectRef;
  if (
    !projectRef ||
    environment.scopeKind !== "PROJECT" ||
    environment.projectRef !== projectRef ||
    environment.organizationRef !== view.value?.environment.organizationRef ||
    !environment.nextActions.includes("OPEN")
  )
    return undefined;
  return {
    to: {
      name: "runtime-environment",
      params: { projectRef, environmentRef: environment.ref },
    },
    label: environment.nextActions.includes("UPDATE")
      ? "runtime.editEnvironment"
      : "runtime.viewEnvironment",
  } as const;
}

const currentEnvironmentLink = computed(() =>
  currentEnvironmentHead.value
    ? environmentLink(currentEnvironmentHead.value)
    : undefined,
);

// Для правки берём полномочия текущей публикации. Сводка остаётся привязана к сотруднику.
const timeoutEditor = computed(() => {
  const head = currentEnvironmentHead.value;
  const link = currentEnvironmentLink.value;
  if (
    !head ||
    !link ||
    !exactBinding.value ||
    !head.nextActions.includes("UPDATE")
  )
    return;
  return { ...link.to, hash: "#timeouts" };
});

const webReadStatus = computed(() => {
  const current = view.value;
  if (!current) return;
  const { environment } = current;
  if (!exactBinding.value) {
    return { badge: "UNAVAILABLE", reason: "bindingUnavailable" } as const;
  }
  if (environment.state !== "ACTIVE" || !environment.ready) {
    return { badge: "UNAVAILABLE", reason: "environmentUnavailable" } as const;
  }
  const { mode, rules } = environment.currentVersion.policy.network.webAccess;
  if (
    mode === "NONE" ||
    (mode.startsWith("ALLOWLIST") &&
      !rules.some((rule) => rule.httpMethods.includes("GET")))
  ) {
    return { badge: "DISABLED", reason: "getRuleRequired" } as const;
  }
  return { badge: "READY", reason: "limits" } as const;
});

function notify(state: "APPLIED" | "DRAFT" | "RUNNING" | "FAILED"): void {
  emit("apply-state", state, copy.value.environment.catalog, "next-turn");
}

function environmentOption(
  value: RuntimeEnvironmentSet,
): EnvironmentPickerOption {
  const toolNames = value.currentVersion.tools
    .slice(0, 3)
    .map((tool) => tool.name)
    .join(", ");
  return {
    ref: value.ref,
    title: value.name,
    description: [
      value.description,
      `${t("runtime.revision")} ${String(value.currentVersion.revision)}`,
      ...(value.currentVersion.policy.managedWorkspace
        ? [
            t(
              `runtime.commandModes.${value.currentVersion.policy.resources.workspaceCommands?.mode ?? "CORPORATE"}`,
            ),
          ]
        : []),
      expandedCommands(value) || commandsBlocked(value) ? "" : toolNames,
    ]
      .filter(Boolean)
      .join(" · "),
    meta: value.ready
      ? t(`states.${value.state}`)
      : t("runtime.environmentCannotBind"),
    environment: value,
  };
}

const selectedOption = computed<EnvironmentPickerOption | undefined>(() => {
  if (selectedCandidate.value?.ref === selectedEnvironment.value)
    return selectedCandidate.value;
  const environment = view.value?.environment;
  const head = currentEnvironmentHead.value;
  return environment?.ref === selectedEnvironment.value
    ? environmentOption(
        props.canEdit && head?.ready && head.state === "ACTIVE"
          ? head
          : environment,
      )
    : undefined;
});

const candidateEnvironmentLink = computed(() => {
  const environment = selectedOption.value?.environment;
  return environment && environment.ref !== view.value?.environment.ref
    ? environmentLink(environment)
    : undefined;
});

async function loadCurrentEnvironmentHead(controller: AbortController) {
  currentEnvironmentHead.value = undefined;
  const current = view.value;
  const { agentRef, projectRef } = props;
  if (!projectRef || !current) return;
  // Карточка сохраняет закреплённую ревизию, а каталог предлагает актуальную.
  const environmentRef = current.environmentBinding.environmentRef;
  try {
    const environment = await loadRuntimeEnvironment(
      environmentRef,
      controller.signal,
    );
    if (
      request === controller &&
      !controller.signal.aborted &&
      props.agentRef === agentRef &&
      props.projectRef === projectRef &&
      view.value === current &&
      environment.ref === environmentRef &&
      current.environment.ref === environmentRef &&
      current.environment.currentVersion.ref ===
        current.environmentBinding.versionRef &&
      environmentLink(environment)
    )
      currentEnvironmentHead.value = environment;
  } catch {
    // Недоступное окружение не скрывает закреплённую ревизию агента.
  }
}

function sync(controller: AbortController): void {
  const current = view.value;
  if (!current) return;
  if (!exactBinding.value) {
    notify("FAILED");
    return;
  }
  selectedEnvironment.value = current.environment.ref;
  selectedCandidate.value = undefined;
  notify("APPLIED");
  void loadCurrentEnvironmentHead(controller);
}

async function load(): Promise<void> {
  request?.abort();
  const controller = new AbortController();
  request = controller;
  view.value = undefined;
  versionChanged.value = false;
  selectedEnvironment.value = "";
  selectedCandidate.value = undefined;
  currentEnvironmentHead.value = undefined;
  busy.value = false;
  loading.value = true;
  problem.value = undefined;
  try {
    const next = await loadAgentRuntime(props.agentRef, controller.signal);
    if (request !== controller) return;
    view.value = next;
    sync(controller);
  } catch (error) {
    if (request === controller) problem.value = asProblem(error);
  } finally {
    if (request === controller) loading.value = false;
  }
}

async function loadEnvironmentPage(
  query: string,
  cursor?: string,
  signal?: AbortSignal,
  pageSize = 30,
): Promise<AsyncEntityOptionPage> {
  const current = view.value;
  if (!current || !exactBinding.value) return { items: [] };
  const page = await searchRuntimeEnvironments(
    props.projectRef,
    query,
    cursor,
    pageSize,
    signal,
  );
  if (current !== view.value || signal?.aborted) return { items: [] };
  if (
    page.items.some(
      (item) =>
        !inScope(item) ||
        item.organizationRef !== current.environment.organizationRef,
    )
  )
    throw invalidSearchResult();
  return {
    items: page.items.map(environmentOption),
    ...(page.nextPageToken ? { nextPageToken: page.nextPageToken } : {}),
  };
}

function select(value: string | null | readonly string[]): void {
  if (typeof value !== "string") return;
  selectedEnvironment.value = value;
  notify(dirty.value ? "DRAFT" : "APPLIED");
}

function selectOption(value: EnvironmentPickerOption): void {
  selectedCandidate.value = value;
  notify(dirty.value ? "DRAFT" : "APPLIED");
}

async function bind(): Promise<void> {
  const current = view.value;
  const controller = request;
  const selectedVersion = selectedOption.value?.environment.currentVersion;
  if (!current || !controller || busy.value || !dirty.value || !selectedVersion)
    return;
  busy.value = true;
  problem.value = undefined;
  notify("RUNNING");
  try {
    const next = await bindRuntimeEnvironment(
      props.agentRef,
      selectedEnvironment.value,
      current.agentVersion,
    );
    if (request !== controller) return;
    view.value = next;
    // Команда привязки принимает ссылку на окружение и версию сотрудника.
    // После записи сверяем ревизию сервера с предпросмотром перед выбором.
    versionChanged.value =
      selectedVersion.ref !== next.environment.currentVersion.ref ||
      selectedVersion.digest !== next.environment.currentVersion.digest;
    sync(controller);
  } catch (error) {
    if (request !== controller) return;
    problem.value = asProblem(error);
    notify("FAILED");
  } finally {
    if (request === controller) busy.value = false;
  }
}

watch([() => props.agentRef, () => props.projectRef], load, {
  immediate: true,
});
onBeforeUnmount(() => {
  request?.abort();
  request = undefined;
});
</script>

<template>
  <AsyncState :loading="loading" :problem="problem" @retry="load">
    <p v-if="view && !exactBinding" role="alert">
      {{ $t("runtime.managedWebRead.bindingUnavailable") }}
    </p>
    <div v-else-if="view" class="environment-layout">
      <article class="environment-current panel">
        <div class="environment-current__head">
          <div>
            <h2>{{ copy.environment.current }}</h2>
            <p>{{ view.environment.description }}</p>
          </div>
          <StatusBadge :state="view.environment.state" />
        </div>
        <div class="environment-current__identity">
          <span class="environment-current__icon">
            <Layers3 :size="21" aria-hidden="true" />
          </span>
          <div>
            <h3>{{ view.environment.name }}</h3>
            <code>{{ view.environment.ref }}</code>
          </div>
        </div>
        <RouterLink
          v-if="currentEnvironmentLink"
          class="button environment-editor-link"
          :to="currentEnvironmentLink.to"
        >
          {{ t(currentEnvironmentLink.label) }}
        </RouterLink>
        <div
          v-if="view.environment.readinessBlockers.length"
          class="environment-current__blockers"
          role="status"
        >
          <StatusBadge state="UNAVAILABLE" />
          <ul>
            <li
              v-for="blocker in view.environment.readinessBlockers"
              :key="blocker"
            >
              {{ environmentReadinessMessage(blocker, t) }}
            </li>
          </ul>
        </div>
        <p v-if="versionChanged" role="alert">
          {{ copy.environment.versionChanged }}
        </p>
        <dl class="environment-current__meta">
          <div>
            <dt>{{ $t("runtime.managedWorkspace") }}</dt>
            <dd>
              <StatusBadge
                :state="
                  view.environment.currentVersion.policy.managedWorkspace
                    ? 'ACTIVE'
                    : 'DISABLED'
                "
              />
            </dd>
          </div>
          <div>
            <dt>
              {{ $t("common.version", { version: view.environment.version }) }}
            </dt>
            <dd>rev {{ view.environment.currentVersion.revision }}</dd>
          </div>
          <div>
            <dt>{{ copy.environment.values }}</dt>
            <dd>{{ view.environment.currentVersion.values.length }}</dd>
          </div>
          <div>
            <dt>{{ copy.environment.secrets }}</dt>
            <dd>
              {{ view.environment.currentVersion.secretDescriptors.length }}
            </dd>
          </div>
          <div>
            <dt>{{ copy.environment.image }}</dt>
            <dd>{{ view.environment.currentVersion.image.reference }}</dd>
          </div>
        </dl>
        <AgentEnvironmentSettings :environment="view.environment" />
        <RuntimeSchedulingSummary
          v-if="exactBinding"
          :resources="view.environment.currentVersion.policy.resources"
        />
        <template v-if="timeoutEditor">
          <RouterLink
            class="button environment-editor-link"
            :to="timeoutEditor"
          >
            {{
              locale.startsWith("ru")
                ? "Настроить сроки в окружении"
                : "Edit environment timeouts"
            }}
          </RouterLink>
          <p class="environment-web-access__help">
            {{
              locale.startsWith("ru")
                ? "Откроется последняя опубликованная версия окружения. После публикации новую версию нужно назначить сотруднику. Сроки уже начатого хода сохранятся."
                : "This opens the latest published environment. The new version must be assigned to the employee after publication. An active turn keeps its deadlines."
            }}
          </p>
        </template>
        <p class="environment-web-access__help">
          <template
            v-if="
              view.environment.currentVersion.policy.network.webAccess.mode ===
              'NONE'
            "
          >
            {{ $t("runtime.webAccessModeHelp.NONE") }}
          </template>
          {{ $t("runtime.webAccessToolBoundary") }}
        </p>
        <section
          v-if="webReadStatus"
          class="environment-tools"
          aria-labelledby="environment-web-read"
        >
          <div class="environment-tools__head">
            <h3 id="environment-web-read">
              {{ $t("runtime.managedWebRead.title") }}
            </h3>
            <StatusBadge
              :state="webReadStatus.badge"
              :label="
                webReadStatus.badge === 'READY'
                  ? $t('runtime.managedWebRead.configured')
                  : undefined
              "
            />
          </div>
          <p>{{ $t(`runtime.managedWebRead.${webReadStatus.reason}`) }}</p>
          <p
            v-if="
              view.environment.currentVersion.policy.network.webAccess
                .excludedDomains?.length
            "
          >
            {{ $t("runtime.exclusions") }} ·
            {{
              view.environment.currentVersion.policy.network.webAccess.excludedDomains.join(
                ", ",
              )
            }}
          </p>
        </section>
        <section
          v-if="
            view.environment.currentVersion.policy.network.webAccess.rules
              .length
          "
          class="environment-tools"
        >
          <div class="environment-tools__head">
            <h3>{{ $t("capabilityAuthority.webRules") }}</h3>
          </div>
          <ul>
            <li
              v-for="rule in view.environment.currentVersion.policy.network
                .webAccess.rules"
              :key="rule.domainPattern"
            >
              <div>
                <strong>{{ rule.domainPattern }}</strong>
                <code>{{ rule.httpMethods.join(", ") }}</code>
              </div>
            </li>
          </ul>
        </section>
        <section class="environment-tools">
          <div class="environment-tools__head">
            <h3>{{ copy.environment.tools }}</h3>
            <span
              v-if="
                !commandsBlocked(view.environment) &&
                !expandedCommands(view.environment)
              "
              >{{ view.environment.currentVersion.tools.length }}</span
            >
          </div>
          <p v-if="commandsBlocked(view.environment)">
            {{ $t("runtime.filePermissions.limited") }}
          </p>
          <p v-else-if="expandedCommands(view.environment)">
            {{ $t("runtime.expandedCommands") }}
          </p>
          <p v-else-if="view.environment.currentVersion.tools.length === 0">
            {{ copy.environment.noTools }}
          </p>
          <ul v-else>
            <li
              v-for="tool in view.environment.currentVersion.tools"
              :key="tool.name"
            >
              <div>
                <strong>{{ tool.name }}</strong>
                <code>{{ tool.command }}</code>
              </div>
              <p>{{ tool.description }}</p>
              <small v-if="tool.usageHint">
                {{ copy.environment.usageHint }}: {{ tool.usageHint }}
              </small>
            </li>
          </ul>
        </section>
      </article>

      <article class="environment-catalog panel">
        <div class="environment-catalog__head">
          <div>
            <h2>{{ copy.environment.catalog }}</h2>
            <p>{{ copy.environment.serverSearch }}</p>
          </div>
          <Search :size="19" aria-hidden="true" />
        </div>
        <AsyncEntityPicker
          :key="view.environmentBinding.versionRef"
          :model-value="selectedEnvironment"
          :selected="selectedOption"
          :load-page="loadEnvironmentPage"
          :placeholder="copy.environment.choose"
          :search-placeholder="copy.environment.choose"
          :disabled="busy"
          @update:model-value="select"
          @select="selectOption"
        />
        <section
          v-if="selectedOption"
          class="environment-candidate"
          aria-live="polite"
        >
          <div class="environment-candidate__head">
            <div>
              <span>{{ copy.environment.selectedPreview }}</span>
              <strong>{{ selectedOption.environment.name }}</strong>
            </div>
            <StatusBadge
              :state="
                selectedOption.environment.ready ? 'READY' : 'UNAVAILABLE'
              "
              :label="
                selectedOption.environment.ready
                  ? undefined
                  : t('runtime.environmentCannotBind')
              "
            />
          </div>
          <p>{{ selectedOption.environment.description }}</p>
          <dl>
            <div>
              <dt>{{ $t("runtime.revision") }}</dt>
              <dd>{{ selectedOption.environment.currentVersion.revision }}</dd>
            </div>
            <div>
              <dt>{{ copy.environment.image }}</dt>
              <dd>
                {{ selectedOption.environment.currentVersion.image.reference }}
              </dd>
            </div>
            <div>
              <dt>{{ copy.environment.tools }}</dt>
              <dd v-if="commandsBlocked(selectedOption.environment)">
                {{ $t("runtime.filePermissions.limited") }}
              </dd>
              <dd v-else-if="expandedCommands(selectedOption.environment)">
                {{ $t("runtime.expandedCommands") }}
              </dd>
              <dd v-else>
                {{
                  selectedOption.environment.currentVersion.tools
                    .map((tool) => tool.name)
                    .join(", ") || copy.environment.noTools
                }}
              </dd>
            </div>
          </dl>
          <template
            v-if="
              selectedOption.environment.ref !== view.environment.ref ||
              selectedOption.environment.currentVersion.ref !==
                view.environment.currentVersion.ref
            "
          >
            <AgentEnvironmentSettings
              :environment="selectedOption.environment"
            />
            <RuntimeSchedulingSummary
              :resources="
                selectedOption.environment.currentVersion.policy.resources
              "
            />
          </template>
          <div
            v-if="selectedOption.environment.readinessBlockers.length"
            class="environment-candidate__blockers"
          >
            <strong>{{ copy.environment.readinessBlockers }}</strong>
            <ul>
              <li
                v-for="blocker in selectedOption.environment.readinessBlockers"
                :key="blocker"
              >
                {{ environmentReadinessMessage(blocker, t) }}
              </li>
            </ul>
          </div>
          <RouterLink
            v-if="candidateEnvironmentLink"
            class="button environment-editor-link"
            :to="candidateEnvironmentLink.to"
          >
            {{ t(candidateEnvironmentLink.label) }}
          </RouterLink>
        </section>
        <div class="environment-catalog__selection">
          <div>
            <span>{{ $t("common.selected") }}</span>
            <strong>{{ selectedOption?.title ?? selectedEnvironment }}</strong>
          </div>
          <button
            class="button button--primary"
            type="button"
            :disabled="busy || !dirty"
            @click="bind"
          >
            <Save :size="16" aria-hidden="true" />{{
              selectedEnvironment === view.environment.ref
                ? copy.environment.updatePin
                : copy.environment.bind
            }}
          </button>
        </div>
      </article>
    </div>
  </AsyncState>
</template>

<style scoped>
.environment-layout {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(100%, 400px), 1fr));
  gap: 16px;
}
.environment-current,
.environment-catalog {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  overflow-wrap: anywhere;
  min-width: 0;
  align-content: start;
  gap: 14px;
}
.environment-editor-link {
  justify-self: start;
}
.environment-current__head,
.environment-catalog__head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 12px;
}
.environment-current h2,
.environment-current h3,
.environment-current p,
.environment-catalog h2,
.environment-catalog p {
  margin: 0;
}
.environment-current__head p,
.environment-catalog__head p {
  margin-top: 4px;
  color: var(--muted);
  font-size: 0.8rem;
}
.environment-catalog__head > svg {
  color: var(--accent-strong);
}
.environment-current__identity {
  display: flex;
  align-items: flex-start;
  gap: 12px;
  padding: 13px;
  border: 1px solid var(--border);
  border-radius: 8px;
  background: var(--surface);
}
.environment-current__icon {
  display: inline-grid;
  flex: 0 0 auto;
  place-items: center;
  width: 38px;
  height: 38px;
  border: 1px solid color-mix(in srgb, var(--accent) 25%, var(--border));
  border-radius: 7px;
  color: var(--accent-strong);
  background: var(--accent-soft);
}
.environment-current__identity code {
  display: block;
  margin-top: 5px;
  color: var(--muted);
  font-family: var(--font-mono);
  font-size: 0.72rem;
  overflow-wrap: anywhere;
}
.environment-current__blockers {
  display: flex;
  align-items: flex-start;
  gap: 10px;
  padding: 10px 12px;
  border: 1px solid var(--warning-border, var(--border));
  border-radius: 8px;
  background: var(--warning-soft, var(--panel));
}
.environment-current__blockers ul {
  min-width: 0;
  margin: 0;
  padding-left: 17px;
  color: var(--muted);
  font-size: 0.78rem;
  line-height: 1.45;
}
.environment-current__meta {
  display: grid;
  gap: 8px;
  margin: 0;
}
.environment-current__meta div {
  display: flex;
  justify-content: space-between;
  gap: 12px;
  padding-bottom: 8px;
  border-bottom: 1px solid var(--hairline);
}
.environment-current__meta dt {
  color: var(--muted);
}
.environment-current__meta dd {
  min-width: 0;
  margin: 0;
  font-family: var(--font-mono);
  overflow-wrap: anywhere;
  text-align: right;
}
.environment-web-access__help {
  color: var(--muted);
}
.environment-tools {
  display: grid;
  gap: 9px;
  padding-top: 2px;
}
.environment-tools__head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
}
.environment-tools__head h3 {
  font-size: 0.86rem;
}
.environment-tools__head span {
  color: var(--subtle);
  font-family: var(--font-mono);
  font-size: 0.72rem;
}
.environment-tools > p {
  color: var(--muted);
  font-size: 0.78rem;
}
.environment-tools ul {
  display: grid;
  gap: 7px;
  padding: 0;
  margin: 0;
  list-style: none;
}
.environment-tools li {
  display: grid;
  gap: 4px;
  padding: 9px 10px;
  border: 1px solid var(--hairline);
  border-radius: 7px;
  background: var(--panel);
}
.environment-tools li > div {
  display: flex;
  min-width: 0;
  align-items: baseline;
  justify-content: space-between;
  gap: 8px;
}
.environment-tools li code {
  min-width: 0;
  color: var(--accent-strong);
  font-size: 0.7rem;
  overflow-wrap: anywhere;
  text-align: right;
}
.environment-tools li p,
.environment-tools li small {
  margin: 0;
  color: var(--muted);
  font-size: 0.72rem;
  line-height: 1.4;
}
.environment-candidate {
  display: grid;
  gap: 9px;
  padding: 12px;
  border: 1px solid var(--border);
  border-radius: 8px;
  background: var(--panel);
}
.environment-candidate__head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 10px;
}
.environment-candidate__head > div {
  display: grid;
  min-width: 0;
  gap: 2px;
}
.environment-candidate__head span {
  color: var(--subtle);
  font-size: 0.7rem;
}
.environment-candidate p {
  color: var(--muted);
  font-size: 0.78rem;
}
.environment-candidate dl {
  display: grid;
  gap: 7px;
  margin: 0;
}
.environment-candidate dl div {
  display: grid;
  grid-template-columns: minmax(90px, 0.35fr) minmax(0, 1fr);
  gap: 10px;
}
.environment-candidate dt {
  color: var(--subtle);
}
.environment-candidate dd {
  min-width: 0;
  margin: 0;
  overflow-wrap: anywhere;
}
.environment-candidate__blockers {
  padding: 9px 10px;
  border-radius: 7px;
  color: var(--warning);
  background: var(--warning-soft);
  font-size: 0.76rem;
}
.environment-candidate__blockers ul {
  margin: 5px 0 0;
  padding-left: 18px;
}
.environment-catalog__selection {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding-top: 12px;
  border-top: 1px solid var(--border);
}
.environment-catalog__selection div {
  display: grid;
  min-width: 0;
  gap: 3px;
}
.environment-catalog__selection span {
  color: var(--subtle);
  font-size: 0.72rem;
}
.environment-catalog__selection strong {
  overflow-wrap: anywhere;
}
@media (max-width: 640px) {
  .environment-catalog__selection {
    align-items: stretch;
    flex-direction: column;
  }
}
</style>
