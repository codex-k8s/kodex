<script setup lang="ts">
import { computed, onBeforeUnmount, ref, useId, watch } from "vue";
import { useI18n } from "vue-i18n";
import { useProblemMessage } from "@/shared/ui/problem-message";
import type {
  IntegrationConnection,
  ManagedConfiguration,
} from "@/shared/api/generated/openapi/types.gen";
import { asProblem, type AppProblem } from "@/shared/api/problem";
import AsyncEntityPicker from "@/shared/ui/AsyncEntityPicker.vue";
import ModalDialog from "@/shared/ui/ModalDialog.vue";
import ProblemNotice from "@/shared/ui/ProblemNotice.vue";
import GitSourcePreview from "./GitSourcePreview.vue";
import { gitSourceRestriction, gitSourceScope } from "./git-source-scope";
import { catalogPath, validCatalogEntries } from "./integration-catalog";
import { previewPackagePin } from "./git-package";
import type { AsyncEntityOption } from "@/shared/ui/async-entity-picker";
import {
  executeGitSource,
  forgetGitSource,
  gitSourceConnection,
  gitSourceConnections,
  pendingGitSource,
  prepareGitSource,
  prepareGitSourceApply,
  rememberGitSource,
  type GitSourceAttempt,
} from "./git-source";

const props = defineProps<{
  configuration: ManagedConfiguration;
  disabled?: boolean;
}>();
const fieldPrefix = `git-source-${useId()}`;
const emit = defineEmits<{ changed: []; busy: [value: boolean] }>();
const { t } = useI18n();
const problemMessage = useProblemMessage();
const open = ref(false);
const working = ref(false);
const awaitingRead = ref(false);
const problem = ref<AppProblem>();
const pending = ref<GitSourceAttempt>();
type GitOption = AsyncEntityOption & {
  repositoryScope?: ReturnType<typeof gitSourceScope>;
  unavailable?: string;
};
const selected = ref<GitOption>();
const repository = ref("");
const refName = ref("");
const path = ref("");
const format = ref<"JSON" | "YAML">("YAML");
const source = computed(() => props.configuration.gitSource);
const packageRepository = "codex-k8s/kodex-integrations";
const packagePaths = [
  { title: "SearXNG", path: "searxng/package.json" },
  { title: "Crawl4AI", path: "crawl4ai/package.json" },
] as const;
const presetPath = ref<string>();
const selectedGitHubPackage = computed(
  () =>
    usesPreview.value &&
    repository.value === packageRepository &&
    path.value === presetPath.value,
);
const selectionIssue = computed(
  () =>
    selected.value?.unavailable ??
    gitSourceRestriction(selected.value?.repositoryScope, repository.value),
);
function selectPackage(packagePath: string): void {
  if (!usesPreview.value || locked.value || props.disabled) return;
  repository.value = packageRepository;
  presetPath.value = packagePath;
  path.value = packagePath;
  format.value = "JSON";
  refName.value = "";
}
const catalog = computed(() => source.value?.catalog);
const historicalCatalog = computed(() => {
  const git = source.value;
  const index = git?.catalog;
  if (
    !index ||
    props.configuration.managedBy !== "GIT" ||
    props.configuration.kind !== "INTEGRATION_DEFINITION" ||
    props.configuration.archived ||
    git.state === "DETACHED" ||
    git.previewConfigurationVersion ||
    index.commitSha !== git.acceptedCommitSha ||
    index.commitSha !== git.refName ||
    !validCatalogEntries(index.entries) ||
    !index.entries.some(
      (entry) =>
        entry.path === git.path && entry.sha256 === git.acceptedContentSha256,
    )
  )
    return;
  return index;
});
const catalogSelection = ref("");
const catalogEntry = computed(() =>
  catalog.value?.entries.find((entry) => entry.path === catalogSelection.value),
);
watch(
  () => catalog.value?.ref,
  () => {
    catalogSelection.value = "";
  },
  { flush: "sync" },
);
const catalogCurrent = computed(
  () =>
    !!catalog.value &&
    usesPreview.value &&
    !props.configuration.archived &&
    source.value?.state === "PREVIEW_READY" &&
    source.value.previewConfigurationVersion === props.configuration.version &&
    source.value.refName === catalog.value.commitSha &&
    validCatalogEntries(catalog.value.entries),
);
const connection = ref<IntegrationConnection>();
const readingConnection = ref(false);
const providerLabel = computed(() => {
  switch (source.value?.providerKey) {
    case "github":
      return "GitHub";
    case "gitlab":
      return "GitLab";
    default:
      return t("gitSource.title");
  }
});
watch(
  [() => source.value?.connectionRef, () => source.value?.providerKey],
  async ([connectionRef, provider], _, onCleanup) => {
    connection.value = undefined;
    readingConnection.value = Boolean(connectionRef);
    if (!connectionRef) return;
    const read = new AbortController();
    onCleanup(() => read.abort());
    try {
      const current = await gitSourceConnection(connectionRef, read.signal);
      if (!read.signal.aborted && current.definitionKey === provider)
        connection.value = current;
    } catch {
      // Недоступное подключение скрыто, сведения об источнике остаются читаемыми.
    } finally {
      if (!read.signal.aborted) readingConnection.value = false;
    }
  },
  { immediate: true },
);
const usesPreview = computed(
  () =>
    props.configuration.kind === "INTEGRATION_DEFINITION" &&
    props.configuration.managedBy === "UI",
);
const previewCommitValid = computed(
  () => !usesPreview.value || /^[a-f0-9]{40}$/.test(refName.value.trim()),
);
function showCatalog(): void {
  if (!usesPreview.value || locked.value || props.disabled) return;
  presetPath.value = undefined;
  repository.value = source.value?.repositoryRef ?? repository.value;
  refName.value = source.value?.refName ?? "";
  path.value = catalogPath;
  format.value = "JSON";
  selected.value = connection.value
    ? connectionOption(connection.value)
    : undefined;
  open.value = true;
}
const indexMode = computed(
  () => usesPreview.value && path.value === catalogPath,
);
const configureLabel = computed(() =>
  t(usesPreview.value ? "gitSource.preparePreview" : "gitSource.configure"),
);
function closeDialog(): void {
  if (working.value) return;
  open.value = false;
  // Не скрываем ошибку с неподтверждённым исходом или ожидаемым перечитыванием.
  if (!pending.value && !awaitingRead.value) problem.value = undefined;
}
function acceptCurrent(): void {
  const attempt = pending.value;
  if (
    !attempt ||
    working.value ||
    props.disabled ||
    props.configuration.version <= attempt.version
  )
    return;
  try {
    forgetGitSource(attempt, sessionStorage);
    pending.value = undefined;
    problem.value = undefined;
  } catch (error) {
    problem.value = asProblem(error);
  }
}
const locked = computed(
  () => working.value || awaitingRead.value || !!pending.value,
);
const controller = new AbortController();
watch(locked, (value) => emit("busy", value), { immediate: true });
watch(
  () => props.configuration.ref,
  (configurationRef) => {
    try {
      pending.value = pendingGitSource(configurationRef, sessionStorage);
    } catch (error) {
      problem.value = asProblem(error);
      awaitingRead.value = true;
    }
  },
  { immediate: true },
);
watch(
  () => props.configuration,
  () => {
    awaitingRead.value = false;
  },
);
onBeforeUnmount(() => {
  controller.abort();
  emit("busy", false);
});
function connectionOption(item: IntegrationConnection): GitOption {
  const provider = item.definitionKey;
  const repositoryScope = usesPreview.value ? gitSourceScope(item) : undefined;
  let unavailable: string | undefined;
  if (selectedGitHubPackage.value && provider !== "github") {
    unavailable = "gitSource.requiresGitHub";
  } else if (provider !== "github" && provider !== "gitlab") {
    unavailable = "gitSource.providerOnly";
  } else if (
    usesPreview.value &&
    item.credentialPolicy === "INITIATOR_REQUIRED"
  ) {
    unavailable = "gitSource.sharedConnectionRequired";
  } else if (
    usesPreview.value &&
    (item.state !== "CONNECTED" || !item.credentialsConfigured)
  ) {
    unavailable = "gitSource.connectionUnavailable";
  }
  const issue =
    unavailable ?? gitSourceRestriction(repositoryScope, repository.value);
  return {
    ref: item.ref,
    title: item.name,
    description:
      provider === "github"
        ? "GitHub"
        : provider === "gitlab"
          ? "GitLab"
          : provider,
    repositoryScope,
    unavailable,
    disabled: !!issue,
    disabledReason: issue && t(issue),
  };
}
async function connections(
  query: string,
  cursor: string | undefined,
  signal: AbortSignal,
  pageSize = 30,
) {
  const result = await gitSourceConnections(query, cursor, signal, pageSize);
  return {
    items: result.items.map(connectionOption),
    nextPageToken: result.nextPageToken,
  };
}
async function run(
  action: "configure" | "refresh" | "apply" | "retry" | "package",
): Promise<void> {
  if (working.value || awaitingRead.value || props.disabled) return;
  if (action === "package" && !catalogCurrent.value) return;
  working.value = true;
  problem.value = undefined;
  try {
    let attempt = pending.value;
    if (!attempt) {
      if (action === "apply") {
        attempt = prepareGitSourceApply(props.configuration);
      } else if (action === "package") {
        const selectedSource = source.value;
        const entry = catalogEntry.value;
        const index = catalog.value;
        const version = props.configuration.version;
        if (!catalogCurrent.value || !selectedSource || !index || !entry)
          return;
        // Во время запроса могут смениться права, снимок или выбранная версия.
        const selectionChanged = () =>
          props.disabled ||
          !catalogCurrent.value ||
          source.value !== selectedSource ||
          catalog.value !== index ||
          catalogEntry.value !== entry ||
          props.configuration.version !== version;
        const current = await gitSourceConnection(
          selectedSource.connectionRef,
          controller.signal,
        );
        if (controller.signal.aborted || selectionChanged()) return;
        if (
          current.ref !== selectedSource.connectionRef ||
          current.definitionKey !== selectedSource.providerKey ||
          current.credentialPolicy === "INITIATOR_REQUIRED" ||
          current.state !== "CONNECTED" ||
          !current.credentialsConfigured ||
          gitSourceRestriction(
            gitSourceScope(current),
            selectedSource.repositoryRef,
          )
        ) {
          emit("changed");
          return;
        }
        attempt = prepareGitSource(props.configuration, {
          connectionRef: current.ref,
          expectedConnectionVersion: current.version,
          repositoryRef: selectedSource.repositoryRef,
          refName: index.commitSha,
          path: entry.path,
          contentFormat: "JSON",
          previewOnly: true,
          catalogRef: index.ref,
        });
      } else if (action === "configure") {
        if (!selected.value || selectionIssue.value) return;
        const connection = await gitSourceConnection(
          selected.value.ref,
          controller.signal,
        );
        if (controller.signal.aborted) return;
        selected.value = connectionOption(connection);
        if (selectionIssue.value) return;
        attempt = prepareGitSource(props.configuration, {
          connectionRef: connection.ref,
          expectedConnectionVersion: connection.version,
          repositoryRef: repository.value,
          refName: refName.value.trim(),
          path: path.value,
          contentFormat: format.value,
          ...(usesPreview.value ? { previewOnly: true } : {}),
        });
      } else if (action === "refresh") {
        attempt = prepareGitSource(props.configuration);
      } else {
        return;
      }
      rememberGitSource(attempt, sessionStorage);
      pending.value = attempt;
    }
    await executeGitSource(attempt, controller.signal, props.configuration);
    if (controller.signal.aborted) return;
    forgetGitSource(attempt, sessionStorage);
    pending.value = undefined;
    awaitingRead.value = true;
    open.value = false;
    emit("changed");
  } catch (error) {
    if (controller.signal.aborted) return;
    problem.value = asProblem(error);
    const attempt = pending.value;
    if (
      attempt &&
      (attempt.action === "APPLY" || attempt.input?.previewOnly) &&
      !problem.value.retryable &&
      [400, 403, 404, 409, 412, 422].includes(problem.value.status)
    ) {
      forgetGitSource(attempt, sessionStorage);
      pending.value = undefined;
      emit("changed");
    }
  } finally {
    if (!controller.signal.aborted) working.value = false;
  }
}
</script>

<template>
  <section
    class="git-source-panel"
    :aria-label="t('gitSource.title')"
    :aria-busy="working"
  >
    <h3>{{ t("gitSource.title") }}</h3>
    <ProblemNotice v-if="problem && !open" :problem="problem" />
    <dl v-if="source">
      <dt>{{ t("gitSource.state") }}</dt>
      <dd v-if="source.previewConfigurationVersion" role="status">
        {{
          source.path === catalogPath && source.state === "PREVIEW_READY"
            ? t("packageFile.catalogReady")
            : t(`gitSource.previewState.${source.state}`)
        }}
      </dd>
      <dd v-else>{{ source.state }}</dd>
      <dt>{{ t("gitSource.connection") }}</dt>
      <dd>
        {{ providerLabel }} ·
        <RouterLink
          v-if="connection"
          :to="{
            name: 'integrations',
            query: { connectionRef: connection.ref },
          }"
        >
          {{ connection.name }}
        </RouterLink>
        <span v-else-if="readingConnection">{{ t("common.loading") }}</span>
        <span v-else>{{ t("gitSource.connectionDetailsUnavailable") }}</span>
      </dd>
      <dt>{{ t("gitSource.repository") }}</dt>
      <dd>{{ source.repositoryRef }}</dd>
      <dt>{{ t("gitSource.ref") }}</dt>
      <dd>{{ source.refName }}</dd>
      <dt>{{ t("gitSource.path") }}</dt>
      <dd>{{ source.path }}</dd>
      <dt>{{ t("gitSource.generation") }}</dt>
      <dd>{{ source.generation }} / {{ source.version }}</dd>
      <template v-if="source.acceptedCommitSha"
        ><dt>Commit SHA</dt>
        <dd>{{ source.acceptedCommitSha }}</dd></template
      >
      <template v-if="source.acceptedContentSha256"
        ><dt>SHA-256</dt>
        <dd>{{ source.acceptedContentSha256 }}</dd></template
      >
      <template v-if="source.acceptedRevisionRef"
        ><dt>{{ t("gitSource.accepted") }}</dt>
        <dd>{{ source.acceptedRevisionRef }}</dd></template
      >
      <template v-if="source.syncedAt"
        ><dt>{{ t("gitSource.synced") }}</dt>
        <dd>{{ source.syncedAt }}</dd></template
      >
      <template v-if="source.failureCode"
        ><dt>{{ t("gitSource.failure") }}</dt>
        <dd>
          {{
            problemMessage(
              source.failureCode,
              "errors.syncFailed",
              "gitSource.previewFailure",
            )
          }}
        </dd></template
      >
    </dl>
    <details v-if="historicalCatalog" class="git-source-panel__history">
      <summary>{{ t("packageFile.historicalCatalog") }}</summary>
      <p>{{ t("packageFile.historicalHint") }}</p>
      <code dir="ltr">{{ historicalCatalog.commitSha }}</code>
      <p>{{ t("packageFile.indexDigest") }}</p>
      <code dir="ltr">{{ historicalCatalog.rawContentSha256 }}</code>
      <ul>
        <li v-for="item in historicalCatalog.entries" :key="item.path">
          <strong>{{ item.key }} · {{ item.version }}</strong>
          <div dir="ltr">{{ item.path }}</div>
          <code dir="ltr">SHA-256 {{ item.sha256 }}</code>
        </li>
      </ul>
    </details>
    <fieldset v-if="usesPreview && catalog" class="git-source-panel__catalog">
      <legend>{{ t("packageFile.catalog") }}</legend>
      <code dir="ltr">{{ catalog.commitSha }}</code>
      <small>{{ t("packageFile.indexDigest") }}</small>
      <code dir="ltr">{{ catalog.rawContentSha256 }}</code>
      <p v-if="!catalogCurrent" role="status">{{ t("packageFile.cached") }}</p>
      <label
        >{{ t("packageFile.entry") }}
        <select v-model="catalogSelection" :disabled="locked || disabled">
          <option value="" disabled>{{ t("packageFile.selectPath") }}</option>
          <option
            v-for="item in catalog.entries"
            :key="item.path"
            :value="item.path"
          >
            {{ item.key }} · {{ item.version }} · {{ item.path }}
          </option>
        </select></label
      >
      <code v-if="catalogEntry" dir="ltr"
        >SHA-256 {{ catalogEntry.sha256 }}</code
      >
      <button
        type="button"
        class="button"
        @click="run('package')"
        :disabled="
          disabled ||
          locked ||
          !catalogCurrent ||
          !catalogEntry ||
          !connection ||
          !connection.credentialsConfigured ||
          connection.state !== 'CONNECTED'
        "
      >
        {{ t("packageFile.previewEntry") }}
      </button>
    </fieldset>
    <GitSourcePreview
      v-if="source?.preview"
      :key="source.preview.ref"
      :preview="source.preview"
      :stale="!previewPackagePin(configuration)"
      :disabled="locked || !!disabled"
      @apply="run('apply')"
    />
    <p v-if="pending" role="status">{{ t("gitSource.unknown") }}</p>
    <button
      v-if="pending && configuration.version > pending.version"
      class="button"
      :disabled="working || disabled"
      @click="acceptCurrent"
    >
      {{ t("gitSource.acceptCurrent") }}
    </button>
    <p v-if="awaitingRead" role="status">{{ t("gitSource.readback") }}</p>
    <div class="git-source-panel__actions">
      <button
        v-if="pending"
        class="button"
        :disabled="working || disabled || awaitingRead"
        @click="run('retry')"
      >
        {{ t("gitSource.retry") }}
      </button>
      <template v-else>
        <button
          class="button"
          :disabled="locked || disabled"
          @click="open = true"
        >
          {{ configureLabel }}
        </button>
        <button
          v-if="usesPreview"
          type="button"
          class="button"
          :disabled="locked || disabled"
          @click="showCatalog"
        >
          {{
            t(catalog ? "packageFile.refreshCatalog" : "packageFile.catalog")
          }}
        </button>
        <button
          v-if="configuration.managedBy === 'GIT'"
          class="button"
          :disabled="locked || disabled"
          @click="run('refresh')"
        >
          {{ t("gitSource.refresh") }}
        </button>
      </template>
      <button
        v-if="
          !usesPreview ||
          pending ||
          awaitingRead ||
          source?.previewConfigurationVersion
        "
        class="button"
        :disabled="working || disabled"
        @click="emit('changed')"
      >
        {{ t("common.refresh") }}
      </button>
    </div>
    <ModalDialog
      v-if="open"
      :title="indexMode ? t('packageFile.catalog') : configureLabel"
      :busy="working"
      @close="closeDialog"
    >
      <form class="git-source-panel__form" @submit.prevent="run('configure')">
        <p>
          {{
            t(
              indexMode
                ? "packageFile.catalogHelp"
                : usesPreview
                  ? "gitSource.prepareHelp"
                  : "gitSource.transition",
            )
          }}
        </p>
        <ProblemNotice v-if="problem" :problem="problem" />
        <fieldset v-if="usesPreview" :disabled="locked || disabled">
          <legend>{{ t("gitSource.externalPackages") }}</legend>
          <div class="git-source-panel__actions">
            <button
              type="button"
              class="button"
              v-for="item in packagePaths"
              :key="item.path"
              @click="selectPackage(item.path)"
            >
              {{ item.title }}
            </button>
          </div>
          <small>{{ t("gitSource.packageHelp") }}</small>
        </fieldset>
        <small v-if="usesPreview && !disabled && !locked">
          {{ t("packageFile.restricted") }}
          <RouterLink
            :to="{
              name: 'configuration',
              params: {
                kind: 'INTEGRATION_DEFINITION',
                configurationRef: 'new',
              },
            }"
            target="_blank"
            rel="noopener noreferrer"
          >
            {{ t("packageFile.openArchive") }}
          </RouterLink>
        </small>
        <AsyncEntityPicker
          :model-value="selected?.ref"
          :selected="selected"
          :load-page="connections"
          :context-key="selectedGitHubPackage ? packageRepository : 'git'"
          :trigger-label="t('gitSource.connection')"
          :disabled="locked"
          @select="selected = $event"
          @update:model-value="!$event && (selected = undefined)"
        />
        <p v-if="selectionIssue" role="status">{{ t(selectionIssue) }}</p>
        <label
          >{{ t("gitSource.repository")
          }}<input
            v-model="repository"
            :id="`${fieldPrefix}-repository`"
            :name="`${fieldPrefix}-repository`"
            required
            maxlength="256"
            :disabled="locked"
        /></label>
        <div class="git-source-panel__field">
          <label :for="`${fieldPrefix}-ref`">{{
            t(usesPreview ? "gitSource.commit" : "gitSource.ref")
          }}</label>
          <input
            v-model="refName"
            :id="`${fieldPrefix}-ref`"
            :name="`${fieldPrefix}-ref`"
            :aria-describedby="`${fieldPrefix}-ref-help`"
            required
            :maxlength="usesPreview ? 40 : 256"
            :disabled="locked"
          />
          <small :id="`${fieldPrefix}-ref-help`">{{
            t(usesPreview ? "gitSource.commitHelp" : "gitSource.refHelp")
          }}</small>
        </div>
        <label
          >{{ t("gitSource.path")
          }}<input
            v-model="path"
            :id="`${fieldPrefix}-path`"
            :name="`${fieldPrefix}-path`"
            required
            maxlength="512"
            :disabled="locked"
        /></label>
        <label
          >{{ t("managed.format")
          }}<select
            v-model="format"
            :id="`${fieldPrefix}-format`"
            :name="`${fieldPrefix}-format`"
            :disabled="locked || indexMode"
          >
            <option>JSON</option>
            <option>YAML</option>
          </select></label
        >
        <button
          type="submit"
          class="button button--primary"
          :disabled="
            locked ||
            disabled ||
            !selected ||
            !previewCommitValid ||
            !!selectionIssue
          "
        >
          {{ indexMode ? t("packageFile.verifyIndex") : configureLabel }}
        </button>
      </form>
    </ModalDialog>
  </section>
</template>

<style scoped>
.git-source-panel {
  display: grid;
  grid-template-columns: auto minmax(0, 1fr);
  align-items: center;
  gap: 10px 16px;
  min-width: 0;
  padding-block: 8px;
}
.git-source-panel__catalog {
  display: grid;
  min-width: 0;
  grid-column: 1/-1;
  gap: 8px;
  overflow-wrap: anywhere;
}
.git-source-panel__catalog select {
  max-width: 100%;
}
.git-source-panel__history {
  min-width: 0;
  overflow-wrap: anywhere;
}
.git-source-panel__history summary {
  cursor: pointer;
}
.git-source-panel__history li + li {
  margin-top: 0.75rem;
}
.git-source-panel h3 {
  margin: 0;
}
.git-source-panel > :not(h3):not(.git-source-panel__actions) {
  grid-column: 1 / -1;
}
.git-source-panel dl {
  display: grid;
  grid-template-columns: minmax(0, 1fr) minmax(0, 2fr);
  gap: 0.5rem;
  margin: 0;
}
.git-source-panel dd {
  margin: 0;
  overflow-wrap: anywhere;
}
.git-source-panel__actions {
  display: flex;
  flex-wrap: wrap;
  gap: 0.5rem;
  justify-self: end;
}
.git-source-panel__form,
.git-source-panel__form label,
.git-source-panel__field {
  display: grid;
  gap: 0.75rem;
  min-width: 0;
}
.git-source-panel__form fieldset {
  min-width: 0;
  overflow-wrap: anywhere;
  display: grid;
  gap: 0.5rem;
}
.git-source-panel__form fieldset .git-source-panel__actions {
  justify-self: start;
}
.git-source-panel__form input,
.git-source-panel__form select {
  width: 100%;
  min-width: 0;
}
@media (max-width: 900px) {
  .git-source-panel {
    grid-template-columns: minmax(0, 1fr);
  }
  .git-source-panel__actions {
    grid-column: 1;
    justify-self: start;
  }
}
</style>
