<script setup lang="ts">
import { ref } from "vue";
import PageFrame from "@/shared/ui/PageFrame.vue";
import ModalDialog from "@/shared/ui/ModalDialog.vue";
import OverlayPanel from "@/shared/ui/OverlayPanel.vue";
import AgentProfilePanel from "@/features/agents/detail/AgentProfilePanel.vue";
import IntegrationConnectionsPanel from "@/features/integrations/ui/IntegrationConnectionsPanel.vue";
import IntegrationCatalogPanel from "@/features/integrations/ui/IntegrationCatalogPanel.vue";
import { buildIntegrationPackages } from "@/features/integrations/ui/model";
import ConfigurationCatalog from "@/features/managed-configurations/ConfigurationCatalog.vue";
import RoleImageCatalog from "@/features/role-images/RoleImageCatalog.vue";
import { useRoleImagesStore } from "@/features/role-images/store";
import { usePlatformStore } from "@/features/platform/store";
import { selectProjectRef } from "@/shared/project-context";
import AccessTabs from "@/features/access/components/AccessTabs.vue";
import GroupsPanel from "@/features/access/components/GroupsPanel.vue";
import ParticipantsPanel from "@/features/access/components/ParticipantsPanel.vue";
import RolesPanel from "@/features/access/components/RolesPanel.vue";
import BindingsPanel from "@/features/access/components/BindingsPanel.vue";
import EffectiveAccessPanel from "@/features/access/components/EffectiveAccessPanel.vue";
import type {
  AccessRole,
  AccessSubject,
  BootstrapState,
  ManagedConfigurationSummary,
  RoleImageRecipe,
  IntegrationConnection,
  IntegrationDefinition,
} from "@/shared/api/generated/openapi/types.gen";
import ProviderAccountsWorkspace from "@/features/providers/ProviderAccountsWorkspace.vue";
import { useProvidersStore } from "@/features/providers/store";

const dialog = ref("");
const name = "Проверка подключения к демонстрационному каталогу";
const date = "2026-08-30T08:00:00Z";
const projectRef = "project_demo";
const organizationRef = "organization_demo";
const platform = usePlatformStore();
platform.bootstrap = {
  organizationRef,
  currentUser: { ref: "user_demo", displayName: "Демонстрационный участник" },
} as BootstrapState;
selectProjectRef(projectRef);
const recipe: RoleImageRecipe = {
  ref: "recipe_project",
  scopeKind: "PROJECT",
  organizationRef,
  projectRef,
  version: 1,
  name,
  state: "ACTIVE",
  environment: { environmentKey: "standard" },
  generation: 1,
  promotedImageReady: false,
  sourceAvailable: false,
  managedLineage: {
    origin: "MANAGED",
    managedBy: "GIT",
    sourceRef: "repo_demo",
    sourceRevision: "a".repeat(64),
  },
  createdAt: date,
  updatedAt: date,
  nextActions: [],
};
platform.applyPlatformSnapshot("ROLE_IMAGE_RECIPE", projectRef, {
  catalog: {
    recipes: [recipe],
    organizationRecipes: [
      {
        ...recipe,
        scopeKind: "ORGANIZATION",
        projectRef: "",
        ref: "recipe_organization",
      },
    ],
    organizationRecipesPage: {},
    roleEnvironments: [],
  },
});
// Для проверки разметки достаточно готовых снимков без запроса прав на создание.
useRoleImagesStore().loadSupportingCatalogs = () => Promise.resolve();
const configuration: ManagedConfigurationSummary = {
  ref: "configuration_demo",
  kind: "INTEGRATION_DEFINITION",
  version: 1,
  name,
  managedBy: "GIT",
  source: "repo_demo",
  sourceRevision: "b".repeat(64),
  updatedAt: date,
  archived: false,
  nextActions: [],
};
platform.applyPlatformSnapshot("MANAGED_CONFIGURATION", projectRef, {
  catalog: {
    managedConfigurations: [
      configuration,
      {
        ...configuration,
        projectRef,
        kind: "PROMPT_TEMPLATE",
        ref: "prompt_demo",
      },
    ],
    managedConfigurationPages: [],
  },
});
const subject: AccessSubject = {
  ref: "user_demo",
  displayName: "Демонстрационный участник",
  kind: "USER",
  active: true,
  oidcGroupRefs: [],
};
const role: AccessRole = {
  ref: "role_demo",
  version: 1,
  kind: "CUSTOM",
  state: "ACTIVE",
  bindingCount: 1,
  updatedAt: date,
  currentVersion: {
    ref: "version_demo",
    roleRef: "role_demo",
    revision: 1,
    name: "Редактор документов",
    description: name,
    permissionKeys: [],
    allowedScopes: ["PROJECT"],
    changeComment: "",
    createdAt: date,
    createdBy: subject,
  },
};
const profile = ref({
  name,
  purpose: "Подготавливает отчёты",
  roleDescription: "Проверяет документы",
});
const definition: IntegrationDefinition = {
  key: "synthetic",
  name,
  description: "Демонстрационное подключение",
  category: "source-control",
  builtIn: true,
  version: 1,
  nextActions: [],
  connectionCount: 1,
  healthyConnectionCount: 1,
  available: true,
  capabilities: [],
  configurationFields: [],
  schemaVersion: "integrations.kodex.io/v1",
  definitionVersion: "3.0.0",
  origin: "SHIPPED",
  digest: "a".repeat(64),
  adapter: "SYNTHETIC_HTTP",
  adapterOwner: "integration-gateway",
  executionRoute: "MANAGED_MCP",
  adapterReadiness: "READY",
};
const connection: IntegrationConnection = {
  credentialDelivery: { kind: "TOKEN" },
  ref: "connection_fixture",
  version: 1,
  definitionKey: definition.key,
  name,
  state: "CONNECTED",
  credentialPolicy: "PROJECT_SHARED",
  credentialsConfigured: true,
  credentialsHint: "Не требуются",
  lastTestedAt: "2026-08-30T10:00:00Z",
  lastTestOutcome: "READY",
  capabilities: [],
  grants: [],
  nextActions: ["TEST", "DISABLE", "MANAGE_GRANTS", "UPDATE", "DELETE"],
  definitionVersion: definition.definitionVersion,
  definitionDigest: definition.digest,
  publicConfiguration: {},
};
useProvidersStore().applySnapshot(
  [
    {
      ref: "pacc_demo",
      externalAccountMasked: "de***mo",
      version: 1,
      definitionKey: "demo",
      name,
      state: "AUTHORIZED",
      enabled: true,
      ready: true,
      maximumConcurrentExecutions: 1,
      nextActions: [
        "EDIT",
        "CONFIGURE_CREDENTIAL",
        "DISABLE",
        "REVOKE",
        "DELETE",
      ],
      createdAt: "2026-08-30T08:00:00Z",
      updatedAt: "2026-08-30T08:00:00Z",
    },
  ],
  "",
  [],
  [
    {
      key: "demo",
      name: "Демонстрационная модель",
      description: name,
      authorizationMethods: ["API_KEY"],
      modelIds: ["demo"],
      defaultModelId: "demo",
      ready: true,
      available: true,
      readinessBlockers: [],
    },
  ],
);
</script>

<template>
  <PageFrame
    title="Администрирование"
    :subtitle="'Пример-' + 'длинного'.repeat(12)"
  >
    <template #actions>
      <button type="button" class="button" @click="dialog = 'modal'">
        Настройки модели
      </button>
      <button type="button" class="button" @click="dialog = 'panel'">
        Настройки подключения
      </button>
    </template>
    <AgentProfilePanel
      v-model="profile"
      role-name="Редактор"
      agent-ref="agent_demo"
      :busy="false"
      :dirty="true"
      :can-edit="true"
      :avatar-asset="{ state: 'AVAILABLE' }"
    />
    <ProviderAccountsWorkspace />
    <IntegrationCatalogPanel
      :packages="buildIntegrationPackages([definition], true)"
      :categories="[definition.category]"
      search=""
      category=""
    />
    <IntegrationConnectionsPanel
      :connections="[connection]"
      :definitions="{ [definition.key]: definition }"
      core-ready
      busy-ref=""
    />
    <RoleImageCatalog :project-ref="projectRef" />
    <RoleImageCatalog
      :organization-scope="{ kind: 'ORGANIZATION', organizationRef }"
    />
    <ConfigurationCatalog kind="INTEGRATION_DEFINITION" />
    <ConfigurationCatalog kind="PROMPT_TEMPLATE" />
    <AccessTabs active="participants" />
    <ParticipantsPanel
      :subjects="[subject]"
      :groups="[]"
      :projects="[]"
      :bindings="[]"
      :platform-memberships="[]"
      :project-memberships="[]"
    />
    <GroupsPanel
      :groups="[
        {
          ref: 'group_demo',
          displayName: 'Группа редакторов документов',
          state: 'ACTIVE',
          memberCount: 7,
          bindingCount: 2,
          syncedAt: date,
          lastSeenAt: date,
        },
      ]"
      :bindings="[]"
    />
    <RolesPanel :roles="[role]" :permissions="[]" />
    <BindingsPanel
      :projects="[]"
      :agents-by-project="{}"
      :bindings="[
        {
          ref: 'binding_demo',
          version: 1,
          state: 'ACTIVE',
          subject,
          roleVersion: role.currentVersion,
          scope: { kind: 'PROJECT', projectRef: 'project_demo' },
          conditions: { requireOwner: false },
          createdAt: date,
          updatedAt: date,
          managementKind: 'DIRECT',
        },
      ]"
    />
    <EffectiveAccessPanel
      :subjects="[subject]"
      :permissions="[]"
      :roles="[role]"
      :projects="[]"
      :agents="[]"
      :workflows="[]"
      :integrations="[]"
    />
    <ModalDialog v-if="dialog === 'modal'" :title="name" @close="dialog = ''">
      <label class="field">Описание<textarea /></label>
      <template #actions>
        <button class="button" type="button" @click="dialog = ''">
          Отменить изменения
        </button>
        <button class="button" type="button" @click="dialog = ''">
          Сохранить настройки модели
        </button>
      </template>
    </ModalDialog>
    <OverlayPanel
      :open="dialog === 'panel'"
      :ariaLabel="name"
      mode="responsive"
      close-label="Закрыть"
      @close="dialog = ''"
    >
      <template #header
        ><h2>{{ name }}</h2></template
      >
      <label class="field">Описание<textarea /></label>
      <template #footer>
        <button class="button" type="button" @click="dialog = ''">
          Сбросить настройки подключения
        </button>
        <button class="button" type="button" @click="dialog = ''">
          Сохранить настройки подключения
        </button>
      </template>
    </OverlayPanel>
  </PageFrame>
</template>

<style scoped>
.page-frame {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  gap: 16px;
  padding: 14px;
}
</style>
