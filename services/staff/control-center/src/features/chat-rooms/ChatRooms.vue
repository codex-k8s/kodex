<script setup lang="ts">
import {
  keptTranscriptEnd,
  scrollTranscriptToEnd,
  useTranscriptScroll,
} from "@/features/runs/transcript-scroll";
import { supportViewRef } from "@/shared/api/support-context";
import {
  computed,
  nextTick,
  onBeforeUnmount,
  onMounted,
  ref,
  watch,
} from "vue";
import { useRouter, useRoute } from "vue-router";
import { useI18n } from "vue-i18n";
import { ArrowLeft, Plus, Users, MessagesSquare, Reply } from "@lucide/vue";
import { roomDirectory, roomHistory } from "@/shared/api/chat-rooms";
import type {
  ChatRoom,
  ChatRoomMessage,
} from "@/shared/api/generated/openapi/types.gen";
import { asProblem, type AppProblem } from "@/shared/api/problem";
import ProblemNotice from "@/shared/ui/ProblemNotice.vue";
import ModalDialog from "@/shared/ui/ModalDialog.vue";
import ScrollLoader from "@/shared/ui/ScrollLoader.vue";
import SafeMarkdown from "@/shared/ui/SafeMarkdown.vue";
import RoomComposer from "./RoomComposer.vue";
import RoomEditor from "./RoomEditor.vue";
import RoomFiles from "./RoomFiles.vue";
import { canLaunch, createRoomGallery, lookup, readWindow } from "./model";
import { useRoomLabels } from "@/shared/ui/chat-room-labels";

const gallery = createRoomGallery();
const supportReadOnly = Boolean(supportViewRef());
const props = defineProps<{
  target: string;
  projectRef?: string;
  userRef: string;
}>();
const router = useRouter();
const route = useRoute();
const labels = useRoomLabels();
const translator = useI18n();
const { locale, t } = translator;
const rooms = ref<ChatRoom[]>([]);
const room = ref<ChatRoom>();
const messages = ref<ChatRoomMessage[]>([]);
const byRef = computed(() => new Map(messages.value.map((m) => [m.ref, m])));
const directory = computed(
  () => props.target === "list" || (supportReadOnly && props.target === "new"),
);
const creating = computed(() => !supportReadOnly && props.target === "new");
const editing = ref(false);
const suspended = ref(false);
const busy = ref(false);
const writing = ref(false);
const issue = ref<AppProblem>();
const denied = computed(
  () =>
    issue.value &&
    ["forbidden", "not-found", "unauthorized"].includes(issue.value.kind),
);
const cursor = ref("");
const feed = ref<HTMLElement>();
const reply = ref("");
const jumping = ref("");
const date = computed(
  () =>
    new Intl.DateTimeFormat(locale.value, {
      dateStyle: "short",
      timeStyle: "short",
    }),
);
let controller: AbortController | undefined;
let timer: ReturnType<typeof setTimeout> | undefined;

const following = ref(true);
function latest() {
  const view = feed.value;
  if (view) scrollTranscriptToEnd(view);
}
const scrollState = useTranscriptScroll(
  feed,
  following,
  latest,
  () => !suspended.value && !editing.value && !jumping.value,
);
function readPosition() {
  const view = feed.value;
  if (!view) return;
  const unchanged = keptTranscriptEnd(view);
  following.value =
    (following.value && unchanged) ||
    view.scrollHeight - view.scrollTop - view.clientHeight < 60;
  scrollState.remember();
}

function navigate(target?: string) {
  void router.replace({ query: { ...route.query, chatRoom: target } });
}
function clear() {
  controller?.abort();
  clearTimeout(timer);
  suspended.value = false;
  room.value = undefined;
  rooms.value = [];
  messages.value = [];
  cursor.value = "";
  reply.value = "";
  jumping.value = "";
  editing.value = false;
  writing.value = false;
  busy.value = false;
}
function status(state: string) {
  const key = "states." + state;
  return translator.te(key) ? t(key) : state;
}
function focusMessage(ref: string) {
  const target = Array.from(
    feed.value?.querySelectorAll<HTMLElement>("article") ?? [],
  ).find((item) => item.dataset.message === ref);
  if (target) {
    following.value = false;
    target.focus({ preventScroll: true });
    target.scrollIntoView({ block: "center" });
  }
}
let reading: Promise<void> | undefined;
function load(more = false, scroll = false) {
  if (creating.value || document.hidden || (more && !cursor.value)) return;
  reading = readPage(more, scroll);
  return reading;
}
async function readPage(more: boolean, scroll: boolean) {
  clearTimeout(timer);
  controller?.abort();
  const active = new AbortController();
  controller = active;
  const { signal } = active;
  busy.value = true;
  try {
    if (directory.value) {
      const window = await readWindow(
        (cursor) => roomDirectory(props.projectRef, signal, cursor),
        rooms.value.length + Number(more),
        signal,
      );
      if (signal.aborted) return;
      rooms.value = window.items;
      cursor.value = window.cursor;
    } else {
      const first = !room.value || suspended.value;
      let current: ChatRoom | undefined;
      const page = await readWindow(
        async (cursor) => {
          const data = await roomHistory(props.target, signal, cursor);
          if (
            data.room.ref !== props.target ||
            (current && data.room.version !== current.version)
          )
            throw new Error("Chat room changed during reading");
          current = data.room;
          return data;
        },
        messages.value.length + Number(more),
        signal,
      );
      if (signal.aborted || !current) return;
      const viewport = feed.value;
      const oldHeight = viewport?.scrollHeight ?? 0;
      const oldTop = viewport?.scrollTop ?? 0;
      if (more) scrollState.remember();
      const atBottom =
        !viewport ||
        oldHeight - viewport.scrollTop - viewport.clientHeight < 60;
      room.value = current;
      suspended.value = false;
      messages.value = page.items.reverse();
      cursor.value = page.cursor;

      issue.value = undefined;
      // Последняя страница убирает индикатор над лентой. Измеряем положение
      // записи уже после этого изменения, вместе с добавленными сообщениями.
      if (more) busy.value = false;
      await nextTick();
      signal.throwIfAborted();
      const view = feed.value;
      if (view) {
        if (more) {
          // Карточки файлов могли уже восстановить позицию после обновления DOM.
          // Если запись исчезла, отсчитываем прирост от исходного положения.
          if (!scrollState.reconcileScroll(view))
            view.scrollTop = oldTop + view.scrollHeight - oldHeight;
          readPosition();
        } else if (first || atBottom || scroll) {
          following.value = true;
          latest();
        }
      }
    }
    issue.value = undefined;
  } catch (error) {
    if (signal.aborted) return;
    issue.value = asProblem(error);
    if (denied.value) {
      clear();
      return;
    }
  } finally {
    if (!signal.aborted) {
      busy.value = false;
      timer = setTimeout(() => void load(), 8000);
    }
  }
}
async function jump(ref: string) {
  if (jumping.value) return;
  jumping.value = ref;
  // Если автозагрузка уже запросила страницу, переходим к записи
  // после её отрисовки, не отправляя второй запрос с тем же курсором.
  if (busy.value) await reading;
  while (
    !byRef.value.has(ref) &&
    cursor.value &&
    !busy.value &&
    !issue.value &&
    jumping.value
  ) {
    const before = cursor.value;
    await load(true);
    if (before === cursor.value) break;
  }
  if (jumping.value) focusMessage(ref);
  jumping.value = "";
}
function saved(updated: ChatRoom) {
  if (creating.value) navigate(updated.ref);
  else {
    editing.value = false;
    void load();
  }
}
function replyDisabled(message: ChatRoomMessage) {
  return (
    writing.value ||
    suspended.value ||
    !room.value ||
    (message.fromAgent &&
      (!message.authorRef ||
        !message.text.trim() ||
        !canLaunch(room.value, message.authorRef)))
  );
}
function respond(message: ChatRoomMessage) {
  if (!replyDisabled(message)) reply.value = message.ref;
}
function sent() {
  reply.value = "";
  void load(false, true);
}
function deniedRead() {
  clear();
  void load();
}
function deniedSend() {
  // Отказ мог относиться только к поручению или вложению. Сама беседа
  // становится доступна лишь после нового чтения с текущими правами.
  suspendThread();
  void load();
}
function visibility() {
  if (!document.hidden) {
    void load();
    return;
  }
  if (!room.value || editing.value) {
    clear();
    return;
  }
  // Выбор файлов на телефоне может временно скрыть документ. Сохраняем
  // незавершённый ввод, но до проверки доступа не показываем историю.
  suspendThread();
}
function suspendThread() {
  suspended.value = true;
  jumping.value = "";
  controller?.abort();
  clearTimeout(timer);
  busy.value = false;
}
watch(
  () => props.projectRef,
  () => {
    clear();
    void load();
  },
);
function restore(event: PageTransitionEvent) {
  if (event.persisted) void load();
}
onMounted(() => {
  window.addEventListener("pagehide", clear);
  window.addEventListener("pageshow", restore);
  document.addEventListener("visibilitychange", visibility);
  void load();
});
onBeforeUnmount(() => {
  window.removeEventListener("pagehide", clear);
  window.removeEventListener("pageshow", restore);
  document.removeEventListener("visibilitychange", visibility);
  clear();
});
</script>
<template>
  <ModalDialog
    class="chat-room-modal"
    :title="
      creating
        ? labels.create
        : editing
          ? labels.edit
          : suspended
            ? labels.rooms
            : room?.title || labels.rooms
    "
    size="lg"
    :busy="writing"
    @close="navigate()"
  >
    <template v-if="!directory && !creating && !editing" #before-title>
      <button
        type="button"
        class="icon-button"
        :aria-label="labels.rooms"
        :title="labels.rooms"
        :disabled="writing"
        @click="navigate('list')"
      >
        <ArrowLeft :size="18" aria-hidden="true" />
      </button>
    </template>
    <RoomEditor
      v-if="creating || (editing && room?.canManage)"
      :room="room"
      :project-ref="projectRef"
      :user-ref="userRef"
      @busy="writing = $event"
      @saved="saved"
      @cancel="creating ? navigate('list') : (editing = false)"
      @denied="deniedRead"
    />
    <template v-else>
      <p v-if="denied" role="alert">{{ labels.noAccess }}</p>
      <ProblemNotice
        v-else-if="issue"
        :problem="issue"
        compact
        @retry="load()"
      />
      <section v-if="directory" class="directory">
        <button
          v-if="!supportReadOnly"
          class="button button--primary"
          type="button"
          @click="navigate('new')"
        >
          <Plus :size="16" />{{ labels.create }}
        </button>
        <div v-if="!rooms.length && !busy && !issue" class="empty">
          <MessagesSquare :size="30" /><strong>{{ labels.empty }}</strong
          ><span v-if="!supportReadOnly">{{ labels.start }}</span>
        </div>
        <button
          v-for="entry in rooms"
          :key="entry.ref"
          class="room-row"
          type="button"
          @click="navigate(entry.ref)"
        >
          <MessagesSquare :size="20" /><b>{{ entry.title }}</b>
          <small
            >{{ labels.people }} · {{ entry.users.length }} &nbsp;
            {{ labels.ai }} · {{ entry.agents.length }}</small
          >
        </button>
        <ScrollLoader
          v-if="cursor"
          :context-key="projectRef"
          :cursor="cursor"
          :busy="busy || !!jumping"
          :failed="!!issue"
          @load="load(true)"
        />
      </section>
      <section v-else-if="room" v-show="!suspended" class="thread">
        <div v-if="!suspended" class="roster">
          <details>
            <summary>
              {{ labels.people }} · {{ room.users.length }} &nbsp;
              {{ labels.ai }} · {{ room.agents.length }}
            </summary>
            <p>{{ room.users.map((item) => item.name).join(", ") }}</p>
            <p v-if="room.agents.length">
              {{ labels.ai }} ·
              {{ room.agents.map((item) => item.name).join(", ") }}
            </p>
          </details>
          <button
            v-if="!supportReadOnly && room.canManage"
            type="button"
            class="button button--small room-edit"
            :aria-label="labels.edit"
            :title="labels.edit"
            :disabled="writing"
            @click="editing = true"
          >
            <Users :size="16" aria-hidden="true" /><span>{{
              labels.edit
            }}</span>
          </button>
        </div>
        <div
          v-if="!suspended"
          ref="feed"
          @scroll.passive="readPosition"
          class="feed"
          role="log"
          :aria-label="room.title"
        >
          <ScrollLoader
            v-if="cursor"
            :context-key="target"
            :root="feed"
            :cursor="cursor"
            :busy="busy || !!jumping"
            :failed="!!issue"
            @load="load(true)"
          />
          <div v-if="!messages.length" class="empty">
            <MessagesSquare :size="30" />{{ labels.noMessages }}
          </div>
          <article
            v-for="message in messages"
            :key="message.ref"
            :data-message="message.ref"
            tabindex="-1"
            :class="{
              mine: !message.fromAgent && message.authorRef === userRef,
              bot: message.fromAgent,
            }"
          >
            <header>
              <strong>{{
                !message.fromAgent && message.authorRef === userRef
                  ? labels.self
                  : message.authorName || labels.unknown
              }}</strong>
              <small v-if="message.fromAgent"
                >{{ labels.ai }} · {{ status(message.state) }}</small
              >
              <time :datetime="message.occurredAt">{{
                date.format(new Date(message.occurredAt))
              }}</time>
            </header>
            <button
              v-if="message.replyRef"
              type="button"
              class="quoted"
              :aria-label="
                byRef.has(message.replyRef) || cursor
                  ? labels.jump
                  : labels.missing
              "
              :aria-description="byRef.get(message.replyRef)?.text || undefined"
              :disabled="(!cursor && !byRef.has(message.replyRef)) || !!jumping"
              @click="jump(message.replyRef)"
            >
              <template v-if="byRef.has(message.replyRef)"
                ><b>{{
                  byRef.get(message.replyRef)?.authorName || labels.unknown
                }}</b>
                ·
                {{
                  byRef.get(message.replyRef)?.text || labels.filesOnly
                }}</template
              >
              <template v-else>{{
                cursor ? labels.jump : labels.missing
              }}</template>
            </button>
            <div v-if="message.mentions.length" class="mentions">
              <span v-for="id in message.mentions" :key="id"
                >@{{ lookup(room.agents, id) ?? labels.unknown }}</span
              >
            </div>
            <SafeMarkdown
              v-if="message.fromAgent && message.text"
              :content="message.text"
            />
            <p v-else-if="message.text">{{ message.text }}</p>
            <RoomFiles
              v-if="!issue && message.artifacts.length"
              :refs="message.artifacts"
              :revisions="message.artifactRevisionRefs"
              :gallery="gallery"
              @layout="scrollState.adjust"
              :project-ref="room.projectRef"
            />
            <button
              v-if="!supportReadOnly"
              class="respond"
              type="button"
              :disabled="replyDisabled(message)"
              @click="respond(message)"
            >
              <Reply :size="14" />{{ labels.reply }}
              <span
                v-if="message.fromAgent && !canLaunch(room, message.authorRef)"
              >
                · {{ labels.cannotLaunch }}
              </span>
            </button>
          </article>
        </div>
        <RoomComposer
          v-if="!supportReadOnly"
          :room="room"
          :suspended="suspended"
          :reply="suspended ? undefined : byRef.get(reply)"
          :reply-ref="reply"
          @sent="sent"
          @cancel-reply="reply = ''"
          @busy="writing = $event"
          @denied="deniedSend"
          @refresh="load()"
        />
      </section>
      <p v-if="busy && !rooms.length && (!room || suspended)" role="status">
        {{ $t("common.loading") }}
      </p>
    </template>
  </ModalDialog>
</template>
<style scoped>
.directory,
.empty {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  gap: 10px;
}
.empty {
  justify-items: center;
  text-align: center;
  padding: 32px 12px;
  color: var(--muted);
}
.directory > .button {
  justify-self: start;
}
.room-row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
  padding: 14px;
  border: 1px solid var(--border);
  background: var(--surface);
  color: inherit;
  text-align: start;
  border-radius: 12px;
  cursor: pointer;
}
.room-row b {
  flex: 1;
  min-width: 12ch;
  overflow-wrap: anywhere;
}
.chat-room-modal :deep(.modal__header h2) {
  flex: 1;
}
.chat-room-modal :deep(.modal__body:has(> .thread)) {
  display: flex;
  flex-direction: column;
}
.thread {
  display: flex;
  flex-direction: column;
  gap: 8px;
  height: min(70dvh, 750px);
  min-height: 300px;
}
.roster,
header,
.mentions,
.respond {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}
.roster {
  justify-content: space-between;
}
details {
  max-height: 16dvh;
  overflow: auto;
  cursor: pointer;
}
.feed {
  display: flex;
  flex-direction: column;
  gap: 10px;
  padding: 6px;
  min-height: 105px;
  overflow: auto;
  overscroll-behavior: contain;
  flex: 1;
  overflow-anchor: none;
}
.scroll-loader {
  min-height: 1.5rem;
}
article {
  border-radius: 14px 14px 14px 3px;
  padding: 10px 14px;
  background: var(--surface);
  border: 1px solid var(--border);
  max-width: 90%;
  align-self: flex-start;
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  gap: 6px;
  overflow-wrap: anywhere;
}
article:focus {
  outline: 2px solid var(--accent);
}
article.mine {
  background: var(--accent-soft);
  align-self: flex-end;
  border-radius: 14px 14px 3px 14px;
}
article.bot {
  border-inline-start: 3px solid var(--accent);
  max-width: 100%;
}
article p {
  margin: 0;
  white-space: pre-wrap;
}
small,
time,
.respond {
  font-size: 0.8rem;
  color: var(--muted);
}
time {
  margin-inline-start: auto;
}
.respond,
.quoted {
  background: none;
  border: none;
  padding: 0;
  cursor: pointer;
}
.respond {
  justify-self: end;
  padding: 4px 0;
}
.quoted {
  text-align: start;
  color: inherit;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
  border-inline-start: 3px solid var(--accent);
  padding: 4px 8px;
}
.mentions,
.respond:hover {
  color: var(--accent);
}
.room-row:hover,
.quoted:hover {
  background: var(--accent-soft);
}
@media (max-width: 520px), (max-height: 480px) {
  .chat-room-modal:has(.thread) {
    padding: 0;
  }
  .chat-room-modal :deep(.modal:has(.thread)) {
    width: 100%;
    max-width: 100vw;
    height: 100dvh;
    max-height: 100dvh;
    border-radius: 0;
  }
  .chat-room-modal:has(.thread) :deep(.modal__header) {
    padding: max(4px, env(safe-area-inset-top)) 10px 4px;
    gap: 6px;
  }
  .chat-room-modal:has(.thread) :deep(.modal__header h2) {
    display: -webkit-box;
    -webkit-line-clamp: 2;
    -webkit-box-orient: vertical;
    overflow: hidden;
  }
  .chat-room-modal :deep(.modal__body:has(> .thread)) {
    min-height: 0;
    padding: 4px 10px max(8px, env(safe-area-inset-bottom));
  }
  .thread {
    flex: 1;
    min-height: 0;
    height: auto;
    gap: 4px;
  }
  .roster details {
    flex: 1;
    min-width: 0;
  }
  .roster summary {
    padding-block: 10px;
  }
  .room-edit {
    width: 44px;
    min-height: 44px;
  }
  .room-edit span {
    display: none;
  }
  article {
    max-width: 97%;
    padding: 8px;
  }
  .roster {
    gap: 4px;
  }
}
</style>
