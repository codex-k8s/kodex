<script setup lang="ts">
import { computed, ref, watch } from "vue";
import { useI18n } from "vue-i18n";
import { loadAgentRuntime } from "./runtime-api";
import { officeInstructions } from "./office-instructions";
import {
  searchHosts,
  searchSources,
  webEngines,
  webEngineLabel,
  type WebEngine,
} from "@/features/runtime/search-sources";
import type { RuntimeWebAccess } from "@/shared/api/generated/openapi/types.gen";
const props = defineProps<{
  agentRef: string;
  agentVersion?: number;
  current: string;
  busy: boolean;
}>();
const emit = defineEmits<{ append: [value: string] }>();
const { locale } = useI18n();
const ru = computed(() => locale.value.startsWith("ru"));
const open = ref(false);
const access = ref<RuntimeWebAccess>();
const source = ref("");
const engine = ref<WebEngine | "">("");
const confirmSearch = ref(false);
const customSearch = computed(
  () =>
    Boolean(source.value) &&
    !searchSources.some((host) => host === source.value),
);
watch(
  source,
  () => {
    engine.value = "";
    confirmSearch.value = false;
  },
  { flush: "sync" },
);
watch(
  engine,
  () => {
    confirmSearch.value = false;
  },
  { flush: "sync" },
);
const loading = ref(false);
const failed = ref(false);
const hosts = computed(() => searchHosts(access.value));
const hasCustomHost = computed(() =>
  hosts.value.some((host) => !searchSources.some((known) => known === host)),
);
const preview = computed(() =>
  officeInstructions(
    ru.value,
    source.value,
    access.value,
    engine.value || undefined,
  ),
);
const added = computed(() => props.current.includes(preview.value));
watch(
  () => [open.value, props.agentRef, props.agentVersion] as const,
  async ([active, id], _, onCleanup) => {
    access.value = undefined;
    source.value = "";
    failed.value = false;
    loading.value = active;
    if (!active) return;
    const controller = new AbortController();
    onCleanup(() => controller.abort());
    try {
      const view = await loadAgentRuntime(id, controller.signal);
      if (
        !controller.signal.aborted &&
        view.configuration.agentRef === id &&
        view.environment.ready
      )
        access.value = view.environment.currentVersion.policy.network.webAccess;
    } catch {
      if (!controller.signal.aborted) failed.value = true;
    } finally {
      if (!controller.signal.aborted) loading.value = false;
    }
  },
);
function toggle(event: Event) {
  open.value = (event.currentTarget as HTMLDetailsElement).open;
}
function label(host: string) {
  if (host === searchSources[0])
    return ru.value ? "Русская Википедия" : "Russian Wikipedia";
  if (host === searchSources[1])
    return ru.value
      ? "OpenAlex · публикации на русском"
      : "OpenAlex · Russian publications";
  return (ru.value ? "Свой сервер · " : "Custom server · ") + host;
}
</script>
<template>
  <details class="office-preset" @toggle="toggle">
    <summary>
      {{
        ru ? "Шаблон для документов и поиска" : "Document and search template"
      }}
    </summary>
    <div v-if="open" class="office-preset__body">
      <p>
        {{
          ru
            ? "Шаблон дополняет черновик. Для вложений включите «Файлы» в возможностях сотрудника. Для поиска укажите разрешённый домен в рабочем окружении."
            : "Append to the draft. Files require artifact permissions. Network permissions are set in the environment."
        }}
      </p>
      <p v-if="loading" role="status">
        {{ ru ? "Проверяем окружение…" : "Checking environment…" }}
      </p>
      <p v-else-if="failed" role="alert">
        {{
          ru
            ? "Не удалось проверить окружение. Закройте и откройте шаблон для повтора."
            : "Could not check the environment. Close and reopen to retry."
        }}
      </p>
      <label v-else class="field">
        {{ ru ? "Источник поиска" : "Search source" }}
        <select v-model="source" :disabled="busy">
          <option value="">
            {{ ru ? "Только документы" : "Documents only" }}
          </option>
          <option v-for="host in hosts" :key="host" :value="host">
            {{ label(host) }}
          </option>
          <option v-if="!hasCustomHost" disabled>
            {{
              ru
                ? "Яндекс, DuckDuckGo, Google · нужен SearXNG"
                : "Yandex, DuckDuckGo, Google · requires SearXNG"
            }}
          </option>
        </select>
      </label>
      <p v-if="!loading && !failed && !hosts.length" class="secondary-text">
        {{
          ru
            ? "Для поиска выберите в окружении режим «Указанные домены · только чтение»."
            : "To search, publish read-only access and GET for the exact source domain. Apply the version to this employee."
        }}
      </p>
      <p v-if="!loading && !failed && !hasCustomHost" class="secondary-text">
        {{
          ru
            ? "Для поиска через Яндекс, DuckDuckGo или Google разрешите GET для домена своего сервера SearXNG. Опубликуйте окружение и примените его к сотруднику."
            : "To use Yandex, DuckDuckGo or Google, allow GET for your SearXNG host. Publish the environment and apply it to this employee."
        }}
      </p>
      <label v-if="customSearch" class="field">
        {{ ru ? "Поисковая система" : "Search engine" }}
        <select v-model="engine" :disabled="busy">
          <option value="">
            {{ ru ? "По настройкам сервера" : "Server defaults" }}
          </option>
          <option v-for="item in webEngines" :key="item" :value="item">
            {{ webEngineLabel(item, ru) }}
          </option>
        </select>
      </label>
      <label v-if="customSearch" class="office-preset__confirm">
        <input v-model="confirmSearch" type="checkbox" :disabled="busy" />
        <span>{{
          ru
            ? "Подтверждаю, что это наш сервер SearXNG, на нём включены выдача JSON и выбранный поиск. Текст запроса передаётся поисковым системам. Список разрешённых систем ограничивает администратор сервера."
            : "This is our SearXNG server with JSON and the selected search enabled. Search engines receive query text. The server administrator controls allowed engines."
        }}</span>
      </label>
      <pre>{{ preview }}</pre>
      <button
        class="button"
        type="button"
        :disabled="busy || loading || added || (customSearch && !confirmSearch)"
        @click="emit('append', preview)"
      >
        {{
          added
            ? ru
              ? "Уже в инструкциях"
              : "Already in instructions"
            : ru
              ? "Добавить в конец инструкций"
              : "Append to instructions"
        }}
      </button>
    </div>
  </details>
</template>
<style scoped>
.office-preset {
  min-width: 0;
  border: 1px solid var(--border);
  padding: 12px;
  border-radius: 8px;
}
.office-preset__confirm {
  display: flex;
  align-items: flex-start;
  gap: 8px;
}
summary {
  cursor: pointer;
  font-weight: 600;
}
.office-preset__body {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  gap: 10px;
  padding-top: 10px;
  overflow-wrap: anywhere;
}
p,
pre {
  margin: 0;
}
pre {
  white-space: pre-wrap;
  max-height: 15rem;
  overflow: auto;
  background: var(--surface-subtle);
  padding: 10px;
  font: inherit;
}
select {
  max-width: 100%;
}
button {
  justify-self: start;
  white-space: normal;
}
</style>
