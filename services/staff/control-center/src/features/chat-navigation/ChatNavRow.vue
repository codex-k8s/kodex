<script setup lang="ts">
import { ChevronDown, ChevronRight, CircleAlert, Pin } from "@lucide/vue";
import ChatAvatar from "@/shared/ui/ChatAvatar.vue";
import EntityIcon from "@/shared/ui/EntityIcon.vue";

withDefaults(
  defineProps<{
    title: string;
    path?: string;
    extra?: string;
    groupIcon?: "PROJECT" | "AGENT" | "WORKFLOW" | "RUN" | "PINNED";
    image?: string | null;
    expanded?: boolean;
    actionable?: boolean;
    state?: string;
    unread?: boolean;
  }>(),
  { expanded: undefined },
);
const emit = defineEmits<{ expand: []; open: [] }>();
function openLink(event: MouseEvent): void {
  if (
    !event.defaultPrevented &&
    event.button === 0 &&
    !event.altKey &&
    !event.ctrlKey &&
    !event.metaKey &&
    !event.shiftKey
  )
    emit("open");
}
</script>

<template>
  <div class="chat-nav-row chat-pin-reveal">
    <button
      v-if="path && expanded !== undefined"
      class="icon-button chat-nav-row__toggle"
      type="button"
      :aria-expanded="expanded"
      :aria-label="
        $t(expanded ? 'chatNavigation.collapse' : 'chatNavigation.expand', {
          name: title,
        })
      "
      @click="emit('expand')"
    >
      <ChevronDown v-if="expanded" :size="14" aria-hidden="true" />
      <ChevronRight v-else :size="14" aria-hidden="true" />
    </button>
    <RouterLink
      v-if="path"
      v-slot="{ href, isExactActive, navigate }"
      :to="path"
      custom
    >
      <a
        class="nav-link chat-nav-row__link"
        :class="{
          'nav-link--active': isExactActive && $route.fullPath === path,
        }"
        :href="href"
        :aria-current="
          isExactActive && $route.fullPath === path ? 'page' : undefined
        "
        :title="extra ? `${title} · ${extra}` : title"
        @click="
          openLink($event);
          navigate($event);
        "
      >
        <span class="nav-link__label">
          <ChatAvatar :name="title" :image-url="image" />
          <span
            >{{ title }}<small v-if="extra">{{ extra }}</small></span
          >
        </span>
        <span
          v-if="state === 'RUNNING' || state === 'CANCELLING'"
          class="chat-nav-row__dots"
          :aria-label="$t(`states.${state}`)"
          :title="$t(`states.${state}`)"
        >
          <i /><i /><i />
        </span>
        <span
          v-else-if="state === 'FAILED'"
          class="chat-nav-row__error"
          :aria-label="$t('states.FAILED')"
          :title="$t('states.FAILED')"
        >
          <CircleAlert :size="15" aria-hidden="true" />
        </span>
        <span
          v-else-if="state === 'WAITING_HUMAN'"
          class="chat-nav-row__waiting"
          >{{ $t("chatNavigation.waiting") }}</span
        >
        <span
          v-if="unread"
          class="chat-nav-row__unread"
          :aria-label="$t('chatNavigation.unread')"
          :title="$t('chatNavigation.unread')"
        />
      </a>
    </RouterLink>
    <component
      :is="expanded !== undefined || actionable ? 'button' : 'div'"
      v-else
      class="nav-link chat-nav-row__link"
      :class="{ 'chat-nav-row__branch': expanded !== undefined || actionable }"
      :type="expanded !== undefined || actionable ? 'button' : undefined"
      :aria-expanded="expanded"
      :title="extra ? title + ' · ' + extra : title"
      @click="
        expanded !== undefined ? emit('expand') : actionable && emit('open')
      "
    >
      <span class="nav-link__label">
        <ChevronDown v-if="expanded === true" :size="14" aria-hidden="true" />
        <ChevronRight
          v-else-if="expanded === false"
          :size="14"
          aria-hidden="true"
        />
        <Pin v-if="groupIcon === 'PINNED'" :size="16" aria-hidden="true" />
        <EntityIcon v-else-if="groupIcon" :kind="groupIcon" :size="16" />
        <ChatAvatar v-else :name="title" :image-url="image" />
        <span
          >{{ title }}<small v-if="extra">{{ extra }}</small></span
        >
      </span>
    </component>
    <slot />
  </div>
</template>

<style scoped>
.chat-nav-row {
  display: flex;
  align-items: center;
  gap: 2px;
  min-width: 0;
  --chat-avatar-size: 30px;
}
.chat-nav-row__toggle {
  width: 23px;
  min-height: 28px;
  padding: 0;
  flex: 0 0 23px;
}
.chat-nav-row__link {
  flex: 1 1 auto;
  gap: 4px;
  min-width: 0;
  min-height: 44px;
  margin: 0;
  padding: 5px 7px;
  font-size: 0.84rem;
}
.chat-nav-row__branch {
  border: 0;
  background: transparent;
  font-family: inherit;
  text-align: start;
  cursor: pointer;
}
.chat-nav-row__branch:hover,
.chat-nav-row__branch:focus-visible {
  background: var(--accent-soft);
}
.chat-nav-row__link small {
  display: block;
  min-width: 0;
  overflow: hidden;
  color: var(--muted);
  text-overflow: ellipsis;
}
.chat-nav-row__link :deep(.entity-icon) {
  width: 20px;
  height: 20px;
  border: 0;
  background: transparent;
}
.chat-nav-row__link:not(a):not(button):hover {
  background: transparent;
  color: var(--muted);
}
.chat-nav-row__waiting {
  color: var(--warning);
  font-size: 0.7rem;
  white-space: nowrap;
}
.chat-nav-row__error {
  display: flex;
  flex: 0 0 auto;
  color: var(--danger);
}
.chat-nav-row__unread {
  flex: 0 0 7px;
  width: 7px;
  height: 7px;
  border-radius: 50%;
  background: var(--accent-strong);
}
.chat-nav-row__dots {
  display: inline-flex;
  gap: 2px;
  flex: 0 0 auto;
}
.chat-nav-row__dots i {
  width: 4px;
  height: 4px;
  border-radius: 50%;
  background: var(--accent-strong);
  animation: chat-dot 1.15s ease-in-out infinite alternate;
}
.chat-nav-row__dots i:nth-child(2) {
  animation-delay: 0.15s;
}
.chat-nav-row__dots i:nth-child(3) {
  animation-delay: 0.3s;
}
@keyframes chat-dot {
  from {
    opacity: 0.4;
  }
  to {
    opacity: 1;
  }
}
@media (prefers-reduced-motion: reduce) {
  .chat-nav-row__dots i {
    animation: none;
  }
}
</style>
