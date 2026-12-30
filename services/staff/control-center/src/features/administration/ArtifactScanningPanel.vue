<script setup lang="ts">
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
const { t, locale } = useI18n();
const prefix = "administration.artifactScanning.diagnostics";
function instant(timestamp?: string): string {
  return timestamp
    ? new Date(timestamp).toLocaleString(locale.value)
    : t(prefix + ".unknown");
}
const hours = computed(() => {
  const time = current.value.signatureTime;
  return time
    ? Math.floor((Date.now() - Date.parse(time)) / 3600000)
    : undefined;
});
const current = ref(props.settings);
const mirrorUrl = ref("");
const artifactMode =
  ref<SetArtifactScanningRequest["artifactMode"]>("required");
const scanTimeoutSeconds = ref(60);
const busy = ref(false);
const problem = ref<AppProblem>();

function setForm(settings: ArtifactScanningSettings): void {
  current.value = settings;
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
    Number.isInteger(scanTimeoutSeconds.value) &&
    scanTimeoutSeconds.value >= 1 &&
    scanTimeoutSeconds.value <= 60 &&
    !!current.value.allowedMirrors?.includes(mirrorUrl.value),
);
const dirty = computed(
  () =>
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
    <div v-if="current.scannerStatus" role="status" class="scan-health">
      <strong
        >{{ t(prefix + ".engine") }} ·
        {{ t(prefix + ".health." + current.scannerStatus) }}</strong
      >
      <p
        v-if="
          !pending &&
          current.artifactMode === 'required' &&
          !['READY', 'EXPIRING'].includes(current.scannerStatus)
        "
      >
        {{ t(prefix + ".blocked") }}
      </p>
      <dl>
        <template v-if="current.signatureVersion">
          <dt>{{ t(prefix + ".loaded") }}</dt>
          <dd>
            {{ current.signatureVersion }} ·
            {{ instant(current.signatureTime) }}
          </dd>
          <template v-if="hours !== undefined && hours >= 0">
            <dt>{{ t(prefix + ".age") }}</dt>
            <dd>{{ t(prefix + ".ageHours", { hours }) }}</dd>
          </template>
        </template>
        <dt>{{ t(prefix + ".update") }}</dt>
        <dd>
          {{ t(prefix + ".updater." + (current.updaterStatus || "UNKNOWN")) }}
        </dd>
        <template v-if="current.downloadedVersion">
          <dt>{{ t(prefix + ".download") }}</dt>
          <dd>{{ current.downloadedVersion }}</dd>
        </template>
        <dt>{{ t(prefix + ".attempt") }}</dt>
        <dd>{{ instant(current.updateAttempt) }}</dd>
        <dt>{{ t(prefix + ".success") }}</dt>
        <dd>{{ instant(current.updateSuccess) }}</dd>
        <template v-if="current.updateNext">
          <dt>{{ t(prefix + ".next") }}</dt>
          <dd>{{ instant(current.updateNext) }}</dd>
        </template>
      </dl>
      <p
        v-if="
          current.updaterStatus === 'UPDATED' &&
          current.downloadedVersion &&
          current.signatureVersion &&
          Number(current.downloadedVersion) > Number(current.signatureVersion)
        "
      >
        {{ t(prefix + ".waiting") }}
      </p>
    </div>
    <p v-if="current.unavailable" role="status">
      {{
        current.artifactMode
          ? t(prefix + ".managed")
          : $t("administration.artifactScanning.unavailable")
      }}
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
      :disabled="busy || (!current.unavailable && dirty)"
      @click="emit('refresh')"
    >
      {{ $t("administration.artifactScanning.refresh") }}
    </button>
    <ProblemNotice v-if="problem" :problem="problem" compact />
  </section>
</template>

<style scoped>
.scan-health {
  margin-block: 0.75rem;
  overflow-wrap: anywhere;
}
.scan-health dl {
  display: grid;
  grid-template-columns: minmax(0, 1fr) minmax(0, 1fr);
  gap: 0.35rem 1rem;
}
.scan-health dd {
  margin: 0;
  font-variant-numeric: tabular-nums;
}
@media (max-width: 640px) {
  .scan-health dl {
    grid-template-columns: minmax(0, 1fr);
  }
  .scan-health dd {
    margin-bottom: 0.5rem;
  }
}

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
