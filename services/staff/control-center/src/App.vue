<script setup lang="ts">
import { provide } from "vue";
import { useRoute } from "vue-router";

import AppShell from "@/app/AppShell.vue";
import AuthGate from "@/app/AuthGate.vue";
import { usePlatformStore } from "@/features/platform/store";
import { useSessionStore } from "@/features/session/store";
import { chatAgentAvatarLookup } from "@/shared/lib/avatar";
import ConfirmDialogHost from "@/shared/ui/ConfirmDialogHost.vue";

const route = useRoute();
const session = useSessionStore();
const platform = usePlatformStore();
provide(chatAgentAvatarLookup, (agentRef) => {
  const avatar = platform.agents[agentRef]?.avatar;
  return avatar?.source === "ARTIFACT" ? avatar.contentPath : undefined;
});
</script>

<template>
  <RouterView v-if="route.meta.public" />
  <AppShell v-else-if="session.phase === 'authenticated'" />
  <AuthGate v-else />
  <ConfirmDialogHost />
</template>
