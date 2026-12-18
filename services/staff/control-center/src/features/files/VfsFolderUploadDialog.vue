<script setup lang="ts">
import { computed, onBeforeUnmount, ref, useId } from "vue";
import { useI18n } from "vue-i18n";
import { bindArtifactToVfsFolder, uploadArtifactItem } from "./api";
import type {
  Artifact,
  VfsUploadTarget,
} from "@/shared/api/generated/openapi/types.gen";
import { artifactContentAdmitted } from "@/shared/api/artifact-admission";
import {
  maximumUploadBytes,
  fileSizeLimitProblem,
} from "@/shared/api/artifact-upload";
import { asProblem, type AppProblem } from "@/shared/api/problem";
import ModalDialog from "@/shared/ui/ModalDialog.vue";
import ProblemNotice from "@/shared/ui/ProblemNotice.vue";
import StatusBadge from "@/shared/ui/StatusBadge.vue";
import { useServerMessage } from "@/shared/ui/server-message";

const props = defineProps<{ target: VfsUploadTarget; folderName: string }>();
const emit = defineEmits<{ close: []; uploaded: [] }>();
const { locale } = useI18n();
const ru = computed(() => locale.value.toLowerCase().startsWith("ru"));
const inputId = useId();
const serverMessage = useServerMessage();
const scopeLabel = computed(() => {
  const name = serverMessage(props.target.name);
  if (props.target.kind === "AGENT")
    return ru.value ? `Сотрудник «${name}»` : `Agent “${name}”`;
  if (props.target.kind === "ENVIRONMENT") {
    const version = String(props.target.targetVersion);
    return ru.value
      ? `Сотрудники проекта, которым назначено окружение «${name}», версия ${version}`
      : `Project agents assigned to “${name}”, version ${version}`;
  }
  return ru.value ? `Проект «${name}»` : `Project “${name}”`;
});
type State =
  | "READY"
  | "UPLOADING"
  | "BINDING"
  | "DONE"
  | "UNASSIGNED"
  | "FAILED";
interface UploadRow {
  file: File;
  state: State;
  scan?: Artifact["scanState"];
  problem?: AppProblem;
}
const rows = ref<UploadRow[]>([]);
const uploadStatus = ref<HTMLUListElement>();
const busy = ref(false);
const targetVersion = ref(props.target.targetVersion);
let request: AbortController | undefined;
function selectFiles(event: Event): void {
  const input = event.target as HTMLInputElement;
  rows.value = Array.from(input.files ?? []).map((file) =>
    file.size > maximumUploadBytes
      ? {
          file,
          state: "FAILED",
          problem: fileSizeLimitProblem(),
        }
      : { file, state: "READY" },
  );
}
function stateLabel(state: State): string {
  const labels = ru.value
    ? {
        READY: "Готов к загрузке",
        UPLOADING: "Загрузка и проверка",
        BINDING: "Назначается доступ",
        DONE: "Файл доступен в папке",
        UNASSIGNED: "Файл загружен, доступ не назначен",
        FAILED: "Файл не загружен",
      }
    : {
        READY: "Ready to upload",
        UPLOADING: "Uploading and scanning",
        BINDING: "Assigning access",
        DONE: "File available in the folder",
        UNASSIGNED: "File uploaded, access was not assigned",
        FAILED: "Upload failed",
      };
  return labels[state];
}
async function upload(): Promise<void> {
  if (busy.value || !rows.value.some((row) => row.state === "READY")) return;
  request = new AbortController();
  const { signal } = request;
  const target = { ...props.target, targetVersion: targetVersion.value };
  let anyUploaded = false;
  uploadStatus.value?.focus({ preventScroll: true });
  busy.value = true;
  try {
    for (const row of rows.value) {
      if (row.state !== "READY") continue;
      try {
        signal.throwIfAborted();
        row.state = "UPLOADING";
        const artifact = await uploadArtifactItem(target.projectRef, row.file, {
          ...(target.kind === "PROJECT" ? {} : { folderPath: target.path }),
          signal,
          onProgress() {},
        });
        signal.throwIfAborted();
        if (artifact.projectRef !== target.projectRef)
          throw new Error("Unexpected upload scope");
        anyUploaded = true;
        row.scan = artifact.scanState;
        if (!artifactContentAdmitted(artifact.scanState)) {
          row.state = "UNASSIGNED";
          continue;
        }
        if (target.kind !== "PROJECT") {
          row.state = "BINDING";
          await bindArtifactToVfsFolder(artifact, target, true, signal);
          signal.throwIfAborted();
          // Existing knowledge bindings advance the agent version once per new file.
          if (target.kind === "AGENT") {
            target.targetVersion++;
            targetVersion.value = target.targetVersion;
          }
        }
        row.state = "DONE";
      } catch (error) {
        if (signal.aborted) return;
        row.problem = asProblem(error);
        row.state = row.state === "BINDING" ? "UNASSIGNED" : "FAILED";
      }
    }
  } finally {
    if (!signal.aborted) {
      busy.value = false;
      if (anyUploaded) emit("uploaded");
    }
  }
}
onBeforeUnmount(() => request?.abort());
</script>

<template>
  <ModalDialog
    :title="ru ? 'Загрузить файлы сюда' : 'Upload files here'"
    :busy="busy"
    size="lg"
    @close="emit('close')"
  >
    <form class="vfs-folder-upload" @submit.prevent="upload">
      <dl>
        <div>
          <dt>{{ ru ? "Папка" : "Folder" }}</dt>
          <dd>{{ folderName }}</dd>
        </div>
        <div>
          <dt>{{ ru ? "Область доступа" : "Access scope" }}</dt>
          <dd>{{ scopeLabel }}</dd>
        </div>
      </dl>
      <label :for="inputId">
        {{ ru ? "Выбрать файлы" : "Choose files" }}
        <input
          :id="inputId"
          type="file"
          multiple
          :disabled="busy"
          @change="selectFiles"
        />
      </label>
      <ul
        v-if="rows.length"
        ref="uploadStatus"
        tabindex="-1"
        aria-live="polite"
      >
        <li v-for="(row, index) in rows" :key="index">
          <div class="vfs-folder-upload__status">
            <strong>{{ row.file.name }}</strong>
            <StatusBadge v-if="row.scan" :state="row.scan" />
            <span>{{ stateLabel(row.state) }}</span>
          </div>
          <ProblemNotice v-if="row.problem" :problem="row.problem" compact />
        </li>
      </ul>
      <button
        class="button button--primary"
        type="submit"
        :disabled="busy || !rows.some((row) => row.state === 'READY')"
      >
        {{ ru ? "Загрузить" : "Upload" }}
      </button>
    </form>
  </ModalDialog>
</template>

<style scoped>
.vfs-folder-upload,
.vfs-folder-upload label,
.vfs-folder-upload dd {
  display: grid;
  gap: 8px;
  overflow-wrap: anywhere;
}
.vfs-folder-upload dl,
.vfs-folder-upload ul {
  display: grid;
  gap: 10px;
  padding: 0;
  margin: 0;
}
.vfs-folder-upload dt {
  color: var(--muted);
  font-size: 0.8rem;
}
.vfs-folder-upload dd {
  margin: 2px 0 0;
}
.vfs-folder-upload ul {
  list-style: none;
}
.vfs-folder-upload li {
  padding: 8px 0;
  border-top: 1px solid var(--border);
}
.vfs-folder-upload__status {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
}
.vfs-folder-upload button {
  justify-self: end;
}
</style>
