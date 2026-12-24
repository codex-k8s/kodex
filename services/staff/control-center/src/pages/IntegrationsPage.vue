<script setup lang="ts">
import { useServerMessage } from "@/shared/ui/server-message";
import { Plus, RefreshCw } from "@lucide/vue";
import { useRoute, useRouter } from "vue-router";
import { useI18n } from "vue-i18n";
import {
  computed,
  onBeforeUnmount,
  onMounted,
  reactive,
  ref,
  useId,
  watch,
} from "vue";

import {
  canConfigureCredential,
  definitionRequiresCredential,
  executeConnectionSetup,
  prepareConnectionConfiguration,
  type PendingCredentialSetup,
} from "@/features/integrations/connection-setup";
import {
  connectionIdentityHint,
  readCredentialDelivery,
} from "@/features/integrations/credential-delivery";
import {
  loadExactIntegrationDefinition,
  loadShippedIntegrationDefinitions,
} from "@/features/integrations/definition-lookup";
import IntegrationCatalogPanel from "@/features/integrations/ui/IntegrationCatalogPanel.vue";
import SearchServicesDialog from "@/features/integrations/ui/SearchServicesDialog.vue";
import { useIntegrationPackageDescriptions } from "@/features/integrations/ui/package-description";
import {
  gitLabScopeForm,
  changeGitLabScopeField,
} from "@/features/integrations/gitlab-scope-form";
import IntegrationPublicConfigurationFields from "@/features/integrations/ui/IntegrationPublicConfigurationFields.vue";
import {
  connectionApprovalText,
  connectionConfigurationProblem,
} from "@/features/integrations/connection-field-text";
import {
  sharedSSHSetupContext,
  isSSHBrokerDefinition,
} from "@/features/integrations/ssh-identity-setup-context";
import SSHIdentitySetupPanel from "@/features/integrations/ui/SSHIdentitySetupPanel.vue";
import IntegrationCredentialField from "@/features/integrations/ui/IntegrationCredentialField.vue";
import { usesMultilineSSHCredential } from "@/features/integrations/credential-input";
import { githubSetupText } from "@/features/integrations/github-setup-text";
import { githubConfiguredScope } from "@/shared/api/github-configured-scope";
import { isScopedGitHubConnection } from "@/features/integrations/github-repository-scope";
import GitHubRepositoryScopeSelector from "@/features/integrations/ui/GitHubRepositoryScopeSelector.vue";
import PersonalApprovalConsentsPanel from "@/features/integrations/ui/PersonalApprovalConsentsPanel.vue";
import { configurableApprovalOperations } from "@/features/integrations/operation-approval";
import IntegrationOperationApprovalFields from "@/features/integrations/ui/IntegrationOperationApprovalFields.vue";
import IntegrationOperationApprovalsDialog from "@/features/integrations/ui/IntegrationOperationApprovalsDialog.vue";
import {
  githubScopeForm,
  isPersonalGitHubScope,
} from "@/features/integrations/github-scope-form";
import PersonalConnectionsPanel from "@/features/integrations/ui/PersonalConnectionsPanel.vue";
import PersonalEmailConnectionsPanel from "@/features/integrations/ui/PersonalEmailConnectionsPanel.vue";
import { usePersonalConnections } from "@/features/integrations/personal-connections";
import { usePersonalEmailConnections } from "@/features/integrations/personal-email-connections";
import IntegrationConnectionsPanel from "@/features/integrations/ui/IntegrationConnectionsPanel.vue";
import IntegrationGrantsPanel from "@/features/integrations/ui/IntegrationGrantsPanel.vue";
import type { IntegrationGrantSelection } from "@/features/integrations/grant-candidates";
import IntegrationSectionTabs from "@/features/integrations/ui/IntegrationSectionTabs.vue";
import IntegrationKubernetesOperations from "@/features/integrations/ui/IntegrationKubernetesOperations.vue";
import CommunicationChannels from "@/features/telegram-notifications/CommunicationChannels.vue";
import {
  buildIntegrationPackages,
  canEditIntegrationConnection,
  flattenIntegrationGrants,
  integrationCategories,
  integrationConnectionRows,
  isUnboundOpenAPITemplate,
  publicIntegrationConfiguration,
  type IntegrationGrantPresentation,
  type IntegrationConnectionFilter,
  type IntegrationsSection,
} from "@/features/integrations/ui/model";
import { usePlatformStore } from "@/features/platform/store";
import { asProblem, unwrap, AppProblem } from "@/shared/api/problem";
import {
  changeIntegrationGrant,
  getAgent,
  getProject,
  getWorkflow,
  listIntegrationDefinitions,
  listIntegrationConnections,
  queryEffectiveAccess,
} from "@/shared/api/generated/openapi/sdk.gen";
import { requestSignal } from "@/shared/api/client";
import {
  ownerInvalidationSignal,
  ownerRequestSignal,
} from "@/shared/api/owner-lifetime";
import { requestConfirmation } from "@/shared/ui/confirmation";
import { setSnapshotValue } from "@/shared/lib/snapshot-equality";
import { selectedProjectRef } from "@/shared/project-context";
import type {
  IntegrationConnection,
  IntegrationConfigurationField,
  IntegrationDefinition,
  IntegrationOperationApprovalMinimum,
  EmailMailboxOwnership,
  PersonalIntegrationConnection,
} from "@/shared/api/generated/openapi/types.gen";
import { csrfToken, idempotencyKey, mutate } from "@/shared/api/mutation";
import AsyncState from "@/shared/ui/AsyncState.vue";
import AsyncEntityPicker from "@/shared/ui/AsyncEntityPicker.vue";
import ModalDialog from "@/shared/ui/ModalDialog.vue";
import StatusBadge from "@/shared/ui/StatusBadge.vue";
import InteractionIdentitiesPanel from "@/features/integrations/ui/InteractionIdentitiesPanel.vue";
import EmailEffectPanel from "@/features/integrations/ui/EmailEffectPanel.vue";
import EmailMailboxCredentialPanel from "@/features/integrations/ui/EmailMailboxCredentialPanel.vue";
import EmailMailboxOwnershipPanel from "@/features/integrations/ui/EmailMailboxOwnershipPanel.vue";
import EmailMailboxConfigurationPanel from "@/features/integrations/ui/EmailMailboxConfigurationPanel.vue";
import PageFrame from "@/shared/ui/PageFrame.vue";
import ProblemNotice from "@/shared/ui/ProblemNotice.vue";
import CodeEditor from "@/shared/ui/CodeEditor.vue";
import CodeDiff from "@/shared/ui/CodeDiff.vue";
import { serializeConfigurationDocument } from "@/features/managed-configurations/document";
import { useAdaptiveCursorPageSize } from "@/shared/ui/cursor-list";
import {
  connectionDraftYaml,
  parseConnectionYaml,
} from "@/features/integrations/configuration-yaml";

const serverMessage = useServerMessage();
const { t, locale } = useI18n();
const { description: packageDescription, matchingKeys } =
  useIntegrationPackageDescriptions();
const fieldPrefix = `integration-connection-${useId()}`;
const platform = usePlatformStore();
const route = useRoute();
const router = useRouter();
const githubText = computed(() => githubSetupText(locale.value));
const githubPersonalSetupRef = computed(() => {
  const ref = route.query.githubSetupRef;
  return typeof ref === "string" && /^int_[A-Za-z0-9_-]{8,96}$/.test(ref)
    ? ref
    : undefined;
});
const githubMode =
  ref<IntegrationConnection["credentialPolicy"]>("INITIATOR_REQUIRED");
const githubSharedAllowed = ref(false);
function githubPersonalSetupPath(connectionRef: string) {
  return {
    path: "/integrations",
    query: { connections: "mine", githubSetupRef: connectionRef },
  };
}
const connectionSearch = ref("");
const connectionEntries = ref<IntegrationConnection[]>([]);
const connectionListRoot = ref<HTMLElement>();
const connectionPageSize = useAdaptiveCursorPageSize({
  container: connectionListRoot,
  itemSelector: ".connection-row",
  itemCount: () => connectionEntries.value.length,
  estimatedItemHeight: 64,
  estimatedColumns: 1,
});
const connectionCursor = ref("");
const connectionLoading = ref(false);
const connectionProblem = ref<AppProblem>();
let connectionController: AbortController | undefined;
let connectionTimer: ReturnType<typeof setTimeout> | undefined;
let connectionGeneration = 0;
let connectionActive = true;
const connectionOwner = ownerInvalidationSignal();
const connectionCursors = new Set<string>();
const connectionsUnavailable = computed(
  () =>
    platform.realtimeAvailabilityKnown &&
    !platform.realtimeAvailableKinds.includes("INTEGRATION_CONNECTION") &&
    !platform.realtimeAvailableKinds.includes("INTEGRATION_GRANT"),
);

function applyConnectionSnapshot(): boolean {
  if (connectionSearch.value.trim()) return false;
  const snapshot = platform.realtimeSnapshot(
    "INTEGRATION_CONNECTION",
    selectedProjectRef(),
  );
  if (!snapshot) return false;
  connectionController?.abort();
  connectionGeneration += 1;
  connectionCursors.clear();
  setSnapshotValue(connectionEntries, Object.values(platform.connections));
  connectionCursor.value = platform.integrationConnectionNextPageToken ?? "";
  connectionLoading.value = false;
  connectionProblem.value = undefined;
  integrationsLoaded.value = true;
  return true;
}
function invalidIntegrationPage() {
  return new AppProblem({
    status: 502,
    code: "INVALID_INTEGRATION_PAGE",
    kind: "unknown",
    retryable: true,
  });
}

async function loadConnections(more = false): Promise<void> {
  if (
    !connectionActive ||
    connectionsUnavailable.value ||
    (more && (connectionLoading.value || !connectionCursor.value))
  )
    return;
  connectionController?.abort();
  const controller = new AbortController();
  connectionController = controller;
  const current = ++connectionGeneration;
  const scope = selectedProjectRef();
  connectionLoading.value = true;
  connectionProblem.value = undefined;
  try {
    const token = more ? connectionCursor.value : undefined;
    const page = (
      await unwrap(
        listIntegrationConnections({
          query: {
            query: connectionSearch.value.trim(),
            pageSize: connectionPageSize.value,
            pageToken: token,
          },
          signal: requestSignal(controller.signal),
        }),
      )
    ).data;
    if (
      current !== connectionGeneration ||
      controller.signal.aborted ||
      scope !== selectedProjectRef()
    )
      return;
    const items = more
      ? [...connectionEntries.value, ...page.items]
      : page.items;
    if (
      typeof page.nextPageToken !== "string" ||
      page.nextPageToken.length > 512 ||
      new Set(items.map((item) => item.ref)).size !== items.length ||
      (page.nextPageToken &&
        (page.nextPageToken === token ||
          (more && connectionCursors.has(page.nextPageToken))))
    )
      throw invalidIntegrationPage();
    if (!more) connectionCursors.clear();
    if (token) connectionCursors.add(token);
    connectionEntries.value = items;
    connectionCursor.value = page.nextPageToken;
    if (!more && !connectionSearch.value.trim())
      integrationsLoaded.value = true;
  } catch (error) {
    if (current === connectionGeneration && !controller.signal.aborted)
      connectionProblem.value = asProblem(error);
  } finally {
    if (current === connectionGeneration) connectionLoading.value = false;
  }
}
function clearConnectionDirectory() {
  if (connectionTimer) clearTimeout(connectionTimer);
  connectionController?.abort();
  connectionGeneration += 1;
  connectionCursors.clear();
  connectionEntries.value = [];
  connectionCursor.value = "";
  connectionLoading.value = false;
  connectionProblem.value = undefined;
  integrationsLoaded.value = false;
}
watch(connectionSearch, () => {
  connectionController?.abort();
  connectionGeneration += 1;
  if (connectionTimer) clearTimeout(connectionTimer);
  if (connectionsUnavailable.value) return;
  if (!connectionSearch.value.trim() && applyConnectionSnapshot()) return;
  connectionEntries.value = [];
  connectionCursor.value = "";
  connectionLoading.value = true;
  connectionTimer = setTimeout(() => void loadConnections(), 500);
});
watch(
  [
    connectionsUnavailable,
    () => platform.integrationRealtimeRevision,
    () =>
      platform.realtimeSnapshot("INTEGRATION_CONNECTION", selectedProjectRef()),
    () =>
      Object.values(platform.connections)
        .map((item) => `${item.ref}:${String(item.version)}`)
        .sort()
        .join("|"),
  ],
  () => {
    if (
      !connectionsUnavailable.value &&
      (connectionSearch.value.trim() || applyConnectionSnapshot())
    )
      return;
    clearConnectionDirectory();
  },
);
const sectionForQuery = (section: unknown): IntegrationsSection => {
  switch (section) {
    case "communications":
      return "COMMUNICATIONS";
    case "catalog":
      return "CATALOG";
    case "grants":
      return "GRANTS";
    default:
      return "CONNECTIONS";
  }
};
const activeSection = ref<IntegrationsSection>(
  sectionForQuery(route.query.section),
);
const connectionFilter = computed<IntegrationConnectionFilter>(() => {
  if (route.query.connections === "shared") return "SHARED";
  if (
    route.query.connections === "mine" ||
    (route.query.connections === undefined &&
      route.query.section === "personal")
  )
    return "MINE";
  return "ALL";
});
const personal = usePersonalConnections();
const mailboxes = usePersonalEmailConnections();
const focusedPersonal = ref<PersonalIntegrationConnection>();
const personalLoading = computed(
  () => personal.loading.value || mailboxes.loading.value,
);
const personalHasMore = computed(
  () => !!(personal.nextPageToken.value || mailboxes.nextPageToken.value),
);
const createChoice = ref(false);
const createFor = ref<"PERSONAL" | "ORGANIZATION">("PERSONAL");
const createDefinition = ref<IntegrationDefinition>();
const createLookup = ref<AbortController>();
const createLookupProblem = ref<AppProblem>();

function selectConnectionFilter(filter: IntegrationConnectionFilter): void {
  void router.replace({
    query: {
      ...route.query,
      section: undefined,
      githubSetupRef: undefined,
      connections: filter === "ALL" ? undefined : filter.toLowerCase(),
    },
  });
}

function loadPersonalDirectory(more = false): void {
  const query = connectionSearch.value.trim();
  if (personal.query.value !== query || mailboxes.query.value !== query) {
    personal.query.value = query;
    mailboxes.query.value = query;
    personal.items.value = [];
    mailboxes.items.value = [];
    personal.nextPageToken.value = "";
    mailboxes.nextPageToken.value = "";
  }
  void personal.load(more);
  void mailboxes.load(more);
}

const directoryCursor = computed(() => {
  const tokens = [
    connectionFilter.value !== "MINE" && connectionCursor.value,
    connectionFilter.value !== "SHARED" &&
      personal.query.value === connectionSearch.value.trim() &&
      personal.nextPageToken.value,
    connectionFilter.value !== "SHARED" &&
      mailboxes.query.value === connectionSearch.value.trim() &&
      mailboxes.nextPageToken.value,
  ];
  return tokens.some(Boolean) ? JSON.stringify(tokens) : undefined;
});
const directoryFailure = computed(
  () =>
    !!(
      (connectionFilter.value !== "MINE" &&
        connectionProblem.value &&
        connectionCursor.value) ||
      (connectionFilter.value !== "SHARED" &&
        ((personal.problem.value && personal.nextPageToken.value) ||
          (mailboxes.problem.value && mailboxes.nextPageToken.value)))
    ),
);
function loadDirectoryPage(): void {
  const retry = directoryFailure.value;
  if (connectionFilter.value !== "MINE" && (!retry || connectionProblem.value))
    void loadConnections(true);
  if (
    connectionFilter.value === "SHARED" ||
    personal.query.value !== connectionSearch.value.trim()
  )
    return;
  if (!retry || personal.problem.value) void personal.load(true);
  if (!retry || mailboxes.problem.value) void mailboxes.load(true);
}
function refreshConnectionDirectory(): void {
  if (connectionFilter.value !== "MINE") void loadConnections();
  loadPersonalDirectory();
}

watch(
  [activeSection, connectionSearch, githubPersonalSetupRef],
  ([section, search, setup], _previous, onCleanup) => {
    if (section !== "CONNECTIONS" || setup) return;
    const timer = setTimeout(
      () => loadPersonalDirectory(),
      search.trim() !== personal.query.value ? 500 : 0,
    );
    onCleanup(() => clearTimeout(timer));
  },
  { immediate: true },
);
function closePersonalSettings(): void {
  personal.closeEditor();
  focusedPersonal.value = undefined;
}
const communicationsProjectRef = computed(() => {
  const candidate = route.query.projectRef ?? selectedProjectRef();
  return typeof candidate === "string" && candidate ? candidate : undefined;
});
const kubernetesOperation = computed(() => {
  const { kubernetesRunRef: runRef, kubernetesNodeRef: nodeRef } = route.query;
  return typeof runRef === "string" &&
    runRef.length > 0 &&
    typeof nodeRef === "string" &&
    nodeRef.length > 0
    ? { runRef, nodeRef }
    : undefined;
});
const catalogSearch = ref("");
const catalogCategory = ref("");
const catalogDefinitions = ref<IntegrationDefinition[]>([]);
const catalogDescriptionMatches = ref<IntegrationDefinition[]>([]);
const visibleCatalogDefinitions = computed(() => {
  const items = new Map(
    catalogDefinitions.value.map((item) => [item.key, item]),
  );
  for (const item of catalogDescriptionMatches.value) {
    if (!items.has(item.key)) items.set(item.key, item);
  }
  return [...items.values()];
});
const catalogListRoot = ref<HTMLElement>();
const catalogPageSize = useAdaptiveCursorPageSize({
  container: catalogListRoot,
  itemSelector: ".package-row",
  itemCount: () => visibleCatalogDefinitions.value.length,
  estimatedItemHeight: 64,
  estimatedColumns: 1,
});
const catalogNextPageToken = ref<string>();
const catalogLoading = ref(false);
const catalogProblem = ref<AppProblem>();
let catalogController: AbortController | undefined;
let catalogGeneration = 0;
let catalogTimer: ReturnType<typeof setTimeout> | undefined;
const catalogCursors = new Set<string>();

function applyCatalogSnapshot(): boolean {
  if (catalogSearch.value.trim() || catalogCategory.value) return false;
  const snapshot = platform.realtimeSnapshot(
    "INTEGRATION_CONNECTION",
    selectedProjectRef(),
  );
  if (!snapshot) return false;
  catalogController?.abort();
  catalogGeneration += 1;
  catalogCursors.clear();
  setSnapshotValue(catalogDefinitions, Object.values(platform.definitions));
  catalogDescriptionMatches.value = [];
  catalogNextPageToken.value = platform.integrationDefinitionNextPageToken;
  catalogLoading.value = false;
  catalogProblem.value = undefined;
  integrationsLoaded.value = true;
  return true;
}
async function loadCatalogPage(more = false): Promise<void> {
  if (more && (!catalogNextPageToken.value || catalogLoading.value)) return;
  catalogController?.abort();
  const request = new AbortController();
  catalogController = request;
  const generation = ++catalogGeneration;
  const query = catalogSearch.value.trim();
  const category = catalogCategory.value || undefined;
  catalogLoading.value = true;
  catalogProblem.value = undefined;
  try {
    const page = (
      await unwrap(
        listIntegrationDefinitions({
          query: {
            query,
            category,
            pageSize: catalogPageSize.value,
            pageToken: more ? catalogNextPageToken.value : undefined,
          },
          signal: requestSignal(request.signal),
        }),
      )
    ).data;
    if (request.signal.aborted || generation !== catalogGeneration) return;
    const items = more
      ? [...catalogDefinitions.value, ...page.items]
      : page.items;
    if (
      new Set(items.map((item) => item.key)).size !== items.length ||
      (more &&
        page.nextPageToken &&
        (page.nextPageToken === catalogNextPageToken.value ||
          catalogCursors.has(page.nextPageToken)))
    )
      throw invalidIntegrationPage();
    if (!more) {
      const received = new Set(items.map((item) => item.key));
      const matches = await loadShippedIntegrationDefinitions(
        matchingKeys(query).filter((key) => !received.has(key)),
        category,
        request.signal,
      );
      if (generation !== catalogGeneration) return;
      catalogDescriptionMatches.value = matches;
      catalogCursors.clear();
    }
    if (page.nextPageToken) catalogCursors.add(page.nextPageToken);
    catalogDefinitions.value = items;
    catalogNextPageToken.value = page.nextPageToken || undefined;
    platform.integrationDefinitionActions = page.nextActions;
  } catch (error) {
    if (!request.signal.aborted && generation === catalogGeneration)
      catalogProblem.value = asProblem(error);
  } finally {
    if (generation === catalogGeneration) catalogLoading.value = false;
  }
}
watch(
  () => [
    activeSection.value,
    catalogSearch.value,
    catalogCategory.value,
    locale.value,
  ],
  (_value, previous) => {
    catalogController?.abort();
    catalogGeneration += 1;
    if (catalogTimer) clearTimeout(catalogTimer);
    if (activeSection.value !== "CATALOG") return;
    if (applyCatalogSnapshot()) return;
    catalogDefinitions.value = [];
    catalogDescriptionMatches.value = [];
    catalogNextPageToken.value = undefined;
    catalogProblem.value = undefined;
    catalogLoading.value = true;
    catalogTimer = setTimeout(
      () => void loadCatalogPage(),
      previous[0] === "CATALOG" ? 500 : 0,
    );
  },
);
watch(
  [
    () => platform.integrationRealtimeRevision,
    () =>
      platform.realtimeSnapshot("INTEGRATION_CONNECTION", selectedProjectRef()),
    () =>
      Object.values(platform.definitions)
        .map((item) => `${item.key}:${item.digest}`)
        .sort()
        .join("|"),
  ],
  () => {
    if (
      catalogSearch.value.trim() ||
      catalogCategory.value ||
      applyCatalogSnapshot()
    )
      return;
    catalogController?.abort();
    catalogGeneration += 1;
    catalogCursors.clear();
    catalogDefinitions.value = [];
    catalogDescriptionMatches.value = [];
    catalogNextPageToken.value = undefined;
    catalogLoading.value = false;
    catalogProblem.value = undefined;
  },
);
const dialog = ref(false);
const dialogMode = ref<"CREATE" | "CREDENTIAL" | "EDIT">("CREATE");
const editingConnection = ref<IntegrationConnection>();
const credentialConnection = ref<IntegrationConnection>();
const sharedSSHMode = computed(
  () =>
    dialogMode.value === "CREDENTIAL" &&
    !!credentialConnection.value &&
    isSSHBrokerDefinition(credentialConnection.value.definitionKey),
);
const sharedSSHContext = computed(() =>
  dialogMode.value === "CREDENTIAL" && credentialConnection.value
    ? sharedSSHSetupContext(credentialConnection.value)
    : undefined,
);
const detailsConnection = ref<IntegrationConnection>();
const approvalSettingsOpen = ref(false);
const createApprovalPolicies = ref<IntegrationOperationApprovalMinimum[]>([]);
const observedApprovalVersion = computed(() => {
  const ref = detailsConnection.value?.ref;
  return ref ? platform.connections[ref]?.version : undefined;
});
watch(
  () => detailsConnection.value?.ref,
  () => {
    approvalSettingsOpen.value = false;
  },
  { flush: "sync" },
);
const mailboxOwnership = ref<EmailMailboxOwnership>();
watch(
  () => [detailsConnection.value?.ref, detailsConnection.value?.version],
  () => {
    mailboxOwnership.value = undefined;
  },
  { flush: "sync" },
);
const detailsCapabilitiesExpanded = ref(false);
const detailsApprovalMinimums = computed(
  () =>
    new Map(
      detailsConnection.value?.approvalMinimumPolicies?.map(
        ({ capabilityKey, minimum }) => [capabilityKey, minimum],
      ),
    ),
);
const visibleDetailsCapabilities = computed(() => {
  const capabilities = detailsConnection.value?.capabilities ?? [];
  return detailsCapabilitiesExpanded.value
    ? capabilities
    : capabilities.slice(0, 5);
});
watch(
  () => detailsConnection.value?.ref,
  () => {
    detailsCapabilitiesExpanded.value = false;
  },
);
const mailboxCredentialBusy = ref(false);
const mailboxConfigurationBusy = ref(false);
const mailboxConfigurationPanel = ref<{ canClose(): Promise<boolean> }>();
const assistantForm = computed(() => route.query.assistantForm === "1");
const integrationsLoaded = ref(false);
const assistantCredentialDefinition = ref<IntegrationDefinition>();
async function closeConnectionDetails(): Promise<void> {
  if (mailboxCredentialBusy.value || mailboxConfigurationBusy.value) return;
  if (
    mailboxConfigurationPanel.value &&
    !(await mailboxConfigurationPanel.value.canClose())
  )
    return;
  detailsConnection.value = undefined;
  void router.replace({
    query: {
      ...route.query,
      connectionRef: undefined,
      invocationRef: undefined,
    },
  });
}
function openConnectionDetails(connection: IntegrationConnection): void {
  detailsProblem.value = undefined;
  void router.replace({
    query: {
      ...route.query,
      connectionRef: connection.ref,
      invocationRef: undefined,
    },
  });
}
function mailboxRouteRef(name: string): string | undefined {
  const value = route.query[name];
  return route.query.connectionRef === detailsConnection.value?.ref &&
    typeof value === "string" &&
    /^[A-Za-z0-9_-]{8,128}$/.test(value)
    ? value
    : undefined;
}
function selectMailboxRevision(
  configurationRef: string,
  revisionRef: string,
): void {
  const connectionRef = detailsConnection.value?.ref;
  if (connectionRef)
    void router.replace({
      query: {
        ...route.query,
        connectionRef,
        mailboxConfigurationRef: configurationRef,
        mailboxRevisionRef: revisionRef,
      },
    });
}
let detailsGeneration = 0;
const returnedInvocationRef = computed(() =>
  route.query.connectionRef === detailsConnection.value?.ref &&
  typeof route.query.invocationRef === "string"
    ? route.query.invocationRef
    : undefined,
);
const detailsProblem = ref<AppProblem>();
const detailsLoading = ref(false);
const detailsDefinition = computed(() =>
  detailsConnection.value
    ? platform.definitions[detailsConnection.value.definitionKey]
    : undefined,
);
const detailsGitHubScoped = computed(() => {
  const connection = detailsConnection.value;
  return !!connection && isScopedGitHubConnection(connection);
});
const detailsGitHubScope = computed(() =>
  detailsConnection.value && detailsGitHubScoped.value
    ? githubConfiguredScope(detailsConnection.value.publicConfiguration)
    : undefined,
);
const detailsConfiguration = computed(() => {
  const connection = detailsConnection.value;
  if (!connection) return [];
  const entries = publicIntegrationConfiguration(
    connection,
    detailsDefinition.value,
  );
  return detailsGitHubScoped.value
    ? entries
        .filter(({ key }) => !["scope_kind", "repositories"].includes(key))
        .map((entry) =>
          entry.key === "service_identity"
            ? { ...entry, label: githubText.value.serviceIdentity }
            : entry,
        )
    : entries;
});
async function openDetailsAction(
  action: "EDIT" | "CREDENTIAL" | "GRANTS",
): Promise<void> {
  const connection = detailsConnection.value;
  if (!connection) return;
  detailsConnection.value = undefined;
  await router.replace({
    query: {
      ...route.query,
      connectionRef: undefined,
      invocationRef: undefined,
    },
  });
  if (action === "EDIT") await openEdit(connection);
  else if (action === "CREDENTIAL") await openCredential(connection);
  else openGrants(connection);
}
async function loadRouteConnection(): Promise<void> {
  const { connectionRef, invocationRef } = route.query;
  const current = ++detailsGeneration;
  if (
    typeof connectionRef !== "string" ||
    !/^[A-Za-z0-9_-]{8,128}$/.test(connectionRef) ||
    (invocationRef !== undefined &&
      (typeof invocationRef !== "string" ||
        !/^[A-Za-z0-9_-]{8,128}$/.test(invocationRef)))
  ) {
    detailsConnection.value = undefined;
    detailsProblem.value = undefined;
    return;
  }
  if (detailsConnection.value?.ref === connectionRef) return;
  detailsConnection.value = undefined;
  detailsProblem.value = undefined;
  try {
    const connection = await platform.readConnection(connectionRef);
    if (current !== detailsGeneration) return;
    if (
      connection.ref !== connectionRef ||
      (invocationRef !== undefined && connection.definitionKey !== "email")
    )
      throw new Error("Integration connection route mismatch");
    detailsConnection.value = connection;
  } catch (error) {
    if (current === detailsGeneration) detailsProblem.value = asProblem(error);
  }
}
async function retryRouteConnection(): Promise<void> {
  if (detailsProblem.value?.retryable && !detailsConnection.value)
    await loadRouteConnection();
}
watch(
  () => [route.query.connectionRef, route.query.invocationRef],
  loadRouteConnection,
  { immediate: true },
);
async function refreshConnectionDetails(): Promise<void> {
  const current = detailsConnection.value;
  if (!current || detailsLoading.value) return;
  detailsLoading.value = true;
  detailsProblem.value = undefined;
  try {
    const fresh = await platform.readConnection(current.ref);
    if (detailsConnection.value?.ref !== current.ref) return;
    if (
      fresh.ref !== current.ref ||
      fresh.version <
        Math.max(
          detailsConnection.value.version,
          observedApprovalVersion.value ?? 0,
        )
    )
      throw new Error("Integration connection readback mismatch");
    detailsConnection.value = fresh;
  } catch (error) {
    if (detailsConnection.value?.ref === current.ref)
      detailsProblem.value = asProblem(error);
  } finally {
    detailsLoading.value = false;
  }
}
function applyConnectionDetails(snapshot: IntegrationConnection): void {
  const current = detailsConnection.value;
  if (
    !current ||
    current.ref !== snapshot.ref ||
    snapshot.version < current.version ||
    snapshot.version < (platform.connections[snapshot.ref]?.version ?? 0)
  )
    return;
  detailsConnection.value = snapshot;
  platform.connections[snapshot.ref] = snapshot;
}
function acceptOperationApprovals(snapshot: IntegrationConnection): void {
  applyConnectionDetails(snapshot);
  approvalSettingsOpen.value = false;
  operationSuccess.value = t("integrations.operationApprovalsSaved");
}
async function openOperationApprovals(): Promise<void> {
  const current = detailsConnection.value;
  if (!current || detailsLoading.value) return;
  await refreshConnectionDetails();
  if (
    !detailsProblem.value &&
    detailsConnection.value?.ref === current.ref &&
    (observedApprovalVersion.value ?? 0) <= detailsConnection.value.version
  )
    approvalSettingsOpen.value = true;
}
const deleteCandidate = ref<IntegrationConnection>();
const busy = ref(false);
const problem = ref<AppProblem>();
const credentialStepFailed = ref(false);
const credentialRequired = ref(false);
const credentialValue = ref("");
const pendingCredential = ref<PendingCredentialSetup>();
const commandRef = ref("");
const commandAction = ref<"TEST" | "ENABLE" | "DISABLE">();
const operationSuccess = ref("");
const feedbackRef = ref("");
const commandFeedbackInDetails = computed(
  () =>
    !!feedbackRef.value && detailsConnection.value?.ref === feedbackRef.value,
);
const pendingTest = ref<{ ref: string; version: number }>();
function refreshTestFeedback(connection?: IntegrationConnection): void {
  const details = detailsConnection.value;
  if (
    connection &&
    details?.ref === connection.ref &&
    connection.version > details.version
  )
    detailsConnection.value = connection;
  const pending = pendingTest.value;
  if (
    !pending ||
    !connection ||
    connection.version <= pending.version ||
    connection.state === "TESTING"
  )
    return;
  operationSuccess.value = t("integrationsRedesign.testFinished", {
    name: connection.name,
    outcome: serverMessage(connection.lastTestOutcome ?? connection.state),
  });
  pendingTest.value = undefined;
}
watch(
  () =>
    pendingTest.value ? platform.connections[pendingTest.value.ref] : undefined,
  refreshTestFeedback,
);
const grantConnectionRef = ref("");
const grantFilterLoading = ref(false);
const grantFilterProblem = ref<AppProblem>();
let grantFilterGeneration = 0;
const wizardConnectionRef = ref("");
const wizardConnectionLoading = ref(false);
const wizardConnectionProblem = ref<AppProblem>();
const grantWizardOpen = ref(false);
const formSubmitted = ref(false);
const configurationMode = ref<"FORM" | "YAML">("FORM");
const yamlContent = ref("");
const yamlInvalid = ref(false);
const configurationDiff = ref(false);
const originalConfigurationYaml = computed(() =>
  serializeConfigurationDocument(
    Object.fromEntries(
      configurationFields.value
        .filter((field) =>
          Object.hasOwn(
            editingConnection.value?.publicConfiguration ?? {},
            field.key,
          ),
        )
        .map((field) => [
          field.key,
          editingConnection.value?.publicConfiguration[field.key],
        ]),
    ),
    "YAML",
  ),
);
const normalizedConfigurationYaml = computed(() =>
  serializeConfigurationDocument(preparedConfiguration.value.value, "YAML"),
);

function selectConfigurationMode(mode: "FORM" | "YAML"): void {
  if (mode === configurationMode.value || !selectedDefinition.value) return;
  if (mode === "YAML") {
    yamlContent.value = connectionDraftYaml(
      configurationFields.value,
      form.configuration,
    );
    configurationMode.value = mode;
    try {
      form.configuration = parseConnectionYaml(
        yamlContent.value,
        configurationFields.value,
      );
      yamlInvalid.value = false;
    } catch {
      yamlInvalid.value = true;
    }
    return;
  }
  try {
    form.configuration = parseConnectionYaml(
      yamlContent.value,
      configurationFields.value,
    );
    yamlInvalid.value = false;
    configurationMode.value = mode;
  } catch {
    formSubmitted.value = true;
    yamlInvalid.value = true;
  }
}

function updateYaml(value: string): void {
  yamlContent.value = value;
  if (!selectedDefinition.value) return;
  try {
    form.configuration = parseConnectionYaml(value, configurationFields.value);
    yamlInvalid.value = false;
  } catch {
    yamlInvalid.value = true;
  }
}

const form = reactive({
  definitionKey: "",
  name: "",
  configuration: {} as Record<string, string>,
});
const grant = reactive({
  projectRef: "",
  targetKind: "AGENT" as "AGENT" | "WORKFLOW",
  targetRef: "",
  capabilityKey: "",
});

const definitions = computed(() => Object.values(platform.definitions));
const connections = computed(() =>
  connectionEntries.value.map((item) => {
    const receipt = platform.connections[item.ref];
    return receipt && receipt.version >= item.version ? receipt : item;
  }),
);
const directoryCount = computed(
  () =>
    integrationConnectionRows(
      connections.value,
      personal.items.value,
      mailboxes.items.value,
    ).length,
);
const canCreateConnection = computed(() =>
  platform.integrationDefinitionActions.includes("CREATE_CONNECTION"),
);
const packages = computed(() =>
  buildIntegrationPackages(definitions.value, canCreateConnection.value),
);
const categories = computed(() => integrationCategories(packages.value));
const visiblePackages = computed(() =>
  buildIntegrationPackages(
    visibleCatalogDefinitions.value,
    canCreateConnection.value,
  ),
);
const allGrants = computed(() => flattenIntegrationGrants(connections.value));
const directoryPending = computed(
  () =>
    connectionLoading.value ||
    (!connectionSearch.value.trim() &&
      !integrationsLoaded.value &&
      !connectionsUnavailable.value &&
      !platform.problems.integrations &&
      !connectionProblem.value),
);
const grantsLoading = computed(() =>
  grantConnectionRef.value ? grantFilterLoading.value : directoryPending.value,
);
const grantCount = computed(() =>
  directoryPending.value ||
  connectionProblem.value ||
  platform.problems.integrations
    ? undefined
    : allGrants.value.length,
);
const visibleGrants = computed(() =>
  grantConnectionRef.value
    ? grantFilterConnection.value
      ? flattenIntegrationGrants([grantFilterConnection.value])
      : []
    : allGrants.value,
);
const grantFilterConnection = computed(
  () =>
    platform.connections[grantConnectionRef.value] ??
    connections.value.find((item) => item.ref === grantConnectionRef.value),
);
const selectedDefinition = computed(
  () =>
    (assistantCredentialDefinition.value?.key === form.definitionKey
      ? assistantCredentialDefinition.value
      : undefined) ??
    (createDefinition.value?.key === form.definitionKey
      ? createDefinition.value
      : undefined) ??
    visibleCatalogDefinitions.value.find(
      (item) => item.key === form.definitionKey,
    ) ??
    platform.definitions[form.definitionKey],
);
const configurationDefinition = computed(() => {
  const definition = selectedDefinition.value;
  const editing = editingConnection.value;
  return definition && editing?.configurationFields
    ? {
        ...definition,
        configurationFields: editing.configurationFields,
        capabilities: editing.capabilities,
      }
    : definition;
});
const configurationFields = computed(
  () => configurationDefinition.value?.configurationFields ?? [],
);
const boundCredentialDefinition = computed(
  () =>
    dialogMode.value === "CREDENTIAL" &&
    credentialConnection.value !== undefined &&
    selectedDefinition.value !== undefined &&
    credentialConnection.value.definitionDigest !==
      selectedDefinition.value.digest,
);
const githubCreate = computed(
  () =>
    dialogMode.value === "CREATE" &&
    isPersonalGitHubScope(selectedDefinition.value),
);
watch([dialog, githubCreate], ([open, github], _previous, onCleanup) => {
  githubSharedAllowed.value = false;
  if (!open || !github) return;
  const controller = new AbortController();
  onCleanup(() => controller.abort());
  const target = {
    kind: "RESOURCE_KIND",
    resourceKind: "INTEGRATION",
  } as const;
  void (async () => {
    try {
      const { data } = await unwrap(
        queryEffectiveAccess({
          body: { target, permissionKeys: ["integration.manage"] },
          headers: { "X-CSRF-Token": csrfToken() },
          signal: requestSignal(controller.signal),
        }),
      );
      const [decision] = data.items;
      if (!controller.signal.aborted)
        githubSharedAllowed.value =
          data.items.length === 1 &&
          decision?.decision === "ALLOWED" &&
          decision.permissionKey === "integration.manage" &&
          decision.target.kind === target.kind &&
          decision.target.resourceKind === target.resourceKind &&
          !decision.target.projectRef &&
          !decision.target.resourceRef;
    } catch {
      /* The personal mode remains available if service authority cannot be confirmed. */
    }
  })();
});
const canManageDefinitions = ref(false);
watch(
  [
    activeSection,
    () => platform.bootstrap?.organizationRef,
    () => platform.bootstrap?.platformRole,
  ],
  ([section, organizationRef], _previous, onCleanup) => {
    if (section !== "CATALOG" || !organizationRef) {
      canManageDefinitions.value = false;
      return;
    }
    const controller = new AbortController();
    onCleanup(() => controller.abort());
    void (async () => {
      try {
        const { data } = await unwrap(
          queryEffectiveAccess({
            body: {
              target: {
                kind: "ORGANIZATION",
                resourceKind: "ORGANIZATION",
                resourceRef: organizationRef,
              },
              permissionKeys: ["organization.manage"],
            },
            headers: { "X-CSRF-Token": csrfToken() },
            signal: requestSignal(controller.signal),
          }),
        );
        if (controller.signal.aborted) return;
        const [decision] = data.items;
        canManageDefinitions.value =
          data.items.length === 1 &&
          decision?.permissionKey === "organization.manage" &&
          decision.target.kind === "ORGANIZATION" &&
          decision.target.resourceRef === organizationRef &&
          decision.decision === "ALLOWED";
      } catch {
        if (!controller.signal.aborted) canManageDefinitions.value = false;
      }
    })();
  },
  { immediate: true },
);
function changeGitHubMode(
  mode: IntegrationConnection["credentialPolicy"],
): void {
  if (mode === "PROJECT_SHARED" && !githubSharedAllowed.value) return;
  githubMode.value = mode;
  credentialValue.value = "";
  credentialRequired.value = false;
  form.configuration.service_identity = "";
}
const requiresCredential = computed(() =>
  definitionRequiresCredential(selectedDefinition.value),
);
const connectionIdentityHintKey = computed(() =>
  dialogMode.value === "EDIT"
    ? connectionIdentityHint(
        editingConnection.value?.credentialDelivery,
        editingConnection.value?.credentialPolicy,
      )
    : connectionIdentityHint(
        selectedDefinition.value?.credentialDelivery,
        "CREATE",
      ),
);
const showsCredentialInput = computed(
  () =>
    dialogMode.value === "CREDENTIAL" ||
    (dialogMode.value !== "EDIT" &&
      requiresCredential.value &&
      (!githubCreate.value || githubMode.value === "PROJECT_SHARED")),
);
const visibleConfigurationFields = computed(() => {
  const definition = configurationDefinition.value;
  const gitLabFields = gitLabScopeForm(definition, form.configuration);
  if (gitLabFields !== definition?.configurationFields) return gitLabFields;
  return githubScopeForm(
    definition,
    githubCreate.value
      ? githubMode.value === "PROJECT_SHARED"
      : editingConnection.value?.credentialPolicy === "PROJECT_SHARED",
  );
});
const dialogCapabilities = computed(
  () =>
    (dialogMode.value === "CREDENTIAL"
      ? credentialConnection.value?.capabilities
      : editingConnection.value?.capabilities) ??
    selectedDefinition.value?.capabilities ??
    [],
);
const preparedConfiguration = computed(() =>
  prepareConnectionConfiguration(
    configurationFields.value.map(
      (field) =>
        visibleConfigurationFields.value.find(
          (item) => item.key === field.key,
        ) ?? field,
    ),
    form.configuration,
  ),
);
const createApprovalOperations = computed(() => {
  const definition = selectedDefinition.value;
  return dialogMode.value === "CREATE" &&
    definition?.executionRoute === "MANAGED_MCP"
    ? configurableApprovalOperations(
        dialogCapabilities.value,
        definition.key,
        form.configuration.scope_kind,
      )
    : [];
});
const canManageOperationApprovals = computed(() => {
  const connection = detailsConnection.value;
  return (
    !!connection &&
    canEditIntegrationConnection(connection) &&
    detailsDefinition.value?.executionRoute === "MANAGED_MCP" &&
    configurableApprovalOperations(
      connection.capabilities,
      connection.definitionKey,
      connection.publicConfiguration.scope_kind,
    ).length > 0
  );
});
const credentialProblemKey = computed(() => {
  switch (problem.value?.kind) {
    case "unauthorized":
      return "integrations.credentialErrors.unauthorized";
    case "forbidden":
      return "integrations.credentialErrors.forbidden";
    case "not-found":
      return "integrations.credentialErrors.notFound";
    case "conflict":
      return "integrations.credentialErrors.conflict";
    case "unavailable":
      return "integrations.credentialErrors.unavailable";
    default:
      return "integrations.credentialErrors.default";
  }
});
const grantConnection = computed(() =>
  wizardConnectionRef.value &&
  !wizardConnectionLoading.value &&
  !wizardConnectionProblem.value
    ? platform.connections[wizardConnectionRef.value]
    : undefined,
);

function selectSection(section: IntegrationsSection): void {
  activeSection.value = section;
  void router.replace({
    query: {
      ...route.query,
      section: section === "CONNECTIONS" ? undefined : section.toLowerCase(),
      githubSetupRef: undefined,
    },
  });
}
watch(
  () => route.query.section,
  (section) => {
    activeSection.value = sectionForQuery(section);
  },
);

function openConnection(
  definitionKey: string,
  selected?: IntegrationDefinition,
): void {
  const definition =
    selected ??
    visibleCatalogDefinitions.value.find(
      (item) => item.key === definitionKey,
    ) ??
    platform.definitions[definitionKey];
  if (!canCreateConnection.value || !definition?.available) return;
  createDefinition.value = selected;
  createApprovalPolicies.value = [];
  dialogMode.value = "CREATE";
  githubMode.value = "INITIATOR_REQUIRED";
  form.definitionKey = definition.key;
  form.name = definition.name;
  form.configuration = Object.fromEntries(
    definition.configurationFields.map((field) => [
      field.key,
      field.valueType === "BOOLEAN" ? "false" : "",
    ]),
  );
  if (isPersonalGitHubScope(definition))
    form.configuration.scope_kind = "ALL_ACCESSIBLE";
  credentialValue.value = "";
  pendingCredential.value = undefined;
  credentialStepFailed.value = false;
  credentialRequired.value = false;
  formSubmitted.value = false;
  problem.value = undefined;
  operationSuccess.value = "";
  editingConnection.value = undefined;
  credentialConnection.value = undefined;
  configurationMode.value = "FORM";
  yamlContent.value = "";
  yamlInvalid.value = false;
  dialog.value = true;
}

function openCreateChoice(): void {
  createFor.value =
    canCreateConnection.value && connectionFilter.value !== "MINE"
      ? "ORGANIZATION"
      : "PERSONAL";
  createChoice.value = true;
}

function closeCreateChoice(): void {
  if (mailboxes.busy.value) return;
  createLookup.value?.abort();
  createLookup.value = undefined;
  createLookupProblem.value = undefined;
  createChoice.value = false;
}

async function findCreationPackages(
  query: string,
  pageToken: string | undefined,
  signal: AbortSignal,
  pageSize = 20,
) {
  const { data } = await unwrap(
    listIntegrationDefinitions({
      query: { query, pageSize, pageToken },
      signal: requestSignal(signal),
    }),
  );
  return {
    items: data.items.map((item) => ({
      ref: item.key,
      title: item.name,
      ...(item.available
        ? {}
        : {
            disabled: true,
            disabledReason: t("integrationsRedesign.packageUnavailable"),
          }),
    })),
    nextPageToken: data.nextPageToken || undefined,
  };
}

async function chooseCreationPackage(
  key: string | null | readonly string[],
): Promise<void> {
  if (
    typeof key !== "string" ||
    !canCreateConnection.value ||
    createLookup.value
  )
    return;
  const controller = new AbortController();
  createLookup.value = controller;
  createLookupProblem.value = undefined;
  try {
    const definition = await loadExactIntegrationDefinition(
      key,
      controller.signal,
    );
    if (
      controller.signal.aborted ||
      !createChoice.value ||
      !definition.available
    )
      return;
    closeCreateChoice();
    openConnection(definition.key, definition);
  } catch (error) {
    if (!controller.signal.aborted)
      createLookupProblem.value = asProblem(error);
  } finally {
    if (createLookup.value === controller) createLookup.value = undefined;
  }
}

function closeConnectionDialog(force = false): void {
  if (busy.value && !force) return;
  dialog.value = false;
  createApprovalPolicies.value = [];
  dialogMode.value = "CREATE";
  configurationMode.value = "FORM";
  yamlContent.value = "";
  yamlInvalid.value = false;
  credentialValue.value = "";
  pendingCredential.value = undefined;
  editingConnection.value = undefined;
  credentialConnection.value = undefined;
  credentialStepFailed.value = false;
  credentialRequired.value = false;
  formSubmitted.value = false;
  problem.value = undefined;
  form.definitionKey = "";
  form.name = "";
  form.configuration = {};
  assistantCredentialDefinition.value = undefined;
  createDefinition.value = undefined;
  if (route.query.assistantCredentialRef)
    void router.replace({
      query: { ...route.query, assistantCredentialRef: undefined },
    });
}

function editableConfigurationValue(
  connection: IntegrationConnection,
  field: IntegrationConfigurationField,
): string {
  const value = connection.publicConfiguration[field.key];
  if (Array.isArray(value)) return value.map(String).join(", ");
  if (typeof value === "string" || typeof value === "number")
    return String(value);
  if (typeof value === "boolean") return value ? "true" : "false";
  return "";
}

async function openEdit(connection: IntegrationConnection): Promise<void> {
  if (!canEditIntegrationConnection(connection)) return;
  commandRef.value = connection.ref;
  problem.value = undefined;
  operationSuccess.value = "";
  try {
    const current = await platform.readConnection(connection.ref);
    const definition = platform.definitions[current.definitionKey];
    if (!definition || !canEditIntegrationConnection(current)) return;
    dialogMode.value = "EDIT";
    editingConnection.value = current;
    credentialConnection.value = undefined;
    form.definitionKey = current.definitionKey;
    form.name = current.name;
    form.configuration = Object.fromEntries(
      (current.configurationFields ?? definition.configurationFields).map(
        (field) => [field.key, editableConfigurationValue(current, field)],
      ),
    );
    credentialValue.value = "";
    pendingCredential.value = undefined;
    credentialStepFailed.value = false;
    credentialRequired.value = false;
    formSubmitted.value = false;
    dialog.value = true;
  } catch (error) {
    problem.value = asProblem(error);
  } finally {
    commandRef.value = "";
  }
}

function credentialChanged(): void {
  credentialRequired.value = false;
  if (!credentialStepFailed.value || !pendingCredential.value) return;
  pendingCredential.value = {
    ...pendingCredential.value,
    idempotencyKey: idempotencyKey(),
  };
  credentialStepFailed.value = false;
  problem.value = undefined;
}

async function openCredential(
  connection: IntegrationConnection,
  definitionOverride?: IntegrationDefinition,
): Promise<void> {
  const definition =
    definitionOverride ?? platform.definitions[connection.definitionKey];
  if (
    !canConfigureCredential(definition, connection) &&
    !(definition?.available === true && sharedSSHSetupContext(connection))
  )
    return;
  commandRef.value = connection.ref;
  problem.value = undefined;
  try {
    const current = await platform.readConnection(connection.ref);
    if (
      current.ref !== connection.ref ||
      current.definitionKey !== definition?.key ||
      (!canConfigureCredential(definition, current) &&
        !(definition.available && sharedSSHSetupContext(current)))
    )
      return;
    assistantCredentialDefinition.value = definition;
    credentialConnection.value = current;
    dialogMode.value = "CREDENTIAL";
    form.definitionKey = current.definitionKey;
    form.name = current.name;
    form.configuration = {};
    credentialValue.value = "";
    pendingCredential.value = {
      connectionRef: current.ref,
      version: current.version,
      idempotencyKey: idempotencyKey(),
    };
    credentialStepFailed.value = false;
    editingConnection.value = undefined;
    credentialRequired.value = false;
    formSubmitted.value = false;
    dialog.value = true;
  } catch (error) {
    problem.value = asProblem(error);
  } finally {
    commandRef.value = "";
  }
}

watch(
  [() => route.query.assistantCredentialRef, integrationsLoaded] as const,
  ([ref, loaded], _previous, onCleanup) => {
    if (
      !loaded ||
      typeof ref !== "string" ||
      !/^[A-Za-z0-9_-]{8,128}$/.test(ref)
    )
      return;
    const controller = new AbortController();
    onCleanup(() => controller.abort());
    void (async () => {
      try {
        const connection = await platform.readConnection(ref);
        if (controller.signal.aborted || connection.ref !== ref) return;
        const definition = await loadExactIntegrationDefinition(
          connection.definitionKey,
          controller.signal,
        );
        // eslint-disable-next-line @typescript-eslint/no-unnecessary-condition -- onCleanup может прервать поиск definition во время await.
        if (controller.signal.aborted || dialog.value) return;
        if (
          connection.credentialsConfigured ||
          !canConfigureCredential(definition, connection)
        )
          return;
        activeSection.value = "CONNECTIONS";
        await openCredential(connection, definition);
        // eslint-disable-next-line @typescript-eslint/no-unnecessary-condition -- onCleanup может закрыть маршрут во время await.
        if (controller.signal.aborted) closeConnectionDialog(true);
      } catch (error) {
        if (!controller.signal.aborted) problem.value = asProblem(error);
      }
    })();
  },
  { immediate: true },
);

function configurationProblem(field: IntegrationConfigurationField): string {
  return connectionConfigurationProblem(
    preparedConfiguration.value.problems[field.key],
    locale.value,
  );
}
const configurationErrorMessages = computed(() =>
  Object.fromEntries(
    configurationFields.value.map((field) => [
      field.key,
      configurationProblem(field),
    ]),
  ),
);

async function submit(): Promise<void> {
  if (sharedSSHMode.value) return;
  const definition = selectedDefinition.value;
  if (
    !definition ||
    (dialogMode.value === "CREATE" &&
      (!definition.available || !canCreateConnection.value)) ||
    (dialogMode.value === "EDIT" &&
      (!editingConnection.value ||
        !canEditIntegrationConnection(editingConnection.value)))
  )
    return;
  formSubmitted.value = true;
  const selectedGitHubMode = githubCreate.value ? githubMode.value : undefined;
  if (selectedGitHubMode === "PROJECT_SHARED" && !githubSharedAllowed.value)
    return;
  const optionalSharedToken = selectedGitHubMode === "PROJECT_SHARED";
  if (
    dialogMode.value !== "CREDENTIAL" &&
    configurationMode.value === "YAML" &&
    yamlInvalid.value
  )
    return;
  if (
    dialogMode.value !== "CREDENTIAL" &&
    Object.keys(preparedConfiguration.value.problems).length
  )
    return;
  if (
    showsCredentialInput.value &&
    !optionalSharedToken &&
    !credentialValue.value.trim()
  ) {
    credentialRequired.value = true;
    return;
  }
  busy.value = true;
  problem.value = undefined;
  credentialStepFailed.value = false;
  credentialRequired.value = false;
  const oneTimeCredential = credentialValue.value;
  credentialValue.value = "";
  try {
    const publicConfiguration = { ...preparedConfiguration.value.value };
    if (selectedGitHubMode) {
      publicConfiguration.scope_kind = "ALL_ACCESSIBLE";
      delete publicConfiguration.repositories;
      if (selectedGitHubMode === "INITIATOR_REQUIRED")
        delete publicConfiguration.service_identity;
    }
    if (dialogMode.value === "EDIT" && editingConnection.value) {
      const updated = await platform.updateConnection(editingConnection.value, {
        name: form.name,
        publicConfiguration,
      });
      selectSection("CONNECTIONS");
      operationSuccess.value = t("integrationsRedesign.connectionUpdated", {
        name: updated.name,
      });
      closeConnectionDialog(true);
      return;
    }
    const approvalPolicies = createApprovalPolicies.value.filter(
      ({ capabilityKey }) =>
        createApprovalOperations.value.some(({ key }) => key === capabilityKey),
    );
    const outcome = await executeConnectionSetup(
      {
        connection: {
          definitionKey: form.definitionKey,
          name: form.name,
          ...(selectedGitHubMode
            ? { credentialPolicy: selectedGitHubMode }
            : {}),
          ...(Object.keys(publicConfiguration).length
            ? { publicConfiguration }
            : {}),
          ...(approvalPolicies.length
            ? {
                approvalSettings: { minimumPolicies: approvalPolicies },
                approvalDefinitionDigest: definition.digest,
              }
            : {}),
        },
        credentialValue: oneTimeCredential,
        requiresCredential:
          showsCredentialInput.value &&
          (!optionalSharedToken || !!oneTimeCredential.trim()),
        ...(pendingCredential.value
          ? { pending: pendingCredential.value }
          : {}),
      },
      {
        create: (input) => platform.connectIntegration(input),
        configure: (target, value, requestKey) =>
          platform.configureConnectionCredential(
            { ref: target.connectionRef, version: target.version },
            value,
            requestKey,
          ),
        createIdempotencyKey: idempotencyKey,
      },
    );
    if (outcome.status === "CREDENTIAL_FAILED") {
      dialogMode.value = "CREDENTIAL";
      pendingCredential.value = outcome.pending;
      credentialValue.value = "";
      credentialStepFailed.value = true;
      problem.value = asProblem(outcome.error);
      return;
    }
    if (
      selectedGitHubMode &&
      outcome.connection.credentialPolicy !== selectedGitHubMode
    )
      throw new Error("GitHub setup credential mode changed");
    operationSuccess.value = t("integrationsRedesign.connectionSaved", {
      name: outcome.connection.name,
    });
    closeConnectionDialog(true);
    loadPersonalDirectory();
    if (isPersonalGitHubScope(definition)) {
      activeSection.value = "CONNECTIONS";
      await router.replace({
        path: "/integrations",
        query: { connectionRef: outcome.connection.ref },
      });
    } else selectSection("CONNECTIONS");
  } catch (error) {
    problem.value = asProblem(error);
  } finally {
    credentialValue.value = "";
    busy.value = false;
  }
}

async function openDelete(connection: IntegrationConnection): Promise<void> {
  if (!connection.nextActions.includes("DELETE")) return;
  commandRef.value = connection.ref;
  problem.value = undefined;
  operationSuccess.value = "";
  try {
    const current = await platform.readConnection(connection.ref);
    if (!current.nextActions.includes("DELETE")) return;
    deleteCandidate.value = current;
  } catch (error) {
    problem.value = asProblem(error);
  } finally {
    commandRef.value = "";
  }
}

function closeDeleteDialog(force = false): void {
  if (busy.value && !force) return;
  deleteCandidate.value = undefined;
  problem.value = undefined;
}

async function confirmDelete(): Promise<void> {
  const current = deleteCandidate.value;
  if (!current?.nextActions.includes("DELETE")) return;
  busy.value = true;
  problem.value = undefined;
  try {
    const deleted = await platform.deleteConnection(current);
    operationSuccess.value = t("integrationsRedesign.connectionDeleted", {
      name: deleted.name,
    });
    closeDeleteDialog(true);
  } catch (error) {
    problem.value = asProblem(error);
  } finally {
    busy.value = false;
  }
}

async function command(
  connection: IntegrationConnection,
  action: "TEST" | "ENABLE" | "DISABLE",
): Promise<void> {
  if (!connection.nextActions.includes(action) || commandRef.value) return;
  if (action === "DISABLE") {
    const owner = ownerRequestSignal();
    const { ref: connectionRef, version } = connection;
    const path = route.fullPath;
    const confirmed = await requestConfirmation({
      tone: "danger",
      title: t("integrationsRedesign.disableTitle"),
      message: t("integrationsRedesign.disableWarning", {
        name: connection.name,
        count: connection.grants.filter((grant) => grant.enabled).length,
      }),
      confirmLabel: t("common.disable"),
    });
    if (
      !confirmed ||
      !connectionActive ||
      owner.aborted ||
      path !== route.fullPath
    )
      return;
    const newer = [
      platform.connections[connectionRef],
      detailsConnection.value,
      connectionEntries.value.find((row) => row.ref === connectionRef),
    ]
      .filter(
        (row): row is IntegrationConnection =>
          row?.ref === connectionRef && row.version > version,
      )
      .sort((a, b) => b.version - a.version)[0];
    if (
      newer ||
      connection.version !== version ||
      !connection.nextActions.includes(action)
    ) {
      if (newer && detailsConnection.value?.ref === connectionRef)
        detailsConnection.value = newer;
      operationSuccess.value = "";
      feedbackRef.value = connectionRef;
      problem.value = new AppProblem({
        status: 412,
        code: "VERSION_MISMATCH",
        kind: "conflict",
        retryable: false,
      });
      return;
    }
  }
  feedbackRef.value = connection.ref;
  commandRef.value = connection.ref;
  commandAction.value = action;
  problem.value = undefined;
  operationSuccess.value = "";
  pendingTest.value = undefined;
  try {
    const updated = await platform.changeConnection(connection, action);
    if (detailsConnection.value?.ref === updated.ref)
      detailsConnection.value = updated;
    if (action === "TEST" && updated.state === "TESTING")
      pendingTest.value = { ref: updated.ref, version: updated.version };
    operationSuccess.value =
      action === "TEST"
        ? updated.state === "TESTING"
          ? t("integrationsRedesign.testStarted", { name: updated.name })
          : t("integrationsRedesign.testFinished", {
              name: updated.name,
              outcome: serverMessage(updated.lastTestOutcome ?? updated.state),
            })
        : action === "ENABLE"
          ? t("integrationsRedesign.connectionEnabled", { name: updated.name })
          : t("integrationsRedesign.connectionDisabled", {
              name: updated.name,
            });
  } catch (error) {
    problem.value = asProblem(error);
  } finally {
    commandRef.value = "";
    commandAction.value = undefined;
  }
}

let grantSelectionGeneration = 0;
async function selectGrantConnection(connectionRef: string): Promise<void> {
  const generation = ++grantSelectionGeneration;
  wizardConnectionRef.value = connectionRef;
  wizardConnectionLoading.value = !!connectionRef;
  wizardConnectionProblem.value = undefined;
  grant.capabilityKey = "";
  grant.projectRef = "";
  grant.targetKind = "AGENT";
  grant.targetRef = "";
  if (!connectionRef) return;
  try {
    const connection = await platform.readConnection(connectionRef);
    if (connection.ref !== connectionRef)
      throw new Error("Integration connection readback reference mismatch");
  } catch (error) {
    if (generation === grantSelectionGeneration)
      wizardConnectionProblem.value = asProblem(error);
  } finally {
    if (generation === grantSelectionGeneration)
      wizardConnectionLoading.value = false;
  }
}

function openGrants(connection: IntegrationConnection): void {
  if (!connection.nextActions.includes("MANAGE_GRANTS")) return;
  selectSection("GRANTS");
  grantWizardOpen.value = true;
  void selectGrantConnection(connection.ref);
}

function beginGrantWizard(): void {
  void selectGrantConnection("");
  grantWizardOpen.value = true;
}

function closeGrantWizard(): void {
  grantWizardOpen.value = false;
  void selectGrantConnection("");
}

function manageGrantConnection(connection: IntegrationConnection): void {
  closeGrantWizard();
  openConnectionDetails(connection);
}

async function loadGrantFilterConnections(
  query: string,
  cursor: string | undefined,
  signal: AbortSignal,
  pageSize = 40,
) {
  const { data } = await unwrap(
    listIntegrationConnections({
      query: { query: query.trim(), pageToken: cursor, pageSize },
      signal: requestSignal(signal),
    }),
  );
  return {
    items: data.items.map(({ ref, name }) => ({ ref, title: name })),
    nextPageToken: data.nextPageToken || undefined,
  };
}

async function selectGrantFilter(connectionRef: string): Promise<void> {
  const generation = ++grantFilterGeneration;
  grantConnectionRef.value = connectionRef;
  grantFilterProblem.value = undefined;
  grantFilterLoading.value = !!connectionRef;
  if (!connectionRef) return;
  connectionSearch.value = "";
  try {
    await platform.readConnection(connectionRef);
  } catch (error) {
    if (generation === grantFilterGeneration)
      grantFilterProblem.value = asProblem(error);
  } finally {
    if (generation === grantFilterGeneration) grantFilterLoading.value = false;
  }
}

function searchGrantList(query: string): void {
  void selectGrantFilter("");
  connectionSearch.value = query;
}

async function saveGrant(
  selection: IntegrationGrantSelection,
  requestKey: string,
): Promise<IntegrationConnection> {
  if (
    !grantWizardOpen.value ||
    selection.connectionRef !== wizardConnectionRef.value ||
    selection.projectRef !== grant.projectRef ||
    selection.recipientKind !== grant.targetKind
  )
    throw new Error("Integration grant review is stale");
  const { data: receipt } = await mutate(
    (headers) =>
      changeIntegrationGrant({
        path: { connectionRef: selection.connectionRef },
        headers: {
          ...headers,
          "If-Match": headers["If-Match"] ?? "",
        },
        signal: requestSignal(),
        body: {
          capabilityKey: selection.capabilityKey,
          approvalPolicy: selection.approvalPolicy,
          ...(selection.recipientKind === "AGENT"
            ? { agentRef: selection.recipientRef }
            : { workflowRef: selection.recipientRef }),
          enabled: true,
          ...(selection.kubernetesNamespace
            ? { kubernetesNamespace: selection.kubernetesNamespace }
            : {}),
          ...(selection.kubernetesGrantRef
            ? { kubernetesGrantRef: selection.kubernetesGrantRef }
            : {}),
          ...(selection.approvalScopePaths
            ? { approvalScopePaths: selection.approvalScopePaths }
            : {}),
        },
      }),
    selection.connectionVersion,
    requestKey,
  );
  if (
    receipt.ref !== selection.connectionRef ||
    !Number.isSafeInteger(receipt.version) ||
    receipt.version !== selection.connectionVersion + 1
  )
    throw new Error(
      "Integration grant receipt does not match the reviewed connection",
    );
  const cached = platform.connections[receipt.ref];
  if (!cached || cached.version <= receipt.version) {
    platform.connections[receipt.ref] = receipt;
    if (
      !connectionSearch.value.trim() &&
      !connectionEntries.value.some((entry) => entry.ref === receipt.ref)
    )
      connectionEntries.value = [receipt, ...connectionEntries.value];
  }
  return receipt;
}

async function grantProjectName(
  item: IntegrationGrantPresentation,
): Promise<string | undefined> {
  const { agentRef, workflowRef } = item.grant;
  const recipient = agentRef
    ? (platform.agents[agentRef] ??
      (await unwrap(getAgent({ path: { agentRef }, signal: requestSignal() })))
        .data)
    : workflowRef
      ? (platform.workflows[workflowRef] ??
        (
          await unwrap(
            getWorkflow({ path: { workflowRef }, signal: requestSignal() }),
          )
        ).data)
      : undefined;
  if (!recipient?.projectRef || recipient.ref !== (agentRef ?? workflowRef))
    return undefined;
  const { projectRef } = recipient;
  const project =
    platform.projects[projectRef] ??
    (
      await unwrap(
        getProject({ path: { projectRef }, signal: requestSignal() }),
      )
    ).data;
  return project.ref === projectRef ? project.name : undefined;
}

async function revokeGrant(item: IntegrationGrantPresentation): Promise<void> {
  if (!item.connection.nextActions.includes("MANAGE_GRANTS")) return;
  busy.value = true;
  problem.value = undefined;
  try {
    await platform.changeConnectionGrant(item.connection, {
      capabilityKey: item.capabilityKey,
      approvalPolicy: item.grant.approvalPolicy,
      ...(item.grant.agentRef
        ? { agentRef: item.grant.agentRef }
        : { workflowRef: item.grant.workflowRef }),
      enabled: false,
      ...(item.resourceKind === "KUBERNETES_TARGET"
        ? {
            kubernetesNamespace: item.grant.resourceScope.values.namespace,
            kubernetesGrantRef: item.grant.ref,
          }
        : {}),
    });
  } catch (error) {
    problem.value = asProblem(error);
  } finally {
    busy.value = false;
  }
}

async function reloadIntegrationWorkspace(): Promise<void> {
  if (applyConnectionSnapshot()) {
    applyCatalogSnapshot();
    return;
  }
  await platform.reloadPlatformState();
  applyConnectionSnapshot();
  applyCatalogSnapshot();
}

onMounted(() => {
  connectionOwner.addEventListener("abort", clearConnectionDirectory, {
    once: true,
  });
  // При долгом переподключении один раз читаем ту же страницу, что и кнопка обновления.
  // Снимок, поиск, ручное чтение или смена области отменяют ожидание.
  if (!applyConnectionSnapshot() && !connectionsUnavailable.value) {
    const generation = connectionGeneration;
    const owner = ownerRequestSignal();
    const scope = selectedProjectRef();
    connectionTimer = setTimeout(() => {
      if (
        owner.aborted ||
        scope !== selectedProjectRef() ||
        generation !== connectionGeneration ||
        connectionsUnavailable.value ||
        connectionSearch.value.trim() ||
        githubPersonalSetupRef.value ||
        (activeSection.value !== "GRANTS" &&
          (activeSection.value !== "CONNECTIONS" ||
            connectionFilter.value === "MINE"))
      )
        return;
      void loadConnections();
    }, 3000);
  }
  if (activeSection.value === "CATALOG") applyCatalogSnapshot();
  window.addEventListener("pagehide", suspendDirectory);
});

function suspendDirectory(): void {
  personal.suspend();
  mailboxes.suspend();
}

onBeforeUnmount(() => {
  connectionOwner.removeEventListener("abort", clearConnectionDirectory);
  window.removeEventListener("pagehide", suspendDirectory);
  createLookup.value?.abort();
  detailsGeneration++;
  connectionActive = false;
  connectionGeneration += 1;
  connectionController?.abort();
  if (connectionTimer) clearTimeout(connectionTimer);
  catalogController?.abort();
  catalogGeneration += 1;
  grantSelectionGeneration += 1;
  if (catalogTimer) clearTimeout(catalogTimer);
  credentialValue.value = "";
  editingConnection.value = undefined;
  deleteCandidate.value = undefined;
});
</script>

<template>
  <Teleport to="#assistant-form-slot" :disabled="!assistantForm" defer>
    <PageFrame
      :title="$t('integrations.title')"
      :subtitle="$t('integrations.subtitle')"
    >
      <div class="integration-page">
        <ProblemNotice
          v-if="detailsProblem && !detailsConnection"
          :problem="detailsProblem"
          @retry="retryRouteConnection"
        />
        <IntegrationSectionTabs
          :active="activeSection"
          :connection-count="directoryCount"
          :connections-has-more="!!connectionCursor || personalHasMore"
          :package-count="packages.length"
          :grant-count="grantCount"
          :grants-have-more="!!connectionCursor"
          @select="selectSection"
        />

        <ProblemNotice
          v-if="
            problem && !dialog && !deleteCandidate && !commandFeedbackInDetails
          "
          :problem="problem"
          compact
        />
        <div
          v-if="operationSuccess && !dialog && !commandFeedbackInDetails"
          class="operation-success"
          role="status"
        >
          {{ operationSuccess }}
        </div>

        <PersonalApprovalConsentsPanel v-if="activeSection === 'GRANTS'" />

        <AsyncState
          v-if="
            activeSection === 'CONNECTIONS' ||
            activeSection === 'CATALOG' ||
            activeSection === 'GRANTS'
          "
          :loading="
            activeSection !== 'CONNECTIONS' && platform.loading.integrations
          "
          :problem="
            activeSection === 'CONNECTIONS'
              ? undefined
              : platform.problems.integrations
          "
          @retry="reloadIntegrationWorkspace"
        >
          <ProblemNotice
            v-if="
              connectionProblem &&
              ((activeSection === 'CONNECTIONS' &&
                connectionFilter !== 'MINE') ||
                (activeSection === 'GRANTS' && !grantConnectionRef))
            "
            :problem="connectionProblem"
            :on-retry="connectionCursor ? undefined : () => loadConnections()"
          />
          <ProblemNotice
            v-if="activeSection === 'GRANTS' && grantFilterProblem"
            :problem="grantFilterProblem"
            :on-retry="() => selectGrantFilter(grantConnectionRef)"
          />
          <IntegrationKubernetesOperations
            v-if="activeSection === 'CONNECTIONS' && kubernetesOperation"
            :key="JSON.stringify(kubernetesOperation)"
            v-bind="kubernetesOperation"
          />
          <PersonalConnectionsPanel
            v-if="activeSection === 'CONNECTIONS' && githubPersonalSetupRef"
            :key="githubPersonalSetupRef"
            :definitions="platform.definitions"
            :setup-connection-ref="githubPersonalSetupRef"
          />
          <div
            v-else-if="activeSection === 'CONNECTIONS'"
            ref="connectionListRoot"
            class="connection-directory"
          >
            <ProblemNotice
              v-if="connectionFilter !== 'SHARED' && personal.problem.value"
              :problem="personal.problem.value"
              :on-retry="
                personal.nextPageToken.value ? undefined : () => personal.load()
              "
            />
            <ProblemNotice
              v-if="connectionFilter !== 'SHARED' && mailboxes.problem.value"
              :problem="mailboxes.problem.value"
              :on-retry="
                mailboxes.nextPageToken.value
                  ? undefined
                  : () => mailboxes.load()
              "
            />
            <IntegrationConnectionsPanel
              :connections="connections"
              :definitions="platform.definitions"
              :core-ready="platform.integrationCoreReady === true"
              :busy-ref="commandRef"
              :busy-action="commandAction"
              :search="connectionSearch"
              :filter="connectionFilter"
              :personal="personal.items.value"
              :mailboxes="mailboxes.items.value"
              :loading="
                (connectionFilter !== 'MINE' &&
                  (directoryPending || platform.loading.integrations)) ||
                (connectionFilter !== 'SHARED' && personalLoading)
              "
              :cursor="directoryCursor"
              :page-failed="directoryFailure"
              @update:search="connectionSearch = $event"
              @update:filter="selectConnectionFilter"
              @more="loadDirectoryPage"
              @command="command"
              @policy-changed="loadConnections()"
              @credential="openCredential"
              @edit="openEdit"
              @delete="openDelete"
              @grants="openGrants"
              @details="openConnectionDetails"
              @personal-settings="focusedPersonal = $event"
            >
              <template #actions>
                <div class="connection-directory-actions">
                  <button
                    type="button"
                    class="icon-button"
                    :disabled="connectionLoading || personalLoading"
                    :aria-label="$t('personalConnections.refresh')"
                    :title="$t('personalConnections.refresh')"
                    @click="refreshConnectionDirectory"
                  >
                    <RefreshCw :size="16" aria-hidden="true" />
                  </button>
                  <button
                    type="button"
                    class="button button--primary"
                    aria-haspopup="dialog"
                    @click="openCreateChoice"
                  >
                    <Plus :size="16" aria-hidden="true" />
                    {{ $t("personalConnections.addConnection") }}
                  </button>
                </div>
              </template>
            </IntegrationConnectionsPanel>
          </div>

          <div v-else-if="activeSection === 'CATALOG'" ref="catalogListRoot">
            <IntegrationCatalogPanel
              :packages="visiblePackages"
              :categories="categories"
              :search="catalogSearch"
              :category="catalogCategory"
              :loading="catalogLoading"
              :cursor="catalogNextPageToken"
              :problem="catalogProblem"
              @more="loadCatalogPage(true)"
              @retry="loadCatalogPage()"
              @update:search="catalogSearch = $event"
              @update:category="catalogCategory = $event"
              @connect="openConnection"
              @copied="
                (configuration) =>
                  router.push({
                    name: 'configuration',
                    params: {
                      kind: configuration.kind,
                      configurationRef: configuration.ref,
                    },
                  })
              "
            >
              <template #actions>
                <SearchServicesDialog
                  v-if="canManageDefinitions"
                  :key="platform.bootstrap?.organizationRef"
                />
                <RouterLink
                  v-if="canManageDefinitions"
                  class="button"
                  :to="{
                    name: 'configuration-catalog',
                    params: { kind: 'INTEGRATION_DEFINITION' },
                  }"
                >
                  {{ $t("integrationsRedesign.customIntegrationCatalog") }}
                </RouterLink>
                <RouterLink
                  v-if="canManageDefinitions"
                  class="button button--primary"
                  :to="{
                    name: 'configuration-catalog',
                    params: { kind: 'INTEGRATION_DEFINITION' },
                    query: { assistantImportOpen: '1' },
                  }"
                >
                  <Plus :size="16" aria-hidden="true" />
                  {{ $t("integrationsRedesign.addCustomIntegration") }}
                </RouterLink>
              </template>
            </IntegrationCatalogPanel>
          </div>

          <IntegrationGrantsPanel
            v-else
            :grants="visibleGrants"
            :filter-connection="grantFilterConnection"
            :filter-connection-ref="grantConnectionRef"
            :load-filter-connections="loadGrantFilterConnections"
            :wizard-open="grantWizardOpen"
            :connection-loading="wizardConnectionLoading"
            :connection-problem="wizardConnectionProblem"
            :read-connection="platform.readConnection"
            :write-grant="saveGrant"
            :project-name="grantProjectName"
            :selected-connection="grantConnection"
            :project-ref="grant.projectRef"
            :target-kind="grant.targetKind"
            :target-ref="grant.targetRef"
            :capability-key="grant.capabilityKey"
            :busy="busy"
            :search="connectionSearch"
            :loading="grantsLoading"
            :cursor="grantConnectionRef ? undefined : connectionCursor"
            :page-failed="
              grantConnectionRef ? !!grantFilterProblem : !!connectionProblem
            "
            @open-wizard="beginGrantWizard"
            @close-wizard="closeGrantWizard"
            @filter-connection="selectGrantFilter"
            @select-connection="selectGrantConnection"
            @retry-connection="selectGrantConnection(wizardConnectionRef)"
            @manage-connection="manageGrantConnection"
            @update:search="searchGrantList"
            @more="loadConnections(true)"
            @update:project-ref="grant.projectRef = $event"
            @update:target-kind="grant.targetKind = $event"
            @update:target-ref="grant.targetRef = $event"
            @update:capability-key="grant.capabilityKey = $event"
            @revoke="revokeGrant"
          />
        </AsyncState>

        <CommunicationChannels
          v-else-if="activeSection === 'COMMUNICATIONS'"
          :initial-project-ref="communicationsProjectRef"
        />
      </div>

      <ModalDialog
        v-if="focusedPersonal"
        :title="focusedPersonal.name"
        :busy="!!personal.busyRef.value"
        @close="closePersonalSettings"
      >
        <PersonalConnectionsPanel
          :definitions="platform.definitions"
          :embedded-model="personal"
          :focused-connection-ref="focusedPersonal.connectionRef"
        />
      </ModalDialog>

      <ModalDialog
        v-if="createChoice"
        :title="$t('personalConnections.addConnection')"
        :busy="mailboxes.busy.value"
        @close="closeCreateChoice"
      >
        <div class="connection-directory">
          <fieldset
            v-if="canCreateConnection"
            class="connection-create-scope"
            :disabled="mailboxes.busy.value || !!createLookup"
          >
            <legend>{{ $t("integrationsRedesign.connectionAudience") }}</legend>
            <label>
              <input v-model="createFor" type="radio" value="PERSONAL" />
              {{ $t("integrationsRedesign.forYourself") }}
            </label>
            <label>
              <input v-model="createFor" type="radio" value="ORGANIZATION" />
              {{ $t("integrationsRedesign.forOrganization") }}
            </label>
          </fieldset>
          <div
            v-if="createFor === 'ORGANIZATION' && canCreateConnection"
            class="field"
          >
            <span>{{ $t("integrationsRedesign.table.package") }}</span>
            <AsyncEntityPicker
              :load-page="findCreationPackages"
              :trigger-label="$t('integrationsRedesign.table.package')"
              :placeholder="$t('integrationsRedesign.selectPackage')"
              :search-placeholder="$t('integrationsRedesign.searchPackages')"
              :disabled="!!createLookup"
              :clearable="false"
              @update:model-value="chooseCreationPackage"
            />
            <ProblemNotice
              v-if="createLookupProblem"
              :problem="createLookupProblem"
            />
          </div>
          <template v-else>
            <div class="field">
              <span>{{ $t("integrationsRedesign.table.package") }}</span>
              <strong>{{ $t("personalConnections.mailType") }}</strong>
            </div>
            <PersonalEmailConnectionsPanel
              :model="mailboxes"
              @open="closeCreateChoice"
            />
          </template>
        </div>
      </ModalDialog>

      <ModalDialog
        v-if="detailsConnection"
        :title="detailsConnection.name"
        :busy="mailboxCredentialBusy || mailboxConfigurationBusy"
        size="xl"
        @close="closeConnectionDetails"
      >
        <StatusBadge :state="detailsConnection.state" />
        <button
          class="icon-button"
          :disabled="detailsLoading"
          :title="$t('vfs.refresh')"
          :aria-label="$t('vfs.refresh')"
          @click="refreshConnectionDetails"
        >
          <RefreshCw :size="18" />
        </button>
        <ProblemNotice
          v-if="detailsProblem"
          :problem="detailsProblem"
          compact
        />
        <ProblemNotice
          v-else-if="commandFeedbackInDetails && problem"
          :problem="problem"
          compact
        />
        <p
          v-else-if="commandFeedbackInDetails && operationSuccess"
          class="operation-success"
          role="status"
        >
          {{ operationSuccess }}
        </p>
        <p>
          {{
            $t("identity.connectionVersion", {
              version: detailsConnection.version,
            })
          }}
        </p>
        <code
          >{{ detailsConnection.definitionKey }} /
          {{ detailsConnection.definitionVersion }}</code
        >
        <div class="connection-details">
          <section class="connection-details__section">
            <h3>{{ $t("integrations.detailsCredentialsTitle") }}</h3>
            <template v-if="detailsGitHubScoped">
              <p>
                <strong>{{
                  detailsConnection.credentialPolicy === "PROJECT_SHARED"
                    ? githubText.shared
                    : githubText.personal
                }}</strong>
              </p>
              <p
                v-if="
                  detailsConnection.credentialPolicy === 'INITIATOR_REQUIRED' &&
                  detailsGitHubScope
                "
              >
                {{ githubText.currentScope }}
                {{
                  detailsGitHubScope.kind === "ALL_ACCESSIBLE"
                    ? githubText.allRepositories
                    : detailsGitHubScope.repositories
                        .map(({ fullName }) => fullName)
                        .join(", ")
                }}
              </p>
            </template>
            <p>
              {{
                isUnboundOpenAPITemplate(detailsConnection, detailsDefinition)
                  ? $t("integrations.openapiTemplateNextStep")
                  : detailsConnection.definitionKey === "email"
                    ? $t(
                        detailsConnection.state === "CONNECTED"
                          ? "integrations.credentialsConfigured"
                          : "personalConnections.mailSetupNeeded",
                      )
                    : readCredentialDelivery(
                          detailsConnection.credentialDelivery,
                        )?.kind === "NONE"
                      ? $t("integrations.credentialsNotRequired")
                      : detailsConnection.credentialPolicy ===
                          "INITIATOR_REQUIRED"
                        ? $t("integrations.personalCredentialAction")
                        : detailsConnection.credentialsConfigured
                          ? $t("integrations.credentialsConfigured")
                          : $t("integrations.credentialsNotConfigured")
              }}
            </p>
            <p v-if="detailsConnection.lastTestOutcome">
              {{ $t("integrations.lastTest") }}:
              {{ serverMessage(detailsConnection.lastTestOutcome) }}
            </p>
            <p v-if="detailsConnection.lastTestedAt">
              {{ new Date(detailsConnection.lastTestedAt).toLocaleString() }}
            </p>
            <GitHubRepositoryScopeSelector
              v-if="
                detailsGitHubScoped &&
                detailsConnection.credentialPolicy === 'PROJECT_SHARED'
              "
              :key="detailsConnection.ref"
              :shared-connection="detailsConnection"
              @snapshot="applyConnectionDetails"
            />
          </section>
          <section
            v-if="detailsConfiguration.length"
            class="connection-details__section"
          >
            <h3>{{ $t("integrations.publicConfiguration") }}</h3>
            <dl class="connection-details__facts">
              <div v-for="entry in detailsConfiguration" :key="entry.key">
                <dt>{{ entry.label }}</dt>
                <dd :title="entry.value">{{ entry.value }}</dd>
              </div>
            </dl>
          </section>
          <section class="connection-details__section">
            <h3>{{ $t("integrations.capabilities") }}</h3>
            <p v-if="!detailsConnection.capabilities.length">
              {{ $t("integrations.noCapabilities") }}
            </p>
            <ul
              v-else
              :id="`${fieldPrefix}-capabilities`"
              class="connection-details__capabilities"
              tabindex="0"
              :aria-label="$t('integrations.capabilities')"
            >
              <li
                v-for="capability in visibleDetailsCapabilities"
                :key="capability.key"
              >
                <strong>{{ capability.name }}</strong>
                <span>{{ $t("integrations.risk." + capability.risk) }}</span>
                <span v-if="detailsApprovalMinimums.has(capability.key)">
                  {{
                    $t("integrations.operationApprovalsMinimum", {
                      policy: connectionApprovalText(
                        detailsApprovalMinimums.get(capability.key) ??
                          capability.approvalPolicy,
                        locale,
                      ),
                    })
                  }}
                </span>
                <span v-else-if="capability.approvalRequired">{{
                  connectionApprovalText(capability.approvalPolicy, locale)
                }}</span>
                <p>{{ capability.description }}</p>
              </li>
            </ul>
            <button
              v-if="detailsConnection.capabilities.length > 5"
              class="button connection-details__capabilities-toggle"
              type="button"
              :aria-expanded="detailsCapabilitiesExpanded"
              :aria-controls="`${fieldPrefix}-capabilities`"
              @click="
                detailsCapabilitiesExpanded = !detailsCapabilitiesExpanded
              "
            >
              {{
                detailsCapabilitiesExpanded
                  ? $t("integrations.collapseCapabilities", {
                      count: detailsConnection.capabilities.length,
                    })
                  : $t("integrations.showAllCapabilities", {
                      count: detailsConnection.capabilities.length,
                    })
              }}
            </button>
          </section>
        </div>
        <template #actions>
          <div class="connection-details__actions">
            <RouterLink
              v-if="
                detailsGitHubScoped &&
                detailsConnection.credentialPolicy === 'INITIATOR_REQUIRED'
              "
              class="button button--primary"
              :to="githubPersonalSetupPath(detailsConnection.ref)"
              >{{ githubText.continue }}</RouterLink
            >
            <button
              v-if="canEditIntegrationConnection(detailsConnection)"
              class="button"
              type="button"
              :disabled="!!commandRef"
              @click="openDetailsAction('EDIT')"
            >
              {{ $t("integrations.editSettings") }}
            </button>
            <button
              v-if="canManageOperationApprovals"
              class="button"
              type="button"
              :disabled="!!commandRef"
              :aria-busy="detailsLoading || undefined"
              @click="openOperationApprovals"
            >
              {{ $t("integrations.operationApprovals") }}
            </button>
            <button
              v-if="
                canConfigureCredential(detailsDefinition, detailsConnection)
              "
              class="button"
              type="button"
              :disabled="!!commandRef"
              @click="openDetailsAction('CREDENTIAL')"
            >
              {{
                $t(
                  detailsConnection.credentialsConfigured
                    ? "integrations.replaceCredential"
                    : "integrations.configureCredential",
                )
              }}
            </button>
            <button
              v-if="
                !detailsGitHubScoped &&
                detailsConnection.nextActions.includes('TEST')
              "
              class="button button--primary"
              type="button"
              :disabled="!!commandRef"
              @click="command(detailsConnection, 'TEST')"
            >
              {{ $t("integrations.testConnection") }}
            </button>
            <button
              v-if="detailsConnection.nextActions.includes('ENABLE')"
              class="button button--primary"
              type="button"
              :disabled="!!commandRef"
              @click="command(detailsConnection, 'ENABLE')"
            >
              {{ $t("common.enable") }}
            </button>
            <button
              v-if="detailsConnection.nextActions.includes('DISABLE')"
              class="button"
              type="button"
              :disabled="!!commandRef"
              @click="command(detailsConnection, 'DISABLE')"
            >
              {{ $t("common.disable") }}
            </button>
            <button
              v-if="detailsConnection.nextActions.includes('MANAGE_GRANTS')"
              class="button"
              type="button"
              :disabled="!!commandRef"
              @click="openDetailsAction('GRANTS')"
            >
              {{ $t("integrations.manageGrants") }}
            </button>
          </div>
        </template>
        <InteractionIdentitiesPanel
          v-if="detailsConnection.definitionKey === 'mattermost'"
          :key="detailsConnection.ref"
          :connection="detailsConnection"
        />
        <EmailMailboxOwnershipPanel
          v-if="detailsConnection.definitionKey === 'email'"
          :key="detailsConnection.ref"
          :connection="detailsConnection"
          @saved="refreshConnectionDetails"
          @ownership="mailboxOwnership = $event"
        />
        <EmailMailboxCredentialPanel
          v-if="detailsConnection.definitionKey === 'email' && mailboxOwnership"
          :key="detailsConnection.ref"
          :connection="detailsConnection"
          :ownership="mailboxOwnership"
          :disabled="mailboxConfigurationBusy"
          @saved="refreshConnectionDetails"
          @busy="mailboxCredentialBusy = $event"
        />
        <EmailMailboxConfigurationPanel
          v-if="
            detailsConnection.definitionKey === 'email' &&
            mailboxOwnership?.ownerEligible
          "
          :key="
            JSON.stringify([
              detailsConnection.ref,
              mailboxRouteRef('mailboxConfigurationRef'),
              mailboxRouteRef('mailboxRevisionRef'),
            ])
          "
          ref="mailboxConfigurationPanel"
          :connection="detailsConnection"
          :realtime-revision="platform.integrationRealtimeRevision"
          :disabled="mailboxCredentialBusy"
          :initial-configuration-ref="
            mailboxRouteRef('mailboxConfigurationRef')
          "
          :initial-revision-ref="mailboxRouteRef('mailboxRevisionRef')"
          @busy="mailboxConfigurationBusy = $event"
          @saved="refreshConnectionDetails"
          @selected="selectMailboxRevision"
        />
        <EmailEffectPanel
          v-if="detailsConnection.definitionKey === 'email'"
          :key="detailsConnection.ref"
          :connection="detailsConnection"
          :initial-invocation-ref="returnedInvocationRef"
        />
      </ModalDialog>
      <IntegrationOperationApprovalsDialog
        v-if="approvalSettingsOpen && detailsConnection"
        :key="detailsConnection.ref"
        :connection="detailsConnection"
        :observed-version="observedApprovalVersion"
        @close="approvalSettingsOpen = false"
        @saved="acceptOperationApprovals"
      />
      <ModalDialog
        v-if="dialog && selectedDefinition"
        :title="
          dialogMode === 'EDIT'
            ? $t('integrations.editConnectionTitle', { name: form.name })
            : $t(
                dialogMode === 'CREATE'
                  ? 'integrations.connectNamed'
                  : credentialConnection?.credentialsConfigured
                    ? 'integrations.replaceCredentialNamed'
                    : 'integrations.configureCredentialNamed',
                { name: form.name },
              )
        "
        :busy="busy"
        size="lg"
        @close="closeConnectionDialog"
      >
        <SSHIdentitySetupPanel
          v-if="sharedSSHContext"
          :context="sharedSSHContext"
          :disabled="busy"
          @changed="
            closeConnectionDialog();
            reloadIntegrationWorkspace();
          "
        />
        <p v-else-if="sharedSSHMode" role="status">
          {{ $t("personalConnections.metadataUnknown") }}
        </p>
        <form
          v-else
          id="integration-form"
          class="form-grid"
          :inert="busy"
          @submit.prevent="submit"
        >
          <fieldset
            v-if="githubCreate"
            class="field field--wide github-setup-mode"
          >
            <legend>{{ githubText.mode }}</legend>
            <label>
              <input
                type="radio"
                :name="`${fieldPrefix}-github-mode`"
                :checked="githubMode === 'INITIATOR_REQUIRED'"
                @change="changeGitHubMode('INITIATOR_REQUIRED')"
              />
              <span
                ><strong>{{ githubText.personal }}</strong
                ><small>{{ githubText.personalHelp }}</small></span
              >
            </label>
            <label v-if="githubSharedAllowed">
              <input
                type="radio"
                :name="`${fieldPrefix}-github-mode`"
                :checked="githubMode === 'PROJECT_SHARED'"
                @change="changeGitHubMode('PROJECT_SHARED')"
              />
              <span
                ><strong>{{ githubText.shared }}</strong
                ><small>{{ githubText.sharedHelp }}</small></span
              >
            </label>
          </fieldset>
          <section class="field field--wide manifest-summary">
            <div>
              <strong>{{
                dialogMode === "CREDENTIAL" && credentialConnection
                  ? credentialConnection.name
                  : selectedDefinition.name
              }}</strong>
              <span class="mono">
                {{ selectedDefinition.schemaVersion }} · v{{
                  dialogMode === "CREDENTIAL" && credentialConnection
                    ? credentialConnection.definitionVersion
                    : selectedDefinition.definitionVersion
                }}
              </span>
            </div>
            <p>
              {{
                boundCredentialDefinition
                  ? $t("integrations.boundCredentialDefinition")
                  : packageDescription(selectedDefinition)
              }}
            </p>
            <details class="manifest-summary__operations">
              <summary>
                {{ $t("integrations.capabilities") }} ·
                {{ dialogCapabilities.length }}
              </summary>
              <div class="manifest-summary__facts">
                <article
                  v-for="capability in dialogCapabilities"
                  :key="capability.key"
                  class="manifest-summary__operation"
                >
                  <strong>{{ capability.name }}</strong>
                  <div class="manifest-summary__operation-meta">
                    <span>{{
                      $t("integrations.risk." + capability.risk)
                    }}</span>
                    <code>{{ capability.resourceKind }}</code>
                    <span class="manifest-summary__approval">{{
                      connectionApprovalText(capability.approvalPolicy, locale)
                    }}</span>
                  </div>
                </article>
              </div>
            </details>
          </section>
          <label v-if="dialogMode !== 'CREDENTIAL'" class="field field--wide">
            <span>{{ $t("common.name") }}</span>
            <input
              :id="`${fieldPrefix}-name`"
              :name="`${fieldPrefix}-name`"
              v-model.trim="form.name"
              required
              maxlength="160"
              data-dialog-initial-focus
            />
          </label>
          <div
            v-if="dialogMode !== 'CREDENTIAL'"
            class="field field--wide"
            role="group"
            :aria-label="$t('managed.editMode')"
          >
            <div class="segmented-control">
              <button
                v-for="mode in ['FORM', 'YAML'] as const"
                :key="mode"
                type="button"
                :aria-pressed="configurationMode === mode"
                @click="selectConfigurationMode(mode)"
              >
                {{ mode === "FORM" ? $t("managed.form") : "YAML" }}
              </button>
            </div>
            <p v-if="yamlInvalid" role="alert">
              {{ $t("integrationsRedesign.invalidConfigurationYaml") }}
            </p>
            <CodeEditor
              v-if="configurationMode === 'YAML'"
              :model-value="yamlContent"
              :label="$t('managed.content')"
              language="yaml"
              :disabled="busy"
              @update:model-value="updateYaml"
            />
            <button
              v-if="dialogMode === 'EDIT'"
              class="button"
              type="button"
              :aria-expanded="configurationDiff"
              @click="configurationDiff = !configurationDiff"
            >
              {{ $t("managed.diff") }}
            </button>
            <CodeDiff
              v-if="dialogMode === 'EDIT' && configurationDiff && !yamlInvalid"
              :original="originalConfigurationYaml"
              :modified="normalizedConfigurationYaml"
              :label="$t('managed.diff')"
            />
          </div>
          <IntegrationPublicConfigurationFields
            v-if="dialogMode !== 'CREDENTIAL' && configurationMode === 'FORM'"
            :fields="visibleConfigurationFields"
            :definition-name="selectedDefinition.name"
            :values="form.configuration"
            :problems="configurationErrorMessages"
            :submitted="formSubmitted"
            :disabled="busy"
            @change="
              (key, value) =>
                changeGitLabScopeField(
                  configurationDefinition,
                  form.configuration,
                  key,
                  value,
                )
            "
          />
          <details
            v-if="createApprovalOperations.length"
            class="field field--wide manifest-summary"
          >
            <summary>{{ $t("integrations.operationApprovals") }}</summary>
            <IntegrationOperationApprovalFields
              v-model="createApprovalPolicies"
              :capabilities="createApprovalOperations"
              :definition-key="selectedDefinition.key"
              :scope-kind="form.configuration.scope_kind"
              :disabled="busy"
            />
          </details>
          <section
            v-if="dialogMode === 'CREDENTIAL'"
            class="field field--wide card credential-summary"
          >
            <strong>{{ form.name }}</strong>
            <p>
              {{
                $t(
                  credentialConnection?.credentialsConfigured
                    ? "integrations.replaceCredentialHint"
                    : "integrations.metadataAlreadyCreated",
                )
              }}
            </p>
          </section>
          <IntegrationCredentialField
            v-if="showsCredentialInput"
            :model-value="credentialValue"
            :optional="githubCreate && githubMode === 'PROJECT_SHARED'"
            :credential-secret-key="selectedDefinition.credentialSecretKey"
            :definition-name="selectedDefinition.name"
            :authentication-scheme="
              credentialConnection?.publicConfiguration.auth_scheme ??
              form.configuration.auth_scheme
            "
            :localized="
              boundCredentialDefinition
                ? credentialConnection?.credentialLocalized
                : selectedDefinition.credentialLocalized
            "
            :multiline="usesMultilineSSHCredential(selectedDefinition.key)"
            :invalid="credentialRequired"
            :disabled="busy"
            @update:model-value="
              credentialValue = $event;
              credentialChanged();
            "
          />
          <section
            v-else-if="githubCreate"
            class="field field--wide card credential-boundary"
          >
            <strong>{{ githubText.token }}</strong>
            <p>{{ githubText.personalHelp }}</p>
          </section>
          <section v-else class="field field--wide card credential-boundary">
            <strong>{{ $t("integrations.credentials") }}</strong>
            <p>{{ $t(connectionIdentityHintKey) }}</p>
            <p
              v-if="
                connectionIdentityHintKey ===
                  'kubernetesIdentitySetup.sharedHint' ||
                connectionIdentityHintKey ===
                  'kubernetesIdentitySetup.personalHint'
              "
            >
              {{ $t("kubernetesIdentitySetup.identityRequirement") }}
            </p>
          </section>
          <section
            v-if="credentialStepFailed && problem"
            class="field field--wide credential-failure"
            role="alert"
          >
            <strong>{{ $t("integrations.credentialFailedTitle") }}</strong>
            <p>{{ $t(credentialProblemKey) }}</p>
            <p>{{ $t("integrations.metadataPreserved") }}</p>
            <small v-if="problem.correlationId">{{
              problem.correlationId
            }}</small>
          </section>
          <ProblemNotice
            v-if="problem && !credentialStepFailed"
            class="field--wide"
            :problem="problem"
            compact
          />
        </form>
        <template #actions>
          <button
            class="button"
            type="button"
            :disabled="busy"
            @click="closeConnectionDialog()"
          >
            {{ $t("common.cancel") }}
          </button>
          <button
            v-if="!sharedSSHMode"
            class="button button--primary"
            form="integration-form"
            type="submit"
            :disabled="busy"
          >
            {{
              busy
                ? "Сохраняем…"
                : credentialStepFailed
                  ? $t("integrations.retryCredential")
                  : dialogMode === "CREDENTIAL"
                    ? $t(
                        credentialConnection?.credentialsConfigured
                          ? "integrations.replaceCredential"
                          : "integrations.configureCredential",
                      )
                    : dialogMode === "EDIT"
                      ? $t("common.save")
                      : $t("integrations.connect")
            }}
          </button>
        </template>
      </ModalDialog>

      <ModalDialog
        v-if="deleteCandidate"
        :title="$t('integrationsRedesign.deleteTitle')"
        :busy="busy"
        size="md"
        @close="closeDeleteDialog"
      >
        <div class="delete-confirmation">
          <p>
            {{
              $t("integrationsRedesign.deleteWarning", {
                name: deleteCandidate.name,
              })
            }}
          </p>
          <p>{{ $t("integrationsRedesign.deleteConsequences") }}</p>
          <ProblemNotice v-if="problem" :problem="problem" compact />
        </div>
        <template #actions>
          <button
            class="button"
            type="button"
            :disabled="busy"
            @click="closeDeleteDialog()"
          >
            {{ $t("common.cancel") }}
          </button>
          <button
            class="button button--danger"
            type="button"
            :disabled="busy"
            @click="confirmDelete"
          >
            {{
              busy ? $t("integrationsRedesign.deleting") : $t("common.delete")
            }}
          </button>
        </template>
      </ModalDialog>
    </PageFrame>
  </Teleport>
</template>

<style scoped>
.integration-page {
  min-width: 0;
}
.connection-directory {
  display: grid;
  gap: 16px;
}
.connection-directory-actions {
  display: flex;
  align-items: center;
  gap: 8px;
}
.connection-create-scope {
  display: flex;
  flex-wrap: wrap;
  gap: 8px 20px;
  margin: 0;
  padding: 8px 0 0;
  border: 0;
}
.connection-create-scope legend {
  font-weight: 600;
}
.connection-create-scope label {
  display: inline-flex;
  align-items: center;
  gap: 8px;
}
.integration-page > :deep(.problem-notice) {
  margin-bottom: 14px;
}
.operation-success {
  margin-bottom: 14px;
  padding: 10px 12px;
  border: 1px solid color-mix(in srgb, var(--success) 32%, var(--border));
  border-radius: 8px;
  color: var(--text-secondary);
  background: var(--success-soft);
}
.credential-boundary {
  display: grid;
  gap: 6px;
  margin: 0;
  border-radius: 8px;
  background: var(--panel);
}
.github-setup-mode {
  display: grid;
  gap: 8px;
  border: 1px solid var(--hairline);
  border-radius: 8px;
  padding: 10px 12px;
}
.github-setup-mode label {
  display: flex;
  align-items: flex-start;
  gap: 9px;
}
.github-setup-mode label span {
  display: grid;
  gap: 3px;
}
.github-setup-mode small {
  color: var(--text-secondary);
}
.manifest-summary {
  display: grid;
  gap: 8px;
  margin: 0;
  padding: 12px;
  border: 1px solid var(--border);
  border-radius: 8px;
  background: var(--panel);
}
.manifest-summary > div:first-child,
.manifest-summary__facts {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}
.manifest-summary > div:first-child {
  justify-content: space-between;
}
.manifest-summary p {
  margin: 0;
  color: var(--muted);
}
.manifest-summary__operations summary {
  width: fit-content;
  cursor: pointer;
}
.manifest-summary__operations[open] .manifest-summary__facts {
  margin-top: 8px;
}
.manifest-summary__operation {
  display: grid;
  min-width: 0;
  gap: 4px;
  padding: 4px 7px;
  border: 1px solid var(--border);
  border-radius: 6px;
  color: var(--muted);
  background: var(--surface);
  font-size: 0.76rem;
}
.manifest-summary__operation-meta {
  display: flex;
  align-items: baseline;
  flex-wrap: wrap;
  gap: 4px 8px;
}
.manifest-summary__operation-meta code {
  color: var(--text-secondary);
  overflow-wrap: anywhere;
}
.manifest-summary__approval {
  color: var(--text);
  border: 1px solid var(--border);
  border-radius: 6px;
  padding: 1px 5px;
}
.credential-boundary p {
  margin-bottom: 0;
}
.credential-summary,
.credential-failure {
  margin: 0;
}
.connection-details {
  display: grid;
  gap: 14px;
  margin-top: 18px;
}
.connection-details__section {
  padding: 14px;
  border: 1px solid var(--border);
  border-radius: 8px;
}
.connection-details__section h3,
.connection-details__section p {
  margin: 0;
}
.connection-details__section h3 {
  margin-bottom: 8px;
}
.connection-details__section p + p {
  margin-top: 6px;
}
.connection-details__facts {
  display: grid;
  gap: 8px;
  margin: 0;
}
.connection-details__facts div {
  display: grid;
  grid-template-columns: minmax(140px, 1fr) minmax(0, 2fr);
  gap: 12px;
}
.connection-details__facts dd {
  min-width: 0;
  margin: 0;
  overflow-wrap: anywhere;
}
.connection-details__capabilities {
  display: grid;
  gap: 8px;
  max-height: 360px;
  overflow-y: auto;
  overscroll-behavior: contain;
  margin: 0;
  padding: 0;
  list-style: none;
}
.connection-details__capabilities li {
  min-width: 0;
  padding: 8px 10px;
  border: 1px solid var(--border);
  border-radius: 8px;
}
.connection-details__capabilities li span {
  margin-left: 8px;
  color: var(--muted);
}
.connection-details__capabilities li p {
  margin-top: 5px;
  color: var(--muted);
}
.connection-details__capabilities-toggle {
  margin-top: 8px;
}
.connection-details__actions {
  display: flex;
  width: 100%;
  min-width: 0;
  flex-wrap: wrap;
  gap: 8px;
}
.connection-details__actions .button {
  min-width: 0;
  max-width: 100%;
  white-space: normal;
  overflow-wrap: anywhere;
}
@media (max-width: 600px) {
  .connection-details__actions {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
  .connection-details__facts div {
    grid-template-columns: minmax(0, 1fr);
    gap: 4px;
  }
}
.credential-failure {
  display: grid;
  gap: 6px;
  padding: 12px;
  border: 1px solid var(--border-strong);
  border-radius: 8px;
  background: var(--warning-soft);
}
.credential-failure p {
  margin: 0;
}
.delete-confirmation {
  display: grid;
  gap: 10px;
}
.delete-confirmation p {
  margin: 0;
}
</style>
