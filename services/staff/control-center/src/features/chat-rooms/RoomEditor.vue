<script setup lang="ts">
import { ref, onBeforeUnmount, watch } from "vue";
import type {
  ChatRoom,
  ChatRoomMember,
} from "@/shared/api/generated/openapi/types.gen";
import { roomDirectory, roomOptions, saveRoom } from "@/shared/api/chat-rooms";
import { idempotencyKey } from "@/shared/api/mutation";
import { asProblem, type AppProblem } from "@/shared/api/problem";
import ProblemNotice from "@/shared/ui/ProblemNotice.vue";
import { useRoomLabels } from "@/shared/ui/chat-room-labels";

const props = defineProps<{
  room?: ChatRoom;
  projectRef?: string;
  userRef: string;
}>();
const emit = defineEmits<{
  busy: [value: boolean];
  saved: [room: ChatRoom];
  cancel: [];
  denied: [];
}>();
const labels = useRoomLabels();
const title = ref(props.room?.title ?? "");
const project = ref(props.room?.projectRef ?? props.projectRef ?? "");
const people = ref<ChatRoomMember[]>([]);
const agents = ref<ChatRoomMember[]>([]);
const projects = ref<ChatRoomMember[]>([]);
const users = ref<string[]>(
  props.room?.users
    .filter((item) => item.ref !== props.userRef)
    .map((item) => item.ref) ?? [],
);
const selected = ref<string[]>(
  props.room?.agents.map((item) => item.ref) ?? [],
);
const issue = ref<AppProblem>();
const loading = ref(false);
const ready = ref(false);
const busy = ref(false);
const life = new AbortController();
const originalVersion = props.room?.version;
let pending: { intent: string; key: string } | undefined;
const reload = ref(0);
let reading: AbortController | undefined;
let timer: ReturnType<typeof setTimeout> | undefined;
function clearDirectory() {
  clearTimeout(timer);
  reading?.abort();
  ready.value = false;
  loading.value = false;
  projects.value = [];
  people.value = [];
  agents.value = [];
}
function hide() {
  clearDirectory();
}
function show() {
  if (document.hidden) hide();
  else reload.value++;
}
document.addEventListener("visibilitychange", show);
window.addEventListener("pagehide", hide);
window.addEventListener("pageshow", show);
onBeforeUnmount(() => {
  document.removeEventListener("visibilitychange", show);
  window.removeEventListener("pagehide", hide);
  window.removeEventListener("pageshow", show);
  clearDirectory();
  life.abort();
});

async function readDirectory(background = false) {
  if (document.hidden || life.signal.aborted) return;
  if (!background) clearDirectory();
  const controller = new AbortController();
  reading = controller;
  const { signal } = controller;
  const value = project.value;
  loading.value = !background;
  if (!background) issue.value = undefined;
  try {
    const [availableProjects, page, available] = await Promise.all([
      !props.room && !props.projectRef ? roomOptions("", [], signal) : [],
      value ? roomDirectory(value, signal) : undefined,
      value
        ? roomOptions(
            value,
            props.room?.agents.map((agent) => agent.ref) ?? [],
            signal,
          )
        : [],
    ]);
    signal.throwIfAborted();
    projects.value = availableProjects;
    if (!page) return;
    if (
      !props.room &&
      !props.projectRef &&
      !availableProjects.some((item) => item.ref === value)
    ) {
      project.value = "";
      return;
    }
    people.value = page.users.filter((user) => user.ref !== props.userRef);
    agents.value = available;
    users.value = users.value.filter((id) =>
      people.value.some((person) => person.ref === id),
    );
    selected.value = selected.value.filter((id) =>
      agents.value.some((agent) => agent.ref === id),
    );
    ready.value = true;
  } catch (error) {
    if (!signal.aborted) {
      clearDirectory();
      issue.value = asProblem(error);
    }
  } finally {
    if (!signal.aborted) {
      loading.value = false;
      timer = setTimeout(() => void readDirectory(true), 15000);
    }
  }
}

watch(
  [project, reload],
  ([value], before) => {
    if (before[0] !== undefined && value !== before[0]) {
      users.value = [];
      selected.value = [];
    }
    void readDirectory();
  },
  { immediate: true, flush: "sync" },
);
async function save() {
  if (
    !ready.value ||
    busy.value ||
    !project.value ||
    !title.value.trim() ||
    props.room?.version !== originalVersion
  )
    return;
  busy.value = true;
  emit("busy", true);
  issue.value = undefined;
  const members = { users: users.value, agents: selected.value };
  const room = props.room;
  // Перечитывание списка участников создаёт новые массивы даже при том же
  // составе. Повтор после потери подтверждения относится к исходной команде.
  const intent = JSON.stringify([project.value, title.value.trim(), members]);
  if (pending?.intent !== intent) pending = { intent, key: idempotencyKey() };
  try {
    const result = await saveRoom(
      room,
      project.value,
      title.value.trim(),
      members,
      pending.key,
      life.signal,
    );
    if (!life.signal.aborted) emit("saved", result.data);
  } catch (error) {
    if (life.signal.aborted) return;
    issue.value = asProblem(error);
    if ([401, 403, 404].includes(issue.value.status)) {
      clearDirectory();
      if (room) emit("denied");
    }
  } finally {
    busy.value = false;
    emit("busy", false);
  }
}
</script>
<template>
  <form class="room-editor" @submit.prevent="save">
    <label v-if="!room && !projectRef"
      >{{ labels.project }}
      <select v-model="project" required :disabled="busy">
        <option value="">{{ labels.selectProject }}</option>
        <option v-for="p in projects" :key="p.ref" :value="p.ref">
          {{ p.name }}
        </option>
      </select>
    </label>
    <label v-if="!room"
      >{{ labels.title
      }}<input v-model="title" maxlength="120" required :disabled="busy"
    /></label>
    <p v-if="!room" class="muted">{{ labels.creator }}</p>
    <ProblemNotice v-if="issue" :problem="issue" @retry="reload++" />
    <p v-if="loading" role="status">{{ $t("common.loading") }}</p>
    <div v-else-if="project" class="room-choices">
      <fieldset :disabled="busy">
        <legend>{{ labels.people }}</legend>
        <p v-if="!people.length" class="muted">{{ labels.emptyUsers }}</p>
        <label v-for="person in people" :key="person.ref"
          ><input v-model="users" type="checkbox" :value="person.ref" />{{
            person.name
          }}</label
        >
      </fieldset>
      <fieldset :disabled="busy">
        <legend>{{ labels.agents }}</legend>
        <p v-if="!agents.length" class="muted">{{ labels.emptyAgents }}</p>
        <label v-for="agent in agents" :key="agent.ref"
          ><input v-model="selected" type="checkbox" :value="agent.ref" />{{
            agent.name
          }}</label
        >
      </fieldset>
    </div>
    <p v-if="room && room.version !== originalVersion" role="alert">
      {{ labels.stale }}
    </p>
    <div class="room-actions">
      <button
        type="button"
        class="button"
        :disabled="busy"
        @click="emit('cancel')"
      >
        {{ labels.cancel }}
      </button>
      <button
        type="submit"
        class="button button--primary"
        :disabled="
          !ready ||
          busy ||
          !project ||
          !title.trim() ||
          room?.version !== originalVersion
        "
      >
        {{ room ? labels.save : labels.create }}
      </button>
    </div>
  </form>
</template>
<style scoped>
.room-editor,
.room-editor > label {
  display: grid;
  gap: 12px;
  min-width: 0;
  grid-template-columns: minmax(0, 1fr);
}
.room-editor > label {
  gap: 4px;
}
.room-choices {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(230px, 100%), 1fr));
  gap: 10px;
}
fieldset {
  border: 1px solid var(--border);
  border-radius: 10px;
  min-width: 0;
  padding: 10px;
  max-height: 36dvh;
  overflow: auto;
}
fieldset label,
.room-actions {
  display: flex;
  align-items: center;
  gap: 8px;
  min-height: 36px;
}
fieldset input {
  width: auto;
  min-height: 0;
}
.room-actions {
  justify-content: flex-end;
  flex-wrap: wrap;
}
p {
  margin: 0;
}
</style>
