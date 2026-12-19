<script setup lang="ts">
import ChatAvatar from "@/shared/ui/ChatAvatar.vue";

defineProps<{
  name: string;
  entityRef: string;
  url?: string;
  label: string;
}>();
</script>

<template>
  <span class="agent-avatar" :aria-label="label" role="img">
    <ChatAvatar
      kind="agent"
      :name="name"
      :entity-ref="entityRef"
      :image-url="url"
    />
  </span>
</template>

<style scoped>
.agent-avatar {
  display: inline-flex;
  --chat-avatar-size: 88px;
}
</style>
