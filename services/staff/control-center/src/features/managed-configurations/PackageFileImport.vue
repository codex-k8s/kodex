<script setup lang="ts">
import type { IntegrationGitCatalogEntry } from "@/shared/api/generated/openapi/types.gen";
import { FileUp, FileArchive } from "@lucide/vue";
import { computed, onBeforeUnmount, ref, shallowRef, watch } from "vue";
import { ownerRequestSignal } from "@/shared/api/owner-lifetime";
import ModalDialog from "@/shared/ui/ModalDialog.vue";
import {
  openGitPackageArchive,
  type GitPackageArchive,
} from "./git-package-archive";
import {
  PackageDigestMismatch,
  previewPackageFile,
  type PackageFilePreview,
} from "./package-file";

const props = defineProps<{ disabled: boolean; occupied: boolean }>();
const emit = defineEmits<{ apply: [name: string, content: string] }>();
const picker = ref<HTMLInputElement>();
const zipPicker = ref<HTMLInputElement>();
const archive = shallowRef<GitPackageArchive>();
const path = ref("");
const catalog = shallowRef<IntegrationGitCatalogEntry[]>();
const entryPath = ref("");
const entry = computed(() =>
  catalog.value?.find((item) => item.path === entryPath.value),
);
const readingIndex = computed(
  () => !!archive.value?.catalog && archive.value.catalog === path.value,
);
const commit = ref("");
const archiveError = ref("");
const invalidArchive = ref(false);
const preview = shallowRef<PackageFilePreview>();
const reading = ref(false);
const failed = ref(false);
const applied = ref(false);
const expected = ref("");
const blocked = computed(() => props.disabled || props.occupied);
const mismatch = computed(
  () =>
    !!expected.value.trim() &&
    (entry.value?.sha256 ?? expected.value.trim().toLowerCase()) !==
      preview.value?.sha256,
);
const commitMismatch = computed(
  () =>
    !!archive.value &&
    archive.value.commit !== commit.value.trim().toLowerCase(),
);
const ready = computed(
  () =>
    !!archive.value &&
    !blocked.value &&
    !reading.value &&
    !!path.value &&
    (!catalog.value || !!entry.value) &&
    !commitMismatch.value &&
    /^[a-f0-9]{64}$/i.test(expected.value.trim()),
);
watch(
  path,
  () => {
    expected.value = "";
  },
  { flush: "sync" },
);
watch(
  [path, commit, expected],
  () => {
    catalog.value = undefined;
    entryPath.value = "";
    archiveError.value = "";
    if (archive.value) preview.value = undefined;
  },
  { flush: "sync" },
);
watch(
  entryPath,
  () => {
    archiveError.value = "";
    if (archive.value) preview.value = undefined;
  },
  { flush: "sync" },
);
let active: AbortSignal | undefined;
function clear(): void {
  active?.removeEventListener("abort", clear);
  active = undefined;
  catalog.value = undefined;
  entryPath.value = "";
  archive.value = undefined;
  path.value = "";
  commit.value = "";
  archiveError.value = "";
  invalidArchive.value = false;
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

async function choose(file?: File, fromArchive = false): Promise<void> {
  clear();
  if (!file || blocked.value) return;
  const signal = ownerRequestSignal();
  if (signal.aborted) return;
  active = signal;
  signal.addEventListener("abort", clear, { once: true });
  reading.value = true;
  const isArchive = fromArchive || /\.zip$/i.test(file.name);
  try {
    if (isArchive) {
      const result = await openGitPackageArchive(file);
      if (active === signal) {
        archive.value = result;
        if (result.catalog) path.value = result.catalog;
        else if (result.paths.length === 1) path.value = result.paths[0] ?? "";
      }
      return;
    }
    const result = await previewPackageFile(file);
    if (active === signal) preview.value = result;
  } catch {
    if (active === signal) {
      failed.value = true;
      invalidArchive.value = isArchive;
    }
  } finally {
    if (active === signal) reading.value = false;
  }
}
async function verify(): Promise<void> {
  const current = archive.value;
  if (!current || !ready.value || !active || active.aborted) return;
  const selected = path.value;
  const digest = expected.value.trim().toLowerCase();
  archiveError.value = "";
  reading.value = true;
  try {
    const candidate = entry.value;
    const revision = commit.value.trim().toLowerCase();
    if (readingIndex.value && !catalog.value) {
      const items = await current.readIndex(selected, revision, digest);
      if (
        archive.value === current &&
        selected === path.value &&
        revision === commit.value.trim().toLowerCase() &&
        digest === expected.value.trim().toLowerCase()
      )
        catalog.value = items;
      return;
    }
    const result = await current.preview(
      candidate?.path ?? selected,
      revision,
      candidate?.sha256 ?? digest,
    );
    if (
      candidate &&
      (candidate.key !== result.metadata.key ||
        candidate.version !== result.metadata.version)
    )
      throw new PackageDigestMismatch("Package metadata mismatch");
    if (
      archive.value === current &&
      candidate === entry.value &&
      selected === path.value &&
      !commitMismatch.value &&
      digest === expected.value.trim().toLowerCase()
    )
      preview.value = result;
  } catch (error) {
    if (archive.value === current)
      archiveError.value =
        error instanceof PackageDigestMismatch
          ? "gitSource.digestMismatch"
          : "packageFile.invalid";
  } finally {
    if (archive.value === current) reading.value = false;
  }
}
function selectFile(input?: HTMLInputElement): void {
  if (!input) return;
  const file = input.files?.[0];
  input.value = "";
  void choose(file, input === zipPicker.value);
}
function apply(): void {
  if (
    !preview.value ||
    blocked.value ||
    mismatch.value ||
    (archive.value && !ready.value) ||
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
      <FileUp :size="18" aria-hidden="true" />{{ $t("packageFile.choose") }}
    </button>
    <input
      hidden
      ref="picker"
      type="file"
      accept=".json,application/json"
      :disabled="blocked"
      :aria-label="$t('packageFile.choose')"
      @change="selectFile(picker)"
    />
    <button
      class="button"
      type="button"
      :disabled="blocked"
      @click="zipPicker?.click()"
    >
      <FileArchive :size="18" aria-hidden="true" />{{
        $t("packageFile.chooseArchive")
      }}
    </button>
    <input
      hidden
      ref="zipPicker"
      type="file"
      accept=".zip,application/zip"
      :disabled="blocked"
      :aria-label="$t('packageFile.chooseArchive')"
      @change="selectFile(zipPicker)"
    />
    <p v-if="failed" role="alert">
      {{
        $t(
          invalidArchive ? "packageFile.invalidArchive" : "packageFile.invalid",
        )
      }}
    </p>
    <p v-else-if="reading" role="status">{{ $t("common.loading") }}</p>
    <p v-else-if="occupied" role="status">
      {{ $t(applied ? "packageFile.ready" : "packageFile.occupied") }}
    </p>
    <p v-else class="muted">{{ $t("packageFile.help") }}</p>
    <ModalDialog
      v-if="archive && !preview"
      :title="$t('packageFile.archiveTitle')"
      @close="clear"
    >
      <div class="package-file__review" :aria-busy="reading">
        <p>
          {{
            $t(
              readingIndex
                ? "packageFile.indexHelp"
                : "packageFile.archiveHelp",
            )
          }}
        </p>
        <label
          >{{ $t("gitSource.path") }}
          <select v-model="path" :disabled="reading" required>
            <option value="" disabled>
              {{ $t("packageFile.selectPath") }}
            </option>
            <option v-for="name in archive.paths" :value="name" :key="name">
              {{ name }}
            </option>
          </select>
        </label>
        <code v-if="path" dir="ltr">{{ path }}</code>
        <label
          >{{ $t("packageFile.commit") }}
          <input
            v-model="commit"
            dir="ltr"
            autocomplete="off"
            spellcheck="false"
            :aria-invalid="!!commit && commitMismatch"
            :disabled="reading"
            required
          />
        </label>
        <p v-if="commit.trim() && commitMismatch" role="alert">
          {{ $t("packageFile.wrongCommit") }}
        </p>
        <label
          >{{
            $t(readingIndex ? "packageFile.indexDigest" : "packageFile.digest")
          }}
          <input
            v-model="expected"
            dir="ltr"
            autocomplete="off"
            spellcheck="false"
            :disabled="reading || !path"
            required
          />
        </label>
        <label v-if="catalog"
          >{{ $t("packageFile.entry") }}
          <select v-model="entryPath" :disabled="reading" required>
            <option value="" disabled>
              {{ $t("packageFile.selectPath") }}
            </option>
            <option v-for="item in catalog" :key="item.path" :value="item.path">
              {{ item.key }} · {{ item.version }} · {{ item.path }}
            </option>
          </select>
        </label>
        <p v-if="archiveError" role="alert">{{ $t(archiveError) }}</p>
        <p v-else-if="reading" role="status">{{ $t("common.loading") }}</p>
      </div>
      <template #actions>
        <button type="button" class="button" @click="clear">
          {{ $t("common.cancel") }}
        </button>
        <button
          type="button"
          class="button button--primary"
          :disabled="!ready"
          @click="verify"
        >
          {{
            $t(
              readingIndex && !catalog
                ? "packageFile.verifyIndex"
                : "packageFile.verify",
            )
          }}
        </button>
      </template>
    </ModalDialog>
    <ModalDialog
      v-if="preview"
      :title="$t('packageFile.preview')"
      size="lg"
      @close="clear"
    >
      <div class="package-file__review">
        <h3>
          {{ preview.spec.name }} · {{ preview.metadata.key }} ·
          {{ preview.metadata.version }}
        </h3>
        <p>{{ preview.spec.description }}</p>
        <dl>
          <template v-if="archive">
            <dt>{{ $t("gitSource.commit") }}</dt>
            <dd>
              <code dir="ltr">{{ archive.commit }}</code>
            </dd>
            <dt>{{ $t("gitSource.path") }}</dt>
            <dd>
              <code dir="ltr">{{ entry?.path ?? path }}</code>
            </dd>
          </template>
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
        <p v-if="!archive">{{ $t("packageFile.compare") }}</p>
        <label v-if="!archive"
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
        <p>{{ $t("packageFile.steps") }}</p>
      </div>
      <template #actions>
        <button type="button" class="button" @click="clear">
          {{ $t("common.cancel") }}
        </button>
        <button
          type="button"
          class="button button--primary"
          :disabled="blocked || mismatch || (!!archive && !ready)"
          @click="apply"
        >
          {{ $t("packageFile.apply") }}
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
.package-file__review code {
  overflow-wrap: anywhere;
}
.package-file__review select,
.package-file__review input {
  width: 100%;
  min-width: 0;
}
</style>
