<script setup lang="ts">
import { ref, watch } from "vue";
import { useChatSelection } from "./selection";
import {
  Check,
  Clock3,
  ChevronDown,
  ChevronRight,
  CircleAlert,
  Pin,
  UsersRound,
} from "@lucide/vue";
import ChatAvatar from "@/shared/ui/ChatAvatar.vue";
import EntityIcon from "@/shared/ui/EntityIcon.vue";

const props = withDefaults(
  defineProps<{
    title: string;
    kind?: "agent" | "workflow" | "project" | "kodex";
    entityRef?: string;
    priority?: number;
    ariaName?: string;
    sessionNumber?: number;
    subject?: string;
    heading?: boolean;
    path?: string;
    extra?: string;
    groupIcon?: "PROJECT" | "AGENT" | "WORKFLOW" | "RUN" | "PINNED" | "SHARED";
    image?: string | null;
    expanded?: boolean;
    actionable?: boolean;
    state?: string;
    unread?: boolean;
  }>(),
  { expanded: undefined },
);
const emit = defineEmits<{ expand: []; open: [] }>();
const row = ref<HTMLElement>();
const { active, choose } = useChatSelection(
  () => props.path,
  () => props.priority ?? 2,
);
watch(
  [active, row],
  ([selected, element], _old, cleanup) => {
    if (!selected || !element) return;
    const tree = element.closest(".chat-navigation");
    const panel = element.closest(".sidebar");
    if (!tree || !panel) return;
    // Ветки выше выбранного чата загружаются независимо и меняют его положение.
    // После первого действия пользователя оставляем прокрутку под его управлением.
    const input = new AbortController();
    const observer = new ResizeObserver(() => {
      // При откреплении открытого чата выбор переходит к строке под
      // сотрудником. Соседнее закрепление с фокусом должно остаться видно.
      const focused = document.activeElement?.closest(".chat-nav-row");
      if (focused && focused !== element && tree.contains(focused)) {
        stop();
        return;
      }
      element.scrollIntoView({ block: "nearest", inline: "nearest" });
    });
    const stop = () => {
      observer.disconnect();
      input.abort();
    };
    for (const event of ["wheel", "touchstart", "pointerdown", "keydown"]) {
      panel.addEventListener(event, stop, {
        passive: true,
        signal: input.signal,
      });
    }
    observer.observe(tree);
    observer.observe(panel);
    cleanup(stop);
  },
  { flush: "post" },
);
function openLink(event: MouseEvent): void {
  if (
    !event.defaultPrevented &&
    event.button === 0 &&
    !event.altKey &&
    !event.ctrlKey &&
    !event.metaKey &&
    !event.shiftKey
  ) {
    choose();
    emit("open");
  }
}
</script>

<template>
  <div
    ref="row"
    class="chat-nav-row chat-pin-reveal"
    :class="{
      'chat-nav-row--active': active,
      'chat-nav-row--heading': heading,
      'chat-nav-row--project': kind === 'project',
    }"
  >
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
    <RouterLink v-if="path" v-slot="{ href, navigate }" :to="path" custom>
      <a
        class="chat-nav-row__link"
        :href="href"
        :aria-label="ariaName"
        :aria-description="ariaName ? extra : undefined"
        :aria-current="active ? 'page' : undefined"
        :title="extra ? `${title} · ${extra}` : title"
        @click="
          openLink($event);
          navigate($event);
        "
      >
        <span class="chat-nav-row__label">
          <EntityIcon
            v-if="groupIcon && groupIcon !== 'PINNED' && groupIcon !== 'SHARED'"
            :kind="groupIcon"
            :size="16"
          />
          <ChatAvatar
            v-else
            :name="title"
            :kind="kind"
            :entity-ref="entityRef"
            :image-url="image"
          />
          <span
            >{{
              subject && title.startsWith(subject + ": ")
                ? title.slice(subject.length + 2) || title
                : title
            }}<small v-if="sessionNumber">{{
              $t("chatNavigation.sessionNumber", { index: sessionNumber })
            }}</small>
            <small v-if="extra">{{ extra }}</small></span
          >
        </span>
        <span
          v-if="state === 'SUCCEEDED' || state === 'QUEUED'"
          class="chat-nav-row__status"
          :title="$t('states.' + state)"
          :aria-label="$t('states.' + state)"
        >
          <Check v-if="state === 'SUCCEEDED'" :size="14" aria-hidden="true" />
          <Clock3 v-else :size="14" aria-hidden="true" />
        </span>
        <span
          v-else-if="state === 'RUNNING' || state === 'CANCELLING'"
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
      class="chat-nav-row__link chat-nav-row__branch"
      :type="expanded !== undefined || actionable ? 'button' : undefined"
      :aria-expanded="expanded"
      :title="extra ? title + ' · ' + extra : title"
      @click="
        expanded !== undefined ? emit('expand') : actionable && emit('open')
      "
    >
      <span v-if="expanded !== undefined" class="chat-nav-row__toggle">
        <ChevronDown v-if="expanded === true" :size="14" aria-hidden="true" />
        <ChevronRight
          v-else-if="expanded === false"
          :size="14"
          aria-hidden="true"
        />
      </span>
      <span class="chat-nav-row__label">
        <Pin v-if="groupIcon === 'PINNED'" :size="16" aria-hidden="true" />
        <UsersRound
          v-else-if="groupIcon === 'SHARED'"
          :size="16"
          aria-hidden="true"
        />
        <EntityIcon v-else-if="groupIcon" :kind="groupIcon" :size="16" />
        <ChatAvatar
          v-else
          :name="title"
          :kind="kind"
          :entity-ref="entityRef"
          :image-url="image"
        />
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
  --chat-avatar-size: 30px;
  --toggle: 24px;
  display: flex;
  align-items: center;
  min-width: 0;
  border-radius: 8px;
  padding-inline-end: 3px;
  color: var(--text);
  scroll-margin-block: 4px;
}
.chat-nav-row:hover,
.chat-nav-row:focus-within {
  background: color-mix(in srgb, var(--accent-soft) 64%, transparent);
}
.chat-nav-row.chat-nav-row--active {
  background: var(--accent-soft);
  color: var(--accent-strong);
  font-weight: 600;
}
.chat-nav-row--heading {
  color: var(--muted);
  font-weight: 600;
  margin-top: 5px;
}
.chat-nav-row--project .chat-nav-row__branch {
  font-weight: 600;
}
.chat-nav-row__toggle {
  flex: 0 0 var(--toggle);
  width: var(--toggle);
  min-width: 0;
  display: grid;
  place-items: center;
  color: var(--muted);
  padding: 0;
  min-height: 32px;
}
.chat-nav-row__link {
  flex: 1 1 0;
  display: flex;
  gap: 6px;
  align-items: center;
  min-width: 0;
  min-height: 44px;
  margin: 0;
  padding: 4px 3px 4px var(--toggle);
  background: none;
  color: inherit;
  font: inherit;
  font-size: 0.87rem;
  line-height: 1.26;
  border: 0;
  border-radius: 6px;
  text-decoration: none;
  text-align: start;
}
button.chat-nav-row__link {
  cursor: pointer;
}
.chat-nav-row__toggle + .chat-nav-row__link,
.chat-nav-row__branch[aria-expanded] {
  padding-inline-start: 0;
}
.chat-nav-row__branch {
  gap: 0;
}
.chat-nav-row__label {
  display: flex;
  gap: 9px;
  align-items: center;
  min-width: 0;
  flex: 1;
}
.chat-nav-row__label > span:last-child,
.chat-nav-row__label small {
  display: block;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.chat-nav-row__link:focus-visible .chat-nav-row__label > span:last-child {
  white-space: normal;
  overflow-wrap: anywhere;
}
.chat-nav-row__link:has(.chat-nav-row__label small) {
  min-height: 50px;
}
.chat-nav-row__label small {
  color: var(--muted);
  font-size: 0.75rem;
  font-weight: 400;
}
.chat-nav-row__label small {
  margin-top: 2px;
}
.chat-nav-row__label :deep(.entity-icon),
.chat-nav-row__label > svg {
  flex: none;
  width: 20px;
  height: 20px;
  border: 0;
  color: var(--muted);
  background: none;
}
.chat-nav-row__status {
  display: flex;
  color: var(--muted);
  flex: none;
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
