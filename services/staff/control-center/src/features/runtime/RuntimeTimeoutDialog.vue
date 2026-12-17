<script setup lang="ts">
import { computed, ref, shallowRef, watch } from "vue";
import { useI18n } from "vue-i18n";
import { searchProjects } from "@/features/projects/api";
import RuntimeSchedulingSummary from "./RuntimeSchedulingSummary.vue";
import { useRuntimeStore } from "./store";
import { hasEnvironmentAction } from "./environment-capabilities";
import {
  matchesTimeoutSnapshot,
  filterTimeoutGroups,
  timeoutGroups,
  type TimeoutSnapshot,
} from "./timeout-overview";
import { requestSignal } from "@/shared/api/client";
import {
  getRuntimeEnvironmentSet,
  getRuntimeEnvironmentReadiness,
} from "@/shared/api/generated/openapi/sdk.gen";
import type { RuntimeEnvironmentSet } from "@/shared/api/generated/openapi/types.gen";
import { unwrap, asProblem, type AppProblem } from "@/shared/api/problem";
import { invalidSearchResult } from "@/shared/api/search-result";
import AsyncEntityPicker from "@/shared/ui/AsyncEntityPicker.vue";
import type {
  AsyncEntityOption,
  AsyncEntityOptionPage,
} from "@/shared/ui/async-entity-picker";
import ProblemNotice from "@/shared/ui/ProblemNotice.vue";
import ModalDialog from "@/shared/ui/ModalDialog.vue";

const props = defineProps<{ environment?: RuntimeEnvironmentSet }>();
defineEmits<{ close: [] }>();
const { locale } = useI18n();
const ru = computed(() => locale.value.startsWith("ru"));
const runtime = useRuntimeStore();
const project = shallowRef<AsyncEntityOption>();
const choice = shallowRef<AsyncEntityOption>();
const projectRef = computed(
  () => props.environment?.projectRef ?? project.value?.ref,
);
const environmentRef = computed(
  () => props.environment?.ref ?? choice.value?.ref,
);
const projectPath = computed(() =>
  projectRef.value ? "/projects/" + encodeURIComponent(projectRef.value) : "",
);
const snapshot = shallowRef<TimeoutSnapshot>();
const problem = ref<AppProblem>();
const refreshing = ref(false);
const stale = ref(false);
const refresh = ref(0);
const query = ref("");
const environmentOnly = ref(false);
const overview = computed(() => timeoutGroups(locale.value, snapshot.value));
const groups = computed(() =>
  filterTimeoutGroups(overview.value, query.value, environmentOnly.value),
);
const count = computed(() =>
  groups.value.reduce((n, group) => n + group.rows.length, 0),
);
const observation = computed(
  () =>
    snapshot.value &&
    new Date(snapshot.value.readiness.observedAt).toLocaleString(locale.value),
);
const editor = computed(() =>
  snapshot.value && hasEnvironmentAction(snapshot.value.environment, "UPDATE")
    ? projectPath.value +
      "/environments/" +
      encodeURIComponent(snapshot.value.environment.ref) +
      "#timeouts"
    : undefined,
);

async function projects(
  query: string,
  cursor: string | undefined,
  signal: AbortSignal,
  pageSize?: number,
): Promise<AsyncEntityOptionPage> {
  const page = await searchProjects(query, cursor, signal, pageSize);
  return {
    items: page.items.map((item) => ({ ref: item.ref, title: item.name })),
    nextPageToken: page.nextPageToken,
  };
}
async function environments(
  query: string,
  cursor: string | undefined,
  signal: AbortSignal,
  pageSize?: number,
): Promise<AsyncEntityOptionPage> {
  const ref = projectRef.value;
  if (!ref) return { items: [] };
  const page = await runtime.searchEnvironmentPage(
    ref,
    query,
    cursor,
    signal,
    pageSize,
  );
  if (
    page.items.some(
      (item) => item.scopeKind !== "PROJECT" || item.projectRef !== ref,
    )
  )
    throw invalidSearchResult();
  return {
    items: page.items.map((item) => ({ ref: item.ref, title: item.name })),
    nextPageToken: page.nextPageToken,
  };
}
function selectProject(item: AsyncEntityOption) {
  choice.value = undefined;
  project.value = item;
}

watch(
  [projectRef, environmentRef, () => props.environment?.version, refresh],
  async ([scope, reference], _, onCleanup) => {
    snapshot.value = undefined;
    problem.value = undefined;
    stale.value = false;
    refreshing.value = false;
    if (!scope || !reference) return;
    const controller = new AbortController();
    onCleanup(() => controller.abort());
    refreshing.value = true;
    const options = {
      path: { environmentRef: reference },
      signal: requestSignal(controller.signal),
      cache: "no-store" as const,
    };
    try {
      const [{ data: environment }, { data: readiness }] = await Promise.all([
        unwrap(getRuntimeEnvironmentSet(options)),
        unwrap(getRuntimeEnvironmentReadiness(options)),
      ]);
      if (controller.signal.aborted) return;
      if (
        environment.scopeKind !== "PROJECT" ||
        environment.projectRef !== scope ||
        environment.ref !== reference ||
        readiness.environmentRef !== reference
      )
        throw invalidSearchResult();
      if (!matchesTimeoutSnapshot(environment, readiness)) {
        stale.value = true;
        return;
      }
      snapshot.value = { environment, readiness };
    } catch (error) {
      if (!controller.signal.aborted) problem.value = asProblem(error);
    } finally {
      if (!controller.signal.aborted) refreshing.value = false;
    }
  },
  { immediate: true, flush: "sync" },
);
</script>
<template>
  <ModalDialog
    :title="
      ru ? 'Таймауты запуска и исполнения' : 'Startup and execution timeouts'
    "
    size="xl"
    @close="$emit('close')"
    @pointerdown.stop
    @keydown.esc.stop
  >
    <div class="timeout-overview">
      <p tabindex="-1" data-dialog-initial-focus>
        {{
          snapshot
            ? ru
              ? "Показаны настройки опубликованной версии. После изменения сроков опубликуйте новую версию и проверьте привязку сотрудника."
              : "Published settings are shown. After editing, publish the new version and check the employee binding."
            : environment
              ? ""
              : ru
                ? "Выберите проект и окружение, чтобы увидеть опубликованные настройки и сроки служебных аренд."
                : "Select a project and environment to see published settings and server lease durations."
        }}
      </p>
      <div v-if="!environment" class="timeout-picker">
        <AsyncEntityPicker
          :model-value="project?.ref"
          :selected="project"
          :clearable="false"
          :load-page="projects"
          :trigger-label="$t('app.project')"
          :placeholder="$t('app.chooseProject')"
          @select="selectProject"
        />
        <AsyncEntityPicker
          :key="projectRef"
          :model-value="choice?.ref"
          :selected="choice"
          :clearable="false"
          :load-page="environments"
          :disabled="!projectRef"
          :trigger-label="$t('runtime.environmentsTitle')"
          :placeholder="$t('runtime.searchEnvironment')"
          @select="choice = $event"
        />
      </div>
      <div
        v-if="environmentRef"
        class="timeout-readback"
        :aria-busy="refreshing"
      >
        <div role="status">
          <span v-if="refreshing">{{ $t("common.loading") }}</span>
          <span v-else-if="stale">{{
            ru
              ? "Версии окружения и проверки готовности расходятся. Обновите данные."
              : "Environment and readiness versions do not match. Refresh the data."
          }}</span>
          <template v-else-if="snapshot">
            <strong
              >{{ snapshot.environment.name }} · {{ $t("runtime.revision") }}
              {{ snapshot.environment.currentVersion.revision }}</strong
            >
            <span>
              · {{ ru ? "Проверено" : "Observed" }} {{ observation }}</span
            >
          </template>
        </div>
        <button
          class="button"
          type="button"
          :disabled="refreshing"
          @click="refresh++"
        >
          {{ ru ? "Обновить" : "Refresh" }}
        </button>
      </div>
      <ProblemNotice v-if="problem" :problem="problem" compact />
      <nav
        class="timeout-links"
        :aria-label="ru ? 'Настройки сроков' : 'Timeout controls'"
      >
        <RouterLink v-if="editor" class="button button--primary" :to="editor">{{
          ru ? "Настроить сроки окружения" : "Edit environment timeouts"
        }}</RouterLink>
        <template v-if="projectPath">
          <RouterLink
            v-if="!environment"
            class="button"
            :to="projectPath + '/environments'"
            >{{ $t("nav.environments") }}</RouterLink
          >
          <RouterLink class="button" :to="projectPath + '/role-images'">{{
            $t("roleImages.title")
          }}</RouterLink>
          <RouterLink class="button" :to="projectPath + '/workflows'">{{
            $t("nav.workflows")
          }}</RouterLink>
          <RouterLink class="button" :to="projectPath + '/runs'">{{
            $t("nav.runs")
          }}</RouterLink>
        </template>
        <RouterLink
          v-if="!environment"
          class="button"
          to="/organization/assistant/environment"
          >{{
            ru
              ? "Окружение системного помощника"
              : "System assistant environment"
          }}</RouterLink
        >
      </nav>
      <details>
        <summary>
          {{
            ru
              ? "Как читать сроки и проверять настройки"
              : "How to check timeout settings"
          }}
        </summary>
        <p>
          {{
            ru
              ? "Пределы в коде относятся к этой версии приложения. Значения из базового манифеста приведены для справки. Фактические настройки можно сверить в ConfigMap указанного компонента."
              : "Code limits refer to this release. Base manifest values are provided for reference. Check the component’s ConfigMap for deployed settings."
          }}
        </p>
        <p>
          {{
            ru
              ? "В чате запуска показаны причина ожидания и текущий этап. Когда сервер сообщает срок, рядом с полем сообщения видно оставшееся время. На паузе остаток подготовки сохраняется."
              : "The run chat shows the queue reason and current stage. When the server supplies a deadline, time remaining appears by the composer. Paused preparation preserves the remaining time."
          }}
        </p>
      </details>
      <div class="timeout-filter">
        <input
          v-model="query"
          type="search"
          maxlength="160"
          :aria-label="ru ? 'Поиск по таймаутам' : 'Find timeouts'"
          :placeholder="ru ? 'Этап или имя параметра' : 'Stage or setting name'"
        />
        <label
          ><input v-model="environmentOnly" type="checkbox" />{{
            ru ? "Только настройки окружения" : "Environment settings only"
          }}</label
        >
        <span role="status">{{
          count
            ? (ru ? "Найдено " : "Found ") + count
            : ru
              ? "Нет совпадений"
              : "No results"
        }}</span>
      </div>
      <RuntimeSchedulingSummary
        v-if="snapshot"
        :resources="snapshot.environment.currentVersion.policy.resources"
      />
      <section v-for="group in groups" :key="group.title">
        <h3>{{ group.title }}</h3>
        <dl>
          <div v-for="row in group.rows" :key="row.title" class="timeout-row">
            <dt>{{ row.title }}</dt>
            <dd>
              <strong>{{ row.value }}</strong
              ><span>{{ row.help }}</span
              ><code>{{ row.source }}</code>
            </dd>
          </div>
        </dl>
      </section>
    </div>
  </ModalDialog>
</template>
<style scoped>
.timeout-overview {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  gap: 16px;
  overflow-wrap: anywhere;
  line-height: 1.55;
}
.timeout-filter,
.timeout-filter label {
  display: flex;
  gap: 8px;
  align-items: center;
  flex-wrap: wrap;
}
.timeout-filter input[type="search"] {
  flex: 1 1 240px;
  min-width: 0;
}
.timeout-filter span {
  color: var(--muted);
}
.timeout-overview summary {
  cursor: pointer;
  color: var(--muted);
}
.timeout-overview p,
.timeout-overview dl,
.timeout-overview dd {
  margin: 0;
}
.timeout-overview h3 {
  margin: 0;
  padding: 10px 12px;
  border-radius: 8px;
  background: var(--surface-alt, var(--surface));
  font-size: 1rem;
}
.timeout-overview :focus-visible {
  outline: 2px solid currentColor;
  outline-offset: 2px;
}
.timeout-picker,
.timeout-row {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 12px;
}
.timeout-row {
  grid-template-columns: minmax(0, 1fr) minmax(0, 2fr);
  border-bottom: 1px solid var(--border);
  padding: 12px;
}
.timeout-row dt {
  font-weight: 600;
}
.timeout-row dd {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  gap: 4px;
}
.timeout-row code {
  white-space: normal;
  overflow-wrap: anywhere;
  color: var(--muted);
  font-size: 0.8rem;
}
.timeout-links,
.timeout-readback {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
}
.timeout-readback {
  justify-content: space-between;
}
.timeout-links .button {
  white-space: normal;
  max-width: 100%;
  height: auto;
  text-align: center;
}
@media (max-width: 680px) {
  .timeout-picker,
  .timeout-row {
    grid-template-columns: minmax(0, 1fr);
    gap: 6px;
  }
  .timeout-row {
    padding-inline: 0;
  }
  .timeout-links .button {
    flex: 1 1 11rem;
  }
}
</style>
