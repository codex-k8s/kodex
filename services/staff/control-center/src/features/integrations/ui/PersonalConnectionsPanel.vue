<script setup lang="ts">
import { usePersonalConnectionDisplay } from "../personal-connection-display";
import ScrollLoader from "@/shared/ui/ScrollLoader.vue";
import { computed, onBeforeUnmount, onMounted, ref, useId, watch } from "vue";
import { useI18n } from "vue-i18n";
import {
  KeyRound,
  Mail,
  PackageOpen,
  Plus,
  RefreshCw,
  Search,
} from "@lucide/vue";
import {
  personalConnectionAllows,
  usePersonalConnections,
} from "../personal-connections";
import { personalCredentialDelivery } from "../credential-delivery";
import SSHIdentitySetupPanel from "./SSHIdentitySetupPanel.vue";
import { personalSSHSetupContext } from "../ssh-identity-setup-context";
import GitHubRepositoryScopeSelector from "./GitHubRepositoryScopeSelector.vue";
import { usesMultilineSSHCredential } from "../credential-input";
import KubernetesResourceMaterialPanel from "./KubernetesResourceMaterialPanel.vue";
import KubernetesIdentitySetupPanel from "./KubernetesIdentitySetupPanel.vue";
import { isPersonalKubernetesSetup } from "../kubernetes-identity-setup-api";
import ProblemNotice from "@/shared/ui/ProblemNotice.vue";
import ModalDialog from "@/shared/ui/ModalDialog.vue";
import PersonalEmailConnectionsPanel from "./PersonalEmailConnectionsPanel.vue";
import { usePersonalEmailConnections } from "../personal-email-connections";
import type { IntegrationDefinition } from "@/shared/api/generated/openapi/types.gen";
import { githubSetupText } from "../github-setup-text";

const props = defineProps<{
  includeMail?: boolean;
  definitions?: Readonly<Record<string, IntegrationDefinition>>;
  setupConnectionRef?: string;
  embeddedModel?: ReturnType<typeof usePersonalConnections>;
  focusedConnectionRef?: string;
}>();
const { t, locale } = useI18n();
const setupText = computed(() => githubSetupText(locale.value));
const prefix = useId();
const model =
  props.embeddedModel ??
  usePersonalConnections(undefined, props.setupConnectionRef);
const mailbox =
  props.includeMail && !props.setupConnectionRef
    ? usePersonalEmailConnections()
    : undefined;
const addView = ref<"TYPE" | "EMAIL">();
const mailboxItems = computed(
  () =>
    mailbox?.items.value.filter(
      (item) => item.ownership.policy === "INITIATOR_REQUIRED",
    ) ?? [],
);
const mailboxProblem = computed(() => mailbox?.problem.value);
const mailboxLoading = computed(() => mailbox?.loading.value ?? false);
const mailboxBusy = computed(() => mailbox?.busy.value ?? false);
const pendingMailbox = computed(() => Boolean(mailbox?.pending.value));
const loadingAny = computed(() => loading.value || mailboxLoading.value);
const canLoadMore = computed(() =>
  Boolean(nextPageToken.value || mailbox?.nextPageToken.value),
);
const pageFailed = computed(() =>
  Boolean(
    (problem.value && nextPageToken.value) ||
    (mailboxProblem.value && mailbox?.nextPageToken.value),
  ),
);
const appliedQuery = ref("");
function loadAll(more = false): void {
  if (!more) appliedQuery.value = query.value.trim();
  if (mailbox && !more) mailbox.query.value = query.value;
  const retry = more && pageFailed.value;
  if (!retry || problem.value) void model.load(more);
  if (!retry || mailboxProblem.value) void mailbox?.load(more);
}
function suspend(): void {
  model.suspend();
  mailbox?.suspend();
}
const {
  items,
  unconfirmedChecks,
  setupConnection,
  query,
  nextPageToken,
  loading,
  busyRef,
  problem,
  requiresRefresh,
  credentialValue,
  editingRef,
  success,
  unavailable,
} = model;
const displayItems = usePersonalConnectionDisplay(() => items.value);
const entries = computed(() =>
  displayItems.value
    .filter(
      (connection) =>
        (!props.focusedConnectionRef ||
          connection.connectionRef === props.focusedConnectionRef) &&
        !mailboxItems.value.some(
          (item) => item.ownership.connectionRef === connection.connectionRef,
        ) &&
        (connection.policy === "INITIATOR_REQUIRED" ||
          Boolean(connection.credential)),
    )
    .map((connection) => ({
      connection,
      sshContext: personalSSHSetupContext(connection),
    })),
);
const setupCredential = computed(() =>
  props.setupConnectionRef
    ? entries.value[0]?.connection.credential
    : undefined,
);
const setupScopeConfirmed = ref(false);
const pendingScopeVersion = ref<number>();
watch(
  () => setupCredential.value?.bindingRef,
  () => {
    setupScopeConfirmed.value = false;
  },
);
const setupPhase = computed(() => {
  const credential = setupCredential.value;
  if (!credential?.credentialConfigured || credential.state === "REVOKED")
    return setupText.value.token;
  if (credential.state !== "READY") return setupText.value.test;
  if (
    pendingScopeVersion.value !== undefined &&
    credential.connectionVersion <= pendingScopeVersion.value
  )
    return setupText.value.test;
  if (setupScopeConfirmed.value || setupConnection.value)
    return setupText.value.ready;
  return setupText.value.repositories;
});
const pendingCheck = computed(() => {
  const credential = props.focusedConnectionRef
    ? entries.value[0]?.connection.credential
    : setupCredential.value;
  return credential?.state === "CHECKING" ? credential.bindingRef : undefined;
});
let setupPollAttempts = 0;
watch(
  [pendingCheck, loading, busyRef, requiresRefresh, problem],
  ([binding, isLoading, active, stale, failed], previous, onCleanup) => {
    if (!binding) {
      setupPollAttempts = 0;
      return;
    }
    if (previous[0] !== binding) setupPollAttempts = 0;
    if (isLoading || active || stale || failed || setupPollAttempts >= 35)
      return;
    // Первые результаты показываем быстро. Тот же бюджет в 35 чтений
    // покрывает и ожидание появления новой версии ключа в шлюзе.
    const interval = setupPollAttempts < 10 ? 1000 : 5000;
    const timer = setTimeout(() => {
      setupPollAttempts++;
      if (props.focusedConnectionRef)
        void model.refreshCheck(props.focusedConnectionRef);
      else void model.load();
    }, interval);
    onCleanup(() => clearTimeout(timer));
  },
  { immediate: true },
);
onMounted(() => {
  if (props.embeddedModel) return;
  window.addEventListener("pagehide", suspend);
  loadAll();
});
onBeforeUnmount(() => window.removeEventListener("pagehide", suspend));
</script>

<template>
  <section
    class="personal-connections"
    :aria-labelledby="embeddedModel ? undefined : `${prefix}-title`"
  >
    <header v-if="!embeddedModel" class="personal-heading">
      <div>
        <h2 :id="`${prefix}-title`">
          {{
            setupConnectionRef
              ? setupText.continue
              : t("personalConnections.title")
          }}
        </h2>
        <p v-if="!setupConnectionRef" class="muted">
          {{ t("personalConnections.description") }}
        </p>
      </div>
      <div class="personal-actions">
        <RouterLink
          v-if="setupConnectionRef"
          class="button"
          :to="{ path: '/integrations', query: { connections: 'mine' } }"
        >
          {{ setupText.allConnections }}
        </RouterLink>
        <button
          class="button"
          type="button"
          :disabled="!!busyRef || mailboxBusy || loadingAny || unavailable"
          @click="loadAll()"
        >
          <RefreshCw :size="16" aria-hidden="true" />{{
            t("personalConnections.refresh")
          }}
        </button>
        <button
          v-if="mailbox"
          class="button button--primary"
          type="button"
          @click="addView = pendingMailbox ? 'EMAIL' : 'TYPE'"
        >
          <Plus :size="16" aria-hidden="true" />{{
            t(
              pendingMailbox
                ? "personalConnections.resumeEmail"
                : "personalConnections.addConnection",
            )
          }}
        </button>
      </div>
    </header>
    <form
      v-if="!setupConnectionRef && !embeddedModel"
      class="personal-search"
      @submit.prevent="loadAll()"
    >
      <label :for="`${prefix}-search`">{{
        t("personalConnections.search")
      }}</label>
      <input
        :id="`${prefix}-search`"
        v-model="query"
        type="search"
        maxlength="200"
        :disabled="!!busyRef || mailboxBusy || unavailable"
      />
      <button
        class="button"
        type="submit"
        :disabled="!!busyRef || mailboxBusy || loadingAny || unavailable"
      >
        <Search :size="16" aria-hidden="true" />{{
          t("personalConnections.find")
        }}
      </button>
    </form>
    <ProblemNotice v-if="problem" :problem="problem" />
    <ProblemNotice
      v-if="mailboxProblem && addView !== 'EMAIL'"
      :problem="mailboxProblem"
    />
    <p v-if="requiresRefresh" role="alert">
      {{ t("personalConnections.refreshRequired") }}
    </p>
    <button
      v-if="requiresRefresh && embeddedModel"
      type="button"
      class="button"
      :disabled="loading || !!busyRef"
      @click="loadAll()"
    >
      {{ t("personalConnections.refresh") }}
    </button>
    <p v-if="success" role="status">
      {{ t(`personalConnections.success.${success}`) }}
    </p>
    <p v-if="loadingAny && !pendingCheck" role="status">
      {{ t("personalConnections.loading") }}
    </p>
    <p
      v-if="
        !loadingAny &&
        !problem &&
        !mailboxProblem &&
        !entries.length &&
        !mailboxItems.length
      "
    >
      {{ t("personalConnections.empty") }}
    </p>

    <article
      v-for="item in mailboxItems"
      :key="`mail:${item.ownership.connectionRef}`"
      class="card personal-connection"
    >
      <header class="personal-heading">
        <h3>{{ item.name }}</h3>
        <span>{{ t("personalConnections.mailType") }}</span>
      </header>
      <p>
        {{
          t(
            item.available
              ? "states.READY"
              : `personalEmail.states.${item.ownership.state}`,
          )
        }}
      </p>
      <p
        v-if="!item.available && item.ownership.state !== 'REVOKED'"
        class="muted"
      >
        {{
          t(
            item.ownership.ownerEligible ||
              item.ownership.state === "UNCONFIGURED"
              ? "personalConnections.mailSetupNeeded"
              : "personalEmail.ownerUnavailable",
          )
        }}
      </p>
      <RouterLink
        class="button"
        :to="{
          name: 'integrations',
          query: {
            connections: 'mine',
            connectionRef: item.ownership.connectionRef,
          },
        }"
        >{{ t("personalEmail.open") }}</RouterLink
      >
    </article>
    <article
      v-for="{ connection, sshContext } in entries"
      :key="connection.connectionRef"
      :class="{ 'card personal-connection': !embeddedModel }"
      :data-connection-ref="connection.connectionRef"
    >
      <header v-if="!embeddedModel" class="personal-heading">
        <h3>{{ connection.name }}</h3>
        <span>{{
          props.definitions?.[connection.definitionKey]?.name ??
          connection.definitionKey
        }}</span>
      </header>
      <p
        v-if="
          unconfirmedChecks.has(connection.connectionRef) &&
          personalConnectionAllows(connection, 'TEST')
        "
        role="alert"
        class="field-error"
      >
        {{ t("personalConnections.checkUnconfirmed") }}
      </p>
      <p
        v-else-if="
          setupConnectionRef ||
          connection.policy === 'INITIATOR_REQUIRED' ||
          connection.credential
        "
      >
        {{
          setupConnectionRef
            ? setupPhase
            : t(
                `personalConnections.states.${connection.credential?.state ?? "NOT_CONFIGURED"}`,
              )
        }}
      </p>
      <p
        v-if="setupConnectionRef && connection.credential?.state === 'INVALID'"
        class="muted"
      >
        {{ setupText.credentialError }}
      </p>
      <p v-if="!connection.available || !connection.enabled" class="muted">
        {{ t("personalConnections.unavailable") }}
      </p>
      <p
        v-if="!personalCredentialDelivery(connection)"
        class="muted"
        role="status"
      >
        {{ t("personalConnections.metadataUnknown") }}
      </p>
      <p
        v-else-if="
          personalCredentialDelivery(connection)?.kind === 'BROKER_IDENTITY'
        "
        class="muted"
      >
        {{ t("personalConnections.brokerManaged") }}
      </p>
      <template v-if="connection.credential">
        <p v-if="connection.credential.expiresAt">
          {{
            t(
              sshContext
                ? "personalConnections.sshExpiry"
                : "personalConnections.expiry",
              {
                value: new Date(connection.credential.expiresAt).toLocaleString(
                  locale,
                  {
                    year: "numeric",
                    month: "2-digit",
                    day: "2-digit",
                    hour: "2-digit",
                    minute: "2-digit",
                    second: "2-digit",
                    timeZoneName: "short",
                  },
                ),
              },
            )
          }}
        </p>
        <p>{{ t("personalConnections.confirmed") }}</p>
        <ul v-if="connection.credential.verifiedCapabilityKeys.length">
          <li
            v-for="key in connection.credential.verifiedCapabilityKeys"
            :key="key"
          >
            {{ key }}
          </li>
        </ul>
        <p v-else class="muted">{{ t("personalConnections.noneConfirmed") }}</p>
        <p v-if="connection.credential.deniedCapabilityKeys.length">
          {{
            t("personalConnections.denied", {
              operations: connection.credential.deniedCapabilityKeys.join(", "),
            })
          }}
        </p>
      </template>
      <SSHIdentitySetupPanel
        v-if="sshContext"
        :context="sshContext"
        :disabled="!!busyRef || loading || requiresRefresh || unavailable"
        @changed="model.load()"
      />
      <GitHubRepositoryScopeSelector
        v-if="
          connection.definitionKey === 'github' &&
          connection.policy === 'INITIATOR_REQUIRED' &&
          (pendingScopeVersion === undefined ||
            connection.connectionVersion > pendingScopeVersion) &&
          connection.credential?.state === 'READY' &&
          connection.credential.verifiedCapabilityKeys.includes(
            'github.identity.read',
          )
        "
        :connection="connection"
        :configured-connection="setupConnection"
        @changed="model.load()"
        @confirmed="setupScopeConfirmed = true"
        @scope-updated="pendingScopeVersion = connection.connectionVersion"
      />
      <KubernetesIdentitySetupPanel
        v-if="isPersonalKubernetesSetup(connection)"
        :context="{
          connectionRef: connection.connectionRef,
          connectionVersion: connection.connectionVersion,
          expectedVersion: connection.credential?.version ?? 0,
          requirements: connection.kubernetesSetupRequirements,
          policy: connection.policy,
          available: connection.available,
          enabled: connection.enabled,
        }"
        :disabled="
          !!busyRef ||
          loading ||
          requiresRefresh ||
          unavailable ||
          connection.credential?.state === 'CHECKING'
        "
        @changed="model.load()"
      />
      <KubernetesResourceMaterialPanel
        v-if="isPersonalKubernetesSetup(connection)"
        :context="{
          connectionRef: connection.connectionRef,
          connectionVersion: connection.connectionVersion,
          expectedVersion: connection.credential?.version ?? 0,
          policy: connection.policy,
          available: connection.available,
          enabled: connection.enabled,
        }"
        :disabled="
          !!busyRef ||
          loading ||
          requiresRefresh ||
          unavailable ||
          connection.credential?.state === 'CHECKING'
        "
      />
      <p class="muted">{{ t("personalConnections.permissionsHelp") }}</p>
      <p
        v-if="
          ['gitlab', 'jira-server-dc', 'confluence-server-dc'].includes(
            connection.definitionKey,
          ) && connection.policy === 'INITIATOR_REQUIRED'
        "
        class="muted"
      >
        {{ t("personalConnections.objectReadHelp") }}
      </p>
      <p
        v-if="
          connection.definitionKey === 'gitlab' &&
          connection.policy === 'INITIATOR_REQUIRED'
        "
        class="muted"
      >
        {{ t("personalConnections.gitlabWriteHelp") }}
      </p>
      <p
        v-if="
          connection.definitionKey === 'confluence-server-dc' &&
          connection.policy === 'INITIATOR_REQUIRED'
        "
        class="muted"
      >
        {{ t("personalConnections.pageUpdateHelp") }}
      </p>
      <p
        v-if="
          connection.definitionKey === 'jira-server-dc' &&
          connection.policy === 'INITIATOR_REQUIRED'
        "
        class="muted"
      >
        {{ t("personalConnections.jiraWriteHelp") }}
      </p>
      <div class="personal-actions">
        <button
          v-if="focusedConnectionRef && pendingCheck && !requiresRefresh"
          type="button"
          class="button"
          :disabled="loading || !!busyRef || unavailable"
          @click="model.refreshCheck(connection.connectionRef)"
        >
          {{ t("personalConnections.refresh") }}
        </button>
        <button
          v-if="personalConnectionAllows(connection, 'SAVE')"
          class="button"
          type="button"
          :disabled="!!busyRef || loading || requiresRefresh || unavailable"
          @click="model.edit(connection)"
        >
          <KeyRound :size="16" aria-hidden="true" />{{
            t(
              connection.credential?.credentialConfigured
                ? "personalConnections.replace"
                : "personalConnections.add",
            )
          }}
        </button>
        <button
          v-if="personalConnectionAllows(connection, 'TEST')"
          class="button"
          type="button"
          :disabled="!!busyRef || loading || requiresRefresh || unavailable"
          @click="model.execute(connection.connectionRef, 'TEST')"
        >
          {{ t("personalConnections.test") }}
        </button>
        <button
          v-if="personalConnectionAllows(connection, 'REVOKE')"
          class="button button--danger"
          type="button"
          :disabled="!!busyRef || loading || requiresRefresh || unavailable"
          @click="model.execute(connection.connectionRef, 'REVOKE')"
        >
          {{ t("personalConnections.revoke") }}
        </button>
      </div>
      <form
        v-if="editingRef === connection.connectionRef"
        class="personal-editor"
        @submit.prevent="model.execute(connection.connectionRef, 'SAVE')"
      >
        <label :for="`${prefix}-key`">{{
          t(
            usesMultilineSSHCredential(connection.definitionKey)
              ? "integrations.sshPrivateKeyValue"
              : "personalConnections.key",
          )
        }}</label>
        <textarea
          v-if="usesMultilineSSHCredential(connection.definitionKey)"
          class="ssh-credential-input"
          :id="`${prefix}-key`"
          v-model="credentialValue"
          name="personal-integration-key"
          rows="7"
          autocomplete="off"
          maxlength="16384"
          autocapitalize="none"
          spellcheck="false"
          required
        />
        <input
          v-else
          :id="`${prefix}-key`"
          v-model="credentialValue"
          name="personal-integration-key"
          type="password"
          autocomplete="off"
          maxlength="16384"
          spellcheck="false"
          required
        />
        <p class="muted">
          {{
            t(
              usesMultilineSSHCredential(connection.definitionKey)
                ? "integrations.sshPrivateKeyHelp"
                : "personalConnections.keyHelp",
            )
          }}
        </p>
        <div class="personal-actions">
          <button
            class="button button--primary"
            type="submit"
            :disabled="!credentialValue.trim() || !!busyRef || unavailable"
          >
            {{ t("personalConnections.save") }}
          </button>
          <button class="button" type="button" @click="model.closeEditor()">
            {{ t("personalConnections.cancel") }}
          </button>
        </div>
      </form>
    </article>
    <ScrollLoader
      v-if="canLoadMore && !embeddedModel && !requiresRefresh && !unavailable"
      :context-key="query"
      :cursor="JSON.stringify([nextPageToken, mailbox?.nextPageToken.value])"
      :busy="
        loadingAny ||
        !!busyRef ||
        mailboxBusy ||
        !!editingRef ||
        query.trim() !== appliedQuery
      "
      :failed="pageFailed"
      @load="loadAll(true)"
    />
    <ModalDialog
      v-if="addView && mailbox"
      :title="
        t(
          addView === 'TYPE'
            ? 'personalConnections.addConnection'
            : 'personalEmail.title',
        )
      "
      :busy="mailboxBusy"
      size="sm"
      @close="addView = undefined"
    >
      <div v-if="addView === 'TYPE'" class="stack">
        <p>{{ t("personalConnections.chooseType") }}</p>
        <div class="personal-actions">
          <button class="button" type="button" @click="addView = 'EMAIL'">
            <Mail :size="16" aria-hidden="true" />{{
              t("personalConnections.mailType")
            }}
          </button>
          <RouterLink
            class="button"
            :to="{ name: 'integrations', query: { section: 'catalog' } }"
          >
            <PackageOpen :size="16" aria-hidden="true" />{{
              t("personalConnections.integrationCatalog")
            }}
          </RouterLink>
        </div>
      </div>
      <PersonalEmailConnectionsPanel
        v-else
        :model="mailbox"
        @open="addView = undefined"
      />
    </ModalDialog>
  </section>
</template>

<style scoped>
.personal-connections {
  display: grid;
  gap: 16px;
}
.personal-heading,
.personal-actions,
.personal-search {
  display: flex;
  align-items: center;
  gap: 12px;
  flex-wrap: wrap;
}
.personal-heading {
  justify-content: space-between;
}
.personal-heading h2,
.personal-heading h3 {
  margin: 0;
}
.personal-search input {
  flex: 1;
  min-width: min(180px, 100%);
}
.personal-connection {
  padding: 20px;
}
.personal-editor {
  display: grid;
  gap: 8px;
  margin-top: 16px;
}
.personal-editor input {
  width: 100%;
}
</style>
