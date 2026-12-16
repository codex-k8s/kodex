<script setup lang="ts">
import type { Agent } from "@/shared/api/generated/openapi/types.gen";
import ChatAvatar from "@/shared/ui/ChatAvatar.vue";
import StatusBadge from "@/shared/ui/StatusBadge.vue";

defineProps<{ agents: readonly Agent[] }>();
</script>

<template>
  <div class="project-agent-list" role="list">
    <div
      v-for="agent in agents"
      :key="agent.ref"
      class="project-agent-list__cell"
      role="listitem"
    >
      <RouterLink
        class="project-agent-list__item"
        :to="`/projects/${encodeURIComponent(agent.projectRef)}/agents/${encodeURIComponent(agent.ref)}`"
      >
        <ChatAvatar
          class="project-agent-list__avatar"
          kind="agent"
          :name="agent.name"
          :entity-ref="agent.ref"
          :image-url="agent.avatar?.contentPath ?? agent.avatarUrl"
        />
        <span class="project-agent-list__copy">
          <strong>{{ agent.name }}</strong>
          <small>{{ agent.purpose || agent.roleDescription }}</small>
        </span>
        <StatusBadge :state="agent.state" />
      </RouterLink>
    </div>
  </div>
</template>

<style scoped>
.project-agent-list {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(280px, 1fr));
  gap: 1px;
  background: var(--hairline);
}
.project-agent-list__cell {
  display: grid;
  min-width: 0;
}
.project-agent-list__item {
  display: grid;
  min-width: 0;
  min-height: 82px;
  grid-template-columns: auto minmax(0, 1fr) auto;
  align-items: center;
  gap: 11px;
  padding: 11px 14px;
  background: var(--surface);
  color: inherit;
  text-decoration: none;
}
.project-agent-list__item:hover {
  background: var(--panel);
  text-decoration: none;
}
.project-agent-list__avatar {
  --chat-avatar-size: 42px;
}
.project-agent-list__copy {
  display: grid;
  min-width: 0;
  gap: 2px;
}
.project-agent-list__copy strong,
.project-agent-list__copy small {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.project-agent-list__copy small {
  color: var(--muted);
  font-size: 0.76rem;
}
@media (max-width: 620px) {
  .project-agent-list {
    grid-template-columns: 1fr;
  }
}
</style>
