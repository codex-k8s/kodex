<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from "vue";
import { useI18n } from "vue-i18n";
import { useRoute } from "vue-router";
import { asProblem, type AppProblem } from "@/shared/api/problem";
import { useSessionStore } from "@/features/session/store";
import ModalDialog from "@/shared/ui/ModalDialog.vue";
import ProblemNotice from "@/shared/ui/ProblemNotice.vue";
import {
  readModelInput,
  type ModelInputDocument,
  type ModelInputRequest,
} from "./model-input";
import type { RunActivityItem } from "./run-activity";

const props = defineProps<{ items: readonly RunActivityItem[] }>();
const entries = computed(() => {
  const attempts = new Map<
    string,
    {
      key: string;
      request: ModelInputRequest;
      occurredAt: string;
    }
  >();
  for (const item of props.items) {
    const value = item.modelMeasurement;
    const execution = item.execution;
    if (
      !execution ||
      value?.source !== "HTTP_REQUEST" ||
      !/^request_[a-f0-9]{48}$/.test(value.ref)
    )
      continue;
    const request = {
      runRef: execution.runRef,
      sessionRef: execution.sessionRef,
      turnRef: execution.turnRef,
      requestRef: value.ref,
      phase: value.phase,
    };
    const key = JSON.stringify([
      request.runRef,
      request.sessionRef,
      request.turnRef,
      request.requestRef,
      request.phase,
    ]);
    attempts.set(key, { key, request, occurredAt: item.occurredAt });
  }
  return [...attempts.values()].reverse();
});
const { locale } = useI18n();
const route = useRoute();
const dateFormatter = computed(
  () =>
    new Intl.DateTimeFormat(locale.value, {
      dateStyle: "short",
      timeStyle: "medium",
    }),
);
const open = ref(false);
const selected = ref("");
const formed = ref(false);
const raw = ref(false);
const search = ref("");
const document = ref<ModelInputDocument>();
const problem = ref<AppProblem>();
const loading = ref(false);
const copied = ref(false);
let active: AbortController | undefined;

const formattedSections = computed(() =>
  Object.entries(document.value?.sections ?? {}).map(([name, value]) => {
    const text =
      typeof value === "string" ? value : JSON.stringify(value, null, 2);
    return { name, text, searchText: `${name}\n${text}`.toLocaleLowerCase() };
  }),
);
const sections = computed(() => {
  const term = search.value.trim().toLocaleLowerCase();
  return term
    ? formattedSections.value.filter((section) =>
        section.searchText.includes(term),
      )
    : formattedSections.value;
});

function clear(): void {
  active?.abort();
  active = undefined;
  document.value = undefined;
  problem.value = undefined;
  loading.value = false;
  copied.value = false;
}

async function load(): Promise<void> {
  clear();
  const entry = entries.value.find(
    (candidate) => candidate.key === selected.value,
  );
  if (!open.value || !entry) return;
  const controller = new AbortController();
  active = controller;
  loading.value = true;
  try {
    const result = await readModelInput(
      entry.request,
      formed.value,
      controller.signal,
    );
    if (active === controller) document.value = result;
  } catch (error) {
    if (active === controller) {
      const failure = asProblem(error);
      if (failure.kind !== "not-found") problem.value = failure;
    }
  } finally {
    if (active === controller) loading.value = false;
  }
}

function show(): void {
  open.value = true;
  selected.value = entries.value[0]?.key ?? "";
}

function close(): void {
  open.value = false;
  clear();
  search.value = "";
  raw.value = false;
}

async function copy(): Promise<void> {
  try {
    if (!document.value?.text) return;
    await navigator.clipboard.writeText(document.value.text);
    copied.value = true;
  } catch {
    copied.value = false;
  }
}

async function reauthenticate(): Promise<void> {
  clear();
  try {
    await useSessionStore().beginLogin(route.fullPath, true);
  } catch (error) {
    if (open.value) problem.value = asProblem(error);
  }
}

watch([open, selected, formed], () => {
  if (open.value) void load();
});
watch(entries, (attempts) => {
  if (
    open.value &&
    selected.value &&
    !attempts.some((entry) => entry.key === selected.value)
  )
    close();
});
onBeforeUnmount(clear);
</script>

<template>
  <button class="button button--ghost" type="button" @click="show">
    {{ $t("modelMeasurements.inputInspector.title") }}
  </button>
  <Teleport to="body">
    <ModalDialog
      v-if="open"
      :title="$t('modelMeasurements.inputInspector.title')"
      size="xl"
      @close="close"
    >
      <div class="model-input-inspector stack">
        <label v-if="entries.length" class="model-input-inspector__select">
          {{ $t("modelMeasurements.inputInspector.request") }}
          <select v-model="selected">
            <option
              v-for="(entry, index) in entries"
              :key="entry.key"
              :value="entry.key"
            >
              {{ dateFormatter.format(new Date(entry.occurredAt)) }} ·
              {{ $t(`modelMeasurements.${entry.request.phase}`) }} ·
              {{ entries.length - index }}
            </option>
          </select>
        </label>
        <div v-if="selected" class="model-input-inspector__actions">
          <button
            class="button button--secondary"
            type="button"
            :aria-pressed="formed"
            @click="formed = true"
          >
            {{ $t("modelMeasurements.inputInspector.formed") }}
          </button>
          <button
            class="button button--secondary"
            type="button"
            :aria-pressed="!formed"
            @click="formed = false"
          >
            {{ $t("modelMeasurements.inputInspector.sent") }}
          </button>
        </div>
        <p v-if="loading" role="status">{{ $t("common.loading") }}</p>
        <ProblemNotice v-else-if="problem" :problem="problem" @retry="load" />
        <p v-else-if="!document?.text" role="status">
          {{
            $t(
              `modelMeasurements.inputInspector.${document?.metadata.status ?? "NOT_CAPTURED"}`,
            )
          }}
        </p>
        <button
          v-if="problem?.code === 'FRESH_AUTHENTICATION_REQUIRED'"
          type="button"
          class="button button--secondary"
          @click="reauthenticate"
        >
          {{ $t("runtimeSecrets.reauthenticate") }}
        </button>
        <template v-if="document && !loading">
          <p v-if="document.text">
            {{
              $t(
                formed
                  ? "modelMeasurements.inputInspector.formedBoundary"
                  : "modelMeasurements.inputInspector.sentBoundary",
              )
            }}
          </p>
          <dl class="model-input-inspector__metadata">
            <dt>{{ $t("modelMeasurements.inputInspector.model") }}</dt>
            <dd>
              {{
                document.metadata.provider === "UNKNOWN"
                  ? $t("modelMeasurements.unknown")
                  : document.metadata.provider
              }}
              · {{ document.metadata.model }}
            </dd>
            <dt>{{ $t("modelMeasurements.inputInspector.revision") }}</dt>
            <dd>{{ document.metadata.runtimeRevisionRef }}</dd>
            <dt>{{ $t("modelMeasurements.inputInspector.request") }}</dt>
            <dd>
              {{ document.metadata.requestRef }} ·
              {{
                $t(
                  `modelMeasurements.inputInspector.kinds.${document.metadata.kind}`,
                )
              }}
            </dd>
            <dt>{{ $t("modelMeasurements.inputInspector.session") }}</dt>
            <dd>
              {{ document.metadata.sessionRef }} ·
              {{ document.metadata.turnRef }}
            </dd>
          </dl>
          <template v-if="document.text">
            <div class="model-input-inspector__actions">
              <label
                ><input v-model="raw" type="checkbox" />
                {{ $t("modelMeasurements.inputInspector.raw") }}</label
              >
              <input
                v-if="!raw"
                v-model="search"
                type="search"
                :aria-label="$t('modelMeasurements.inputInspector.search')"
                :placeholder="$t('modelMeasurements.inputInspector.search')"
              />
              <button
                type="button"
                class="button button--secondary"
                @click="copy"
              >
                {{
                  $t(
                    copied
                      ? "modelMeasurements.inputInspector.copied"
                      : "modelMeasurements.inputInspector.copy",
                  )
                }}
              </button>
            </div>
            <pre v-if="raw">{{ document.text }}</pre>
            <template v-else>
              <p v-if="search.trim() && !sections.length" role="status">
                {{ $t("modelMeasurements.inputInspector.searchEmpty") }}
              </p>
              <details v-for="section in sections" :key="section.name">
                <summary tabindex="0">{{ section.name }}</summary>
                <pre>{{ section.text }}</pre>
              </details>
            </template>
          </template>
        </template>
      </div>
    </ModalDialog>
  </Teleport>
</template>

<style scoped>
.model-input-inspector {
  min-width: 0;
}
.model-input-inspector__select {
  display: grid;
  gap: 6px;
}
.model-input-inspector__actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
}
.model-input-inspector__metadata {
  display: grid;
  grid-template-columns: auto minmax(0, 1fr);
  gap: 4px 12px;
}
.model-input-inspector__metadata dd {
  margin: 0;
  overflow-wrap: anywhere;
}
pre {
  max-height: 48vh;
  overflow: auto;
  overflow-wrap: anywhere;
  white-space: pre-wrap;
}
</style>
