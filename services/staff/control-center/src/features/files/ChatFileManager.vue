<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref } from "vue";
import { useI18n } from "vue-i18n";
import { useRoute, useRouter } from "vue-router";
import { usePlatformStore } from "@/features/platform/store";
import type { Artifact } from "@/shared/api/generated/openapi/types.gen";
import ModalDialog from "@/shared/ui/ModalDialog.vue";
import FilesWorkspace from "./FilesWorkspace.vue";
import VfsBrowser from "./VfsBrowser.vue";
import type { VfsFolderLocation } from "./vfs-location";
import { artifactTab, chatFileFolders } from "./chat-file-location";

const props = defineProps<{
  artifact: Artifact;
  projectRef: string;
  initialView: "file" | "folder";
}>();
const emit = defineEmits<{ close: [] }>();
const { t } = useI18n();
const platform = usePlatformStore();
const view = ref(props.initialView);
const selectedRef = ref(props.artifact.ref);
const initialTab = ref(artifactTab(props.artifact.source));
const folders = ref(
  chatFileFolders(
    props.artifact,
    platform.projects[props.projectRef]?.name ?? t("vfs.kind.PROJECT"),
    platform.runs[props.artifact.runRef ?? ""]?.title ?? t("vfs.kind.RUN"),
  ),
);
function selectFile(reference: string, trail: VfsFolderLocation[]): void {
  // При возврате читаем эту подпапку заново с действующими правами.
  folders.value = trail;
  selectedRef.value = reference;
  initialTab.value = artifactTab(
    platform.artifacts[reference]?.source ?? props.artifact.source,
  );
  view.value = "file";
}

// Запись без изменения URL оставляет выбор беседы и сессии за текущей страницей.
// Назад закрывает именно это окно. При переходе в другой чат отката маршрута нет.
const router = useRouter();
const route = useRoute();
const marker = crypto.randomUUID();
const original = route.fullPath;
let disposed = false;
let closing = false;
const ownsEntry = () =>
  (history.state as { chatFileDialog?: unknown } | null)?.chatFileDialog ===
    marker && route.fullPath === original;
function close(): void {
  if (closing) return;
  closing = true;
  if (ownsEntry()) router.back();
  emit("close");
}
function leave(): void {
  if (!ownsEntry()) emit("close");
}
onMounted(async () => {
  const failure = await router.push({
    path: route.path,
    query: route.query,
    hash: route.hash,
    force: true,
    state: { chatFileDialog: marker },
  });
  if (failure) return;
  if (disposed) {
    if (ownsEntry()) router.back();
    return;
  }
  window.addEventListener("popstate", leave);
});
onBeforeUnmount(() => {
  disposed = true;
  window.removeEventListener("popstate", leave);
});
</script>

<template>
  <Teleport to="body">
    <ModalDialog :title="$t('files.title')" size="full" @close="close">
      <div
        class="chat-file-manager"
        @keydown.esc="
          ($event.target as Element).closest(
            '.chat-file-manager [role=dialog]',
          ) && $event.stopPropagation()
        "
      >
        <div
          class="segmented-control"
          role="group"
          :aria-label="$t('files.tabs')"
        >
          <button
            type="button"
            :aria-pressed="view === 'file'"
            @click="view = 'file'"
          >
            {{ $t("files.tab.FILES") }}
          </button>
          <button
            type="button"
            :aria-pressed="view === 'folder'"
            @click="view = 'folder'"
          >
            {{ $t("vfs.structure") }}
          </button>
        </div>
        <FilesWorkspace
          v-if="view === 'file'"
          embedded
          mode="ACTIVE"
          :project-ref="projectRef"
          :initial-artifact-ref="selectedRef"
          :initial-tab="initialTab"
          @selection="selectedRef = $event"
        />
        <VfsBrowser
          v-else
          :project-ref="projectRef"
          :embedded-trail="folders"
          @open-artifact="selectFile"
        />
      </div>
    </ModalDialog>
  </Teleport>
</template>

<style scoped>
.chat-file-manager {
  min-width: 0;
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  gap: 12px;
}
.chat-file-manager .segmented-control {
  justify-self: start;
  max-width: 100%;
}
.chat-file-manager .segmented-control button[aria-pressed="true"] {
  background: var(--accent-soft);
  color: var(--accent);
}
</style>
