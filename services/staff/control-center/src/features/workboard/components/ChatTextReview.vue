<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref } from "vue";
import type { OwnerGate } from "@/shared/api/generated/openapi/types.gen";
import { ownerRequestSignal } from "@/shared/api/owner-lifetime";
import SafeMarkdown from "@/shared/ui/SafeMarkdown.vue";
import { readAddressedGate } from "../gate-navigation";
import { verifiedReviewText } from "../text-review";

const props = defineProps<{ gate: OwnerGate }>();
const emit = defineEmits<{ verified: [ready: boolean] }>();
const markdown = ref<string>();
const loading = ref(true);
const request = new AbortController();
function close() {
  request.abort();
  markdown.value = undefined;
  emit("verified", false);
}
onMounted(async () => {
  const gate = props.gate;
  const signal = ownerRequestSignal();
  if (signal.aborted) {
    close();
    return;
  }
  signal.addEventListener("abort", close, {
    once: true,
    signal: request.signal,
  });
  try {
    const detail = await readAddressedGate(
      gate.ref,
      gate.projectRef,
      request.signal,
      gate.organizationRef,
    );
    const text = await verifiedReviewText(gate, detail);
    if (!request.signal.aborted && text) {
      markdown.value = text;
      emit("verified", true);
    }
  } catch {
    // Отказ в доступе или смена сессии не разрешают принять решение по превью.
  } finally {
    loading.value = false;
  }
});
onBeforeUnmount(close);
</script>
<template>
  <div v-if="gate.textReview" class="chat-review">
    <strong>{{ gate.contextSummary }}</strong>
    <p v-if="loading" role="status">{{ $t("common.loading") }}</p>
    <template v-else-if="markdown">
      <small
        >{{ $t("serverMessages.CHAT_TEXT_REVIEW_LINES") }}
        {{ gate.textReview.firstLine }}–{{ gate.textReview.lastLine }} · SHA-256
        {{ gate.textReview.sha256 }}</small
      >
      <SafeMarkdown :content="markdown" literal />
      <details>
        <summary>{{ $t("decisions.resultSource") }}</summary>
        <pre>{{ markdown }}</pre>
      </details>
    </template>
    <p v-else role="alert">
      {{ $t("serverMessages.CHAT_TEXT_REVIEW_UNAVAILABLE") }}
    </p>
  </div>
</template>
<style scoped>
.chat-review {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  gap: 10px;
  overflow-wrap: anywhere;
}
.chat-review small {
  color: var(--text-muted);
}
.chat-review pre {
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  user-select: text;
}
.chat-review summary {
  cursor: pointer;
}
</style>
