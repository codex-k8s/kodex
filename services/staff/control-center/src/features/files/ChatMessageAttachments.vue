<script setup lang="ts">
import { onMounted, onScopeDispose, ref, watch } from "vue";

import type {
  Artifact,
  AttachmentSetPurpose,
} from "@/shared/api/generated/openapi/types.gen";
import { onSupportFilesVerified } from "./artifact-catalog-revision";
import { readChatFiles } from "./chat-attachment-read";
import { asProblem, type AppProblem } from "@/shared/api/problem";
import ProblemNotice from "@/shared/ui/ProblemNotice.vue";
import ResultFileCard from "./ResultFileCard.vue";

const props = defineProps<{
  attachmentSetRef: string;
  projectRef?: string;
  purpose: AttachmentSetPurpose | readonly AttachmentSetPurpose[];
  expanded?: boolean;
}>();
const opened = ref(props.expanded);
const files = ref<(Artifact & { attachmentPosition?: number })[]>([]);
const loading = ref(false);
const ready = ref(false);
const problem = ref<AppProblem>();
let controller: AbortController | undefined;

onSupportFilesVerified(() => {
  if (opened.value) void load(true);
});

async function load(recheck = false): Promise<void> {
  if (controller || (!recheck && ready.value)) return;
  const read = new AbortController();
  controller = read;
  const { attachmentSetRef, projectRef, purpose } = props;
  const current = () => controller === read && !read.signal.aborted;
  loading.value = !recheck;
  if (!recheck) files.value = [];
  problem.value = undefined;
  try {
    const { set, resolved } = await readChatFiles(
      { attachmentSetRef, projectRef, purpose },
      read.signal,
    );
    if (!current()) return;
    // Номер из набора совпадает с картой папки даже при недоступности
    // предыдущего вложения. Имя для скачивания оставляем исходным.
    files.value = resolved.flatMap((result, index) => {
      if (result.status !== "fulfilled") return [];
      return [
        {
          ...result.value,
          attachmentPosition:
            set.itemCount > 1 ? set.items[index]?.position : undefined,
        },
      ];
    });
    const unavailable = resolved.find((result) => result.status === "rejected");
    if (unavailable?.status === "rejected")
      problem.value = asProblem(unavailable.reason);
    ready.value = !unavailable;
  } catch (error) {
    if (current()) {
      files.value = [];
      ready.value = false;
      problem.value = asProblem(error);
    }
  } finally {
    if (current()) {
      loading.value = false;
      controller = undefined;
    }
  }
}

function reset(): void {
  controller?.abort();
  controller = undefined;
  loading.value = false;
  ready.value = false;
  problem.value = undefined;
  files.value = [];
}
function toggle(event: Event): void {
  opened.value = (event.currentTarget as HTMLDetailsElement).open;
}
onMounted(() => {
  if (opened.value) void load();
});
watch(
  [
    opened,
    () => props.attachmentSetRef,
    () => props.projectRef,
    () => props.purpose,
  ],
  () => {
    reset();
    if (opened.value) void load();
  },
);
onScopeDispose(reset);
</script>

<template>
  <details class="work-message-files" :open="opened" @toggle="toggle">
    <summary>{{ $t("runs.inputFiles") }}</summary>
    <p v-if="loading" role="status">{{ $t("common.loading") }}</p>
    <ProblemNotice v-if="problem" :problem="problem" @retry="load()" />
    <ResultFileCard
      v-for="artifact in files"
      :key="artifact.currentRevisionRef"
      :artifact="artifact"
      :attachment-position="artifact.attachmentPosition"
      chat
    />
  </details>
</template>

<style scoped>
.work-message-files {
  min-width: 0;
}
.work-message-files summary {
  cursor: pointer;
  font-size: 0.85rem;
  color: var(--muted);
}
.work-message-files > :not(summary) {
  margin-top: 4px;
}
</style>
