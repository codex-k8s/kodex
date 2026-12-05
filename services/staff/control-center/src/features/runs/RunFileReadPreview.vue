<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref, useId } from "vue";
import { useI18n } from "vue-i18n";

import { requestSignal } from "@/shared/api/client";
import { previewRunFileRead } from "@/shared/api/generated/openapi/sdk.gen";
import type { RunFileReadPreview } from "@/shared/api/generated/openapi/types.gen";
import {
  assertOwnerRequest,
  ownerInvalidationSignal,
} from "@/shared/api/owner-lifetime";
import { unwrap } from "@/shared/api/problem";

const props = defineProps<{ runRef: string; eventRef: string }>();
const { t, n } = useI18n();
const previewId = useId();
const container = ref<HTMLDivElement>();
const lifecycle = new AbortController();
const opened = ref(false);
const loading = ref(false);
const failed = ref(false);
const page = ref<RunFileReadPreview>();
let read: AbortController | undefined;

function close() {
  read?.abort();
  read = undefined;
  page.value = undefined;
  opened.value = false;
  loading.value = false;
  failed.value = false;
}

async function load() {
  close();
  const controller = new AbortController();
  read = controller;
  opened.value = true;
  loading.value = true;
  ownerInvalidationSignal().addEventListener("abort", close, {
    once: true,
    signal: controller.signal,
  });

  try {
    assertOwnerRequest(controller.signal);
    const response = await unwrap(
      previewRunFileRead({
        path: { runRef: props.runRef, eventRef: props.eventRef },
        cache: "no-store",
        signal: requestSignal(controller.signal),
      }),
    );
    assertOwnerRequest(controller.signal);
    page.value = response.data;
  } catch {
    if (read === controller) failed.value = true;
  } finally {
    if (read === controller) loading.value = false;
  }
}

onMounted(() => {
  const details = container.value?.closest("details");
  details?.addEventListener(
    "toggle",
    () => {
      if (!details.open) close();
    },
    { signal: lifecycle.signal },
  );
});

onBeforeUnmount(() => {
  lifecycle.abort();
  close();
});
</script>

<template>
  <div ref="container" class="run-file-read-preview">
    <button
      type="button"
      class="button button--small"
      :aria-expanded="opened"
      :aria-controls="previewId"
      @click="opened && !failed ? close() : load()"
    >
      {{
        t(
          failed
            ? "runs.fileReadRetry"
            : opened
              ? "runs.fileReadHide"
              : "runs.fileReadShow",
        )
      }}
    </button>
    <div :id="previewId" :hidden="!opened">
      <p v-if="loading" role="status">{{ t("runs.fileReadLoading") }}</p>
      <p v-else-if="failed" role="status">
        {{ t("runs.fileReadUnavailable") }}
      </p>
      <template v-else-if="page">
        <p>
          {{
            t("runs.fileReadSource", {
              name: page.fileName,
              revision: n(page.fileRevision),
            })
          }}
        </p>
        <pre
          v-if="page.text.length"
          class="run-file-read-preview__code"
          tabindex="0"
          :aria-label="t('runs.fileReadFragment')"
        ><code>{{ page.text }}</code></pre>
        <p v-else>{{ t("runs.fileReadEmptyFragment") }}</p>
      </template>
    </div>
  </div>
</template>

<style scoped>
.run-file-read-preview {
  min-width: 0;
  overflow-wrap: anywhere;
}
.run-file-read-preview__code {
  max-height: 16rem;
  padding: 8px;
  overflow: auto;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  background: var(--surface);
}
</style>
