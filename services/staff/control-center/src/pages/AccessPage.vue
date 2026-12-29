<script setup lang="ts">
import { computed, onMounted, ref, watch } from "vue";
import { useI18n } from "vue-i18n";
import { useRoute, useRouter } from "vue-router";

import AccessTabs from "@/features/access/components/AccessTabs.vue";
import BindingEditorDialog from "@/features/access/components/BindingEditorDialog.vue";
import BindingsPanel from "@/features/access/components/BindingsPanel.vue";
import EffectiveAccessPanel from "@/features/access/components/EffectiveAccessPanel.vue";
import GroupsPanel from "@/features/access/components/GroupsPanel.vue";
import ParticipantsPanel from "@/features/access/components/ParticipantsPanel.vue";
import PlatformMembershipEditorDialog from "@/features/access/components/PlatformMembershipEditorDialog.vue";
import ProjectMembershipEditorDialog from "@/features/access/components/ProjectMembershipEditorDialog.vue";
import RoleEditorDialog from "@/features/access/components/RoleEditorDialog.vue";
import RolesPanel from "@/features/access/components/RolesPanel.vue";
import { accessSections, type AccessSection } from "@/features/access/model";
import { useAccessStore } from "@/features/access/store";
import { usePlatformStore } from "@/features/platform/store";
import ProjectPicker from "@/features/projects/ProjectPicker.vue";
import type {
  AccessBinding,
  AccessBindingChangeInput,
  AccessBindingInput,
  AccessRole,
  AccessRoleInput,
  AccessSubject,
  Membership,
  OidcGroup,
  PlatformMembershipChangeInput,
  PlatformMembershipCreateInput,
  ProjectMembershipChangeInput,
} from "@/shared/api/generated/openapi/types.gen";
import { asProblem, type AppProblem } from "@/shared/api/problem";
import ModalDialog from "@/shared/ui/ModalDialog.vue";
import PageFrame from "@/shared/ui/PageFrame.vue";
import ProblemNotice from "@/shared/ui/ProblemNotice.vue";

const access = useAccessStore();
const platform = usePlatformStore();
const route = useRoute();
const router = useRouter();
const { t } = useI18n();

const projectRef = computed(() =>
  typeof route.params.projectRef === "string" ? route.params.projectRef : "",
);
const scopeProject = computed(() =>
  access.projects.find((project) => project.ref === projectRef.value),
);
const memberRef = computed(() =>
  typeof route.query.memberRef === "string" ? route.query.memberRef : "",
);
const memberSearch = computed(() =>
  projectRef.value && memberRef.value
    ? (access.projectMemberships.find(
        (membership) =>
          membership.projectRef === projectRef.value &&
          membership.user.ref === memberRef.value,
      )?.user.displayName ?? "")
    : "",
);
const selectedSubjectRef = computed(() => memberRef.value);
const routeSection = computed(() => {
  const raw =
    route.name === "access" ? route.params.section : route.query.section;
  return typeof raw === "string" &&
    accessSections.includes(raw as AccessSection)
    ? (raw as AccessSection)
    : "participants";
});
const platformMembershipPage = computed(() =>
  platform.realtimeSnapshot(
    "PLATFORM_MEMBERSHIP",
    projectRef.value || undefined,
  ),
);
const participantSubjects = computed(() =>
  access.subjects.filter((subject) => subject.kind !== "OIDC_GROUP"),
);
const bindingSubjects = computed<AccessSubject[]>(() => [
  ...access.subjects.filter((subject) => subject.kind !== "OIDC_GROUP"),
  ...access.groups.map((group) => ({
    ref: group.ref,
    kind: "OIDC_GROUP" as const,
    displayName: group.displayName,
    active: group.state === "ACTIVE",
    oidcGroupRefs: [],
  })),
]);
const editorAgentsProjectRef = ref("");
const editorAgents = computed(
  () => access.agents[editorAgentsProjectRef.value] ?? [],
);
const editorWorkflows = computed(
  () => access.workflows[editorAgentsProjectRef.value] ?? [],
);
const roleDialog = ref(false);
const bindingDialog = ref(false);
const platformDialog = ref(false);
const selectedPlatformMembership = ref<Membership>();
const selectedRole = ref<AccessRole>();
const selectedBinding = ref<AccessBinding>();
const selectedMembership = ref<Membership>();
const initialSubject = ref<AccessSubject>();
const mutationBusy = ref(false);
const mutationProblem = ref<AppProblem>();
const confirmation = ref<
  | { kind: "ARCHIVE_ROLE"; role: AccessRole }
  | { kind: "REVOKE_BINDING"; binding: AccessBinding; scopeName: string }
  | { kind: "REVOKE_MEMBERSHIP"; membership: Membership }
  | { kind: "REVOKE_PLATFORM_MEMBERSHIP"; membership: Membership }
>();

function inspectEffective(subject: AccessSubject): void {
  if (projectRef.value) {
    void router.push({
      name: "project-access",
      params: { projectRef: projectRef.value },
      query: { section: "effective", subjectRef: subject.ref },
    });
    return;
  }
  void router.push({
    name: "access",
    params: { section: "effective" },
    query: { subjectRef: subject.ref },
  });
}

function manageBindingMembership(binding: AccessBinding): void {
  const query = { section: "participants", memberRef: binding.subject.ref };
  if (binding.scope.projectRef) {
    void router.push({
      name: "project-access",
      params: { projectRef: binding.scope.projectRef },
      query,
    });
    return;
  }
  void router.push({
    name: "access",
    params: { section: "participants" },
    query,
  });
}

function addPlatformMember(): void {
  if (!access.platformMembershipActions.includes("MANAGE_MEMBERS")) return;
  selectedPlatformMembership.value = undefined;
  mutationProblem.value = undefined;
  platformDialog.value = true;
}

function editPlatformMember(membership: Membership): void {
  if (!membership.nextActions.includes("EDIT")) return;
  selectedPlatformMembership.value = membership;
  mutationProblem.value = undefined;
  platformDialog.value = true;
}

async function refreshMembershipAssignments(conflict = false): Promise<void> {
  await Promise.all([
    access.loadBindings({ projectRef: projectRef.value || undefined }),
    conflict || projectRef.value
      ? access.loadMembershipPresentation(projectRef.value, memberRef.value)
      : undefined,
  ]);
}

async function savePlatformMember(
  operation: () => Promise<Membership>,
  membership?: Membership,
): Promise<void> {
  if (mutationBusy.value) return;
  mutationBusy.value = true;
  mutationProblem.value = undefined;
  try {
    await operation();
    platformDialog.value = false;
    await refreshMembershipAssignments();
  } catch (error) {
    mutationProblem.value = asProblem(error);
    if (mutationProblem.value.kind === "conflict") {
      await refreshMembershipAssignments(true);
      if (membership) {
        selectedPlatformMembership.value = access.platformMemberships.find(
          (item) => item.ref === membership.ref,
        );
        if (!selectedPlatformMembership.value) platformDialog.value = false;
      }
    }
  } finally {
    mutationBusy.value = false;
  }
}

function createPlatformMember(input: PlatformMembershipCreateInput): void {
  if (!access.platformMembershipActions.includes("MANAGE_MEMBERS")) return;
  void savePlatformMember(() => access.createPlatformMembership(input));
}

function updatePlatformMember(input: PlatformMembershipChangeInput): void {
  const membership = selectedPlatformMembership.value;
  if (!membership?.nextActions.includes("EDIT")) return;
  void savePlatformMember(
    () => access.updatePlatformMembership(membership, input),
    membership,
  );
}

function revokePlatformMember(membership: Membership): void {
  if (!membership.nextActions.includes("REVOKE")) return;
  mutationProblem.value = undefined;
  confirmation.value = { kind: "REVOKE_PLATFORM_MEMBERSHIP", membership };
}

function selectSection(section: AccessSection): void {
  if (route.name === "project-access") {
    void router.push({
      name: "project-access",
      params: { projectRef: projectRef.value },
      query: { section },
    });
    return;
  }
  void router.push({ name: "access", params: { section } });
}

function selectScope(ref: string): void {
  if (ref) {
    void router.push({
      name: "project-access",
      params: { projectRef: ref },
      query: { section: routeSection.value },
    });
    return;
  }
  void router.push({ name: "access", params: { section: routeSection.value } });
}

async function loadSection(section = routeSection.value): Promise<void> {
  if (access.realtimeScopeKey === projectRef.value && !memberSearch.value)
    return;
  if (section === "participants") {
    await Promise.all([
      access.loadSubjects(memberSearch.value),
      access.loadBindings({ projectRef: projectRef.value || undefined }),
    ]);
  } else if (section === "groups") {
    await Promise.all([
      access.loadGroups(),
      access.loadSubjects(),
      access.loadBindings({ projectRef: projectRef.value || undefined }),
    ]);
  } else if (section === "roles") {
    await access.loadRoles(true);
  } else if (section === "bindings") {
    await Promise.all([
      access.loadSubjects(),
      access.loadBindings({
        projectRef: projectRef.value || undefined,
        includeRevoked: false,
      }),
    ]);
  } else {
    await Promise.all([
      access.loadSubjects(),
      access.loadPermissions(),
      access.loadRoles(),
    ]);
  }
}

function applyRealtimeBaseline(): boolean {
  const snapshot = platform.realtimeSnapshot(
    "MEMBERSHIP",
    projectRef.value || undefined,
  );
  if (!snapshot || access.realtimeScopeKey !== projectRef.value) return false;
  access.applySharedSnapshot({
    projects: platform.projectList,
    integrations: Object.values(platform.connections),
    platformMemberships: Object.values(platform.platformMemberships),
    platformMembershipActions: platform.platformMembershipActions,
  });
  return true;
}

const realtimeBaselineVersion = computed(() =>
  JSON.stringify([
    projectRef.value,
    platform.realtimeSnapshot("MEMBERSHIP", projectRef.value || undefined)
      ?.scopeKey,
    access.realtimeScopeKey,
    platform.projectList.map((item) => [item.ref, item.version]),
    Object.values(platform.connections).map((item) => [item.ref, item.version]),
    Object.values(platform.platformMemberships).map((item) => [
      item.ref,
      item.version,
    ]),
  ]),
);

async function loadProjectResources(value: string): Promise<void> {
  editorAgentsProjectRef.value = value;
  await Promise.all([access.loadAgents(value), access.loadWorkflows(value)]);
}

function createRole(): void {
  selectedRole.value = undefined;
  mutationProblem.value = undefined;
  roleDialog.value = true;
}

async function editRole(role: AccessRole): Promise<void> {
  selectedRole.value = role;
  mutationProblem.value = undefined;
  roleDialog.value = true;
  await access.loadRoleVersions(role.ref);
}

async function saveRole(input: AccessRoleInput): Promise<void> {
  mutationBusy.value = true;
  mutationProblem.value = undefined;
  try {
    await access.saveRole(input, selectedRole.value);
    roleDialog.value = false;
  } catch (error) {
    mutationProblem.value = asProblem(error);
    if (mutationProblem.value.kind === "conflict") await access.loadRoles(true);
  } finally {
    mutationBusy.value = false;
  }
}

function archiveRole(role: AccessRole): void {
  mutationProblem.value = undefined;
  confirmation.value = { kind: "ARCHIVE_ROLE", role };
}

function revokeBinding(binding: AccessBinding, scopeName = ""): void {
  mutationProblem.value = undefined;
  confirmation.value = { kind: "REVOKE_BINDING", binding, scopeName };
}

function editMembership(membership: Membership): void {
  if (!projectRef.value || !membership.nextActions.includes("EDIT")) return;
  selectedMembership.value = membership;
  mutationProblem.value = undefined;
}

async function saveMembership(
  input: ProjectMembershipChangeInput,
): Promise<void> {
  const membership = selectedMembership.value;
  if (!membership || !projectRef.value || mutationBusy.value) return;
  mutationBusy.value = true;
  mutationProblem.value = undefined;
  try {
    await access.saveProjectMembership(projectRef.value, membership, input);
    selectedMembership.value = undefined;
    await refreshMembershipAssignments();
  } catch (error) {
    mutationProblem.value = asProblem(error);
    if (mutationProblem.value.kind === "conflict") {
      await refreshMembershipAssignments(true);
      selectedMembership.value = access.projectMemberships.find(
        (item) => item.ref === membership.ref,
      );
    }
  } finally {
    mutationBusy.value = false;
  }
}

function revokeMembership(membership: Membership): void {
  if (!projectRef.value || !membership.nextActions.includes("REVOKE")) return;
  mutationProblem.value = undefined;
  confirmation.value = { kind: "REVOKE_MEMBERSHIP", membership };
}

function closeConfirmation(force = false): void {
  if (mutationBusy.value && !force) return;
  confirmation.value = undefined;
  mutationProblem.value = undefined;
}

async function confirmMutation(): Promise<void> {
  const requested = confirmation.value;
  if (!requested) return;
  mutationBusy.value = true;
  mutationProblem.value = undefined;
  try {
    if (requested.kind === "ARCHIVE_ROLE") {
      await access.archiveRole(requested.role);
    } else if (requested.kind === "REVOKE_BINDING") {
      await access.revokeBinding(requested.binding);
    } else if (requested.kind === "REVOKE_PLATFORM_MEMBERSHIP") {
      await access.revokePlatformMembership(requested.membership);
    } else {
      await access.revokeProjectMembership(
        projectRef.value,
        requested.membership,
      );
    }
    closeConfirmation(true);
    if (
      requested.kind === "REVOKE_PLATFORM_MEMBERSHIP" ||
      requested.kind === "REVOKE_MEMBERSHIP"
    )
      await refreshMembershipAssignments();
  } catch (error) {
    mutationProblem.value = asProblem(error);
    if (mutationProblem.value.kind === "conflict") {
      if (requested.kind === "ARCHIVE_ROLE") {
        await access.loadRoles(true);
      } else if (requested.kind === "REVOKE_BINDING") {
        await access.loadBindings({
          projectRef: projectRef.value || undefined,
          includeRevoked: true,
        });
      } else if (requested.kind === "REVOKE_PLATFORM_MEMBERSHIP") {
        await refreshMembershipAssignments(true);
        const latest = access.platformMemberships.find(
          (item) => item.ref === requested.membership.ref,
        );
        if (latest?.nextActions.includes("REVOKE"))
          confirmation.value = {
            kind: "REVOKE_PLATFORM_MEMBERSHIP",
            membership: latest,
          };
        else confirmation.value = undefined;
      } else {
        await refreshMembershipAssignments(true);
      }
    }
  } finally {
    mutationBusy.value = false;
  }
}

async function createBinding(subject?: AccessSubject): Promise<void> {
  if (mutationBusy.value) return;
  mutationBusy.value = true;
  selectedBinding.value = undefined;
  initialSubject.value = subject;
  editorAgentsProjectRef.value = projectRef.value;
  mutationProblem.value = undefined;
  try {
    await access.loadBindingRoles();
    if (access.problems.bindingRoles) {
      mutationProblem.value = access.problems.bindingRoles;
      return;
    }
    bindingDialog.value = true;
  } finally {
    mutationBusy.value = false;
  }
}

function createGroupBinding(group: OidcGroup): void {
  void createBinding({
    ref: group.ref,
    kind: "OIDC_GROUP",
    displayName: group.displayName,
    active: group.state === "ACTIVE",
    oidcGroupRefs: [],
  });
}

async function editBinding(binding: AccessBinding): Promise<void> {
  if (mutationBusy.value) return;
  mutationBusy.value = true;
  selectedBinding.value = binding;
  initialSubject.value = undefined;
  editorAgentsProjectRef.value = binding.scope.projectRef ?? "";
  mutationProblem.value = undefined;
  try {
    await access.loadBindingRoles();
    if (access.problems.bindingRoles) {
      mutationProblem.value = access.problems.bindingRoles;
      return;
    }
    bindingDialog.value = true;
    if (
      binding.scope.kind === "RESOURCE_INSTANCE" &&
      ["AGENT", "WORKFLOW"].includes(binding.scope.resourceKind ?? "") &&
      binding.scope.projectRef
    )
      void loadProjectResources(binding.scope.projectRef);
  } finally {
    mutationBusy.value = false;
  }
}

async function saveBinding(
  input: AccessBindingInput | AccessBindingChangeInput,
): Promise<void> {
  mutationBusy.value = true;
  mutationProblem.value = undefined;
  try {
    await access.saveBinding(input, selectedBinding.value);
    bindingDialog.value = false;
  } catch (error) {
    mutationProblem.value = asProblem(error);
    if (mutationProblem.value.kind === "conflict") {
      await access.loadBindings({
        projectRef: projectRef.value || undefined,
        includeRevoked: true,
      });
    }
  } finally {
    mutationBusy.value = false;
  }
}

watch(routeSection, (section) => {
  if (!applyRealtimeBaseline()) void loadSection(section);
  // При возврате из «Назначений» выборка могла остаться отфильтрованной.
  else if (section === "participants")
    void access.loadBindings({ projectRef: projectRef.value || undefined });
});
watch([projectRef, memberRef], ([value, selected]) => {
  if (applyRealtimeBaseline() && !selected) return;
  void Promise.all([
    loadSection(),
    access.loadMembershipPresentation(value, selected),
  ]);
});
watch(realtimeBaselineVersion, applyRealtimeBaseline);
onMounted(() => {
  if (!applyRealtimeBaseline()) {
    for (const key of [
      "permissions",
      "subjects",
      "groups",
      "roles",
      "bindings",
      "projects",
      "integrations",
      "platformMemberships",
      "projectMemberships",
    ] as const)
      access.loading[key] = true;
  }
});
</script>

<template>
  <PageFrame
    :title="$t('access.workspaceTitle')"
    :subtitle="
      $t(
        projectRef
          ? 'access.workspaceProjectSubtitle'
          : 'access.workspaceSubtitle',
      )
    "
  >
    <template #actions>
      <div
        class="access-scope-switch"
        :aria-label="$t('access.scopeSelector.label')"
      >
        <button
          class="button"
          :class="{ 'access-scope-switch__active': !projectRef }"
          type="button"
          :aria-pressed="!projectRef"
          @click="selectScope('')"
        >
          {{ $t("access.scopeSelector.organization") }}
        </button>
        <ProjectPicker
          :project="scopeProject"
          :placeholder="$t('access.scopeSelector.project')"
          :clearable="false"
          @select="selectScope"
        />
      </div>
      <button
        v-if="routeSection === 'participants'"
        class="button button--primary"
        type="button"
        :disabled="
          mutationBusy ||
          (!projectRef &&
            !access.platformMembershipActions.includes('MANAGE_MEMBERS'))
        "
        @click="projectRef ? createBinding() : addPlatformMember()"
      >
        {{
          projectRef
            ? $t("access.participants.createBinding")
            : $t("access.platformMembershipEditor.createTitle")
        }}
      </button>
    </template>
    <AccessTabs :active="routeSection" @select="selectSection" />
    <p v-if="routeSection === 'participants'" class="access-identity-note">
      {{ $t("access.participants.authorityHint") }}
    </p>
    <ProblemNotice
      v-if="access.problems.permissions"
      :problem="access.problems.permissions"
      @retry="access.loadPermissions"
    />
    <ProblemNotice
      v-if="mutationProblem && !roleDialog && !bindingDialog && !confirmation"
      :problem="mutationProblem"
      compact
    />

    <ParticipantsPanel
      v-if="routeSection === 'participants'"
      :initial-query="memberSearch"
      :selected-subject-ref="selectedSubjectRef"
      :subjects="participantSubjects"
      :groups="access.groups"
      :projects="access.projects"
      :bindings="access.problems.bindings ? [] : access.bindings"
      :bindings-unavailable="
        Boolean(
          access.problems.bindings ||
          access.loading.bindings ||
          access.realtimeScopeKey !== projectRef,
        )
      "
      :bindings-next-page-token="access.bindingNextPageToken"
      @more-bindings="
        access.loadBindings({ projectRef: projectRef || undefined }, true, 100)
      "
      :platform-memberships="access.platformMemberships"
      :project-memberships="access.projectMemberships"
      :project-ref="projectRef"
      :platform-memberships-unavailable="
        Boolean(
          access.problems.platformMemberships ||
          access.loading.platformMemberships ||
          !platformMembershipPage,
        )
      "
      :platform-memberships-partial="
        Boolean(platformMembershipPage?.nextPageToken)
      "
      :project-memberships-unavailable="
        Boolean(
          access.problems.projectMemberships ||
          access.loading.projectMemberships ||
          platform.realtimeSnapshot('MEMBERSHIP', projectRef)?.nextPageToken,
        )
      "
      :loading="access.loading.subjects"
      :problem="access.problems.subjects"
      :next-page-token="access.subjectNextPageToken"
      :mutation-busy="mutationBusy"
      @edit-membership="editMembership"
      @revoke-membership="revokeMembership"
      @search="
        (query, pageSize) =>
          access.loadSubjects(query, undefined, false, pageSize)
      "
      @more="
        (query, pageSize) =>
          access.loadSubjects(query, undefined, true, pageSize)
      "
      @bind="createBinding"
      @inspect-effective="inspectEffective"
      @edit-platform-membership="editPlatformMember"
      @revoke-platform-membership="revokePlatformMember"
      @retry="loadSection"
    />
    <GroupsPanel
      v-else-if="routeSection === 'groups'"
      :groups="access.groups"
      :bindings="access.bindings"
      :bindings-unavailable="Boolean(access.problems.bindings)"
      :loading="access.loading.groups"
      :problem="access.problems.groups"
      :next-page-token="access.groupNextPageToken"
      @search="(query, pageSize) => access.loadGroups(query, false, pageSize)"
      @more="(query, pageSize) => access.loadGroups(query, true, pageSize)"
      @bind="createGroupBinding"
      @retry="loadSection"
    />
    <RolesPanel
      v-else-if="routeSection === 'roles'"
      :roles="access.roles"
      :permissions="access.permissions"
      :permission-registry-unavailable="Boolean(access.problems.permissions)"
      :loading="access.loading.roles"
      :problem="access.problems.roles"
      :next-page-token="access.roleNextPageToken"
      @create="createRole"
      @edit="editRole"
      @archive="archiveRole"
      @search="
        (query, pageSize) => access.loadRoles(true, false, pageSize, query)
      "
      @more="(query, pageSize) => access.loadRoles(true, true, pageSize, query)"
      @retry="loadSection"
    />
    <BindingsPanel
      v-else-if="routeSection === 'bindings'"
      :bindings="access.bindings"
      :projects="access.projects"
      :agents-by-project="access.agents"
      :loading="access.loading.bindings"
      :problem="access.problems.bindings"
      :next-page-token="access.bindingNextPageToken"
      @create="createBinding()"
      @edit="editBinding"
      @revoke="revokeBinding"
      @manage-membership="manageBindingMembership"
      @search="
        (query, includeRevoked, pageSize) =>
          access.loadBindings(
            {
              query,
              projectRef: projectRef || undefined,
              includeRevoked,
            },
            false,
            pageSize,
          )
      "
      @more="
        (query, includeRevoked, pageSize) =>
          access.loadBindings(
            {
              query,
              projectRef: projectRef || undefined,
              includeRevoked,
            },
            true,
            pageSize,
          )
      "
      @retry="loadSection"
    />
    <EffectiveAccessPanel
      v-else
      :initial-project-ref="projectRef || undefined"
      :initial-subject-ref="
        typeof route.query.subjectRef === 'string'
          ? route.query.subjectRef
          : undefined
      "
      :subjects="bindingSubjects"
      :permissions="access.permissions"
      :roles="access.roles"
      :projects="access.projects"
      :agents="editorAgents"
      :workflows="editorWorkflows"
      :integrations="access.integrations"
      :effective="access.effective"
      :explanation="access.explanation"
      :simulation="access.simulation"
      :loading="
        access.loading.effective ||
        access.loading.explanation ||
        access.loading.simulation
      "
      :problem="
        access.problems.effective ||
        access.problems.explanation ||
        access.problems.simulation
      "
      @query="access.queryEffective"
      @explain="access.explain"
      @simulate="access.simulate"
      @load-project-resources="loadProjectResources"
      @clear="access.clearDecision"
    />

    <RoleEditorDialog
      v-if="roleDialog"
      :role="selectedRole"
      :permissions="access.permissions"
      :versions="
        selectedRole ? (access.roleVersions[selectedRole.ref] ?? []) : []
      "
      :busy="mutationBusy"
      :problem="mutationProblem"
      @close="roleDialog = false"
      @save="saveRole"
    />
    <ProjectMembershipEditorDialog
      v-if="selectedMembership"
      :membership="selectedMembership"
      :busy="mutationBusy"
      :problem="mutationProblem"
      @close="selectedMembership = undefined"
      @save="saveMembership"
    />
    <PlatformMembershipEditorDialog
      v-if="platformDialog"
      :membership="selectedPlatformMembership"
      :busy="mutationBusy"
      :problem="mutationProblem"
      @close="platformDialog = false"
      @create="createPlatformMember"
      @update="updatePlatformMember"
    />
    <BindingEditorDialog
      v-if="bindingDialog"
      :owner="platform.bootstrap?.platformRole === 'OWNER'"
      :binding="selectedBinding"
      :initial-subject="initialSubject"
      :default-project-ref="projectRef"
      :subjects="bindingSubjects"
      :roles="access.bindingRoles"
      :permissions="access.permissions"
      :projects="access.projects"
      :agents="editorAgents"
      :workflows="editorWorkflows"
      :integrations="access.integrations"
      :busy="mutationBusy"
      :problem="mutationProblem"
      @close="bindingDialog = false"
      @save="saveBinding"
      @load-project-resources="loadProjectResources"
    />
    <ModalDialog
      v-if="confirmation"
      :title="
        confirmation.kind === 'ARCHIVE_ROLE'
          ? $t('access.confirmation.archiveRoleTitle')
          : confirmation.kind === 'REVOKE_BINDING'
            ? $t('access.confirmation.revokeBindingTitle')
            : confirmation.kind === 'REVOKE_PLATFORM_MEMBERSHIP'
              ? $t('access.confirmation.revokePlatformMembershipTitle')
              : t('access.projectMembershipEditor.revoke')
      "
      :busy="mutationBusy"
      size="md"
      @close="closeConfirmation"
    >
      <p class="confirmation-copy">
        {{
          confirmation.kind === "ARCHIVE_ROLE"
            ? t("access.rolesWorkspace.archiveConfirm", {
                name: confirmation.role.currentVersion.name,
              })
            : confirmation.kind === "REVOKE_BINDING"
              ? t("access.bindingsWorkspace.revokeConfirm")
              : confirmation.kind === "REVOKE_PLATFORM_MEMBERSHIP"
                ? t("access.confirmation.revokePlatformMembership", {
                    name: confirmation.membership.user.displayName,
                  })
                : t("access.projectMembershipEditor.revokeConfirm", {
                    name: confirmation.membership.user.displayName,
                  })
        }}
      </p>
      <dl
        v-if="confirmation.kind === 'REVOKE_BINDING'"
        class="confirmation-binding"
      >
        <div>
          <dt>{{ $t("access.bindingEditor.subject") }}</dt>
          <dd>
            {{ confirmation.binding.subject.displayName }}
            <code>{{ confirmation.binding.subject.ref }}</code>
          </dd>
        </div>
        <div>
          <dt>{{ $t("access.bindingEditor.role") }}</dt>
          <dd>
            {{ confirmation.binding.roleVersion.name }}
            <small>
              {{
                $t("access.roleEditor.revision", {
                  revision: confirmation.binding.roleVersion.revision,
                })
              }}
            </small>
          </dd>
        </div>
        <div>
          <dt>{{ $t("access.bindingEditor.scope") }}</dt>
          <dd>
            {{
              confirmation.scopeName ||
              $t(`access.scope.values.${confirmation.binding.scope.kind}`)
            }}
            <small v-if="confirmation.scopeName">
              {{ $t(`access.scope.values.${confirmation.binding.scope.kind}`) }}
            </small>
            <code
              v-if="
                confirmation.binding.scope.resourceRef ||
                confirmation.binding.scope.projectRef
              "
            >
              {{
                confirmation.binding.scope.resourceRef ||
                confirmation.binding.scope.projectRef
              }}
            </code>
          </dd>
        </div>
      </dl>
      <ProblemNotice
        v-if="mutationProblem"
        :problem="mutationProblem"
        compact
      />
      <template #actions>
        <button
          class="button"
          type="button"
          :disabled="mutationBusy"
          @click="closeConfirmation()"
        >
          {{ $t("common.cancel") }}
        </button>
        <button
          class="button button--danger"
          type="button"
          :disabled="mutationBusy"
          @click="confirmMutation"
        >
          {{
            mutationBusy
              ? $t("access.confirmation.working")
              : confirmation.kind === "ARCHIVE_ROLE"
                ? $t("access.confirmation.archive")
                : confirmation.kind === "REVOKE_BINDING"
                  ? $t("access.confirmation.revoke")
                  : t("access.projectMembershipEditor.revoke")
          }}
        </button>
      </template>
    </ModalDialog>
  </PageFrame>
</template>

<style scoped>
.access-scope-switch {
  display: flex;
  align-items: center;
  gap: 6px;
  min-width: 0;
}
.access-scope-switch > :last-child {
  width: min(230px, 26vw);
  min-width: 160px;
}
.access-scope-switch__active {
  border-color: var(--accent);
  color: var(--accent-strong);
  background: var(--accent-soft);
}
.access-identity-note {
  margin: -4px 0 16px;
  padding: 10px 14px;
  border-left: 3px solid var(--accent);
  border-radius: 6px;
  color: var(--text);
  background: var(--accent-soft);
  font-size: 0.84rem;
  line-height: 1.45;
}
.confirmation-copy {
  margin: 0;
}
.confirmation-binding {
  display: grid;
  gap: 12px;
  margin: 16px 0 0;
}
.confirmation-binding > div {
  display: grid;
  grid-template-columns: minmax(0, 7rem) minmax(0, 1fr);
  gap: 12px;
}
.confirmation-binding dt {
  color: var(--muted);
}
.confirmation-binding dd {
  margin: 0;
  overflow-wrap: anywhere;
}
.confirmation-binding small,
.confirmation-binding code {
  display: block;
  color: var(--muted);
}
</style>
