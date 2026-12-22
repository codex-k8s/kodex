<script setup lang="ts">
import { useI18n } from "vue-i18n";

defineProps<{ retained: boolean }>();
const { t } = useI18n();
</script>
<template>
  <section class="panel">
    <h2>{{ $t("administration.releaseUpdate.title") }}</h2>
    <p role="status">
      {{ t("administration.releaseUpdate.reconnect.paused") }}
      {{
        t(
          retained
            ? "administration.releaseUpdate.reconnect.retained"
            : "administration.releaseUpdate.reconnect.cleared",
        )
      }}
    </p>
  </section>
</template>
<style scoped>
h2,
p {
  margin: 0;
}
p {
  margin-top: 8px;
  color: var(--muted);
}
</style>
