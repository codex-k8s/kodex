<script setup lang="ts">
import { ChevronDown, ChevronRight, CircleAlert } from "@lucide/vue";
import { ref, watch } from "vue";
import EntityIcon from "@/shared/ui/EntityIcon.vue";

const props = defineProps<{
  title: string;
  path?: string;
  extra?: string;
  icon?: "PROJECT" | "AGENT" | "WORKFLOW" | "RUN";
  image?: string;
  expanded?: boolean;
  state?: string;
  unread?: boolean;
}>();
const emit = defineEmits<{ expand: []; open: [] }>();
const brokenImage = ref(false);
watch(
  () => props.image,
  () => {
    brokenImage.value = false;
  },
);
</script>

<template>
  <div class="chat-nav-row">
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
          emit('open');
          navigate($event);
        "
      >
        <span class="nav-link__label">
          <img
            v-if="image && !brokenImage"
            class="chat-nav-row__image"
            :src="image"
            alt=""
            loading="lazy"
            @error="brokenImage = true"
          />
          <EntityIcon v-else-if="icon" :kind="icon" :size="15" />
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
    <button
      v-else
      class="nav-link chat-nav-row__link chat-nav-row__branch"
      type="button"
      :aria-expanded="expanded"
      :title="title"
      @click="emit('expand')"
    >
      <span class="nav-link__label">
        <ChevronDown v-if="expanded === true" :size="14" aria-hidden="true" />
        <ChevronRight
          v-else-if="expanded === false"
          :size="14"
          aria-hidden="true"
        />
        <img
          v-if="image && !brokenImage"
          class="chat-nav-row__image"
          :src="image"
          alt=""
          loading="lazy"
          @error="brokenImage = true"
        />
        <EntityIcon v-else-if="icon" :kind="icon" :size="15" />
        <span
          >{{ title }}<small v-if="extra">{{ extra }}</small></span
        >
      </span>
    </button>
    <slot />
  </div>
</template>

<style scoped>
.chat-nav-row {
  display: flex;
  align-items: center;
  gap: 2px;
  min-width: 0;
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
  min-height: 34px;
  margin: 0;
  padding: 5px 6px;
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
.chat-nav-row__image {
  width: 20px;
  height: 20px;
  object-fit: cover;
  border-radius: 5px;
}
.chat-nav-row__link :deep(.entity-icon) {
  width: 20px;
  height: 20px;
  border: 0;
  background: transparent;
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
