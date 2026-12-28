<script setup lang="ts">
import { supportViewURL } from "@/shared/api/support-context";
import { computed, ref, watch } from "vue";

import {
  avatarInitials,
  avatarTone,
  chatAvatarPath,
  resourceIconPath,
} from "@/shared/lib/avatar";
import { defaultAvatar, type AvatarKind } from "@/shared/lib/avatar-presets";

const props = defineProps<{
  kind?: AvatarKind;
  entityRef?: string;
  name: string;
  imageUrl?: string | null;
}>();
const image = computed(() => {
  const path =
    props.kind === "project" || props.kind === "workflow"
      ? resourceIconPath(props.imageUrl ?? undefined)
      : chatAvatarPath(props.imageUrl);
  return path ? supportViewURL(path) : undefined;
});
const fallback = computed(() =>
  defaultAvatar(props.kind ?? "user", props.entityRef || props.name),
);
const failedImage = ref<string>();
watch(image, () => {
  failedImage.value = undefined;
});
function rememberImageFailure(event: Event): void {
  if (event.currentTarget instanceof HTMLImageElement)
    failedImage.value = event.currentTarget.getAttribute("src") ?? undefined;
}
</script>

<template>
  <span class="chat-avatar" :data-tone="avatarTone(name)" aria-hidden="true">
    <img
      v-if="image && image !== failedImage"
      :key="image"
      :src="image"
      alt=""
      loading="lazy"
      referrerpolicy="no-referrer"
      @error="rememberImageFailure"
    />
    <img
      v-else-if="fallback"
      :src="fallback"
      alt=""
      class="chat-avatar__default"
    />
    <span v-else>{{ avatarInitials(name) }}</span>
  </span>
</template>

<style scoped>
.chat-avatar {
  display: inline-grid;
  flex: none;
  place-items: center;
  inline-size: var(--chat-avatar-size, 34px);
  block-size: var(--chat-avatar-size, 34px);
  overflow: hidden;
  border: 1px solid color-mix(in srgb, currentColor 20%, var(--border));
  border-radius: 50%;
  background: #dcebf4;
  color: #24455f;
  font-size: calc(var(--chat-avatar-size, 34px) * 0.34);
  font-weight: 700;
  line-height: 1;
}
.chat-avatar[data-tone="1"] {
  background: #e2edd8;
  color: #38532b;
}
.chat-avatar[data-tone="2"] {
  background: #f4e2d7;
  color: #6a412d;
}
.chat-avatar[data-tone="3"] {
  background: #ece2f3;
  color: #594071;
}
.chat-avatar[data-tone="4"] {
  background: #f4ebc9;
  color: #624c19;
}
.chat-avatar[data-tone="5"] {
  background: #dceceb;
  color: #2f5351;
}
.chat-avatar img {
  display: block;
  inline-size: 100%;
  block-size: 100%;
  object-fit: cover;
}
</style>
