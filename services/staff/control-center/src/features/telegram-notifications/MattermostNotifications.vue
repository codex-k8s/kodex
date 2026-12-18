<script setup lang="ts">
import ScrollLoader from "@/shared/ui/ScrollLoader.vue";
import { computed, onScopeDispose, ref, watch } from "vue";
import { useI18n } from "vue-i18n";
import { ownerInvalidationSignal } from "@/shared/api/owner-lifetime";
import { asProblem, type AppProblem } from "@/shared/api/problem";
import type {
  InteractionDeliveryView,
  MattermostSubscription,
  MattermostSubscriptionInput,
} from "@/shared/api/generated/openapi/types.gen";
import { runPath } from "@/shared/routes";
import AsyncEntityPicker from "@/shared/ui/AsyncEntityPicker.vue";
import ProblemNotice from "@/shared/ui/ProblemNotice.vue";
import StatusBadge from "@/shared/ui/StatusBadge.vue";
import {
  readMattermostNotificationConnections,
  readMattermostNotificationDeliveries,
  readMattermostSubscription,
  saveMattermostSubscription,
} from "./mattermost-api";
import type { NotificationAudience, NotificationEvent } from "./model";

const props = defineProps<{
  projectRef: string;
  audience: NotificationAudience;
}>();
const emit = defineEmits<{
  saving: [boolean];
  changed: [MattermostSubscription];
}>();
const { t } = useI18n();
const owner = ownerInvalidationSignal();
const subscription = ref<MattermostSubscription>();
const canManage = ref(false);
const busy = ref(false);
const ready = ref(false);
const problem = ref<AppProblem>();
const connection = ref("");
const selectedConnection = ref<{ ref: string; title: string }>();
const recipient = ref("");
const availableEvents = ["FINISHED", "FAILED", "HUMAN_GATE"] as const;
const events = ref<NotificationEvent[]>([...availableEvents]);
const items = ref<InteractionDeliveryView[]>([]);
const nextPage = ref<string>();
const fetching = ref(false);
const pageError = ref(false);
const pageCursors = new Set<string>();
const scope = computed(() =>
  JSON.stringify([props.projectRef, props.audience]),
);
const hasRecipient = computed(
  () =>
    props.audience !== "PERSONAL" ||
    /^[a-z0-9]{26}$/u.test(recipient.value.trim()),
);
let request: AbortController | undefined;
let timer: ReturnType<typeof setTimeout> | undefined;

function stop() {
  request?.abort();
  clearTimeout(timer);
}
onScopeDispose(stop);

async function refresh(loadForm = false, more = false) {
  if (more && (!nextPage.value || busy.value || fetching.value)) return;
  stop();
  if (owner.aborted) return;
  fetching.value = true;
  const started = scope.value;
  const controller = new AbortController();
  request = controller;
  const signal = AbortSignal.any([owner, controller.signal]);
  const current = () => !signal.aborted && scope.value === started;
  const token = more ? nextPage.value : undefined;
  try {
    const [value, history] = await Promise.all([
      readMattermostSubscription(props.projectRef, signal, props.audience),
      readMattermostNotificationDeliveries(
        props.projectRef,
        signal,
        props.audience,
        token,
      ),
    ]);
    if (!current()) return;
    if (
      more &&
      history.nextPageToken &&
      (history.nextPageToken === token ||
        pageCursors.has(history.nextPageToken))
    )
      throw new Error("Mattermost delivery cursor did not advance");
    const previous = subscription.value;
    subscription.value = value.subscription;
    if (
      !loadForm &&
      value.subscription &&
      (previous?.version !== value.subscription.version ||
        previous.state !== value.subscription.state)
    )
      emit("changed", value.subscription);
    const sameScope =
      !loadForm &&
      previous?.ref === value.subscription?.ref &&
      canManage.value === value.canManage;
    canManage.value = value.canManage;
    if (!sameScope && token) {
      items.value = [];
      nextPage.value = undefined;
      pageCursors.clear();
      void refresh(true);
      return;
    }
    if (token) {
      pageCursors.add(token);
      items.value = [
        ...new Map(
          [...items.value, ...history.items].map((item) => [item.ref, item]),
        ).values(),
      ];
      nextPage.value = history.nextPageToken;
    } else if (sameScope && pageCursors.size) {
      const merged = new Map(history.items.map((item) => [item.ref, item]));
      for (const row of items.value)
        if (!merged.has(row.ref)) merged.set(row.ref, row);
      items.value = [...merged.values()];
    } else {
      pageCursors.clear();
      items.value = history.items;
      nextPage.value = history.nextPageToken;
    }
    pageError.value = false;
    if (loadForm) {
      connection.value = value.subscription?.connectionRef ?? "";
      selectedConnection.value = undefined;
      events.value = value.subscription
        ? [...value.subscription.eventTypes]
        : [...availableEvents];
    }
    problem.value = undefined;
    ready.value = true;
    if (value.subscription?.state === "CHECKING")
      timer = setTimeout(() => void refresh(), 2500);
  } catch (error) {
    if (current()) {
      problem.value = asProblem(error);
      pageError.value = more;
      if (
        ["forbidden", "unauthorized", "not-found"].includes(problem.value.kind)
      ) {
        items.value = [];
        nextPage.value = undefined;
        pageError.value = false;
      }
      ready.value = false;
    }
  } finally {
    if (current()) fetching.value = false;
  }
}

watch(
  scope,
  () => {
    ready.value = false;
    busy.value = false;
    pageError.value = false;
    subscription.value = undefined;
    pageCursors.clear();
    items.value = [];
    nextPage.value = undefined;
    recipient.value = "";
    void refresh(true);
  },
  { immediate: true },
);

async function change(action: MattermostSubscriptionInput["action"]) {
  if (!ready.value || !canManage.value || busy.value || fetching.value) return;
  if (
    action === "SAVE" &&
    (!connection.value || !hasRecipient.value || !events.value.length)
  )
    return;
  if (action !== "SAVE" && !subscription.value) return;
  stop();
  if (owner.aborted) return;
  fetching.value = true;
  const started = scope.value;
  const controller = new AbortController();
  request = controller;
  const signal = AbortSignal.any([owner, controller.signal]);
  const current = () => !signal.aborted && scope.value === started;
  busy.value = true;
  emit("saving", true);
  problem.value = undefined;
  let saved = false;
  try {
    const result = await saveMattermostSubscription(
      props.projectRef,
      signal,
      props.audience,
      action === "SAVE"
        ? {
            action,
            connectionRef: connection.value,
            eventTypes: events.value,
            ...(props.audience === "PERSONAL" && {
              recipientUserId: recipient.value.trim(),
            }),
          }
        : { action },
      subscription.value?.version,
    );
    if (!current()) return;
    subscription.value = result;
    recipient.value = "";
    emit("changed", result);
    saved = true;
  } catch (error) {
    if (current()) {
      problem.value = asProblem(error);
      ready.value = false;
    }
  } finally {
    if (current()) {
      busy.value = false;
      fetching.value = false;
      emit("saving", false);
      if (saved) void refresh();
    }
  }
}

const loadConnections = (
  query: string,
  pageToken: string | undefined,
  signal: AbortSignal,
) => readMattermostNotificationConnections(pageToken, signal, query);
</script>

<template>
  <section class="mattermost-notifications">
    <h3>{{ t("telegramNotifications.mattermost.title") }}</h3>
    <p v-if="!ready && !problem" role="status">{{ t("common.loading") }}</p>
    <ProblemNotice
      v-if="problem"
      :problem="problem"
      :on-retry="pageError ? undefined : () => refresh(true)"
    />
    <StatusBadge
      v-if="subscription"
      :state="subscription.state"
      :label="t(`telegramNotifications.mattermost.state.${subscription.state}`)"
    />
    <form v-if="canManage" @submit.prevent="change('SAVE')">
      <fieldset :disabled="!ready || busy || fetching">
        <AsyncEntityPicker
          :model-value="connection"
          :selected="selectedConnection"
          :load-page="loadConnections"
          :context-key="scope"
          :trigger-label="t('telegramNotifications.connection')"
          :placeholder="t('telegramNotifications.mattermost.connection')"
          :search-placeholder="t('integrationsRedesign.searchConnections')"
          :clearable="false"
          @select="
            (item) => {
              connection = item.ref;
              selectedConnection = item;
            }
          "
        />
        <RouterLink class="button button--ghost" :to="{ name: 'integrations' }">
          {{ t("telegramNotifications.mattermost.setup") }}
        </RouterLink>
        <label v-if="audience === 'PERSONAL'" class="field">
          <span>{{ t("telegramNotifications.mattermost.user") }}</span>
          <input v-model="recipient" maxlength="26" autocomplete="off" />
          <small>{{ t("telegramNotifications.mattermost.userHelp") }}</small>
        </label>
        <fieldset>
          <legend>{{ t("telegramNotifications.events") }}</legend>
          <label v-for="event in availableEvents" :key="event">
            <input v-model="events" type="checkbox" :value="event" />
            {{ t(`telegramNotifications.mattermost.event.${event}`) }}
          </label>
        </fieldset>
        <div class="mattermost-notifications__actions">
          <button
            type="submit"
            class="button button--primary"
            :disabled="!connection || !hasRecipient || !events.length"
          >
            {{ t("common.save") }}
          </button>
          <button
            v-if="subscription?.enabled"
            type="button"
            class="button"
            :disabled="subscription.state === 'CHECKING'"
            @click="change('TEST')"
          >
            {{ t("telegramNotifications.mattermost.test") }}
          </button>
          <button
            v-if="subscription?.enabled"
            type="button"
            class="button"
            @click="change('DISABLE')"
          >
            {{ t("common.disable") }}
          </button>
        </div>
      </fieldset>
    </form>
    <h4>{{ t("telegramNotifications.history") }}</h4>
    <p v-if="ready && !items.length">{{ t("telegramNotifications.empty") }}</p>
    <ul class="mattermost-notifications__history">
      <li v-for="item in items" :key="item.ref">
        <time :datetime="item.createdAt">{{
          new Date(item.createdAt).toLocaleString()
        }}</time>
        <span>{{
          t(`telegramNotifications.mattermost.event.${item.eventType}`)
        }}</span>
        <StatusBadge :state="item.state" />
        <RouterLink v-if="item.runRef" :to="runPath(item.runRef, projectRef)">
          {{ t("telegramNotifications.run") }}
        </RouterLink>
      </li>
    </ul>
    <ScrollLoader
      :cursor="nextPage"
      :context-key="scope"
      :busy="busy || fetching"
      :failed="pageError"
      @load="refresh(false, true)"
    />
  </section>
</template>

<style scoped>
.mattermost-notifications,
.mattermost-notifications fieldset {
  display: grid;
  gap: 8px;
  min-width: 0;
}
.mattermost-notifications fieldset {
  border: 0;
  padding: 0;
  margin: 0;
}
.mattermost-notifications h3,
.mattermost-notifications h4 {
  margin: 0;
}
.mattermost-notifications__actions,
.mattermost-notifications__history li {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  align-items: center;
}
</style>
