<script setup lang="ts">
import { usePersonalConnectionDisplay } from "../personal-connection-display";
import ScrollLoader from "@/shared/ui/ScrollLoader.vue";
import "@/shared/ui/settings-table.css";
import {
  Box,
  FlaskConical,
  Info,
  KeyRound,
  LoaderCircle,
  Pencil,
  Power,
  PowerOff,
  Search,
  ShieldCheck,
  Trash2,
  UserRoundCog,
} from "@lucide/vue";
import { computed, ref, useId } from "vue";
import { useI18n } from "vue-i18n";

import { sharedSSHSetupContext } from "../ssh-identity-setup-context";
import { canConfigureCredential } from "@/features/integrations/connection-setup";
import { isScopedGitHubConnection } from "@/features/integrations/github-repository-scope";
import {
  canEditIntegrationConnection,
  connectionAllows,
  integrationConnectionRows,
  isUnboundOpenAPITemplate,
  type IntegrationConnectionFilter,
} from "@/features/integrations/ui/model";
import type {
  IntegrationConnection,
  IntegrationDefinition,
  MyEmailMailbox,
  PersonalIntegrationConnection,
} from "@/shared/api/generated/openapi/types.gen";
import ModalDialog from "@/shared/ui/ModalDialog.vue";
import EntityIcon from "@/shared/ui/EntityIcon.vue";
import { useServerMessage } from "@/shared/ui/server-message";
import StatusBadge from "@/shared/ui/StatusBadge.vue";
import KubernetesResourceMaterialPanel from "./KubernetesResourceMaterialPanel.vue";
import KubernetesIdentitySetupPanel from "./KubernetesIdentitySetupPanel.vue";
import { readCredentialDelivery } from "../credential-delivery";
import IntegrationCredentialPolicyControl from "./IntegrationCredentialPolicyControl.vue";
import IntegrationPersonalCredential from "./IntegrationPersonalCredential.vue";

const props = defineProps<{
  connections: readonly IntegrationConnection[];
  definitions: Readonly<Record<string, IntegrationDefinition>>;
  coreReady: boolean;
  busyRef: string;
  busyAction?: "TEST" | "ENABLE" | "DISABLE";
  search?: string;
  loading?: boolean;
  cursor?: string;
  pageFailed?: boolean;
  personal?: readonly PersonalIntegrationConnection[];
  mailboxes?: readonly MyEmailMailbox[];
  filter?: IntegrationConnectionFilter;
}>();

const emit = defineEmits<{
  command: [
    connection: IntegrationConnection,
    action: "TEST" | "ENABLE" | "DISABLE",
  ];
  credential: [connection: IntegrationConnection];
  edit: [connection: IntegrationConnection];
  delete: [connection: IntegrationConnection];
  grants: [connection: IntegrationConnection];
  details: [connection: IntegrationConnection];
  "update:search": [query: string];
  "update:filter": [filter: IntegrationConnectionFilter];
  personalSettings: [connection: PersonalIntegrationConnection];
  more: [];
  "policy-changed": [];
}>();

const { t } = useI18n();
const serverMessage = useServerMessage();
const searchId = useId();
const filters = ["ALL", "SHARED", "MINE"] as const;
const displayItems = usePersonalConnectionDisplay(() => props.personal ?? []);
const rows = computed(() => {
  const items = integrationConnectionRows(
    props.connections,
    displayItems.value,
    props.mailboxes ?? [],
  );
  if (props.filter === "SHARED")
    return items.filter(
      ({ shared }) =>
        shared &&
        !(
          shared.definitionKey === "email" &&
          shared.credentialPolicy === "INITIATOR_REQUIRED"
        ),
    );
  if (props.filter === "MINE")
    return items.filter((item) => item.personal || item.mailbox);
  return items;
});

function definition(
  connection: IntegrationConnection,
): IntegrationDefinition | undefined {
  return props.definitions[connection.definitionKey];
}
function needsBinding(connection: IntegrationConnection): boolean {
  return isUnboundOpenAPITemplate(connection, definition(connection));
}
function canPrepareKubernetesMaterial(
  connection: IntegrationConnection,
): boolean {
  const delivery = readCredentialDelivery(
    definition(connection)?.credentialDelivery,
  );
  const current = readCredentialDelivery(connection.credentialDelivery);
  return (
    definition(connection)?.available === true &&
    current?.kind === "BROKER_IDENTITY" &&
    current.brokerPurpose === "KUBERNETES_TARGET" &&
    connection.credentialPolicy === "PROJECT_SHARED" &&
    canEditIntegrationConnection(connection) &&
    delivery?.kind === "BROKER_IDENTITY" &&
    delivery.brokerPurpose === "KUBERNETES_TARGET"
  );
}
// Для личного режима общая проверка не выполняется. Состояние относится
// только к текущей привязке пользователя и не разрешает никаких действий.
function personalState(
  personal: PersonalIntegrationConnection,
): IntegrationConnection["state"] {
  if (!personal.enabled) return "DISABLED";
  const credential = personal.credential;
  if (
    !personal.available ||
    personal.policy !== "INITIATOR_REQUIRED" ||
    !credential?.credentialConfigured ||
    credential.policy !== personal.policy ||
    credential.connectionRef !== personal.connectionRef ||
    credential.connectionVersion !== personal.connectionVersion ||
    (credential.expiresAt !== undefined &&
      !(Date.parse(credential.expiresAt) > Date.now()))
  )
    return "NOT_CONNECTED";
  if (credential.state === "CHECKING") return "TESTING";
  return credential.state === "READY" &&
    credential.verifiedCapabilityKeys.length
    ? "CONNECTED"
    : "NOT_CONNECTED";
}

function visibleState(
  connection: IntegrationConnection,
  personal?: PersonalIntegrationConnection,
): IntegrationConnection["state"] {
  if (
    !usesPersonalCredential(connection) ||
    !personal ||
    (connection.state !== "NOT_CONNECTED" && connection.state !== "CONNECTED")
  )
    return connection.state;
  if (
    connection.ref !== personal.connectionRef ||
    connection.version !== personal.connectionVersion ||
    connection.definitionKey !== personal.definitionKey
  )
    return "NOT_CONNECTED";
  return personalState(personal);
}

function usesPersonalCredential(connection: IntegrationConnection): boolean {
  return (
    !needsBinding(connection) &&
    connection.definitionKey !== "email" &&
    connection.credentialPolicy === "INITIATOR_REQUIRED" &&
    readCredentialDelivery(connection.credentialDelivery)?.kind !== "NONE"
  );
}

const kubernetesConnectionRef = ref("");
const kubernetesIdentityPanel = ref<{ busy: boolean }>();
const kubernetesMaterialPanel = ref<{ busy: boolean }>();
const kubernetesBusy = computed(
  () =>
    kubernetesIdentityPanel.value?.busy ||
    kubernetesMaterialPanel.value?.busy ||
    false,
);
const kubernetesConnection = computed(() => {
  const connection = rows.value.find(
    ({ shared }) => shared?.ref === kubernetesConnectionRef.value,
  )?.shared;
  return connection && canPrepareKubernetesMaterial(connection)
    ? connection
    : undefined;
});

function credentialModeLabel(connection: IntegrationConnection): string {
  if (connection.definitionKey === "email")
    return t(
      connection.credentialPolicy === "INITIATOR_REQUIRED"
        ? "personalEmail.personal"
        : "personalEmail.service",
    );
  return t(`credentialPolicy.modes.${connection.credentialPolicy}`);
}

function credentialStatus(
  connection: IntegrationConnection,
): "READY" | "NOT_REQUIRED" | "NEEDS_ATTENTION" {
  if (needsBinding(connection)) return "NEEDS_ATTENTION";
  if (connection.definitionKey === "email")
    return connection.state === "CONNECTED" ? "READY" : "NEEDS_ATTENTION";
  if (readCredentialDelivery(connection.credentialDelivery)?.kind === "NONE")
    return "NOT_REQUIRED";
  return connection.credentialsConfigured ? "READY" : "NEEDS_ATTENTION";
}

function credentialLabel(connection: IntegrationConnection): string {
  if (needsBinding(connection))
    return t("integrations.openapiTemplateNextStep");
  const status = credentialStatus(connection);
  if (status === "READY") return t("integrations.credentialsReadyShort");
  if (status === "NOT_REQUIRED")
    return t("integrations.credentialsOptionalShort");
  return t(
    connection.definitionKey === "email"
      ? "personalConnections.mailSetupNeeded"
      : "integrations.credentialsMissingShort",
  );
}
function activeGrantCount(connection: IntegrationConnection): number {
  return connection.grants.filter((grant) => grant.enabled).length;
}
function capabilityPreview(connection: IntegrationConnection): string {
  return connection.capabilities
    .slice(0, 3)
    .map((capability) => capability.name)
    .join(" · ");
}
</script>

<template>
  <section class="connections-panel" aria-labelledby="connections-title">
    <header class="panel-heading">
      <h2 id="connections-title">
        {{ t("integrationsRedesign.connectionsTitle") }}
      </h2>
      <slot name="actions" />
    </header>
    <div class="connection-toolbar">
      <div
        v-if="filter"
        class="connection-filters"
        role="group"
        :aria-label="t('integrationsRedesign.connectionFilter')"
      >
        <button
          v-for="choice in filters"
          :key="choice"
          type="button"
          class="button"
          :aria-pressed="filter === choice"
          @click="emit('update:filter', choice)"
        >
          {{ t(`integrationsRedesign.connectionFilters.${choice}`) }}
        </button>
      </div>
      <label class="connection-search" :for="searchId">
        <Search :size="18" aria-hidden="true" />
        <input
          :id="searchId"
          name="integration-connection-search"
          type="search"
          :value="search"
          :aria-label="t('common.search')"
          :placeholder="t('integrationsRedesign.searchConnections')"
          maxlength="200"
          @input="
            emit('update:search', ($event.target as HTMLInputElement).value)
          "
        />
      </label>
      <span class="result-count">{{
        t(
          cursor
            ? "integrationsRedesign.connectionsLoadedCount"
            : "integrationsRedesign.connectionCount",
          { count: rows.length },
        )
      }}</span>
    </div>
    <div
      v-if="
        coreReady &&
        !rows.length &&
        !search?.trim() &&
        !loading &&
        !cursor &&
        (!filter || filter === 'ALL')
      "
      class="core-readiness"
      role="status"
    >
      <ShieldCheck :size="20" aria-hidden="true" />
      <div>
        <h3>{{ t("integrations.noConnectionsTitle") }}</h3>
        <p>{{ t("integrations.webOnlyReady") }}</p>
      </div>
    </div>
    <div
      v-if="rows.length"
      class="connection-table-wrap"
      data-settings-list="actions"
      :aria-busy="loading"
    >
      <table class="connection-table">
        <thead>
          <tr>
            <th scope="col">{{ t("integrationsRedesign.table.name") }}</th>
            <th scope="col">{{ t("integrationsRedesign.table.package") }}</th>
            <th scope="col">{{ t("integrationsRedesign.table.state") }}</th>
            <th scope="col">
              {{ t("integrationsRedesign.table.credentials") }}
            </th>
            <th scope="col">{{ t("integrationsRedesign.table.access") }}</th>
            <th scope="col">{{ t("integrationsRedesign.table.lastTest") }}</th>
            <th scope="col" class="connection-table__actions-heading">
              {{ t("common.actions") }}
            </th>
          </tr>
        </thead>
        <tbody>
          <tr
            v-for="{
              ref,
              shared: connection,
              personal: personalConnection,
              mailbox,
            } in rows"
            :key="ref"
            class="connection-row"
          >
            <template v-if="connection">
              <td>
                <button
                  class="connection-name"
                  type="button"
                  :title="connection.name"
                  @click="emit('details', connection)"
                >
                  <EntityIcon kind="INTEGRATION" />
                  <span>{{ connection.name }}</span>
                </button>
              </td>
              <td :data-label="t('integrationsRedesign.table.package')">
                <strong
                  class="connection-cell-text"
                  :title="
                    definition(connection)?.name ?? connection.definitionKey
                  "
                  >{{
                    definition(connection)?.name ?? connection.definitionKey
                  }}</strong
                >
                <small :title="connection.definitionDigest"
                  >v{{ connection.definitionVersion }}</small
                >
              </td>
              <td :data-label="t('integrationsRedesign.table.state')">
                <StatusBadge
                  :state="visibleState(connection, personalConnection)"
                  :variant="
                    connection.state === 'DEGRADED' ? 'message' : undefined
                  "
                />
              </td>
              <td :data-label="t('integrationsRedesign.table.credentials')">
                <div class="connection-credentials">
                  <small>{{
                    mailbox
                      ? t("integrationsRedesign.personalMailbox")
                      : credentialModeLabel(connection)
                  }}</small>
                  <IntegrationPersonalCredential
                    v-if="mailbox || personalConnection"
                    :mailbox="mailbox"
                    :personal="personalConnection"
                  />
                  <StatusBadge
                    v-else-if="usesPersonalCredential(connection)"
                    state="NEEDS_ATTENTION"
                    :label="t('integrations.credentialsMissingShort')"
                  />
                  <StatusBadge
                    v-else
                    :state="credentialStatus(connection)"
                    :label="credentialLabel(connection)"
                  />
                </div>
              </td>
              <td :data-label="t('integrationsRedesign.table.access')">
                <span>{{
                  t("integrationsRedesign.table.grants", {
                    count: activeGrantCount(connection),
                  })
                }}</span>
                <small :title="capabilityPreview(connection)">{{
                  t("integrationsRedesign.capabilityCount", {
                    count: connection.capabilities.length,
                  })
                }}</small>
              </td>
              <td :data-label="t('integrationsRedesign.table.lastTest')">
                <span v-if="usesPersonalCredential(connection)">
                  {{
                    personalConnection &&
                    visibleState(connection, personalConnection) === "CONNECTED"
                      ? t("personalConnections.states.READY")
                      : t("common.noData")
                  }}
                </span>
                <span
                  v-else-if="connection.lastTestOutcome"
                  class="connection-cell-text"
                  :title="serverMessage(connection.lastTestOutcome)"
                  >{{ serverMessage(connection.lastTestOutcome) }}</span
                >
                <span v-else>{{ t("common.noData") }}</span>
                <time
                  v-if="
                    !usesPersonalCredential(connection) &&
                    connection.lastTestedAt
                  "
                  :datetime="connection.lastTestedAt"
                  >{{
                    new Date(connection.lastTestedAt).toLocaleString()
                  }}</time
                >
              </td>
            </template>
            <template v-else>
              <td>
                <span class="connection-name connection-name--static">
                  <EntityIcon kind="INTEGRATION" />
                  <span>{{ mailbox?.name ?? personalConnection?.name }}</span>
                </span>
              </td>
              <td :data-label="t('integrationsRedesign.table.package')">
                <strong class="connection-cell-text">{{
                  mailbox
                    ? t("personalConnections.mailType")
                    : (definitions[personalConnection?.definitionKey ?? ""]
                        ?.name ?? personalConnection?.definitionKey)
                }}</strong>
              </td>
              <td :data-label="t('integrationsRedesign.table.state')">
                <StatusBadge
                  :state="
                    mailbox
                      ? !mailbox.enabled
                        ? 'DISABLED'
                        : mailbox.available
                          ? 'CONNECTED'
                          : 'NOT_CONNECTED'
                      : personalConnection
                        ? personalState(personalConnection)
                        : 'NOT_CONNECTED'
                  "
                />
              </td>
              <td :data-label="t('integrationsRedesign.table.credentials')">
                <div class="connection-credentials">
                  <small>{{
                    t(
                      mailbox
                        ? "integrationsRedesign.personalMailbox"
                        : "credentialPolicy.modes.INITIATOR_REQUIRED",
                    )
                  }}</small>
                  <IntegrationPersonalCredential
                    :mailbox="mailbox"
                    :personal="personalConnection"
                  />
                </div>
              </td>
              <td :data-label="t('integrationsRedesign.table.access')">
                {{ t("integrationsRedesign.forYourself") }}
              </td>
              <td :data-label="t('integrationsRedesign.table.lastTest')">
                {{
                  !mailbox &&
                  personalConnection &&
                  personalState(personalConnection) === "CONNECTED"
                    ? t("personalConnections.states.READY")
                    : t("common.noData")
                }}
              </td>
            </template>
            <td>
              <div
                class="connection-actions"
                data-row-actions
                role="group"
                :aria-label="
                  connection?.name ?? mailbox?.name ?? personalConnection?.name
                "
              >
                <RouterLink
                  v-if="mailbox"
                  class="icon-button"
                  :aria-label="t('personalEmail.open')"
                  :title="t('personalEmail.open')"
                  :to="{
                    name: 'integrations',
                    query: {
                      ...$route.query,
                      connectionRef: mailbox.ownership.connectionRef,
                    },
                  }"
                >
                  <UserRoundCog :size="17" aria-hidden="true" />
                </RouterLink>
                <button
                  v-else-if="personalConnection"
                  class="icon-button"
                  type="button"
                  :title="t('integrationsRedesign.personalSettings')"
                  :aria-label="t('integrationsRedesign.personalSettings')"
                  @click="emit('personalSettings', personalConnection)"
                >
                  <UserRoundCog :size="17" aria-hidden="true" />
                </button>
                <RouterLink
                  v-else-if="connection && usesPersonalCredential(connection)"
                  class="icon-button"
                  :title="t('integrationsRedesign.personalSettings')"
                  :aria-label="t('integrationsRedesign.personalSettings')"
                  :to="{
                    name: 'integrations',
                    query: {
                      connections: 'mine',
                      ...(isScopedGitHubConnection(connection)
                        ? { githubSetupRef: connection.ref }
                        : {}),
                    },
                  }"
                >
                  <UserRoundCog :size="17" aria-hidden="true" />
                </RouterLink>
                <template v-if="connection">
                  <IntegrationCredentialPolicyControl
                    v-if="!mailbox"
                    :connection="connection"
                    :definition="definition(connection)"
                    :blocked="!!busyRef"
                    @changed="emit('policy-changed')"
                  />
                  <button
                    v-if="canPrepareKubernetesMaterial(connection)"
                    class="icon-button"
                    type="button"
                    :aria-label="t('kubernetesIdentitySetup.sharedTitle')"
                    :title="t('kubernetesIdentitySetup.sharedTitle')"
                    @click="kubernetesConnectionRef = connection.ref"
                  >
                    <Box :size="17" aria-hidden="true" />
                  </button>
                  <button
                    class="icon-button"
                    type="button"
                    :title="t('identity.details')"
                    :aria-label="t('identity.details')"
                    @click="emit('details', connection)"
                  >
                    <Info :size="17" aria-hidden="true" />
                  </button>
                  <button
                    v-if="
                      canConfigureCredential(
                        definition(connection),
                        connection,
                      ) ||
                      (definition(connection)?.available === true &&
                        !!sharedSSHSetupContext(connection))
                    "
                    class="icon-button"
                    type="button"
                    :disabled="busyRef === connection.ref"
                    :title="
                      t(
                        connection.credentialsConfigured
                          ? 'integrations.replaceCredential'
                          : 'integrations.configureCredential',
                      )
                    "
                    :aria-label="
                      t(
                        connection.credentialsConfigured
                          ? 'integrations.replaceCredential'
                          : 'integrations.configureCredential',
                      )
                    "
                    @click="emit('credential', connection)"
                  >
                    <KeyRound :size="17" aria-hidden="true" />
                  </button>
                  <button
                    v-if="connectionAllows(connection, 'TEST')"
                    class="icon-button"
                    type="button"
                    :disabled="busyRef === connection.ref"
                    :aria-busy="
                      busyRef === connection.ref && busyAction === 'TEST'
                    "
                    :title="
                      busyRef === connection.ref && busyAction === 'TEST'
                        ? t('integrationsRedesign.testingConnection')
                        : t('common.test')
                    "
                    :aria-label="t('common.test')"
                    @click="emit('command', connection, 'TEST')"
                  >
                    <LoaderCircle
                      v-if="busyRef === connection.ref && busyAction === 'TEST'"
                      class="spin"
                      :size="17"
                      aria-hidden="true"
                    /><FlaskConical v-else :size="17" aria-hidden="true" />
                  </button>
                  <button
                    v-if="connectionAllows(connection, 'MANAGE_GRANTS')"
                    class="icon-button"
                    type="button"
                    :disabled="busyRef === connection.ref"
                    :title="t('integrations.manageGrants')"
                    :aria-label="t('integrations.manageGrants')"
                    @click="emit('grants', connection)"
                  >
                    <ShieldCheck :size="17" aria-hidden="true" />
                  </button>
                  <button
                    v-if="connectionAllows(connection, 'ENABLE')"
                    class="icon-button"
                    type="button"
                    :disabled="busyRef === connection.ref"
                    :aria-busy="
                      busyRef === connection.ref && busyAction === 'ENABLE'
                    "
                    :title="
                      busyRef === connection.ref && busyAction === 'ENABLE'
                        ? t('integrationsRedesign.enablingConnection')
                        : t('common.enable')
                    "
                    :aria-label="t('common.enable')"
                    @click="emit('command', connection, 'ENABLE')"
                  >
                    <LoaderCircle
                      v-if="
                        busyRef === connection.ref && busyAction === 'ENABLE'
                      "
                      class="spin"
                      :size="17"
                      aria-hidden="true"
                    /><Power v-else :size="17" aria-hidden="true" />
                  </button>
                  <button
                    v-if="connectionAllows(connection, 'DISABLE')"
                    class="icon-button icon-button--danger"
                    type="button"
                    :disabled="busyRef === connection.ref"
                    :aria-busy="
                      busyRef === connection.ref && busyAction === 'DISABLE'
                    "
                    :title="
                      busyRef === connection.ref && busyAction === 'DISABLE'
                        ? t('integrationsRedesign.disablingConnection')
                        : t('common.disable')
                    "
                    :aria-label="t('common.disable')"
                    @click="emit('command', connection, 'DISABLE')"
                  >
                    <LoaderCircle
                      v-if="
                        busyRef === connection.ref && busyAction === 'DISABLE'
                      "
                      class="spin"
                      :size="17"
                      aria-hidden="true"
                    /><PowerOff v-else :size="17" aria-hidden="true" />
                  </button>
                  <button
                    v-if="canEditIntegrationConnection(connection)"
                    class="icon-button"
                    type="button"
                    :disabled="busyRef === connection.ref"
                    :title="t('common.edit')"
                    :aria-label="t('common.edit')"
                    @click="emit('edit', connection)"
                  >
                    <Pencil :size="17" aria-hidden="true" />
                  </button>
                  <button
                    v-if="connectionAllows(connection, 'DELETE')"
                    class="icon-button icon-button--danger"
                    type="button"
                    :disabled="busyRef === connection.ref"
                    :title="t('common.delete')"
                    :aria-label="t('common.delete')"
                    @click="emit('delete', connection)"
                  >
                    <Trash2 :size="17" aria-hidden="true" />
                  </button>
                </template>
              </div>
            </td>
          </tr>
        </tbody>
      </table>
    </div>
    <p v-else-if="loading && !cursor" role="status">
      {{ t("common.loading") }}
    </p>
    <div
      v-else-if="
        !cursor &&
        (!coreReady || search?.trim() || (filter && filter !== 'ALL'))
      "
      class="connection-empty"
    >
      <PowerOff :size="28" aria-hidden="true" />
      <h3>
        {{
          t(
            search?.trim()
              ? "integrationsRedesign.noConnectionMatches"
              : "integrationsRedesign.noConnectionsYet",
          )
        }}
      </h3>
      <p>
        {{
          t(
            search?.trim()
              ? "integrationsRedesign.tryAnotherSearch"
              : "integrations.noConnections",
          )
        }}
      </p>
    </div>
    <ModalDialog
      v-if="kubernetesConnection"
      :title="t('kubernetesIdentitySetup.sharedTitle')"
      :busy="kubernetesBusy"
      size="lg"
      @close="kubernetesConnectionRef = ''"
    >
      <div class="stack">
        <details>
          <summary>
            {{ t("kubernetesIdentitySetup.sharedTitle") }}
          </summary>
          <KubernetesIdentitySetupPanel
            ref="kubernetesIdentityPanel"
            :context="{
              connectionRef: kubernetesConnection.ref,
              connectionVersion: kubernetesConnection.version,
              expectedVersion: kubernetesConnection.version,
              policy: 'PROJECT_SHARED',
              requirements: kubernetesConnection.kubernetesSetupRequirements,
              available: true,
              enabled:
                kubernetesConnection.state !== 'DISABLED' &&
                kubernetesConnection.state !== 'DELETED',
            }"
            :disabled="!!busyRef || !!loading"
            @changed="emit('policy-changed')"
          />
        </details>
        <details>
          <summary>
            {{ t("kubernetesResourceMaterial.title") }}
          </summary>
          <KubernetesResourceMaterialPanel
            ref="kubernetesMaterialPanel"
            :context="{
              connectionRef: kubernetesConnection.ref,
              connectionVersion: kubernetesConnection.version,
              expectedVersion: kubernetesConnection.version,
              policy: 'PROJECT_SHARED',
              available: true,
              enabled:
                kubernetesConnection.state !== 'DISABLED' &&
                kubernetesConnection.state !== 'DELETED',
            }"
            :disabled="!!busyRef || !!loading"
          />
        </details>
      </div>
      <template #actions>
        <button
          class="button"
          type="button"
          :disabled="kubernetesBusy"
          @click="kubernetesConnectionRef = ''"
        >
          {{ t("common.close") }}
        </button>
      </template>
    </ModalDialog>
    <ScrollLoader
      :cursor="cursor"
      :context-key="JSON.stringify([filter, search])"
      :busy="loading"
      :failed="pageFailed"
      @load="emit('more')"
    />
  </section>
</template>

<style scoped>
.connections-panel {
  display: grid;
  gap: 14px;
  min-width: 0;
}
.connection-credentials {
  display: grid;
  min-width: 0;
  justify-items: start;
  gap: 4px;
}
.connection-credentials small {
  margin: 0;
  white-space: normal;
}
.panel-heading {
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: 12px;
}
.panel-heading h2,
.core-readiness h3,
.core-readiness p,
.connection-empty h3,
.connection-empty p {
  margin: 0;
}
.result-count,
.core-readiness p,
.connection-empty p {
  color: var(--muted);
}
.connection-toolbar,
.connection-filters {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}
.connection-toolbar {
  gap: 12px;
}
.connection-toolbar .connection-search {
  flex: 1 1 16rem;
  min-width: 0;
}
.connection-toolbar .result-count {
  margin-inline-start: auto;
}
.connection-filters .button[aria-pressed="true"] {
  color: var(--accent);
  background: var(--accent-soft);
  border-color: var(--accent);
}
.connection-search {
  display: flex;
  align-items: center;
  gap: 8px;
  max-width: 640px;
}
.connection-search input {
  min-width: 0;
  width: 100%;
}
.core-readiness {
  display: flex;
  align-items: flex-start;
  gap: 10px;
  padding: 11px 12px;
  border: 1px solid color-mix(in srgb, var(--success) 30%, var(--border));
  border-radius: 8px;
  background: color-mix(in srgb, var(--success) 6%, var(--surface));
}
.core-readiness > svg {
  flex: 0 0 auto;
  margin-top: 1px;
  color: var(--success);
}
.core-readiness > div {
  display: grid;
  gap: 3px;
}
.connection-table-wrap {
  overflow-x: auto;
  border: 1px solid var(--border);
  border-radius: 8px;
  background: var(--surface);
}
.connection-table {
  width: 100%;
  min-width: 960px;
  table-layout: fixed;
  border-collapse: collapse;
}
.connection-table th,
.connection-table td {
  padding: 9px 10px;
  text-align: left;
  vertical-align: middle;
}
.connection-table th {
  color: var(--muted);
  font-size: 0.72rem;
  font-weight: 600;
}
.connection-table th:nth-child(1) {
  width: 18%;
}
.connection-table th:nth-child(2) {
  width: 10%;
}
.connection-table th:nth-child(3) {
  width: 15.5%;
}
.connection-table th:nth-child(4) {
  width: 17%;
}
.connection-table th:nth-child(5) {
  width: 9%;
}
.connection-table th:nth-child(6) {
  width: 11%;
}
.connection-table th:nth-child(7) {
  width: 19.5%;
}
.connection-row {
  height: 64px;
  border-top: 1px solid var(--border);
}
.connection-row:hover {
  background: var(--panel);
}
.connection-name {
  display: flex;
  align-items: center;
  gap: 10px;
  max-width: 100%;
  min-width: 0;
  padding: 0;
  border: 0;
  color: var(--text);
  background: transparent;
  font: inherit;
  font-weight: 600;
  text-align: left;
  cursor: pointer;
}
.connection-name--static {
  cursor: default;
}
.connection-name:not(.connection-name--static):hover {
  color: var(--accent-strong);
  text-decoration: underline;
}
.connection-name span:last-child,
.connection-cell-text,
.connection-row small,
.connection-row time {
  display: block;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.connection-row small,
.connection-row time {
  margin-top: 3px;
  color: var(--muted);
  font-size: 0.75rem;
}
.connection-actions {
  display: flex;
  flex-wrap: wrap;
  justify-content: flex-end;
  gap: 2px;
  white-space: nowrap;
}
.connection-table__actions-heading {
  text-align: right !important;
}
.connection-actions .icon-button--danger {
  color: var(--danger);
}
.spin {
  animation: connection-spin 0.8s linear infinite;
}
@keyframes connection-spin {
  to {
    transform: rotate(360deg);
  }
}
.connection-empty {
  display: grid;
  justify-items: center;
  gap: 7px;
  padding: 50px 20px;
  border: 1px dashed var(--border-strong);
  border-radius: 8px;
  background: var(--panel);
  text-align: center;
}
@container settings-list (width < 1120px) {
  .connection-name span:last-child,
  .connection-cell-text,
  .connection-row small,
  .connection-row time {
    white-space: normal;
    overflow-wrap: anywhere;
  }
}
</style>
