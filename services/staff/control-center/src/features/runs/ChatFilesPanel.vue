<script setup lang="ts">
import { X } from "@lucide/vue";
import { computed, onMounted, ref, watch } from "vue";
import type { Artifact } from "@/shared/api/generated/openapi/types.gen";
import { ownerRequestSignal } from "@/shared/api/owner-lifetime";
import { isRunnerServiceArtifact } from "@/shared/api/artifact-admission";
import { asProblem, type AppProblem } from "@/shared/api/problem";
import ProblemNotice from "@/shared/ui/ProblemNotice.vue";
import {
  findVersion,
  readChatFiles,
} from "@/features/files/chat-attachment-read";
import { onSupportFilesVerified } from "@/features/files/artifact-catalog-revision";
import { artifactContentKey } from "@/features/files/model";
import ResultFileCard from "@/features/files/ResultFileCard.vue";
import type { RunActivityItem } from "./run-activity";

const props = defineProps<{
  items: readonly RunActivityItem[];
  projectRef: string;
  earlierRoot?: string;
  historyBusy?: boolean;
  historyFailed?: boolean;
}>();
const emit = defineEmits<{ close: []; earlier: []; retry: [] }>();
const search = ref<HTMLInputElement>();
const query = ref("");
const reload = ref(0);
const loading = ref(false);
const problem = ref<AppProblem>();
const inputs = ref<Artifact[]>([]);
const outputs = ref<Artifact[]>([]);
onMounted(() => search.value?.focus());
const sections = computed(() =>
  [
    { label: "runs.chatSourceFiles", files: inputs.value },
    { label: "runs.outputFiles", files: outputs.value },
  ].map((section) => ({
    ...section,
    files: section.files.filter((file) =>
      file.fileName.toLowerCase().includes(query.value.trim().toLowerCase()),
    ),
  })),
);
const sources = computed(() =>
  JSON.stringify(
    props.items.flatMap((item) => {
      const file = item.artifact;
      if (item.inputFiles) return [JSON.stringify(item.inputFiles)];
      if (
        file &&
        file.projectRef === props.projectRef &&
        file.lifecycleState === "ACTIVE" &&
        (file.source === "AGENT_RESULT" ||
          file.source === "INTEGRATION_RESULT") &&
        file.ref === item.artifactRef
      )
        return [artifactContentKey(file)];
      return [];
    }),
  ),
);
const scope = computed(() =>
  JSON.stringify([
    sources.value,
    props.earlierRoot,
    props.historyBusy,
    props.historyFailed,
    props.projectRef,
    reload.value,
  ]),
);
const verification = ref(0);
let reading = false;
onSupportFilesVerified(() => {
  if (
    !reading &&
    !props.historyBusy &&
    !props.historyFailed &&
    !props.earlierRoot
  )
    verification.value++;
});
watch(
  [scope, verification],
  async ([current], [previous], cleanup) => {
    const controller = new AbortController();
    cleanup(() => controller.abort());
    const signal = AbortSignal.any([controller.signal, ownerRequestSignal()]);
    // Только повторное чтение тех же источников сохраняет открытые карточки.
    // Смена области и отказ удаляют старые данные.
    const recheck = current === previous;
    if (!recheck) {
      inputs.value = [];
      outputs.value = [];
    }
    const nextInputs: Artifact[] = recheck ? [] : inputs.value;
    const nextOutputs: Artifact[] = recheck ? [] : outputs.value;
    problem.value = undefined;
    loading.value = !recheck;
    if (props.historyFailed || props.historyBusy) return;
    if (props.earlierRoot) {
      emit("earlier");
      return;
    }
    reading = true;
    const seen = new Set<string>();
    const projectRef = props.projectRef;
    try {
      for (const item of props.items) {
        signal.throwIfAborted();
        const input = item.inputFiles;
        const file = item.artifact;
        if (input && !seen.has(input.attachmentSetRef)) {
          seen.add(input.attachmentSetRef);
          const { resolved } = await readChatFiles(
            { ...input, projectRef },
            signal,
          );
          signal.throwIfAborted();
          for (const entry of resolved) {
            if (entry.status === "fulfilled") nextInputs.push(entry.value);
            else problem.value = asProblem(entry.reason);
          }
        }
        if (
          !file ||
          file.projectRef !== projectRef ||
          file.ref !== item.artifactRef ||
          file.lifecycleState !== "ACTIVE" ||
          !["AGENT_RESULT", "INTEGRATION_RESULT"].includes(file.source) ||
          seen.has(file.currentRevisionRef)
        )
          continue;
        seen.add(file.currentRevisionRef);
        const exact = await findVersion(
          {
            artifactRef: file.ref,
            artifactRevision: file.revision,
            digest: file.digest,
          },
          projectRef,
          signal,
        );
        signal.throwIfAborted();
        if (
          exact.currentRevisionRef === file.currentRevisionRef &&
          exact.lifecycleState === "ACTIVE" &&
          exact.runRef === file.runRef &&
          !isRunnerServiceArtifact(exact)
        )
          nextOutputs.push(exact);
      }
    } catch (e) {
      if (!signal.aborted) problem.value = asProblem(e);
    } finally {
      if (!signal.aborted) {
        inputs.value = nextInputs;
        outputs.value = nextOutputs;
        loading.value = false;
        reading = false;
      }
    }
  },
  { immediate: true },
);
</script>
<template>
  <aside
    class="chat-files"
    :aria-label="$t('runs.chatFiles')"
    @keydown.esc.stop="emit('close')"
  >
    <header>
      <strong>{{ $t("runs.chatFiles") }}</strong
      ><button
        class="icon-button"
        type="button"
        :aria-label="$t('common.close')"
        @click="emit('close')"
      >
        <X :size="18" />
      </button>
    </header>
    <input
      type="search"
      v-model="query"
      ref="search"
      :placeholder="$t('files.search')"
      :aria-label="$t('files.search')"
    />
    <button
      v-if="historyFailed"
      class="button"
      type="button"
      @click="emit('retry')"
    >
      {{ $t("common.retry") }}
    </button>
    <p v-else-if="loading" role="status">{{ $t("common.loading") }}</p>
    <ProblemNotice v-if="problem" :problem="problem" @retry="reload++" />
    <section v-for="section in sections" :key="section.label">
      <h3>{{ $t(section.label) }} · {{ section.files.length }}</h3>
      <p v-if="!section.files.length && !loading && !problem">
        {{ $t(query.trim() ? "runs.noFilesFound" : "runs.emptyFiles") }}
      </p>
      <div
        v-for="(file, index) in section.files"
        :key="file.currentRevisionRef + index"
      >
        <small
          >{{ new Date(file.createdAt).toLocaleString($i18n.locale) }} · v{{
            file.revision
          }}</small
        >
        <ResultFileCard :artifact="file" chat />
      </div>
    </section>
  </aside>
</template>
<style scoped>
.chat-files {
  position: absolute;
  inset: 0 0 0 auto;
  z-index: 6;
  width: min(100%, 29rem);
  overflow: auto;
  background: var(--surface, white);
  border-inline-start: 1px solid var(--border);
  padding: 16px;
  box-shadow: -6px 6px 20px #0001;
  overscroll-behavior: contain;
}
header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin-bottom: 12px;
}
input {
  width: 100%;
}
small {
  display: block;
  color: var(--muted);
  margin: 12px 0 4px;
}
h3 {
  font-size: 1rem;
  margin-block: 18px 8px;
}
</style>
