<script setup lang="ts">
import { computed, ref, onBeforeUnmount, watch, nextTick } from "vue";
import { AtSign, Paperclip, Send, X } from "@lucide/vue";
import { sendRoomMessage, type RoomAttempt } from "@/shared/api/chat-rooms";
import type {
  ChatRoom,
  ChatRoomMessage,
} from "@/shared/api/generated/openapi/types.gen";
import { idempotencyKey } from "@/shared/api/mutation";
import { createAttachmentSetDraftStore } from "@/shared/api/attachment-set-store";
import { uploadCleanAttachmentArtifact } from "@/shared/api/attachment-sets";
import { asProblem, type AppProblem } from "@/shared/api/problem";
import ProblemNotice from "@/shared/ui/ProblemNotice.vue";
import { acceptsImages, canLaunch, lookup, recipients } from "./model";
import { useRoomLabels } from "@/shared/ui/chat-room-labels";

const props = defineProps<{
  room: ChatRoom;
  reply?: ChatRoomMessage;
  replyRef: string;
  suspended?: boolean;
}>();
const emit = defineEmits<{
  sent: [];
  cancelReply: [];
  denied: [];
  refresh: [];
  busy: [value: boolean];
}>();
const labels = useRoomLabels();
const editor = ref<HTMLTextAreaElement>();
const picker = ref<HTMLInputElement>();
const body = ref("");
const mentions = ref<string[]>([]);
const show = ref(false);
const busy = ref(false);
const problem = ref<AppProblem>();
const imageLimit = ref(false);
const files = ref<{ file: File; key: string; ref?: string }[]>([]);
const life = new AbortController();
const draft = createAttachmentSetDraftStore({
  projectRef: () => props.room.projectRef,
  purpose: () => "RUN_INPUT",
  changed: () => undefined,
});
const search = computed(() => /(?:^|\s)@([^\s@]*)$/u.exec(body.value)?.[1]);
const available = computed(() =>
  props.room.agents.filter(
    (agent) =>
      !mentions.value.includes(agent.ref) &&
      agent.name.toLowerCase().includes(search.value?.toLowerCase() ?? ""),
  ),
);
// В окне истории может временно не быть выбранной реплики. До её возврата
// блокируем отправку, сохраняя исходную команду и ключ повтора.
const missingReply = computed(
  () => props.replyRef !== (props.reply?.ref ?? ""),
);
const targets = computed(() => recipients(mentions.value, props.reply));
const stale = computed(() =>
  targets.value.some((id) => !lookup(props.room.agents, id)),
);
const rejectedMention = ref(false);
const blocked = computed(() =>
  targets.value.some((id) => !canLaunch(props.room, id)),
);
const addressed = computed(
  () =>
    !props.suspended &&
    !missingReply.value &&
    !stale.value &&
    !blocked.value &&
    !rejectedMention.value,
);
const audience = computed(() => {
  const text = labels.value;
  if (rejectedMention.value) return text.cannotLaunch;
  if (stale.value) return text.stale;
  if (blocked.value) return text.blockedTargets;
  if (!targets.value.length) return text.noTask;
  if (!body.value.trim()) return text.needsText;
  return (
    text.task +
    " · " +
    targets.value.map((id) => lookup(props.room.agents, id)).join(", ")
  );
});
const valid = computed(
  () =>
    !busy.value &&
    addressed.value &&
    (!!body.value.trim() || (!targets.value.length && files.value.length > 0)),
);
let pending: RoomAttempt | undefined;
watch(
  [
    body,
    mentions,
    () => props.replyRef,
    () => files.value.map((row) => row.key),
  ],
  () => {
    pending = undefined;
    problem.value = undefined;
    rejectedMention.value = false;
  },
  { deep: true, flush: "sync" },
);
watch(
  () => props.replyRef,
  () => {
    if (props.replyRef) void nextTick(() => editor.value?.focus());
  },
);
onBeforeUnmount(() => {
  life.abort();
  draft.reset();
});
function mention(ref: string) {
  if (busy.value || props.suspended) return;
  if (!canLaunch(props.room, ref)) {
    rejectedMention.value = true;
    return;
  }
  if (search.value !== undefined)
    body.value = body.value.slice(0, body.value.lastIndexOf("@"));
  mentions.value = [...new Set([...mentions.value, ref])];
  show.value = false;
  editor.value?.focus();
}
function add(input: File[]) {
  const next = [...files.value.map((row) => row.file), ...input];
  imageLimit.value = !acceptsImages(next);
  if (imageLimit.value) return;
  files.value.push(...input.map((file) => ({ file, key: idempotencyKey() })));
}
function selectFiles() {
  if (!picker.value?.files) return;
  add([...picker.value.files]);
  picker.value.value = "";
}
async function prepare() {
  for (const row of files.value) {
    if (row.ref) continue;
    const uploaded = await uploadCleanAttachmentArtifact(
      props.room.projectRef,
      "RUN_INPUT",
      row.file,
      {
        idempotencyKey: row.key,
        signal: life.signal,
        onProgress: () => undefined,
        onScanning: () => undefined,
      },
    );
    life.signal.throwIfAborted();
    row.ref = uploaded.ref;
  }
  const refs = files.value
    .map((row) => row.ref)
    .filter((ref): ref is string => !!ref);
  if (!refs.length) return undefined;
  if (draft.state().error) draft.reset();
  await draft.reconcile(refs);
  return draft.finalize();
}
async function submit() {
  if (!valid.value) return;
  busy.value = true;
  emit("busy", true);
  const version = props.room.version;
  const replyRef = props.replyRef || undefined;
  try {
    if (!pending) {
      const attachmentSetRef = await prepare();
      life.signal.throwIfAborted();
      // Во время загрузки вложений адресат мог потерять доступ к запуску.
      if (!addressed.value) return;
      pending = {
        key: idempotencyKey(),
        version,
        payload: {
          text: body.value.trim(),
          mentions: [...mentions.value],
          replyRef,
          attachmentSetRef,
        },
      };
    }
    // Для повтора с неизвестным результатом сохраняем исходные вложения,
    // версию и ключ. Периодическое чтение не должно создавать новую команду.
    await sendRoomMessage(
      props.room.ref,
      pending,
      life.signal,
      () => addressed.value,
    );
    if (life.signal.aborted) return;
    pending = undefined;
    problem.value = undefined;
    body.value = "";
    mentions.value = [];
    show.value = false;
    files.value = [];
    imageLimit.value = false;
    draft.reset();
    emit("sent");
  } catch (error) {
    if (life.signal.aborted) return;
    problem.value = asProblem(error);
    if (["not-found", "forbidden"].includes(problem.value.kind)) emit("denied");
    if (problem.value.kind === "conflict") {
      pending = undefined;
      emit("refresh");
    }
  } finally {
    busy.value = false;
    emit("busy", false);
  }
}
</script>
<template>
  <form class="compose" @submit.prevent="submit">
    <ProblemNotice v-if="problem" :problem="problem" compact />
    <div v-if="reply || missingReply" class="inline quote">
      <span v-if="reply && !missingReply"
        >{{ labels.replyTo }} <strong>{{ reply.authorName }}</strong> ·
        {{ reply.text || labels.filesOnly }}</span
      >
      <span v-else role="alert">{{ labels.missing }}</span>
      <button
        type="button"
        class="button button--small"
        :disabled="busy"
        :aria-label="labels.cancel"
        @click="emit('cancelReply')"
      >
        <X :size="15" />
      </button>
    </div>
    <div v-if="files.length || mentions.length" class="inline picks">
      <button
        v-for="ref in mentions"
        :key="ref"
        class="button button--small"
        type="button"
        :disabled="busy"
        @click="mentions = mentions.filter((id) => id !== ref)"
      >
        @{{ lookup(room.agents, ref) ?? labels.unknown }}
        <span v-if="!canLaunch(room, ref)">{{ labels.cannotLaunch }}</span>
        <X :size="14" />
      </button>
      <button
        v-for="(row, i) in files"
        :key="row.key"
        type="button"
        class="button button--small"
        :disabled="busy"
        :title="row.file.name"
        @click="
          files.splice(i, 1);
          imageLimit = false;
        "
      >
        <span>{{ row.file.name }}</span
        ><X :size="14" />
      </button>
    </div>
    <p v-if="imageLimit" role="alert">{{ labels.imageLimit }}</p>
    <div
      v-if="(show || search !== undefined) && room.agents.length"
      class="inline picks mention-options"
    >
      <button
        v-for="agent in available"
        :key="agent.ref"
        type="button"
        class="button button--small"
        :disabled="busy || !canLaunch(room, agent.ref)"
        @click="mention(agent.ref)"
      >
        @{{ agent.name }}
        <span v-if="!canLaunch(room, agent.ref)">{{
          labels.cannotLaunch
        }}</span>
      </button>
      <span v-if="!available.length" class="muted">{{
        labels.emptyAgents
      }}</span>
    </div>
    <textarea
      ref="editor"
      v-model="body"
      :disabled="busy"
      rows="2"
      maxlength="32000"
      :aria-label="labels.placeholder"
      :placeholder="labels.placeholder"
      @keydown.ctrl.enter.prevent="submit"
      @keydown.meta.enter.prevent="submit"
    />
    <div class="inline">
      <input
        ref="picker"
        hidden
        type="file"
        multiple
        :disabled="busy"
        @change="selectFiles"
      />
      <button
        type="button"
        class="button"
        :aria-label="labels.attachment"
        :title="labels.attachment"
        :disabled="busy"
        @click="picker?.click()"
      >
        <Paperclip :size="16" />
      </button>
      <button
        v-if="room.agents.length"
        type="button"
        class="button"
        :aria-pressed="show"
        :aria-label="labels.mention"
        :title="labels.mention"
        :disabled="busy"
        @click="show = !show"
      >
        <AtSign :size="16" />
      </button>
      <p role="status" class="muted audience">{{ audience }}</p>
      <button class="button button--primary" :disabled="!valid" type="submit">
        <Send :size="15" />{{
          busy ? labels.sending : problem ? labels.retry : labels.send
        }}
      </button>
    </div>
  </form>
</template>
<style scoped>
.compose {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  gap: 8px;
  max-height: 42dvh;
  overflow: auto;
  padding: 10px 2px 2px;
  border-top: 1px solid var(--border);
}
.inline {
  display: flex;
  align-items: center;
  gap: 6px;
  flex-wrap: wrap;
}
textarea {
  width: 100%;
  min-height: 54px;
  max-height: 18dvh;
  resize: vertical;
}
p {
  margin: 0;
  font-size: 0.86rem;
}
.audience {
  flex: 1;
  min-width: 9ch;
}
.picks {
  max-height: 104px;
  overflow: auto;
}
.picks button {
  min-width: 0;
  max-width: 100%;
  white-space: normal;
  overflow-wrap: anywhere;
}
.picks span,
.quote span {
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.quote span {
  flex: 1;
}
.quote {
  border-inline-start: 3px solid var(--accent);
  padding-inline-start: 8px;
}
.mention-options {
  padding: 5px;
  border-radius: 10px;
  background: var(--accent-soft);
}
@media (max-width: 540px) {
  .audience {
    flex: 0 0 100%;
    order: -1;
  }
  .inline button[type="submit"] {
    margin-inline-start: auto;
  }
}
</style>
