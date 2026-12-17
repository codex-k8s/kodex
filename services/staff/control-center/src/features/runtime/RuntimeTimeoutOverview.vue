<script setup lang="ts">
import { Timer } from "@lucide/vue";
import { ref } from "vue";
import { useI18n } from "vue-i18n";
import type { RuntimeEnvironmentSet } from "@/shared/api/generated/openapi/types.gen";
import RuntimeTimeoutDialog from "./RuntimeTimeoutDialog.vue";

defineProps<{ environment?: RuntimeEnvironmentSet }>();
const { locale } = useI18n();
const open = ref(false);
</script>
<template>
  <button
    type="button"
    class="button"
    aria-haspopup="dialog"
    @click="open = true"
  >
    <Timer :size="16" aria-hidden="true" />
    {{ locale.startsWith("ru") ? "Все таймауты" : "All timeouts" }}
  </button>
  <Teleport v-if="open" to="body">
    <RuntimeTimeoutDialog :environment="environment" @close="open = false" />
  </Teleport>
</template>
