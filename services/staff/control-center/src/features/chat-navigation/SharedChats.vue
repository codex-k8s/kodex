<script setup lang="ts">
import { supportViewRef } from "@/shared/api/support-context";
import { computed, ref, onBeforeUnmount, onMounted, watch } from "vue";
import { useRouter, useRoute } from "vue-router";
import { useI18n } from "vue-i18n";
import { ArrowLeft } from "@lucide/vue";
import {
  listSharedChats,
  readSharedChat,
} from "@/shared/api/generated/openapi/sdk.gen";
import type {
  SharedChat,
  SharedChatMessage,
} from "@/shared/api/generated/openapi/types.gen";
import { requestSignal } from "@/shared/api/client";
import { unwrap, asProblem, type AppProblem } from "@/shared/api/problem";
import ScrollLoader from "@/shared/ui/ScrollLoader.vue";
import ModalDialog from "@/shared/ui/ModalDialog.vue";
import ProblemNotice from "@/shared/ui/ProblemNotice.vue";

const supportReadOnly = Boolean(supportViewRef());
const props = defineProps<{ target: string; projectRef?: string }>();
const router = useRouter();
const route = useRoute();
const { locale } = useI18n();
const search = ref("");
const canOverview = ref(false);
// Режим открывается только явным действием в этом окне, без сохранения в URL.
const overview = ref(false);
const overviewRevoked = ref(false);
const list = ref<SharedChat[]>([]);
const chat = ref<SharedChat>();
const messages = ref<SharedChatMessage[]>([]);
const cursor = ref("");
const busy = ref(false);
const problem = ref<AppProblem>();
const directory = computed(() => props.target === "list");
const context = computed(() =>
  JSON.stringify([
    props.target,
    props.projectRef,
    search.value,
    overview.value,
  ]),
);
const denied = computed(
  () =>
    problem.value?.kind === "not-found" || problem.value?.kind === "forbidden",
);
const date = computed(
  () =>
    new Intl.DateTimeFormat(locale.value, {
      dateStyle: "medium",
      timeStyle: "short",
    }),
);
let away = false;
let controller: AbortController | undefined;
let timer: ReturnType<typeof setTimeout> | undefined;
function navigate(target?: string) {
  void router.replace({ query: { ...route.query, sharedChat: target } });
}
function clear() {
  list.value = [];
  messages.value = [];
  chat.value = undefined;
  cursor.value = "";
}
function invalidate() {
  controller?.abort();
  clearTimeout(timer);
  busy.value = false;
  clear();
}
async function load(more = false) {
  if (away || document.hidden || busy.value || (more && !cursor.value)) return;
  clearTimeout(timer);
  const active = new AbortController();
  controller = active;
  busy.value = true;
  const signal = requestSignal(active.signal);
  const query = {
    overview: overview.value || undefined,
    cursor: more ? cursor.value : undefined,
  };
  try {
    if (directory.value) {
      const { data } = await unwrap(
        listSharedChats({
          query: {
            ...query,
            search: search.value.trim() || undefined,
            projectRef: props.projectRef,
          },
          signal,
        }),
      );
      if (active.signal.aborted) return;
      canOverview.value = !supportReadOnly && data.canOverview;
      if (canOverview.value) overviewRevoked.value = false;
      if (
        !more &&
        data.items.every(
          (v, i) => JSON.stringify(v) === JSON.stringify(list.value[i]),
        ) &&
        data.nextCursor &&
        list.value.length > data.items.length
      ) {
        // Повторно проверяем следующие страницы до замены уже отображаемого списка.
        const pages = [...data.items];
        let next = data.nextCursor;
        while (next && pages.length < list.value.length) {
          const response = await unwrap(
            listSharedChats({
              query: {
                ...query,
                cursor: next,
                search: search.value.trim() || undefined,
                projectRef: props.projectRef,
              },
              signal,
            }),
          );
          active.signal.throwIfAborted();
          pages.push(...response.data.items);
          if (next === response.data.nextCursor) break;
          next = response.data.nextCursor ?? "";
        }
        list.value = pages;
        cursor.value = next;
      } else {
        list.value = more ? [...list.value, ...data.items] : data.items;
        cursor.value = data.nextCursor ?? "";
      }
    } else {
      const { data } = await unwrap(
        readSharedChat({ path: { sessionRef: props.target }, query, signal }),
      );
      if (active.signal.aborted) return;
      // После отзыва agent.view подпись скрыта и на ранее загруженных страницах.
      if (!data.chat.agent && chat.value?.agent) {
        messages.value = messages.value.map((message) =>
          message.fromUser ? message : { ...message, actor: "" },
        );
      }
      chat.value = data.chat;
      if (more) {
        messages.value.push(...data.items);
        cursor.value = data.nextCursor ?? "";
      } else {
        const last = data.items.at(-1)?.ref;
        const overlap = last
          ? messages.value.findIndex((m) => m.ref === last)
          : -1;
        if (
          overlap >= 0 &&
          overlap < messages.value.length - 1 &&
          data.nextCursor
        ) {
          messages.value = [
            ...data.items,
            ...messages.value.slice(overlap + 1),
          ];
        } else {
          messages.value = data.items;
          cursor.value = data.nextCursor ?? "";
        }
      }
    }
    problem.value = undefined;
  } catch (error) {
    if (!active.signal.aborted) {
      clear();
      problem.value = asProblem(error);
      if (directory.value && denied.value) {
        canOverview.value = false;
        // Изменение режима сбрасывает курсор и отдельно запрашивает обычную выдачу.
        overviewRevoked.value = overview.value;
        overview.value = false;
      }
    }
  } finally {
    if (!active.signal.aborted) {
      busy.value = false;
      if (!denied.value && !problem.value)
        timer = setTimeout(() => void load(), 10000);
    }
  }
}
watch(
  () => props.projectRef,
  () => {
    canOverview.value = false;
    overviewRevoked.value = false;
    overview.value = false;
  },
  { flush: "sync" },
);
watch(
  context,
  () => {
    invalidate();
    problem.value = undefined;
    if (away) return;
    timer = setTimeout(
      () => void load(),
      search.value && directory.value ? 250 : 0,
    );
  },
  { immediate: true, flush: "sync" },
);
function refresh() {
  if (document.hidden) invalidate();
  else void load();
}
function leave() {
  // При возврате из кеша страницы обзор требует нового явного включения.
  away = true;
  invalidate();
  canOverview.value = false;
  overviewRevoked.value = false;
  overview.value = false;
  search.value = "";
}
function restore() {
  if (!away) return;
  away = false;
  refresh();
}
onMounted(() => {
  document.addEventListener("visibilitychange", refresh);
  window.addEventListener("pagehide", leave);
  window.addEventListener("pageshow", restore);
});
onBeforeUnmount(() => {
  invalidate();
  window.removeEventListener("pagehide", leave);
  window.removeEventListener("pageshow", restore);
  document.removeEventListener("visibilitychange", refresh);
});
</script>
<template>
  <ModalDialog
    :title="
      chat ? chat.title || $t('chatShare.untitled') : $t('chatShare.inbox')
    "
    size="lg"
    @close="navigate()"
  >
    <div class="shared">
      <label v-if="directory && (canOverview || overview)" class="overview">
        <input v-model="overview" type="checkbox" />
        {{ $t("chatShare.overview") }}
      </label>
      <p v-if="overview" role="status" class="muted">
        {{ $t("chatShare.overviewHint") }}
      </p>
      <p v-else-if="directory && overviewRevoked" role="status" class="muted">
        {{ $t("chatShare.overviewRevoked") }}
      </p>
      <template v-if="directory">
        <input
          v-model="search"
          type="search"
          maxlength="160"
          :placeholder="$t('chatShare.search')"
          :aria-label="$t('chatShare.search')"
        />
        <button
          v-for="item in list"
          :key="item.sessionRef"
          type="button"
          class="entry"
          @click="navigate(item.sessionRef)"
        >
          <strong>{{ item.title || $t("chatShare.untitled") }}</strong>
          <span
            >{{ item.projectName }} · {{ item.author }} ·
            {{ item.agent || $t("nav.agent") }}</span
          >
        </button>
      </template>
      <template v-else-if="chat">
        <strong
          >{{ chat.projectName }} · {{ chat.author }} ·
          {{ chat.agent || $t("nav.agent") }}</strong
        >
        <p class="muted">{{ $t("chatShare.readOnly") }}</p>
        <article
          v-for="m in messages"
          :key="m.ref"
          :class="{ user: m.fromUser }"
        >
          <strong>{{
            m.actor ||
            (m.fromUser ? chat.author : chat.agent || $t("nav.agent"))
          }}</strong>
          <time :datetime="m.occurredAt">{{
            date.format(new Date(m.occurredAt))
          }}</time>
          <p>{{ m.text }}</p>
        </article>
      </template>
      <p v-if="denied" role="alert">{{ $t("chatShare.denied") }}</p>
      <ProblemNotice
        v-else-if="problem"
        :problem="problem"
        :on-retry="() => load()"
      />
      <p v-else-if="busy && !list.length && !messages.length" role="status">
        {{ $t("common.loading") }}
      </p>
      <p v-else-if="!busy && !list.length && !messages.length">
        {{ $t(directory ? "chatShare.empty" : "common.empty") }}
      </p>
      <ScrollLoader
        :cursor="cursor"
        :context-key="context"
        :busy="busy"
        @load="load(true)"
      />
    </div>
    <template #actions>
      <button
        v-if="!directory"
        class="button button--ghost"
        type="button"
        @click="navigate('list')"
      >
        <ArrowLeft :size="16" />{{ $t("chatShare.inbox") }}
      </button>
      <button class="button" type="button" @click="navigate()">
        {{ $t("common.close") }}
      </button>
    </template>
  </ModalDialog>
</template>
<style scoped>
.overview {
  display: flex;
  align-items: center;
  gap: 8px;
  min-height: 36px;
  cursor: pointer;
}
.shared {
  display: grid;
  gap: 12px;
  overflow-wrap: anywhere;
  grid-template-columns: minmax(0, 1fr);
}
.entry,
article {
  display: flex;
  align-items: baseline;
  gap: 6px;
  flex-wrap: wrap;
  border: 1px solid var(--border);
  padding: 12px;
  border-radius: 10px;
  text-align: start;
}
.entry {
  background: transparent;
  cursor: pointer;
  flex-direction: column;
  color: inherit;
}
.entry:hover,
.user {
  background: var(--accent-soft);
}
article p {
  margin: 0;
  white-space: pre-wrap;
  width: 100%;
}
time,
.entry span {
  font-size: 0.875rem;
  color: var(--muted);
}
</style>
