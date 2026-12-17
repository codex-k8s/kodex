<script setup lang="ts">
import { UsersRound } from "@lucide/vue";
import { computed, useId } from "vue";
import { useI18n } from "vue-i18n";

import { chatRecipientIdentity } from "@/features/runs/chat-recipients";
import type { LogicalWorkSession } from "@/shared/api/generated/openapi/types.gen";
import { sessionNumber } from "@/shared/lib/chat-session-label";

const props = defineProps<{
  sessions: readonly LogicalWorkSession[];
  selection?: string;
}>();
const emit = defineEmits<{ select: [ref: string | undefined] }>();
const { t } = useI18n();
const field = `chat-session-${useId()}`;
const count = computed(
  () => new Set(props.sessions.map(chatRecipientIdentity)).size,
);
const choices = computed(() =>
  props.sessions.map((session) => {
    // Номер должен оставаться видимым даже при обрезке длинного имени.
    const index = sessionNumber(session, props.sessions);
    return {
      ref: session.sessionRef,
      label: index
        ? `${t("chatNavigation.sessionNumber", { index })} · ${session.title}`
        : session.title,
      state: session.state,
    };
  }),
);
const selectionLabel = computed(
  () =>
    choices.value.find((session) => session.ref === props.selection)?.label ??
    t("runs.generalChat"),
);
function select(event: Event): void {
  emit("select", (event.target as HTMLSelectElement).value || undefined);
}
</script>

<template>
  <button
    v-if="sessions.length === 1 && selection"
    type="button"
    class="button button--ghost"
    @click="emit('select', undefined)"
  >
    {{ $t("runs.generalChat") }}
  </button>
  <div v-else-if="sessions.length > 1" class="run-chat-sessions">
    <span :title="$t('runs.chatParticipants', { count })">
      <UsersRound :size="16" aria-hidden="true" />
      <span class="session-count">{{
        $t("runs.chatParticipants", { count })
      }}</span>
      <span class="session-count-compact" aria-hidden="true">{{ count }}</span>
    </span>
    <select
      :id="field"
      :name="field"
      :value="selection ?? ''"
      :aria-label="$t('runs.sessionFilter')"
      :title="selectionLabel"
      @change="select"
    >
      <option value="">{{ $t("runs.generalChat") }}</option>
      <option
        v-for="session in choices"
        :key="session.ref"
        :value="session.ref"
        :title="$t(`states.${session.state}`)"
      >
        {{ session.label }}
      </option>
    </select>
  </div>
</template>

<style scoped>
.run-chat-sessions,
.run-chat-sessions > span {
  display: inline-flex;
  min-width: 0;
  align-items: center;
  gap: 6px;
}
.run-chat-sessions > span {
  flex: none;
  padding-inline: 4px;
  color: var(--muted);
  font-weight: 500;
}
.run-chat-sessions select {
  min-width: 0;
  width: auto;
  max-width: clamp(9rem, 24cqi, 17rem);
  min-height: 32px;
  padding-block: 4px;
  text-overflow: ellipsis;
  font-size: 0.85rem;
}
.session-count-compact {
  display: none;
}
@container (max-width: 850px) {
  .session-count {
    position: absolute;
    width: 1px;
    height: 1px;
    overflow: hidden;
    clip-path: inset(50%);
    white-space: nowrap;
  }
  .session-count-compact {
    display: inline;
  }
}
</style>
