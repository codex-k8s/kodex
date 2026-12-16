<script setup lang="ts">
import ChatAvatar from "@/shared/ui/ChatAvatar.vue";

defineProps<{
  name: string;
  entityRef: string;
  source?: string;
  size?: "compact" | "regular";
}>();
</script>

<template>
  <ChatAvatar
    class="agent-avatar"
    :class="{ 'agent-avatar--compact': size === 'compact' }"
    kind="agent"
    :name="name"
    :entity-ref="entityRef"
    :image-url="source"
  />
</template>

<style scoped>
.agent-avatar {
  --chat-avatar-size: 44px;
}
.agent-avatar--compact {
  --chat-avatar-size: 34px;
}
</style>
