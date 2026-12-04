<script setup lang="ts">
import { computed, ref } from "vue";
import { brandingLogoSource } from "./model";

const props = defineProps<{ source?: string }>();
const defaultSource = brandingLogoSource();
const failedSource = ref<string>();
const imageSource = computed(() =>
  props.source && props.source !== failedSource.value
    ? props.source
    : defaultSource,
);

function useDefaultLogo(event: Event): void {
  const image = event.currentTarget as HTMLImageElement;
  const source = image.getAttribute("src");
  if (source && source === props.source && source !== defaultSource)
    failedSource.value = source;
}
</script>

<template>
  <img :key="imageSource" :src="imageSource" alt="" @error="useDefaultLogo" />
</template>
