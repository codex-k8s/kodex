<script setup lang="ts">
import { ImagePlus, Trash2 } from "@lucide/vue";
import { computed, onBeforeUnmount, ref, shallowRef, watch } from "vue";
import AvatarCropDialog from "@/features/agents/detail/AvatarCropDialog.vue";
import { supportedAvatarFile } from "@/features/agents/detail/avatar";
import { usePlatformStore } from "@/features/platform/store";
import type {
  Project,
  Workflow,
} from "@/shared/api/generated/openapi/types.gen";
import { AppProblem, asProblem } from "@/shared/api/problem";
import AvatarLibrary from "@/shared/ui/AvatarLibrary.vue";
import ChatAvatar from "@/shared/ui/ChatAvatar.vue";
import ProblemNotice from "@/shared/ui/ProblemNotice.vue";
import { saveProjectIcon, saveWorkflowIcon } from "./entity-icon-api";

const props = defineProps<{ target: Project | Workflow }>();
const platform = usePlatformStore();
const fileInput = ref<HTMLInputElement>();
const cropFile = shallowRef<File>();
const problem = shallowRef<AppProblem>();
const invalidImage = ref(false);
const busy = ref(false);
const kind = computed(() =>
  "projectRef" in props.target ? "workflow" : "project",
);
const project = computed(() =>
  "projectRef" in props.target
    ? platform.projects[props.target.projectRef]
    : props.target,
);
const manageable = computed(() => props.target.nextActions.includes("EDIT"));
const canUpload = computed(
  () =>
    manageable.value && project.value?.nextActions.includes("UPLOAD_ARTIFACT"),
);
let request: AbortController | undefined;

watch(
  () => props.target.ref,
  () => {
    request?.abort();
    cropFile.value = undefined;
    problem.value = undefined;
    invalidImage.value = false;
    busy.value = false;
  },
);
onBeforeUnmount(() => request?.abort());

function chooseImage(): void {
  const input = fileInput.value;
  if (!input) return;
  const file = input.files?.[0];
  input.value = "";
  if (!file) return;
  problem.value = undefined;
  invalidImage.value = !supportedAvatarFile(file);
  if (!invalidImage.value) cropFile.value = file;
}

async function save(file?: File): Promise<void> {
  if (busy.value || !manageable.value || (file && !canUpload.value)) return;
  const target = props.target;
  request = new AbortController();
  const { signal } = request;
  const active = () => !signal.aborted && props.target.ref === target.ref;
  invalidImage.value = false;
  problem.value = undefined;
  busy.value = true;
  try {
    let artifactRef: string | undefined;
    if (file) {
      const cropped = new File([file], `icon-${crypto.randomUUID()}.png`, {
        type: "image/png",
      });
      const artifact = await platform.uploadProjectArtifact(
        "projectRef" in target ? target.projectRef : target.ref,
        cropped,
        signal,
      );
      if (!active()) return;
      if (artifact.scanState !== "CLEAN" || !artifact.previewAvailable) {
        throw new AppProblem({
          status: 422,
          code: "ICON_IMAGE_UNAVAILABLE",
          kind: "unavailable",
          retryable: false,
        });
      }
      artifactRef = artifact.ref;
    }
    if ("projectRef" in target) {
      const updated = await saveWorkflowIcon(target, artifactRef, signal);
      if (active()) platform.workflows[updated.ref] = updated;
    } else {
      const updated = await saveProjectIcon(target, artifactRef, signal);
      if (active()) platform.projects[updated.ref] = updated;
    }
    if (!active()) return;
    cropFile.value = undefined;
  } catch (error) {
    if (!active()) return;
    problem.value = asProblem(error);
    // Возвращаемся из обрезки к результату загрузки, чтобы ошибка была видимой.
    cropFile.value = undefined;
  } finally {
    if (active()) busy.value = false;
  }
}
</script>

<template>
  <div class="resource-icon">
    <ChatAvatar
      :kind="kind"
      :name="target.name"
      :entity-ref="target.ref"
      :image-url="target.iconContentPath"
    />
    <template v-if="manageable">
      <AvatarLibrary
        v-if="canUpload"
        :key="target.ref"
        :kind="kind"
        :disabled="busy"
        @apply="save"
      />
      <input
        v-if="canUpload"
        ref="fileInput"
        hidden
        type="file"
        accept="image/jpeg,image/png,image/webp"
        @change="chooseImage"
      />
      <button
        v-if="canUpload"
        class="button button--ghost"
        type="button"
        :disabled="busy"
        @click="fileInput?.click()"
      >
        <ImagePlus :size="17" aria-hidden="true" />{{
          $t("chatNavigation.uploadIcon")
        }}
      </button>
      <button
        v-if="target.iconContentPath"
        class="icon-button"
        type="button"
        :disabled="busy"
        :title="$t('chatNavigation.removeIcon')"
        :aria-label="$t('chatNavigation.removeIcon')"
        @click="save()"
      >
        <Trash2 :size="17" aria-hidden="true" />
      </button>
      <p v-if="invalidImage" class="resource-icon__error" role="alert">
        {{ $t("chatNavigation.invalidIcon") }}
      </p>
      <p
        v-else-if="problem?.code === 'ICON_IMAGE_UNAVAILABLE'"
        class="resource-icon__error"
        role="alert"
      >
        {{ $t("chatNavigation.unavailableIcon") }}
      </p>
      <ProblemNotice v-else-if="problem" :problem="problem" />
      <AvatarCropDialog
        v-if="cropFile"
        :file="cropFile"
        :busy="busy"
        @close="cropFile = undefined"
        @confirm="save"
      />
    </template>
  </div>
</template>

<style scoped>
.resource-icon {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 5px;
}
.resource-icon__error {
  width: 100%;
  margin: 0;
  color: var(--danger);
  font-size: 0.8rem;
}
</style>
