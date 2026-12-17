<script setup lang="ts">
import { onMounted, onScopeDispose, ref, watch } from "vue";

import type {
  Artifact,
  AttachmentSetItem,
  AttachmentSetPurpose,
} from "@/shared/api/generated/openapi/types.gen";
import { readAttachmentSet } from "@/shared/api/attachment-sets";
import {
  loadArtifactRevisionPage,
  readProjectArtifact,
} from "@/shared/api/artifact-revisions";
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

async function findVersion(
  item: AttachmentSetItem,
  projectRef: string | undefined,
  signal: AbortSignal,
): Promise<Artifact> {
  const artifact = await readProjectArtifact(
    projectRef,
    item.artifactRef,
    signal,
  );
  if (
    artifact.revision === item.artifactRevision &&
    artifact.digest === item.digest
  )
    return artifact;
  const visited = new Set<string>();
  let token: string | undefined;
  do {
    const page = await loadArtifactRevisionPage(artifact.ref, token, signal);
    const matching = page.items.find(
      (entry) =>
        entry.revision === item.artifactRevision &&
        entry.digest === item.digest,
    );
    if (matching)
      return {
        ...artifact,
        fileName: matching.fileName,
        mediaType: matching.mediaType,
        sizeBytes: matching.sizeBytes,
        digest: matching.digest,
        scanState: matching.scanState,
        source: matching.source,
        revision: matching.revision,
        currentRevisionRef: matching.ref,
        previewAvailable: matching.previewAvailable,
        captureOrigin: matching.captureOrigin,
      };
    token = page.nextPageToken;
    if (token && visited.has(token)) break;
    if (token) visited.add(token);
  } while (token);
  throw new Error("Work attachment version is unavailable");
}

async function load(): Promise<void> {
  if (ready.value || loading.value) return;
  const read = new AbortController();
  controller = read;
  const { attachmentSetRef, projectRef, purpose } = props;
  const current = () => controller === read && !read.signal.aborted;
  loading.value = true;
  files.value = [];
  problem.value = undefined;
  try {
    const set = await readAttachmentSet(attachmentSetRef, read.signal);
    if (!current()) return;
    if (
      set.ref !== attachmentSetRef ||
      set.projectRef !== projectRef ||
      (typeof purpose === "string"
        ? set.purpose !== purpose
        : !purpose.includes(set.purpose)) ||
      set.state !== "FINALIZED" ||
      set.items.length !== set.itemCount
    )
      throw new Error("Work attachment set scope is invalid");
    const resolved = await Promise.allSettled(
      set.items.map((item) => findVersion(item, projectRef, read.signal)),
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
    if (current()) problem.value = asProblem(error);
  } finally {
    if (current()) loading.value = false;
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
    <ProblemNotice v-if="problem" :problem="problem" compact @retry="load" />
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
