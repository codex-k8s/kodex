<script setup lang="ts">
defineProps<{
  disabled?: boolean;
  inherit?: boolean;
}>();
const file = defineModel<number | "">("file");
const delivery = defineModel<number | "">("delivery");
</script>

<template>
  <fieldset class="file-limits" :disabled="disabled">
    <legend>{{ $t("administration.fileLimits.title") }}</legend>
    <p>
      {{
        $t(
          inherit
            ? "administration.fileLimits.inherit"
            : "administration.fileLimits.system",
        )
      }}
    </p>
    <label class="field">
      <span>{{ $t("administration.fileLimits.file") }}</span>
      <input
        v-model.number="file"
        type="number"
        min="1"
        max="512"
        step="1"
        :required="!inherit"
        :placeholder="
          inherit ? $t('administration.fileLimits.automatic') : undefined
        "
      />
    </label>
    <label class="field">
      <span>{{ $t("administration.fileLimits.delivery") }}</span>
      <input
        v-model.number="delivery"
        type="number"
        min="1"
        max="8"
        step="1"
        :required="!inherit"
        :placeholder="
          inherit ? $t('administration.fileLimits.automatic') : undefined
        "
      />
    </label>
  </fieldset>
</template>

<style scoped>
.file-limits {
  margin: 0;
  padding: 0;
  min-inline-size: 0;
  border: 0;
  display: grid;
  grid-column: 1 / -1;
  grid-template-columns: repeat(auto-fit, minmax(min(100%, 210px), 1fr));
  gap: 12px;
}
legend {
  font-weight: 600;
  padding: 0;
}
p {
  grid-column: 1 / -1;
  margin: 4px 0 0;
}
input {
  width: 100%;
  min-width: 0;
}
</style>
