<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from "vue";
import { usePlatformStore } from "@/features/platform/store";
import { idempotencyKey } from "@/shared/api/mutation";
import { asProblem, type AppProblem } from "@/shared/api/problem";
import AsyncState from "@/shared/ui/AsyncState.vue";
import ProblemNotice from "@/shared/ui/ProblemNotice.vue";
import BrandingLogo from "./BrandingLogo.vue";
import { brandingLogoSource, previewBrandingFile } from "./model";

const platform = usePlatformStore();
const name = ref("");
const logo = ref("");
const preview = ref("");
const version = ref(0);
const fileInput = ref<HTMLInputElement>();
const imageError = ref(false);
const imageLoading = ref(false);
const saving = ref(false);
const saved = ref(false);
const problem = ref<AppProblem>();
const dirty = computed(() => {
  const current = platform.branding;
  return (
    !!current &&
    (name.value !== (current.displayName ?? "") ||
      logo.value !== (current.logoPng ?? ""))
  );
});
const invalidName = computed(
  () =>
    Array.from(name.value.trim()).length > 80 ||
    /[\p{Cc}\p{Bidi_Control}\u2028\u2029]/u.test(name.value.trim()),
);
let fileSelection = 0;
let key = "";

function resetFileInput(): void {
  if (fileInput.value) fileInput.value.value = "";
}

function readSaved(): void {
  const current = platform.branding;
  if (!current) return;
  fileSelection += 1;
  name.value = current.displayName ?? "";
  logo.value = current.logoPng ?? "";
  preview.value = brandingLogoSource(logo.value);
  version.value = current.version;
  imageLoading.value = false;
  imageError.value = false;
  resetFileInput();
}

async function reload(): Promise<void> {
  await platform.loadBranding();
  if (!platform.problems.branding) readSaved();
  saved.value = false;
  problem.value = undefined;
}

function restoreDefaults(): void {
  name.value = "";
  removeLogo();
}

function removeLogo(): void {
  fileSelection += 1;
  logo.value = "";
  preview.value = brandingLogoSource();
  imageError.value = false;
  imageLoading.value = false;
  resetFileInput();
}

async function selectLogo(event: Event): Promise<void> {
  const file = (event.target as HTMLInputElement).files?.[0];
  if (!file) return;
  const selection = ++fileSelection;
  imageError.value = false;
  imageLoading.value = true;
  try {
    const source = await previewBrandingFile(file);
    if (selection !== fileSelection) return;
    preview.value = source;
    logo.value = source.slice(source.indexOf(",") + 1);
  } catch {
    if (selection === fileSelection) imageError.value = true;
  } finally {
    if (selection === fileSelection) {
      imageLoading.value = false;
      resetFileInput();
    }
  }
}

async function save(): Promise<void> {
  if (
    !platform.branding?.canEdit ||
    !dirty.value ||
    invalidName.value ||
    imageLoading.value ||
    imageError.value ||
    saving.value
  )
    return;
  saving.value = true;
  problem.value = undefined;
  saved.value = false;
  key ||= idempotencyKey();
  try {
    await platform.saveBranding(
      { displayName: name.value.trim(), logoImage: logo.value },
      version.value,
      key,
    );
    readSaved();
    saved.value = true;
  } catch (error) {
    problem.value = asProblem(error);
  } finally {
    saving.value = false;
  }
}

watch(
  () => platform.branding,
  (value) => {
    if (value && version.value === 0) readSaved();
  },
  { immediate: true },
);
watch(
  [name, logo, version],
  () => {
    saved.value = false;
    key = "";
  },
  { flush: "sync" },
);
onMounted(() => {
  if (!platform.branding) void platform.loadBranding();
});
onBeforeUnmount(() => {
  fileSelection += 1;
});
</script>

<template>
  <section class="panel branding-panel">
    <h2>{{ $t("branding.title") }}</h2>
    <AsyncState
      :loading="platform.loading.branding && !platform.branding"
      :problem="platform.problems.branding"
      @retry="reload"
    >
      <template v-if="platform.branding">
        <p>{{ $t("branding.description") }}</p>
        <div class="branding-preview">
          <span class="brand-mark" aria-hidden="true">
            <BrandingLogo :source="preview" />
          </span>
          <strong>{{ name.trim() || "Kodex" }}</strong>
        </div>
        <form v-if="platform.branding.canEdit" @submit.prevent="save">
          <fieldset :disabled="saving || platform.loading.branding">
            <label>
              <span>{{ $t("branding.name") }}</span>
              <input
                v-model="name"
                type="text"
                maxlength="160"
                placeholder="Kodex"
                :aria-invalid="invalidName"
                aria-describedby="branding-name-help"
              />
            </label>
            <small
              id="branding-name-help"
              :class="{ 'branding-error': invalidName }"
            >
              {{ $t("branding.nameHelp") }}
            </small>
            <label>
              <span>{{ $t("branding.logo") }}</span>
              <input
                ref="fileInput"
                type="file"
                accept="image/png,image/jpeg"
                aria-describedby="branding-logo-help"
                :aria-invalid="imageError"
                @change="selectLogo"
              />
            </label>
            <small id="branding-logo-help">{{ $t("branding.logoHelp") }}</small>
            <p v-if="imageError" class="branding-error" role="alert">
              {{ $t("branding.imageError") }}
            </p>
            <div class="branding-actions">
              <button
                v-if="logo || imageError"
                type="button"
                class="button"
                @click="removeLogo"
              >
                {{ $t("branding.removeLogo") }}
              </button>
              <button
                type="button"
                class="button"
                :disabled="!name && !logo && !imageError"
                @click="restoreDefaults"
              >
                {{ $t("branding.reset") }}
              </button>
              <button
                type="submit"
                class="button button--primary"
                :disabled="!dirty || invalidName || imageError || imageLoading"
              >
                {{ $t("common.save") }}
              </button>
            </div>
          </fieldset>
        </form>
        <p v-if="saved" role="status">{{ $t("branding.saved") }}</p>
        <ProblemNotice v-if="problem" :problem="problem" />
        <button
          v-if="problem?.status === 412 || problem?.status === 409"
          class="button"
          type="button"
          :disabled="platform.loading.branding"
          @click="reload"
        >
          {{ $t("branding.reload") }}
        </button>
      </template>
    </AsyncState>
  </section>
</template>

<style scoped>
.branding-panel,
.branding-panel fieldset,
.branding-panel label {
  display: grid;
  gap: 8px;
  min-inline-size: 0;
}
.branding-panel fieldset {
  margin: 0;
  padding: 0;
  border: 0;
}
.branding-preview,
.branding-actions {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}
.branding-preview {
  padding: 10px 12px;
  border: 1px solid var(--border);
  border-radius: 8px;
  overflow-wrap: anywhere;
}
.branding-preview strong {
  min-inline-size: 0;
}
.branding-panel p {
  margin: 0;
}
.branding-panel small {
  color: var(--text-secondary);
}
.branding-panel .branding-error {
  color: var(--danger);
}
</style>
