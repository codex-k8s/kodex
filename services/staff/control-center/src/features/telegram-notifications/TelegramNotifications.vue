<script setup lang="ts">
import ScrollLoader from "@/shared/ui/ScrollLoader.vue";
import { computed, shallowRef, useId, watch } from "vue";
import { useI18n } from "vue-i18n";
import type { TelegramSubscription } from "@/shared/api/generated/openapi/types.gen";
import { useRealtimeStore } from "@/features/realtime/store";
import AsyncEntityPicker from "@/shared/ui/AsyncEntityPicker.vue";
import ProblemNotice from "@/shared/ui/ProblemNotice.vue";
import { telegramSubscriptionStateMessages } from "./messages";
import type { ConnectionChoice, NotificationAudience } from "./model";
import PersonalTelegramDestination from "./PersonalTelegramDestination.vue";
import { useTelegramNotifications } from "./state";

const props = withDefaults(
  defineProps<{
    projectRef: string;
    audience?: NotificationAudience;
    active?: boolean;
  }>(),
  { audience: "PROJECT", active: true },
);
const emit = defineEmits<{
  saved: [subscription: TelegramSubscription];
  saving: [value: boolean];
}>();
const heading = useId();
const historyOpen = shallowRef(false);
function toggleHistory(event: Event) {
  historyOpen.value = (event.currentTarget as HTMLDetailsElement).open;
  if (!historyOpen.value) closeHistory();
}
const personalConnection = shallowRef<ConnectionChoice>();
const savingDestination = shallowRef(false);
const { t, locale } = useI18n();
function date(value: string) {
  return new Intl.DateTimeFormat(locale.value, {
    dateStyle: "medium",
    timeStyle: "short",
  }).format(new Date(value));
}
const {
  subscription,
  ready,
  canManage,
  busy,
  saving,
  problem,
  refreshRequired,
  saved,
  stale,
  mayWrite,
  valid,
  connections,
  connectionPage,
  deliveries,
  deliveryPage,
  deliveryFailure,
  connectionRef,
  hours,
  maxEffects,
  events,
  refresh,
  reconcile,
  reportWatchFailure,
  save,
  more,
  closeHistory,
  chooseConnection,
  loadConnectionOptions,
} = useTelegramNotifications(
  () => props.projectRef,
  undefined,
  () => props.audience,
  () => personalConnection.value,
  () => props.active,
);

const realtime = useRealtimeStore();
watch(
  [() => props.projectRef, () => props.audience, () => props.active],
  ([project, audience, active], _previous, onCleanup) => {
    if (!project || !active) return;
    onCleanup(
      realtime.watchTelegramChannel(project, audience, (status) => {
        if (status === "READY" || status === "CHANGED") reconcile();
        else reportWatchFailure(status === "FORBIDDEN");
      }),
    );
  },
  { immediate: true, flush: "sync" },
);

const selectedConnection = computed(() => {
  const match =
    personalConnection.value?.ref === connectionRef.value
      ? personalConnection.value
      : connections.value.find(({ ref }) => ref === connectionRef.value);
  if (match) return { ref: match.ref, title: match.name };
  const current = subscription.value;
  if (!current || current.connectionRef !== connectionRef.value)
    return undefined;
  return {
    ref: current.connectionRef,
    title: t("telegramNotifications.target", {
      bot: current.botId,
      chat: current.chatDisplay,
      topic: current.topicDisplay,
    }),
  };
});
watch([saving, savingDestination], ([subscription, destination]) =>
  emit("saving", subscription || destination),
);
function updatePersonalConnection(value: ConnectionChoice | undefined) {
  const prior = personalConnection.value;
  personalConnection.value = value;
  if (value && !connectionRef.value) connectionRef.value = value.ref;
  else if (!value && prior?.ref === connectionRef.value)
    connectionRef.value = "";
}
watch(saved, (value) => {
  if (value && subscription.value) emit("saved", subscription.value);
});

const deliveryState = {
  WAITING_APPROVAL: "telegramNotifications.waiting",
  DUE: "telegramNotifications.due",
  CLAIMED: "telegramNotifications.claimed",
  SUCCEEDED: "telegramNotifications.succeeded",
  FAILED: "telegramNotifications.deliveryFailed",
  CANCELLED: "telegramNotifications.cancelled",
  UNKNOWN_OUTCOME: "telegramNotifications.unknown",
} as const;
</script>

<template>
  <section
    class="telegram-notifications"
    :aria-labelledby="heading"
    :aria-busy="busy"
  >
    <h3 :id="heading">{{ t("telegramNotifications.title") }}</h3>
    <ProblemNotice v-if="problem" :problem="problem" compact />
    <p v-if="busy && !ready" role="status">
      {{ t("telegramNotifications.loading") }}
    </p>
    <p v-if="refreshRequired" role="alert">
      {{ t("telegramNotifications.refreshRequired") }}
    </p>
    <p v-if="stale" role="alert">{{ t("telegramNotifications.stale") }}</p>
    <p v-if="saved" role="status">{{ t("telegramNotifications.saved") }}</p>
    <template v-if="ready">
      <div v-if="subscription" class="telegram-notifications__status">
        <strong>{{
          t(telegramSubscriptionStateMessages[subscription.state])
        }}</strong>
        <p>
          {{
            t("telegramNotifications.target", {
              bot: subscription.botId,
              chat: subscription.chatDisplay,
              topic: subscription.topicDisplay,
            })
          }}
        </p>
        <p v-if="subscription.expiresAt">
          {{
            t("telegramNotifications.expiryOnly", {
              expiry: date(subscription.expiresAt),
            })
          }}
        </p>
        <p v-if="subscription.maxEffects !== undefined">
          {{
            t("telegramNotifications.usage", {
              used: subscription.usedEffects,
              max: subscription.maxEffects,
            })
          }}
        </p>
        <p
          v-if="
            !subscription.expiresAt && subscription.maxEffects === undefined
          "
        >
          {{ t("telegramNotifications.unlimited") }}
        </p>
      </div>
      <PersonalTelegramDestination
        v-if="audience === 'PERSONAL' && canManage"
        :key="projectRef"
        :project-ref="projectRef"
        :active="active"
        @connection="updatePersonalConnection"
        @changed="reconcile()"
        @saving="savingDestination = $event"
      />
      <p v-if="!canManage">
        {{
          t(
            audience === "PERSONAL"
              ? "telegramNotifications.personalReadonly"
              : "telegramNotifications.readonly",
          )
        }}
      </p>
      <form v-else @submit.prevent="save(true)">
        <fieldset
          class="telegram-notifications__fields"
          :disabled="!mayWrite || savingDestination"
        >
          <div class="field telegram-notifications__connection">
            <span>{{
              t(
                audience === "PERSONAL"
                  ? "telegramNotifications.destination"
                  : "telegramNotifications.connection",
              )
            }}</span>
            <AsyncEntityPicker
              :model-value="connectionRef"
              :selected="selectedConnection"
              :load-page="loadConnectionOptions"
              :context-key="`${projectRef}:${audience}`"
              :trigger-label="
                t(
                  audience === 'PERSONAL'
                    ? 'telegramNotifications.destination'
                    : 'telegramNotifications.connection',
                )
              "
              :placeholder="t('telegramNotifications.choose')"
              :search-placeholder="t('integrationsRedesign.searchConnections')"
              :clearable="false"
              :disabled="!active || !mayWrite"
              @select="
                chooseConnection({ ref: $event.ref, name: $event.title })
              "
            />
            <p
              v-if="
                !connections.length && !connectionPage && !personalConnection
              "
              class="muted"
            >
              {{
                t(
                  audience === "PERSONAL"
                    ? "telegramNotifications.noPersonalChoice"
                    : "telegramNotifications.noConnections",
                )
              }}
            </p>
            <RouterLink
              v-if="audience === 'PROJECT'"
              to="/integrations?section=catalog"
              >{{ t("telegramNotifications.setup") }}</RouterLink
            >
          </div>
          <fieldset class="telegram-notifications__events">
            <legend>{{ t("telegramNotifications.events") }}</legend>
            <label
              ><input v-model="events" type="checkbox" value="FINISHED" />{{
                t("telegramNotifications.finished")
              }}</label
            >
            <label
              ><input v-model="events" type="checkbox" value="FAILED" />{{
                t("telegramNotifications.failed")
              }}</label
            >
            <label
              ><input v-model="events" type="checkbox" value="HUMAN_GATE" />{{
                t("telegramNotifications.humanGate")
              }}</label
            >
          </fieldset>
          <fieldset>
            <legend>{{ t("telegramNotifications.limits") }}</legend>
            <div class="telegram-notifications__limits">
              <label class="field"
                >{{ t("telegramNotifications.duration")
                }}<input
                  v-model.number="hours"
                  type="number"
                  :placeholder="t('telegramNotifications.noDuration')"
                  min="1"
                  max="168"
                  step="1"
              /></label>
              <label class="field"
                >{{ t("telegramNotifications.limit")
                }}<input
                  v-model.number="maxEffects"
                  type="number"
                  :placeholder="t('telegramNotifications.noLimit')"
                  min="1"
                  max="10000"
                  step="1"
              /></label>
            </div>
          </fieldset>
          <div class="telegram-notifications__actions">
            <button
              class="button button--primary"
              type="submit"
              :disabled="!mayWrite || !valid"
            >
              {{
                t(
                  subscription
                    ? "telegramNotifications.replace"
                    : "telegramNotifications.enable",
                )
              }}
            </button>
            <button
              v-if="subscription?.enabled"
              class="button"
              type="button"
              :disabled="!mayWrite"
              @click="save(false)"
            >
              {{ t("telegramNotifications.disable") }}
            </button>
          </div>
        </fieldset>
      </form>
      <details class="telegram-notifications__history" @toggle="toggleHistory">
        <summary>{{ t("telegramNotifications.history") }}</summary>
        <p v-if="deliveries.length === 0">
          {{ t("telegramNotifications.empty") }}
        </p>
        <ul v-else>
          <li v-for="delivery in deliveries" :key="delivery.ref">
            <strong>{{ t(deliveryState[delivery.state]) }}</strong>
            <span
              >{{ date(delivery.createdAt) }} ·
              {{
                t("telegramNotifications.attempt", {
                  attempt: delivery.attempt,
                })
              }}</span
            >
            <RouterLink
              :to="`/projects/${projectRef}/runs/${delivery.runRef}`"
              >{{ t("telegramNotifications.run") }}</RouterLink
            >
            <p v-if="delivery.state === 'UNKNOWN_OUTCOME'">
              {{ t("telegramNotifications.unknownHelp") }}
            </p>
          </li>
        </ul>
        <ScrollLoader
          v-if="active && historyOpen"
          :cursor="deliveryPage"
          :context-key="JSON.stringify([projectRef, audience])"
          :busy="busy"
          :failed="deliveryFailure"
          @load="more('deliveries')"
        />
      </details>
    </template>
    <button
      v-if="problem || refreshRequired || stale"
      class="button"
      type="button"
      :disabled="busy"
      @click="refresh()"
    >
      {{ t("telegramNotifications.refresh") }}
    </button>
  </section>
</template>

<style scoped>
.telegram-notifications {
  display: grid;
  gap: 12px;
  min-width: 0;
  padding-top: 16px;
  border-top: 1px solid var(--border);
}
.telegram-notifications__fields {
  display: grid;
  gap: 16px;
}
.telegram-notifications > .button {
  justify-self: start;
}
.telegram-notifications h3,
.telegram-notifications p {
  margin: 0;
}
.telegram-notifications fieldset {
  min-width: 0;
  margin: 0;
  padding: 0;
  border: 0;
}
.telegram-notifications legend {
  padding: 0;
  margin-bottom: 6px;
  font-weight: 600;
}
.telegram-notifications__connection :deep(.async-picker) {
  width: 100%;
}
.telegram-notifications__connection a {
  justify-self: start;
}
.telegram-notifications__events label {
  display: flex;
  align-items: center;
  gap: 8px;
  padding-block: 4px;
}
.telegram-notifications__limits,
.telegram-notifications__actions {
  display: flex;
  flex-wrap: wrap;
  gap: 12px;
}
.telegram-notifications__limits .field {
  flex: 1 1 180px;
  min-width: 0;
}
.telegram-notifications__status {
  display: grid;
  gap: 4px;
  color: var(--muted);
}
.telegram-notifications__history summary {
  width: fit-content;
  cursor: pointer;
  font-weight: 600;
}
.telegram-notifications__history p,
.telegram-notifications__history ul {
  margin-block: 8px;
}
.telegram-notifications__history li {
  margin-block: 6px;
}
.telegram-notifications__history li span {
  margin-inline: 8px;
}
</style>
