<script setup lang="ts">
import { FileUp } from "@lucide/vue";
import { computed, onBeforeUnmount, ref, shallowRef, watch } from "vue";
import { useI18n } from "vue-i18n";
import { ownerRequestSignal } from "@/shared/api/owner-lifetime";
import ModalDialog from "@/shared/ui/ModalDialog.vue";
import { previewPackageFile, type PackageFilePreview } from "./package-file";
import { packageFileMessages } from "./package-file-messages";

const props = defineProps<{ disabled: boolean; occupied: boolean }>();
const emit = defineEmits<{ apply: [name: string, content: string] }>();
const { t } = useI18n({ useScope: "local", messages: packageFileMessages });
const picker = ref<HTMLInputElement>();
const preview = shallowRef<PackageFilePreview>();
const reading = ref(false);
const failed = ref(false);
const applied = ref(false);
const expected = ref("");
const blocked = computed(() => props.disabled || props.occupied);
const mismatch = computed(
  () =>
    !!expected.value.trim() &&
    expected.value.trim().toLowerCase() !== preview.value?.sha256,
);
let active: AbortSignal | undefined;
function clear(): void {
  active?.removeEventListener("abort", clear);
  active = undefined;
  preview.value = undefined;
  reading.value = false;
  failed.value = false;
  expected.value = "";
}
watch(
  blocked,
  (value) => {
    clear();
    if (!value) applied.value = false;
  },
  { flush: "sync" },
);
onBeforeUnmount(clear);

async function choose(file?: File): Promise<void> {
  clear();
  if (!file || blocked.value) return;
  const signal = ownerRequestSignal();
  if (signal.aborted) return;
  active = signal;
  signal.addEventListener("abort", clear, { once: true });
  reading.value = true;
  try {
    const result = await previewPackageFile(file);
    if (active === signal) preview.value = result;
  } catch {
    if (active === signal) failed.value = true;
  } finally {
    if (active === signal) reading.value = false;
  }
}
function selectFile(): void {
  const input = picker.value;
  if (!input) return;
  const file = input.files?.[0];
  input.value = "";
  void choose(file);
}
function apply(): void {
  if (
    !preview.value ||
    blocked.value ||
    mismatch.value ||
    !active ||
    active.aborted
  )
    return;
  const { spec, content } = preview.value;
  clear();
  applied.value = true;
  emit("apply", spec.name, content);
}
</script>

<template>
  <section class="package-file" :aria-busy="reading">
    <button
      class="button"
      type="button"
      :disabled="blocked"
      @click="picker?.click()"
    >
      <FileUp :size="18" aria-hidden="true" />{{ t("choose") }}
    </button>
    <input
      hidden
      ref="picker"
      type="file"
      accept=".json,application/json"
      :disabled="blocked"
      :aria-label="t('choose')"
      @change="selectFile"
    />
    <p v-if="failed" role="alert">{{ t("invalid") }}</p>
    <p v-else-if="reading" role="status">{{ $t("common.loading") }}</p>
    <p v-else-if="occupied" role="status">
      {{ t(applied ? "ready" : "occupied") }}
    </p>
    <p v-else class="muted">{{ t("help") }}</p>
    <ModalDialog v-if="preview" :title="t('preview')" size="lg" @close="clear">
      <div class="package-file__review">
        <h3>
          {{ preview.spec.name }} · {{ preview.metadata.key }} ·
          {{ preview.metadata.version }}
        </h3>
        <p>{{ preview.spec.description }}</p>
        <dl>
          <dt>{{ $t("gitSource.fileDigest") }}</dt>
          <dd>
            <code>{{ preview.sha256 }}</code>
          </dd>
          <dt>{{ $t("managed.packageFields.origin") }}</dt>
          <dd>{{ preview.metadata.origin }} → UI</dd>
          <dt>{{ $t("managed.packageFields.adapter") }}</dt>
          <dd>{{ preview.spec.adapter }}</dd>
          <template v-if="preview.spec.credential">
            <dt>{{ $t("managed.packageFields.credential") }}</dt>
            <dd>{{ preview.spec.credential.kind }}</dd>
          </template>
          <dt>{{ $t("gitSource.requiredFields") }}</dt>
          <dd>
            {{
              preview.spec.configurationFields
                .filter((field) => field.required)
                .map((field) => field.key)
                .join(", ") || "—"
            }}
          </dd>
          <dt>{{ $t("managed.packageFields.networkDestinations") }}</dt>
          <dd>
            <div
              v-for="(target, index) in preview.spec.networkDestinations"
              :key="index"
            >
              <code
                >{{ target.hostname ?? target.configurationField }}:{{
                  target.port
                }}</code
              >
              · TLS {{ target.tls }}
            </div>
          </dd>
        </dl>
        <p>{{ t("compare") }}</p>
        <label
          >{{ $t("gitSource.expectedDigest") }}
          <input
            v-model="expected"
            autocomplete="off"
            spellcheck="false"
            :aria-invalid="mismatch"
          />
        </label>
        <p v-if="expected.trim()" role="status">
          {{
            $t(mismatch ? "gitSource.digestMismatch" : "gitSource.digestMatch")
          }}
        </p>
        <strong>{{ $t("gitSource.previewOperations") }}</strong>
        <ul>
          <li
            v-for="(operation, index) in preview.spec.capabilities"
            :key="index"
          >
            <strong>{{ operation.name }}</strong> ·
            <code>{{ operation.key }}</code>
            <div v-if="operation.openapi">
              <code
                >{{ operation.openapi.method }}
                {{ operation.openapi.serverOrigin
                }}{{ operation.openapi.path }}</code
              >
            </div>
            <div v-else>
              <code>{{ operation.operation }}</code>
            </div>
            {{ $t(`integrations.risk.${operation.risk}`, operation.risk) }} ·
            {{
              $t(
                `integrations.integrationResourceKinds.${operation.resourceScope.kind}`,
                operation.resourceScope.kind,
              )
            }}
            ·
            {{
              $t(`integrations.approvalPolicies.${operation.approvalPolicy}`)
            }}
          </li>
        </ul>
        <p>{{ t("steps") }}</p>
      </div>
      <template #actions>
        <button type="button" class="button" @click="clear">
          {{ $t("common.cancel") }}
        </button>
        <button
          type="button"
          class="button button--primary"
          :disabled="blocked || mismatch"
          @click="apply"
        >
          {{ t("apply") }}
        </button>
      </template>
    </ModalDialog>
  </section>
</template>

<style scoped>
.package-file {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 12px;
}
.package-file > p {
  flex: 1 1 340px;
  margin: 0;
}
.package-file__review,
.package-file__review ul,
.package-file__review label,
.package-file__review dl {
  display: grid;
  min-width: 0;
  gap: 10px;
}
.package-file__review dl {
  grid-template-columns: minmax(0, 1fr) minmax(0, 2fr);
}
.package-file__review :is(h3, p, dl, dd, ul) {
  margin: 0;
}
.package-file__review ul {
  padding-inline-start: 20px;
}
.package-file__review input {
  width: 100%;
  min-width: 0;
}
</style>
