<script setup lang="ts">
import { History } from "@lucide/vue";
import { ref } from "vue";
import type { Run } from "@/shared/api/generated/openapi/types.gen";
import ModalDialog from "@/shared/ui/ModalDialog.vue";
import RuntimeRevisionDiffPanel from "./RuntimeRevisionDiffPanel.vue";

defineProps<{ run: Pick<Run, "ref" | "sessionRef" | "version"> }>();
const open = ref(false);
</script>
<template>
  <button
    class="icon-button"
    type="button"
    :title="$t('runtimeDiff.selection.title')"
    :aria-label="$t('runtimeDiff.selection.title')"
    aria-haspopup="dialog"
    @click="open = true"
  >
    <History :size="16" aria-hidden="true" />
  </button>
  <ModalDialog
    v-if="open"
    :title="$t('runtimeDiff.selection.title')"
    size="lg"
    @close="open = false"
  >
    <RuntimeRevisionDiffPanel :run="run" />
  </ModalDialog>
</template>
