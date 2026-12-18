<script setup lang="ts">
import FileLimitFields from "@/shared/ui/FileLimitFields.vue";
import { validFileLimit } from "@/shared/ui/file-limits";
import { computed, ref, watch } from "vue";
import { useI18n } from "vue-i18n";

import type {
  ArtifactScanningSettings,
  SetArtifactScanningRequest,
} from "@/shared/api/generated/openapi/types.gen";
import { setArtifactScanning } from "@/shared/api/generated/openapi/sdk.gen";
import { mutateWithRetry } from "@/shared/api/mutation";
import { versionedMutationHeaders } from "@/shared/api/versioned-mutation-headers";
import { asProblem, type AppProblem } from "@/shared/api/problem";
import { requestConfirmation } from "@/shared/ui/confirmation";
import ProblemNotice from "@/shared/ui/ProblemNotice.vue";

const props = defineProps<{ settings: ArtifactScanningSettings }>();
const emit = defineEmits<{ refresh: [] }>();
const { t } = useI18n();
const current = ref(props.settings);
const mirrorUrl = ref("");
const artifactMode =
  ref<SetArtifactScanningRequest["artifactMode"]>("required");
const scanTimeoutSeconds = ref(60);
const fileLimit = ref<number | "">(512);
const deliveryLimit = ref<number | "">(8);
const busy = ref(false);
const problem = ref<AppProblem>();

function setForm(settings: ArtifactScanningSettings): void {
  current.value = settings;
  fileLimit.value = settings.fileSizeLimitMib ?? 512;
  deliveryLimit.value = settings.deliverySizeLimitMib ?? 8;
  mirrorUrl.value = settings.mirrorUrl ?? "";
  artifactMode.value = settings.artifactMode ?? "required";
  scanTimeoutSeconds.value = settings.scanTimeoutSeconds ?? 60;
}

watch(() => props.settings, setForm, { immediate: true });

const pending = computed(
  () =>
    !current.value.unavailable &&
    current.value.version !== current.value.observedVersion,
);
const valid = computed(
  () =>
    validFileLimit(fileLimit.value, 512) &&
    validFileLimit(deliveryLimit.value, 8) &&
    Number.isInteger(scanTimeoutSeconds.value) &&
    scanTimeoutSeconds.value >= 1 &&
    scanTimeoutSeconds.value <= 60 &&
    !!current.value.allowedMirrors?.includes(mirrorUrl.value),
);
const dirty = computed(
  () =>
    fileLimit.value !== (current.value.fileSizeLimitMib ?? 512) ||
    deliveryLimit.value !== (current.value.deliverySizeLimitMib ?? 8) ||
    current.value.mirrorUrl !== mirrorUrl.value ||
    current.value.artifactMode !== artifactMode.value ||
    current.value.scanTimeoutSeconds !== scanTimeoutSeconds.value,
);

async function save(): Promise<void> {
  const version = current.value.version;
  if (!version || !valid.value || !dirty.value || busy.value) return;
  const body: SetArtifactScanningRequest = {
    artifactMode: artifactMode.value,
    mirrorUrl: mirrorUrl.value,
    scanTimeoutSeconds: scanTimeoutSeconds.value,
    fileSizeLimitMib: Number(fileLimit.value),
    deliverySizeLimitMib: Number(deliveryLimit.value),
  };
  busy.value = true;
  problem.value = undefined;
  try {
    if (
      body.artifactMode === "disabled" &&
      current.value.artifactMode !== "disabled" &&
      !(await requestConfirmation({
        title: t("administration.artifactScanning.title"),
        message: t("administration.artifactScanning.disabledHint"),
        confirmLabel: t("common.save"),
      }))
    )
      return;
    if (version !== current.value.version) return;
    const { data } = await mutateWithRetry(
      (headers) =>
        setArtifactScanning({
          headers: versionedMutationHeaders(headers),
          body,
        }),
      version,
    );
    if (
      !data.version ||
      data.version !== version + 1 ||
      data.artifactMode !== body.artifactMode ||
      data.mirrorUrl !== body.mirrorUrl ||
      (data.fileSizeLimitMib ?? 512) !== body.fileSizeLimitMib ||
      (data.deliverySizeLimitMib ?? 8) !== body.deliverySizeLimitMib ||
      data.scanTimeoutSeconds !== body.scanTimeoutSeconds
    )
      throw new Error(t("administration.artifactScanning.unavailable"));
    if (current.value.version === version) setForm(data);
  } catch (error) {
    problem.value = asProblem(error);
  } finally {
    busy.value = false;
  }
}
</script>

<template>
  <section class="panel">
    <h2>{{ $t("administration.artifactScanning.title") }}</h2>
    <p v-if="current.unavailable" role="status">
      {{ $t("administration.artifactScanning.unavailable") }}
    </p>
    <form v-else class="scanning-form" @submit.prevent="save">
      <label>
        {{ $t("administration.artifactScanning.artifactMode") }}
        <select v-model="artifactMode" :disabled="busy">
          <option value="required">
            {{ $t("administration.artifactScanning.required") }}
          </option>
          <option value="disabled">
            {{ $t("administration.artifactScanning.disabled") }}
          </option>
        </select>
      </label>
      <label>
        {{ $t("administration.artifactScanning.timeout") }}
        <input
          v-model.number="scanTimeoutSeconds"
          :disabled="busy"
          type="number"
          min="1"
          max="60"
          required
        />
      </label>
      <label>
        {{ $t("administration.artifactScanning.mirror") }}
        <select v-model="mirrorUrl" :disabled="busy" required>
          <option
            v-if="!current.allowedMirrors?.includes(mirrorUrl)"
            disabled
            :value="mirrorUrl"
          >
            {{ $t("administration.artifactScanning.chooseMirror") }}
          </option>
          <option v-for="url in current.allowedMirrors" :key="url" :value="url">
            {{ url }}
          </option>
        </select>
      </label>
      <p v-if="pending" role="status">
        {{ $t("administration.artifactScanning.pending") }}
      </p>
      <p>{{ $t("administration.artifactScanning.updaterHint") }}</p>
      <FileLimitFields
        v-model:file="fileLimit"
        v-model:delivery="deliveryLimit"
        :disabled="busy"
      />
      <button
        class="button button--primary"
        :disabled="busy || !valid || !dirty"
      >
        {{ $t("common.save") }}
      </button>
    </form>
    <button
      class="button"
      type="button"
      :disabled="busy"
      @click="emit('refresh')"
    >
      {{ $t("administration.artifactScanning.refresh") }}
    </button>
    <ProblemNotice v-if="problem" :problem="problem" compact />
  </section>
</template>

<style scoped>
.scanning-form {
  display: grid;
  gap: 12px;
  margin-bottom: 12px;
}
label {
  display: grid;
  gap: 4px;
}
select,
input {
  min-width: 0;
  width: 100%;
}
</style>
