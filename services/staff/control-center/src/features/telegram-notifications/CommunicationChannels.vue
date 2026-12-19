<script setup lang="ts">
import ScrollLoader from "@/shared/ui/ScrollLoader.vue";
import { Plus, Send, Settings2 } from "@lucide/vue";
import { computed, onScopeDispose, ref, shallowRef } from "vue";
import { useI18n } from "vue-i18n";
import type {
  MattermostSubscription,
  Project,
  TelegramSubscription,
} from "@/shared/api/generated/openapi/types.gen";
import { ownerInvalidationSignal } from "@/shared/api/owner-lifetime";
import { asProblem, type AppProblem } from "@/shared/api/problem";
import { usePlatformStore } from "@/features/platform/store";
import { loadProject, searchProjects } from "@/features/projects/api";
import ProjectPicker from "@/features/projects/ProjectPicker.vue";
import ModalDialog from "@/shared/ui/ModalDialog.vue";
import ProblemNotice from "@/shared/ui/ProblemNotice.vue";
import StatusBadge from "@/shared/ui/StatusBadge.vue";
import { readSubscription } from "./api";
import { telegramSubscriptionStateMessages } from "./messages";
import type { NotificationAudience } from "./model";
import TelegramNotifications from "./TelegramNotifications.vue";
import MattermostNotifications from "./MattermostNotifications.vue";
import { readMattermostSubscription } from "./mattermost-api";

const props = defineProps<{ initialProjectRef?: string }>();
const { t } = useI18n();
const platform = usePlatformStore();
const owner = ownerInvalidationSignal();
const audiences = ["PROJECT", "PERSONAL"] as const;
const providers = ["TELEGRAM", "MATTERMOST"] as const;
type NotificationProvider = (typeof providers)[number];
type Channel = { project: Project; audience: NotificationAudience } & (
  | { provider: "TELEGRAM"; subscription: TelegramSubscription }
  | { provider: "MATTERMOST"; subscription: MattermostSubscription }
);
const rows = shallowRef<Channel[]>([]);
const loading = ref(false);
const listProblem = ref<AppProblem>();
const nextPage = ref<string>();
const listGeneration = ref(0);
const pageTokens = new Set<string>();
const dialog = ref(false);
const editing = ref(false);
const saving = ref(false);
const projectLoading = ref(false);
const projectProblem = ref<AppProblem>();
const project = shallowRef<Project>();
const audience = ref<NotificationAudience>("PROJECT");
const provider = ref<NotificationProvider>("TELEGRAM");
const editorAudiences = computed(() =>
  !editing.value && project.value?.nextActions.includes("EDIT")
    ? audiences
    : [audience.value],
);
let listRequest: AbortController | undefined;
let projectRequest: AbortController | undefined;

function stop() {
  listRequest?.abort();
  projectRequest?.abort();
  rows.value = [];
  project.value = undefined;
  dialog.value = false;
}
owner.addEventListener("abort", stop, { once: true });
onScopeDispose(() => {
  owner.removeEventListener("abort", stop);
  stop();
});

function audienceLabel(value: NotificationAudience) {
  return t(
    value === "PERSONAL"
      ? "telegramNotifications.personalAudience"
      : "telegramNotifications.projectAudience",
  );
}

async function loadChannel(
  project: Project,
  audience: NotificationAudience,
  signal: AbortSignal,
  provider: NotificationProvider,
): Promise<Channel | undefined> {
  try {
    if (provider === "MATTERMOST") {
      const { subscription } = await readMattermostSubscription(
        project.ref,
        signal,
        audience,
      );
      return subscription
        ? { project, audience, provider, subscription }
        : undefined;
    }
    const { subscription } = await readSubscription(
      project.ref,
      signal,
      audience,
    );
    if (subscription) return { project, audience, provider, subscription };
  } catch (error) {
    const problem = asProblem(error);
    if (problem.kind !== "forbidden" && problem.kind !== "not-found")
      throw error;
  }
}

async function refresh(append = false) {
  if (owner.aborted) return;
  const cursor = append ? nextPage.value : undefined;
  if (append && (!cursor || loading.value)) return;
  listRequest?.abort();
  const request = new AbortController();
  listRequest = request;
  const signal = AbortSignal.any([owner, request.signal]);
  loading.value = true;
  listProblem.value = undefined;
  try {
    const page = await searchProjects("", cursor, signal, 6);
    if (
      cursor &&
      page.nextPageToken &&
      (page.nextPageToken === cursor || pageTokens.has(page.nextPageToken))
    )
      throw new Error("Project cursor did not advance");
    const channels = await Promise.all(
      page.items
        .filter((project) => project.lifecycle === "ACTIVE")
        .flatMap((project) =>
          audiences.flatMap((audience) =>
            providers.map((provider) =>
              loadChannel(project, audience, signal, provider),
            ),
          ),
        ),
    );
    if (signal.aborted) return;
    const result = channels.filter((channel): channel is Channel => !!channel);
    const distinct = new Map(
      (append ? rows.value : []).map((row) => [row.subscription.ref, row]),
    );
    for (const row of result) distinct.set(row.subscription.ref, row);
    rows.value = [...distinct.values()];
    if (cursor) pageTokens.add(cursor);
    else pageTokens.clear();
    nextPage.value = page.nextPageToken || undefined;
  } catch (error) {
    if (!signal.aborted) listProblem.value = asProblem(error);
  } finally {
    if (!signal.aborted) loading.value = false;
  }
}

async function selectProject(ref: string) {
  projectRequest?.abort();
  project.value = undefined;
  projectProblem.value = undefined;
  projectLoading.value = false;
  if (!ref || owner.aborted) return;
  const request = new AbortController();
  projectRequest = request;
  const signal = AbortSignal.any([owner, request.signal]);
  projectLoading.value = true;
  try {
    const result = platform.projects[ref] ?? (await loadProject(ref, signal));
    if (result.ref !== ref || result.lifecycle !== "ACTIVE")
      throw new Error("Notification project is unavailable");
    if (!signal.aborted) {
      project.value = result;
      if (!result.nextActions.includes("EDIT")) audience.value = "PERSONAL";
    }
  } catch (error) {
    if (!signal.aborted) projectProblem.value = asProblem(error);
  } finally {
    if (!signal.aborted) projectLoading.value = false;
  }
}

function open(channel?: Channel) {
  projectProblem.value = undefined;
  editing.value = !!channel;
  project.value = channel?.project;
  audience.value = channel?.audience ?? "PROJECT";
  provider.value = channel?.provider ?? "TELEGRAM";
  dialog.value = true;
  if (!channel && props.initialProjectRef)
    void selectProject(props.initialProjectRef);
}

function close() {
  if (saving.value) return;
  projectRequest?.abort();
  projectLoading.value = false;
  project.value = undefined;
  dialog.value = false;
}

function applied(
  scope: NotificationAudience,
  subscription: TelegramSubscription,
) {
  const current = project.value;
  if (!current || current.ref !== subscription.projectRef) return;
  listRequest?.abort();
  listGeneration.value++;
  loading.value = false;
  rows.value = [
    ...rows.value.filter((row) => row.subscription.ref !== subscription.ref),
    { project: current, audience: scope, provider: "TELEGRAM", subscription },
  ];
  saving.value = false;
  close();
}

function applyMattermost(subscription: MattermostSubscription) {
  const current = project.value;
  if (!current || current.ref !== subscription.projectRef) return;
  listRequest?.abort();
  listGeneration.value++;
  loading.value = false;
  rows.value = [
    ...rows.value.filter((row) => row.subscription.ref !== subscription.ref),
    {
      project: current,
      audience: audience.value,
      provider: "MATTERMOST",
      subscription,
    },
  ];
}

void refresh();
</script>

<template>
  <section
    class="channels"
    :aria-label="t('telegramNotifications.channels')"
    :aria-busy="loading"
  >
    <header class="channels__header">
      <h2>{{ t("telegramNotifications.channels") }}</h2>
      <button
        class="button button--primary"
        type="button"
        aria-haspopup="dialog"
        @click="open()"
      >
        <Plus :size="16" aria-hidden="true" />{{
          t("telegramNotifications.addChannel")
        }}
      </button>
    </header>
    <ProblemNotice v-if="listProblem" :problem="listProblem" />
    <p v-if="loading && !rows.length" role="status">
      {{ t("common.loading") }}
    </p>
    <div v-else-if="!rows.length && !listProblem" class="channels__empty">
      {{ t("telegramNotifications.noChannels") }}
    </div>
    <div v-if="rows.length" class="channels__table">
      <table>
        <thead>
          <tr>
            <th scope="col">{{ t("telegramNotifications.type") }}</th>
            <th scope="col">{{ t("app.project") }}</th>
            <th scope="col">{{ t("telegramNotifications.audience") }}</th>
            <th scope="col">{{ t("telegramNotifications.condition") }}</th>
            <th scope="col">{{ t("common.actions") }}</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="row in rows" :key="row.subscription.ref">
            <td>
              <span class="channels__provider"
                ><Send :size="16" aria-hidden="true" />{{
                  row.provider === "MATTERMOST" ? "Mattermost" : "Telegram"
                }}</span
              ><small v-if="row.provider === 'TELEGRAM'">{{
                t("telegramNotifications.target", {
                  bot: row.subscription.botId,
                  chat: row.subscription.chatDisplay,
                  topic: row.subscription.topicDisplay,
                })
              }}</small>
            </td>
            <td>{{ row.project.name }}</td>
            <td>{{ audienceLabel(row.audience) }}</td>
            <td>
              <StatusBadge
                :state="row.subscription.state"
                :label="
                  row.provider === 'TELEGRAM'
                    ? t(
                        telegramSubscriptionStateMessages[
                          row.subscription.state
                        ],
                      )
                    : t(
                        `telegramNotifications.mattermost.state.${row.subscription.state}`,
                      )
                "
              />
            </td>
            <td>
              <button
                class="icon-button"
                type="button"
                aria-haspopup="dialog"
                :aria-label="t('telegramNotifications.editChannel')"
                :title="t('telegramNotifications.editChannel')"
                @click="open(row)"
              >
                <Settings2 :size="17" aria-hidden="true" />
              </button>
            </td>
          </tr>
        </tbody>
      </table>
    </div>
    <div v-if="nextPage || listProblem" class="channels__footer">
      <button
        v-if="listProblem && !nextPage"
        class="button"
        type="button"
        :disabled="loading"
        @click="refresh()"
      >
        {{ t("telegramNotifications.retryChannels") }}
      </button>
      <ScrollLoader
        v-else
        :cursor="nextPage"
        :context-key="String(listGeneration)"
        :busy="loading"
        :failed="!!listProblem"
        @load="refresh(true)"
      />
    </div>

    <ModalDialog
      v-if="dialog"
      :title="
        t(
          editing
            ? 'telegramNotifications.editChannel'
            : 'telegramNotifications.addChannel',
        )
      "
      :busy="saving"
      @close="close"
    >
      <div class="channels__editor">
        <ProblemNotice v-if="projectProblem" :problem="projectProblem" />
        <div class="field">
          <span>{{ t("app.project") }}</span>
          <strong v-if="editing">{{ project?.name }}</strong>
          <ProjectPicker
            v-else
            :project="project"
            :placeholder="t('integrationsRedesign.communicationProject')"
            :include-all="false"
            :clearable="false"
            :disabled="saving || projectLoading"
            @select="selectProject"
          />
        </div>
        <p v-if="projectLoading" role="status">{{ t("common.loading") }}</p>
        <template v-if="project">
          <fieldset v-if="!editing" class="channels__scope" :disabled="saving">
            <legend>{{ t("telegramNotifications.type") }}</legend>
            <label v-for="choice in providers" :key="choice">
              <input
                v-model="provider"
                type="radio"
                name="channel-provider"
                :value="choice"
              />
              {{ choice === "MATTERMOST" ? "Mattermost" : "Telegram" }}
            </label>
          </fieldset>
          <p v-if="editing" class="muted">{{ audienceLabel(audience) }}</p>
          <fieldset v-else class="channels__scope" :disabled="saving">
            <legend>{{ t("telegramNotifications.audience") }}</legend>
            <label v-for="choice in audiences" :key="choice">
              <input
                v-model="audience"
                type="radio"
                name="channel-audience"
                :value="choice"
                :disabled="
                  choice === 'PROJECT' && !project.nextActions.includes('EDIT')
                "
              />
              {{ audienceLabel(choice) }}
            </label>
          </fieldset>
          <div v-if="provider === 'TELEGRAM'" class="channels__settings">
            <TelegramNotifications
              v-for="scope in editorAudiences"
              :key="`${project.ref}:${scope}`"
              :project-ref="project.ref"
              :audience="scope"
              :active="scope === audience"
              class="channels__settings-pane"
              :class="{ 'channels__settings-pane--hidden': scope !== audience }"
              :inert="scope !== audience"
              @saving="saving = $event"
              @saved="applied(scope, $event)"
            />
          </div>
          <MattermostNotifications
            v-else
            :project-ref="project.ref"
            :audience="audience"
            @saving="saving = $event"
            @changed="applyMattermost"
          />
        </template>
      </div>
      <template #actions>
        <button class="button" type="button" :disabled="saving" @click="close">
          {{ t("common.cancel") }}
        </button>
      </template>
    </ModalDialog>
  </section>
</template>

<style scoped>
.channels,
.channels__editor {
  display: grid;
  gap: 16px;
  min-width: 0;
}
.channels h2,
.channels__editor p {
  margin: 0;
}
.channels__header,
.channels__footer {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
}
.channels__empty,
.channels__table {
  border: 1px solid var(--border);
  border-radius: 8px;
  background: var(--surface);
}
.channels__empty {
  padding: 28px;
  text-align: center;
  color: var(--muted);
}
.channels__table {
  overflow: auto;
}
.channels__table table {
  width: 100%;
  border-collapse: collapse;
}
.channels__table th,
.channels__table td {
  padding: 10px 12px;
  text-align: left;
  overflow-wrap: anywhere;
}
.channels__table td {
  border-top: 1px solid var(--border);
}
.channels__table small {
  display: block;
  margin-top: 4px;
  color: var(--muted);
}
.channels__table th:last-child,
.channels__table td:last-child {
  text-align: right;
}
.channels__provider,
.channels__scope label {
  display: inline-flex;
  gap: 8px;
  align-items: center;
}
.channels__provider svg {
  color: var(--accent-strong);
  flex-shrink: 0;
}
.channels__scope {
  display: flex;
  flex-wrap: wrap;
  gap: 8px 18px;
  min-width: 0;
  margin: 0;
  padding: 0;
  border: 0;
}
.channels__scope legend {
  padding: 0;
  margin-bottom: 6px;
  font-weight: 600;
}
.channels__editor :deep(.async-picker) {
  width: 100%;
}
.channels__settings {
  display: grid;
  min-width: 0;
}
.channels__settings-pane {
  grid-area: 1 / 1;
  align-self: start;
}
.channels__settings-pane--hidden {
  visibility: hidden;
}
</style>
