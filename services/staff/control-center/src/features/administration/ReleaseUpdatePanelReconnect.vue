<script setup lang="ts">
import { useI18n } from "vue-i18n";

defineProps<{ retained: boolean }>();
const { t } = useI18n({
  useScope: "local",
  messages: {
    ru: {
      paused:
        "Восстанавливаем связь. Данные скрыты до повторной проверки доступа.",
      retained:
        "При быстром восстановлении связи и прежнем отчёте ручной ввод вернётся автоматически.",
      cleared: "Когда появится новый отчёт, выберите файлы заново.",
    },
    en: {
      paused: "Reconnecting. Data is hidden until access is checked again.",
      retained:
        "Your manual entries will return automatically if the connection recovers soon and the report is unchanged.",
      cleared: "Select the files again when a new report appears.",
    },
  },
});
</script>
<template>
  <section class="panel">
    <h2>{{ $t("administration.releaseUpdate.title") }}</h2>
    <p role="status">
      {{ t("paused") }} {{ t(retained ? "retained" : "cleared") }}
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
